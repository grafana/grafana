// Package gitsync checks that Git Sync data written by one Grafana version survives being
// read and rewritten by the other: the repository, the jobs it queues and archives, and what
// a sync provisioned. Each file covers one kind of data and the phases run them in turn.
package gitsync

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	appjobs "github.com/grafana/grafana/apps/provisioning/pkg/jobs"
	"github.com/grafana/grafana/apps/provisioning/pkg/safepath"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/apis/provisioning/common"
	"github.com/grafana/grafana/pkg/tests/compat"
)

// Every phase writes through the preferred version of the running build and reads through
// every version that build serves. The manifest records the versions each phase served, and
// the newer build fails when it no longer serves one, also when a new preferred version
// replaced it.

const (
	manifestName = "gitsync"
	pathFile     = "git-repository-path"
	tempPrefix   = "grafana-compat-gitsync-"
)

// covered are the resources whose served versions the manifest tracks: the ones the suite
// writes, and the ones a sync writes that it reads back.
var covered = []schema.GroupResource{repositories, jobsResource, historicJobs, folders, dashboards}

func TestMain(m *testing.M) { compat.Main(m) }

func TestCompatSetup(t *testing.T) {
	dir := compat.Dir(t)
	path := newRepositoryPath(t, dir)
	// A failed setup stops the round trip before Verify removes the directory.
	t.Cleanup(func() {
		if t.Failed() {
			_ = os.RemoveAll(path)
		}
	})
	if !t.Run("repository", func(t *testing.T) { setupRepository(t, path) }) {
		return
	}
	t.Run("queued job", func(t *testing.T) { setupQueuedJob(t, dir, path) })
}

func TestCompatUpdate(t *testing.T) {
	dir := compat.Dir(t)
	path := repositoryPath(t, dir)
	var queued *queuedJob
	if !t.Run("read before starting workers", func(t *testing.T) {
		e := server(t, path, false)
		requireVersions(t, e)
		queued = readRepositoryData(t, e, dir, "Original")
	}) {
		return
	}
	t.Run("process and update", func(t *testing.T) { processAndUpdate(t, dir, path, queued) })
}

func TestCompatVerify(t *testing.T) {
	dir := compat.Dir(t)
	path := repositoryPath(t, dir)
	t.Cleanup(func() { require.NoError(t, os.RemoveAll(path)) })
	var archive string
	if !t.Run("read archive before starting workers", func(t *testing.T) {
		e := server(t, path, false)
		requireVersions(t, e)
		archive = verifyArchive(t, e, dir)
	}) {
		return
	}
	// The workers finalize the deletion of the repository, and the archive outlives it.
	e := server(t, path, true)
	e.CleanupAllResources(t)
	deleteArchive(t, e, archive)
}

// env is a running server with the discovery of what it serves, which does not change while
// it runs, so each phase fetches it once.
type env struct {
	*common.ProvisioningTestHelper
	served map[schema.GroupResource]compat.Resource
}

// server starts Grafana on the shared database with the provisioning data in path. The
// workers process jobs and repositories, so a phase that must read data as it was left
// starts it without them.
func server(t *testing.T, path string, workers bool) *env {
	t.Helper()
	opts := common.DefaultGrafanaOpts(path)
	opts.DisableControllers = !workers
	opts.ProvisioningRepositoryTypes = []string{"local"}
	h := common.NewProvisioningTestHelper(t, compat.NewHelperWithOpts(t, opts), path)
	return &env{ProvisioningTestHelper: h, served: compat.Served(t, h.K8sTestHelper)}
}

// preferred is the version clients write through.
func (e *env) preferred(t *testing.T, gr schema.GroupResource) string {
	t.Helper()
	require.NotEmpty(t, e.served[gr].Versions, "%s is not served", gr)
	return e.served[gr].Versions[0]
}

func (e *env) client(gr schema.GroupResource, version string) dynamic.ResourceInterface {
	return e.GetResourceClient(apis.ResourceClientArgs{User: e.Org1.Admin, Namespace: e.Namespace, GVR: gr.WithVersion(version)}).Resource
}

// readVersions reads one object through every served version of its resource, and checks
// that each answers in the version it was asked for.
func (e *env) readVersions(t *testing.T, gr schema.GroupResource, name string) map[string]*unstructured.Unstructured {
	t.Helper()
	require.NotEmpty(t, e.served[gr].Versions, "%s is not served", gr)
	objects := make(map[string]*unstructured.Unstructured, len(e.served[gr].Versions))
	for _, version := range e.served[gr].Versions {
		obj, err := e.client(gr, version).Get(t.Context(), name, metav1.GetOptions{})
		require.NoError(t, err, "%s %s", gr.WithVersion(version), name)
		require.Equal(t, gr.WithVersion(version).GroupVersion().String(), obj.GetAPIVersion(), "%s %s", gr, name)
		objects[version] = obj
	}
	return objects
}

// recordVersions adds the versions this build serves for the covered resources to the manifest.
func recordVersions(t *testing.T, e *env) {
	t.Helper()
	manifest := compat.OpenVersionManifest(t, manifestName)
	for _, gr := range covered {
		require.NotEmpty(t, e.served[gr].Versions, "%s is not served", gr)
		manifest.Record(gr, e.served[gr].Versions...)
	}
	manifest.Save(t)
}

// requireVersions fails when the newer build no longer serves a version the other build served.
func requireVersions(t *testing.T, e *env) {
	t.Helper()
	compat.OpenVersionManifest(t, manifestName).RequireServed(t, e.served)
}

// newRepositoryPath makes the directory the local repository syncs from and remembers it for
// the later phases. The local repository rejects paths with hidden components, which the
// compat state directory has in a local workspace, so the directory is made elsewhere then.
func newRepositoryPath(t *testing.T, dir string) string {
	t.Helper()
	// A second setup would overwrite the only record of the first directory.
	require.NoFileExists(t, filepath.Join(dir, pathFile), "this data directory was set up already; use a new one for each round trip")
	// The directory has to outlive this phase, which t.TempDir() does not.
	path, err := os.MkdirTemp(scratchRoot(dir), tempPrefix) //nolint:usetesting
	require.NoError(t, err)
	if err := os.WriteFile(filepath.Join(dir, pathFile), []byte(path), 0o600); err != nil {
		require.NoError(t, os.Remove(path))
		t.Fatal(err)
	}
	return path
}

func scratchRoot(stateDir string) string {
	dir := filepath.Clean(stateDir)
	if filepath.IsAbs(dir) && safepath.IsSafe(filepath.Join(dir, tempPrefix+"4294967295")) == nil {
		return dir
	}
	return "/tmp"
}

func repositoryPath(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, pathFile)) // #nosec G304 -- file in the compat data directory
	require.NoError(t, err, "run TestCompatSetup first")
	path := string(data)
	require.Equal(t, scratchRoot(dir), filepath.Dir(path))
	require.True(t, strings.HasPrefix(filepath.Base(path), tempPrefix))
	return path
}

const (
	repo      = "compat-local"
	dashboard = "compat-git-dashboard"
	file      = "dashboard.json"
)

var (
	repositories = provisioning.RepositoryResourceInfo.GroupResource()
	jobsResource = provisioning.JobResourceInfo.GroupResource()
	historicJobs = provisioning.HistoricJobResourceInfo.GroupResource()
	folders      = schema.GroupResource{Group: "folder.grafana.app", Resource: "folders"}
	dashboards   = schema.GroupResource{Group: "dashboard.grafana.app", Resource: "dashboards"}
)

// jobIdentity is what the later phases check of the queued job, and of its archive: the name
// the server gave it, who created it, and the author that the recent jobs show.
type jobIdentity struct {
	Name         string
	UID          string
	Creator      string
	AuthorID     string
	AuthorOrigin string
	// Author and AuthorEmail are what the recent jobs show as the author: the name, or the email
	// when the name is missing.
	Author      string
	AuthorEmail string
}

// queuedJob is the pull job as the earlier phase left it.
type queuedJob struct {
	identity jobIdentity
	object   *unstructured.Unstructured
}

// setupRepository creates a local repository, with the workers on because it only
// becomes healthy once they have looked at it.
func setupRepository(t *testing.T, path string) {
	t.Helper()
	e := server(t, path, true)
	version := e.preferred(t, repositories)
	_, err := e.client(repositories, version).Create(t.Context(), &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": repositories.WithVersion(version).GroupVersion().String(),
		"kind":       e.served[repositories].Kind,
		"metadata":   map[string]any{"name": repo},
		"spec": map[string]any{
			"title":       "Original",
			"description": "Local dashboards",
			"type":        string(provisioning.LocalRepositoryType),
			"workflows":   []any{"write"},
			"sync":        map[string]any{"enabled": false, "target": "folder", "intervalSeconds": int64(3600)},
			"local":       map[string]any{"path": path},
		},
	}}, metav1.CreateOptions{})
	require.NoError(t, err)
	e.WaitForHealthyRepository(t, repo)
	readRepository(t, e, "Original")
}

// setupQueuedJob queues a pull job without workers, so the other version finds it unprocessed.
// The job is queued the way the Sync action does it, through the jobs of the repository, which
// also marks the sync of the repository as pending.
func setupQueuedJob(t *testing.T, dir, path string) {
	t.Helper()
	e := server(t, path, false)
	e.WriteToProvisioningPath(t, file, common.DashboardJSON(dashboard, "Git dashboard", 1))
	version := e.preferred(t, repositories)
	rsp := apis.DoRequest(e.K8sTestHelper, apis.RequestParams{
		User: e.Org1.Admin, Method: http.MethodPost, ContentType: "application/json",
		Path: fmt.Sprintf("/apis/%s/namespaces/%s/repositories/%s/jobs", repositories.WithVersion(version).GroupVersion(), e.Namespace, repo),
		// The option is not the zero value, so a version that drops it cannot pass by returning the default.
		Body: common.AsJSON(map[string]any{"action": string(provisioning.JobActionPull), "repository": repo, "pull": map[string]any{"incremental": true}}),
	}, &json.RawMessage{})
	require.Equal(t, http.StatusAccepted, rsp.Response.StatusCode, "%s", rsp.Body)
	var job unstructured.Unstructured
	require.NoError(t, job.UnmarshalJSON(rsp.Body))

	annotations := job.GetAnnotations()
	id := jobIdentity{
		Name: job.GetName(), UID: string(job.GetUID()), Creator: annotations[utils.AnnoKeyCreatedBy],
		AuthorID: annotations[appjobs.AnnoAuthorID], AuthorOrigin: annotations[appjobs.AnnoAuthorOrigin],
		Author: annotations[appjobs.AnnoAuthor], AuthorEmail: annotations[appjobs.AnnoAuthorEmail],
	}
	require.NotEmpty(t, id.Name)
	require.NotEmpty(t, id.UID)
	require.True(t, strings.HasPrefix(id.Creator, "user:"), "job creator %q", id.Creator)
	require.NotEmpty(t, id.AuthorID, "author of the job")
	require.NotEmpty(t, id.AuthorOrigin, "origin of the author of the job")
	require.NotEmpty(t, id.Author+id.AuthorEmail, "the name or the email of the author of the job")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "git-job.json"), common.AsJSON(id), 0o600))
	checkQueued(t, e, id)
	recordVersions(t, e)
}

// readRepositoryData checks the repository and the queued job before any worker touched them.
func readRepositoryData(t *testing.T, e *env, dir, title string) *queuedJob {
	t.Helper()
	readRepository(t, e, title)
	id := readIdentity(t, dir)
	return &queuedJob{identity: id, object: checkQueued(t, e, id)}
}

// processAndUpdate lets the workers process the queued job, checks what it archived and
// provisioned, and changes the repository through the preferred version.
func processAndUpdate(t *testing.T, dir, path string, queued *queuedJob) {
	t.Helper()
	e := server(t, path, true)
	history := e.AwaitJob(t, queued.object)
	// A failed pull archives its error, which is the first thing to show.
	checkArchivedPull(t, queued.identity, history, "the archive of the job", nil)
	// The worker stores the sync status of the repository around when it archived the job.
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		repository, err := e.client(repositories, e.preferred(t, repositories)).Get(t.Context(), repo, metav1.GetOptions{})
		if assert.NoError(c, err) {
			assert.Equal(c, "success", common.MustNestedString(repository.Object, "status", "sync", "state"))
		}
	}, common.WaitTimeoutDefault, common.WaitIntervalDefault)
	times := recordSyncTimes(t, e, dir, history)
	checkSync(t, e, queued.identity, times)
	checkArchive(t, e, queued.identity, string(history.GetUID()), times)
	checkProvisioned(t, e)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "git-archive-uid"), []byte(history.GetUID()), 0o600))

	_, err := e.client(repositories, e.preferred(t, repositories)).Patch(t.Context(), repo, types.MergePatchType,
		[]byte(`{"spec":{"title":"Updated"}}`), metav1.PatchOptions{})
	require.NoError(t, err)
	readRepository(t, e, "Updated")
	checkSync(t, e, queued.identity, times)
	recordVersions(t, e)
}

// verifyArchive reads the repository and the archived job the other version left, and returns
// the name of the archive.
func verifyArchive(t *testing.T, e *env, dir string) string {
	t.Helper()
	readRepository(t, e, "Updated")
	times := readSyncTimes(t, dir)
	checkSync(t, e, readIdentity(t, dir), times)
	uid, err := os.ReadFile(filepath.Join(dir, "git-archive-uid")) // #nosec G304 -- file in the compat data directory
	require.NoError(t, err)
	archive := checkArchive(t, e, readIdentity(t, dir), string(uid), times)
	checkProvisioned(t, e)
	return archive
}

// deleteArchive removes the archive the sync left, which the cleanup of the repository does not
// remove, and checks that no served version still finds it.
func deleteArchive(t *testing.T, e *env, name string) {
	t.Helper()
	require.NoError(t, e.client(historicJobs, e.preferred(t, historicJobs)).Delete(t.Context(), name, metav1.DeleteOptions{}))
	for _, version := range e.served[historicJobs].Versions {
		_, err := e.client(historicJobs, version).Get(t.Context(), name, metav1.GetOptions{})
		require.True(t, apierrors.IsNotFound(err), "archive %s through %s: %v", name, version, err)
	}
}

func readIdentity(t *testing.T, dir string) jobIdentity {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "git-job.json")) // #nosec G304 -- file in the compat data directory
	require.NoError(t, err, "run TestCompatSetup first")
	var id jobIdentity
	require.NoError(t, json.Unmarshal(data, &id))
	return id
}

// readRepository checks the repository through every served version.
func readRepository(t *testing.T, e *env, title string) {
	t.Helper()
	for version, obj := range e.readVersions(t, repositories, repo) {
		spec := common.MustFromUnstructured[provisioning.Repository](t, obj).Spec
		require.Equal(t, title, spec.Title, version)
		require.Equal(t, "Local dashboards", spec.Description, version)
		require.Equal(t, provisioning.LocalRepositoryType, spec.Type, version)
		require.NotNil(t, spec.Local, version)
		require.Equal(t, e.ProvisioningPath, spec.Local.Path, version)
		require.Equal(t, []provisioning.Workflow{"write"}, spec.Workflows, version)
		require.Equal(t, provisioning.SyncOptions{Target: "folder", IntervalSeconds: 3600}, spec.Sync, version)
	}
}

// syncTimes are the times the worker stored, in milliseconds, which the UI shows: the sync in
// the status of the repository, and the run in the status of the archived job.
type syncTimes struct {
	Started     int64
	Finished    int64
	JobStarted  int64
	JobFinished int64
}

// recordSyncTimes reads the times of the sync once the worker finished it, and of the archive
// of its job, and keeps them for the later phases, which must read exactly these in every version.
func recordSyncTimes(t *testing.T, e *env, dir string, archive *unstructured.Unstructured) syncTimes {
	t.Helper()
	repository, err := e.client(repositories, e.preferred(t, repositories)).Get(t.Context(), repo, metav1.GetOptions{})
	require.NoError(t, err)
	started, _, err := unstructured.NestedInt64(repository.Object, "status", "sync", "started")
	require.NoError(t, err)
	finished, _, err := unstructured.NestedInt64(repository.Object, "status", "sync", "finished")
	require.NoError(t, err)
	require.Positive(t, started, "the sync started")
	require.GreaterOrEqual(t, finished, started, "the sync finished after it started")
	jobStarted, _, err := unstructured.NestedInt64(archive.Object, "status", "started")
	require.NoError(t, err)
	jobFinished, _, err := unstructured.NestedInt64(archive.Object, "status", "finished")
	require.NoError(t, err)
	require.Positive(t, jobStarted, "the archived job started")
	require.GreaterOrEqual(t, jobFinished, jobStarted, "the archived job finished after it started")
	times := syncTimes{Started: started, Finished: finished, JobStarted: jobStarted, JobFinished: jobFinished}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "git-sync-times.json"), common.AsJSON(times), 0o600))
	return times
}

func readSyncTimes(t *testing.T, dir string) syncTimes {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "git-sync-times.json")) // #nosec G304 -- file in the compat data directory
	require.NoError(t, err, "run TestCompatUpdate first")
	var times syncTimes
	require.NoError(t, json.Unmarshal(data, &times))
	return times
}

// checkSync checks through every served version that the repository still reports the sync
// the pull job ran: it succeeded, refers to the job, and has the times the worker stored. The
// worker stores this status apart from the spec, so changing the spec must not lose it.
func checkSync(t *testing.T, e *env, id jobIdentity, times syncTimes) {
	t.Helper()
	for version, obj := range e.readVersions(t, repositories, repo) {
		require.Equal(t, "success", common.MustNestedString(obj.Object, "status", "sync", "state"), "sync state in %s", version)
		require.Equal(t, id.Name, common.MustNestedString(obj.Object, "status", "sync", "job"), "sync job in %s", version)
		started, _, err := unstructured.NestedInt64(obj.Object, "status", "sync", "started")
		require.NoError(t, err, version)
		finished, _, err := unstructured.NestedInt64(obj.Object, "status", "sync", "finished")
		require.NoError(t, err, version)
		require.Equal(t, times.Started, started, "start of the sync in %s", version)
		require.Equal(t, times.Finished, finished, "finish of the sync in %s", version)
	}
}

// checkQueued checks the queued job through every served version, and that nothing
// processed it: the sync of the repository is still pending, and there is no archive and no
// dashboard yet. It returns the job as the preferred version serves it.
func checkQueued(t *testing.T, e *env, id jobIdentity) *unstructured.Unstructured {
	t.Helper()
	for version, obj := range e.readVersions(t, repositories, repo) {
		require.Equal(t, "pending", common.MustNestedString(obj.Object, "status", "sync", "state"), "sync state of the repository in %s", version)
	}
	queued := e.readVersions(t, jobsResource, id.Name)
	for version, job := range queued {
		require.Equal(t, id.UID, string(job.GetUID()), version)
		checkPull(t, id, job, version)
	}
	// The Git Sync view lists the active jobs of a repository by its label.
	for _, version := range e.served[jobsResource].Versions {
		list, err := e.client(jobsResource, version).List(t.Context(), metav1.ListOptions{LabelSelector: jobs.LabelRepository + "=" + repo})
		require.NoError(t, err, "active jobs of the repository through %s", version)
		// The view renders the action and the author from the items of the list.
		var entry *unstructured.Unstructured
		for i := range list.Items {
			if string(list.Items[i].GetUID()) == id.UID {
				entry = &list.Items[i]
			}
		}
		require.NotNil(t, entry, "active jobs of the repository through %s list the queued job", version)
		require.Equal(t, jobsResource.WithVersion(version).GroupVersion().String(), entry.GetAPIVersion(), "version of the queued job listed through %s", version)
		checkPull(t, id, entry, version+" active jobs")
	}
	for _, version := range e.served[repositories].Versions {
		_, err := e.client(repositories, version).Get(t.Context(), repo, metav1.GetOptions{}, "jobs", id.UID)
		require.True(t, apierrors.IsNotFound(err), "unexpected archive through %s: %v", version, err)
	}
	_, err := e.DashboardsV1.Resource.Get(t.Context(), dashboard, metav1.GetOptions{})
	require.True(t, apierrors.IsNotFound(err), "unexpected dashboard lookup: %v", err)
	return queued[e.preferred(t, jobsResource)]
}

// checkPull checks what the job asked for, including the pull option a version could drop on
// the way out while the workers still process the stored job, and who the recent jobs show as
// its author.
func checkPull(t *testing.T, id jobIdentity, job *unstructured.Unstructured, version string) {
	t.Helper()
	annotations := job.GetAnnotations()
	require.Equal(t, id.Creator, annotations[utils.AnnoKeyCreatedBy], version)
	require.Equal(t, id.AuthorID, annotations[appjobs.AnnoAuthorID], "author of the job in %s", version)
	require.Equal(t, id.AuthorOrigin, annotations[appjobs.AnnoAuthorOrigin], "origin of the author of the job in %s", version)
	require.Equal(t, id.Author, annotations[appjobs.AnnoAuthor], "name of the author of the job in %s", version)
	require.Equal(t, id.AuthorEmail, annotations[appjobs.AnnoAuthorEmail], "email of the author of the job in %s", version)
	require.Equal(t, repo, common.MustNestedString(job.Object, "spec", "repository"), version)
	require.Equal(t, "pull", common.MustNestedString(job.Object, "spec", "action"), version)
	incremental, found, err := unstructured.NestedBool(job.Object, "spec", "pull", "incremental")
	require.NoError(t, err, version)
	require.True(t, found, "spec.pull.incremental in %s", version)
	require.True(t, incremental, "the pull is incremental in %s", version)
}

// checkArchive checks the archive of the pull job and returns its name. Each served version of the repository
// returns it by the UID of the job and in the recent jobs of the repository, which select it
// by different labels. The checks that do not depend on the version of the repository run once:
// the archive leaves the active queue and every served version of the historic jobs returns it.
func checkArchive(t *testing.T, e *env, id jobIdentity, wantUID string, times syncTimes) string {
	t.Helper()
	var archiveName string
	for _, version := range e.served[repositories].Versions {
		client := e.client(repositories, version)
		history, err := client.Get(t.Context(), repo, metav1.GetOptions{}, "jobs", id.UID)
		require.NoError(t, err, "archive of the job through %s", version)
		checkArchivedPull(t, id, history, version, &times)
		require.Equal(t, wantUID, string(history.GetUID()), "archive through %s", version)
		archiveName = history.GetName()

		recent, err := client.Get(t.Context(), repo, metav1.GetOptions{}, "jobs")
		require.NoError(t, err, "recent jobs through %s", version)
		items, _, err := unstructured.NestedSlice(recent.Object, "items")
		require.NoError(t, err)
		var entry *unstructured.Unstructured
		for _, item := range items {
			job, ok := item.(map[string]any)
			require.True(t, ok, "recent job in %s", version)
			candidate := &unstructured.Unstructured{Object: job}
			if candidate.GetLabels()[jobs.LabelJobOriginalUID] == id.UID {
				entry = candidate
			}
		}
		require.NotNil(t, entry, "recent jobs of the repository through %s list the archive of the job", version)
		// The Recent Jobs view reads the action, outcome and author from this entry.
		checkArchivedPull(t, id, entry, version+" recent jobs", &times)
	}

	require.EventuallyWithT(t, func(c *assert.CollectT) {
		for _, version := range e.served[jobsResource].Versions {
			_, err := e.client(jobsResource, version).Get(t.Context(), id.Name, metav1.GetOptions{})
			assert.True(c, apierrors.IsNotFound(err), "archived job should leave the active queue in %s: %v", version, err)
		}
	}, common.WaitTimeoutDefault, common.WaitIntervalDefault)
	for version, archived := range e.readVersions(t, historicJobs, archiveName) {
		checkArchivedPull(t, id, archived, version, &times)
		require.Equal(t, wantUID, string(archived.GetUID()), version)
	}
	return archiveName
}

// checkArchivedPull checks the archived job, and its start and finish when the times are known,
// which Recent Jobs shows as the start time and the duration.
func checkArchivedPull(t *testing.T, id jobIdentity, archived *unstructured.Unstructured, version string, times *syncTimes) {
	t.Helper()
	checkPull(t, id, archived, version)
	if times != nil {
		started, _, err := unstructured.NestedInt64(archived.Object, "status", "started")
		require.NoError(t, err, version)
		finished, _, err := unstructured.NestedInt64(archived.Object, "status", "finished")
		require.NoError(t, err, version)
		require.Equal(t, times.JobStarted, started, "start of the archived job in %s", version)
		require.Equal(t, times.JobFinished, finished, "finish of the archived job in %s", version)

		// Recent Jobs shows the counts of what the pull changed: the one dashboard it created.
		require.Equal(t, "completed successfully", common.MustNestedString(archived.Object, "status", "message"), version)
		summary, _, err := unstructured.NestedSlice(archived.Object, "status", "summary")
		require.NoError(t, err, version)
		require.Len(t, summary, 1, "summary of the archived job in %s", version)
		entry, ok := summary[0].(map[string]any)
		require.True(t, ok, version)
		require.Equal(t, "dashboard.grafana.app", entry["group"], version)
		require.Equal(t, "Dashboard", entry["kind"], version)
		for _, count := range []string{"create", "write", "totalChanges"} {
			require.EqualValues(t, 1, entry[count], "%s of the archived job summary in %s", count, version)
		}
	}
	require.Equal(t, id.UID, archived.GetLabels()[jobs.LabelJobOriginalUID], version)
	require.Equal(t, "success", common.MustNestedString(archived.Object, "status", "state"), "%v", archived.Object["status"])
	require.Empty(t, common.MustNestedStringSlice(archived.Object, "status", "errors"), version)
}

// checkProvisioned waits for the dashboard the sync provisioned, then checks through every
// served version of the folders and dashboards that the wrapper folder of the repository is
// still managed by it, and that the dashboard still sits in that folder, managed by the
// repository at the file it came from.
func checkProvisioned(t *testing.T, e *env) {
	t.Helper()
	common.RequireRepoManagedDashboard(t, e.DashboardsV1, dashboard, repo, file)
	common.RequireDashboardTitle(t, e.DashboardsV1, dashboard, "Git dashboard")
	for version, obj := range e.readVersions(t, folders, repo) {
		requireConverted(t, obj, "wrapper folder in "+version)
		annotations := obj.GetAnnotations()
		require.Equal(t, string(utils.ManagerKindRepo), annotations[utils.AnnoKeyManagerKind], "wrapper folder in %s", version)
		require.Equal(t, repo, annotations[utils.AnnoKeyManagerIdentity], "wrapper folder in %s", version)
	}
	for version, obj := range e.readVersions(t, dashboards, dashboard) {
		requireConverted(t, obj, "dashboard in "+version)
		annotations := obj.GetAnnotations()
		require.Equal(t, string(utils.ManagerKindRepo), annotations[utils.AnnoKeyManagerKind], version)
		require.Equal(t, repo, annotations[utils.AnnoKeyManagerIdentity], version)
		require.Equal(t, file, annotations[utils.AnnoKeySourcePath], version)
		require.Equal(t, repo, annotations[utils.AnnoKeyFolder], "the dashboard sits in the wrapper folder in %s", version)
		require.Equal(t, "Git dashboard", common.MustNestedString(obj.Object, "spec", "title"), version)
	}
}

// requireConverted fails when a version served the object but reports that it could not
// convert it, which still reads successfully, with the requested version and a partial spec.
func requireConverted(t *testing.T, obj *unstructured.Unstructured, what string) {
	t.Helper()
	failed, _, _ := unstructured.NestedBool(obj.Object, "status", "conversion", "failed")
	if failed {
		msg, _, _ := unstructured.NestedString(obj.Object, "status", "conversion", "error")
		t.Fatalf("%s: conversion failed: %s", what, msg)
	}
}
