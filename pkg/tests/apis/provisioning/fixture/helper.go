// Package fixture provides provisioning test helpers that run Grafana without a Git server.
// Keep container-backed helpers in provisioning/common: their dependencies run host probes at init time.
package fixture

import (
	"context"
	"os"
	"path"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"

	dashboardV0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashboardV1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	dashboardsV2 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2"
	dashboardsV2alpha1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2alpha1"
	dashboardsV2beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2beta1"
	folder "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/apiserver"
	"github.com/grafana/grafana/pkg/tests/testinfra"
)

type Helper struct {
	*apis.K8sTestHelper
	Environment      *apiserver.Environment
	ProvisioningPath string
	Namespace        string // Namespace for this helper (set by WithNamespace or defaults to "default")

	// Default clients for Org1 (backwards compatibility)
	Repositories       *apis.K8sResourceClient
	Connections        *apis.K8sResourceClient
	Jobs               *apis.K8sResourceClient
	Folders            *apis.K8sResourceClient
	DashboardsV0       *apis.K8sResourceClient
	DashboardsV1       *apis.K8sResourceClient
	DashboardsV2       *apis.K8sResourceClient
	DashboardsV2alpha1 *apis.K8sResourceClient
	DashboardsV2beta1  *apis.K8sResourceClient
	AdminREST          *rest.RESTClient
	EditorREST         *rest.RESTClient
	ViewerREST         *rest.RESTClient

	// WaitForJobsBeforeCleanup makes the cleanup wait for active jobs to finish before it deletes anything.
	WaitForJobsBeforeCleanup bool
}

// WithNamespace returns a new Helper scoped to the specified namespace and user.
// This is useful for multi-org testing where you need separate helpers for different organizations.
func (h *Helper) WithNamespace(t *testing.T, namespace string, user apis.User) *Helper {
	t.Helper()
	gv := &schema.GroupVersion{Group: "provisioning.grafana.app", Version: "v0alpha1"}

	scoped := &Helper{
		ProvisioningPath: h.ProvisioningPath,
		Namespace:        namespace,
		K8sTestHelper:    h.K8sTestHelper,

		AdminREST:  user.RESTClient(t, gv),
		EditorREST: user.RESTClient(t, gv),
		ViewerREST: user.RESTClient(t, gv),
	}
	scoped.setClients(func(gvr schema.GroupVersionResource) *apis.K8sResourceClient {
		return scoped.GetResourceClient(apis.ResourceClientArgs{User: user, Namespace: namespace, GVR: gvr})
	})
	return scoped
}

// New attaches the provisioning clients to an existing server and
// leaves its data alone, for suites that carry data from one server to the next.
func New(t *testing.T, k8sHelper *apis.K8sTestHelper, provisioningPath string) *Helper {
	t.Helper()
	gv := &schema.GroupVersion{Group: "provisioning.grafana.app", Version: "v0alpha1"}

	h := &Helper{
		ProvisioningPath: provisioningPath,
		Namespace:        "default", // Default namespace (org1)
		K8sTestHelper:    k8sHelper,

		AdminREST:  k8sHelper.Org1.Admin.RESTClient(t, gv),
		EditorREST: k8sHelper.Org1.Editor.RESTClient(t, gv),
		ViewerREST: k8sHelper.Org1.Viewer.RESTClient(t, gv),
	}
	h.setClients(func(gvr schema.GroupVersionResource) *apis.K8sResourceClient {
		return h.GetResourceClient(apis.ResourceClientArgs{User: k8sHelper.Org1.Admin, Namespace: h.Namespace, GVR: gvr})
	})
	return h
}

// NewInProcess attaches the provisioning clients to an isolated API server.
func NewInProcess(t *testing.T, env *apiserver.Environment, org1 apiserver.OrgUsers, provisioningPath string) *Helper {
	t.Helper()
	gv := provisioning.RepositoryResourceInfo.GroupVersion()
	h := &Helper{
		Environment:      env,
		ProvisioningPath: provisioningPath,
		Namespace:        org1.Admin.Identity.GetNamespace(),
		AdminREST:        env.RESTClient(t, org1.Admin, &gv),
		EditorREST:       env.RESTClient(t, org1.Editor, &gv),
		ViewerREST:       env.RESTClient(t, org1.Viewer, &gv),
	}
	h.setClients(func(gvr schema.GroupVersionResource) *apis.K8sResourceClient {
		return apis.NewResourceClient(t, env.GetResourceClient(t, apiserver.ResourceClientArgs{User: org1.Admin, GVR: gvr}))
	})
	return h
}

func (h *Helper) setClients(client func(schema.GroupVersionResource) *apis.K8sResourceClient) {
	h.Repositories = client(provisioning.RepositoryResourceInfo.GroupVersionResource())
	h.Connections = client(provisioning.ConnectionResourceInfo.GroupVersionResource())
	h.Jobs = client(provisioning.JobResourceInfo.GroupVersionResource())
	h.Folders = client(folder.FolderResourceInfo.GroupVersionResource())
	h.DashboardsV0 = client(dashboardV0.DashboardResourceInfo.GroupVersionResource())
	h.DashboardsV1 = client(dashboardV1.DashboardResourceInfo.GroupVersionResource())
	h.DashboardsV2 = client(dashboardsV2.DashboardResourceInfo.GroupVersionResource())
	h.DashboardsV2alpha1 = client(dashboardsV2alpha1.DashboardResourceInfo.GroupVersionResource())
	h.DashboardsV2beta1 = client(dashboardsV2beta1.DashboardResourceInfo.GroupVersionResource())
}

func (h *Helper) AwaitJob(t *testing.T, job *unstructured.Unstructured) *unstructured.Unstructured {
	t.Helper()

	repo := job.GetLabels()[jobs.LabelRepository]
	require.NotEmpty(t, repo)

	var lastResult *unstructured.Unstructured
	// EventuallyWithT fails via FailNow, which still runs deferred calls, so this
	// only fires when the job never reached the historic store.
	defer func() {
		if lastResult == nil {
			h.logUnarchivedJob(t, job)
		}
	}()
	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		result, err := h.Repositories.Resource.Get(t.Context(), repo, metav1.GetOptions{},
			"jobs", string(job.GetUID()))

		if !assert.False(collect, apierrors.IsNotFound(err)) {
			collect.Errorf("job '%s' not found, still waiting for it to complete", job.GetName())
			return
		}

		assert.NoError(collect, err, "failed to get job '%s' to be found", job.GetName())
		if err != nil {
			return
		}

		lastResult = result
	}, WaitTimeoutDefault, WaitIntervalDefault)
	require.NotNil(t, lastResult, "expected job result to be non-nil")

	return lastResult
}

// logUnarchivedJob explains why a job never showed up in the historic store by
// checking whether it is still in the active store. Job names are deterministic,
// so the UID is compared to rule out a namesake.
func (h *Helper) logUnarchivedJob(t *testing.T, job *unstructured.Unstructured) {
	t.Helper()

	// t.Context() is already cancelled by the time a timed-out wait unwinds.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
	defer cancel()

	name := job.GetName()
	active, err := h.Jobs.Resource.Get(ctx, name, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		t.Logf("job %q (uid %s) is gone from the active store and was never archived", name, job.GetUID())
	case err != nil:
		t.Logf("job %q: could not inspect the active store: %v", name, err)
	case active.GetUID() != job.GetUID():
		t.Logf("job %q: active store holds a different job (uid %s, expected %s)", name, active.GetUID(), job.GetUID())
	default:
		state, _, _ := unstructured.NestedString(active.Object, "status", "state")
		claim := active.GetLabels()[jobs.LabelJobClaim]
		if claim == "" {
			t.Logf("job %q is still active and was never claimed (status.state=%q)", name, state)
			return
		}
		// The claim label is the claim time in unix millis; the owner token is deliberately not logged.
		claimedAt, parseErr := strconv.ParseInt(claim, 10, 64)
		if parseErr != nil {
			t.Logf("job %q is still active and claimed (status.state=%q, unparsable claim %q)", name, state, claim)
			return
		}
		t.Logf("job %q is still active and claimed %s ago (status.state=%q)",
			name, time.Since(time.UnixMilli(claimedAt)).Round(time.Second), state)
	}
}

// WriteToProvisioningPath writes raw data to a file inside the provisioning path.
// Parent directories are created automatically.
func (h *Helper) WriteToProvisioningPath(t *testing.T, name string, data []byte) {
	t.Helper()
	fullPath := path.Join(h.ProvisioningPath, name)
	t.Logf("Writing file to provisioning path '%s'", fullPath)
	err := os.MkdirAll(path.Dir(fullPath), 0o750)
	require.NoError(t, err, "failed to create directories for provisioning path")
	err = os.WriteFile(fullPath, data, 0o600)
	require.NoError(t, err, "failed to write file to provisioning path")
}

// WaitForHealthyRepository waits for a repository to become healthy.
func (h *Helper) WaitForHealthyRepository(t *testing.T, name string) {
	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		repoStatus, err := h.Repositories.Resource.Get(t.Context(), name, metav1.GetOptions{})
		if !assert.NoError(collect, err, "failed to get repository status") {
			return
		}
		errType := MustNestedString(repoStatus.Object, "status", "health", "error")
		assert.Empty(collect, errType, "repository %s has health error: %s - %v", name, errType, repoStatus.Object)
		msgs := MustNestedStringSlice(repoStatus.Object, "status", "health", "message")
		assert.Empty(collect, msgs, "repository %s has health messages: %v", name, msgs)
		status, found, err := unstructured.NestedBool(repoStatus.Object, "status", "health", "healthy")
		assert.NoError(collect, err)
		assert.True(collect, found, "repository %s does not have health status", name)
		assert.True(collect, status, "repository %s is not healthy yet", name)
	}, WaitTimeoutDefault, WaitIntervalDefault, "repository %s should become healthy", name)
}

// DefaultGrafanaOpts configures unified storage and allowed sync targets for provisioning tests.
func DefaultGrafanaOpts(provisioningPath string) testinfra.GrafanaOpts {
	return testinfra.GrafanaOpts{
		EnableFeatureToggles: []string{
			featuremgmt.FlagProvisioningExport,
			// Lets CleanupAllResources force-delete folders (gracePeriodSeconds=0),
			// bypassing the eventually-consistent "folder is empty" admission check.
			// Normal (non-force) deletes still enforce the check, so test behavior
			// outside cleanup is unchanged.
			featuremgmt.FlagKubernetesFolderCascadeDelete,
		},
		// Provisioning requires resources to be fully migrated to unified storage.
		// Mode5 ensures reads/writes go to unified storage, and EnableMigration
		// enables the data migration at startup to migrate legacy data.
		UnifiedStorageConfig: map[string]setting.UnifiedStorageConfig{
			"dashboards.dashboard.grafana.app": {
				DualWriterMode:  grafanarest.Mode5,
				EnableMigration: true,
			},
			"folders.folder.grafana.app": {
				DualWriterMode:  grafanarest.Mode5,
				EnableMigration: true,
			},
		},
		// Longer batched RV WithTx deadline via [unified_storage] resource_version_batch_transaction_timeout.
		UnifiedStorageResourceVersionBatchTransactionTimeout: 60 * time.Second,
		PermittedProvisioningPaths:                           ".|" + provisioningPath,
		// Allow folder, instance, and folderless sync targets for tests
		// (instance is needed for export jobs, folder for most operations,
		// folderless for top-level sync without a wrapper folder)
		ProvisioningAllowedTargets: []string{"folder", "instance", "folderless"},
		// Tests use a local Gitea server over http:// with a token, so permit the
		// otherwise-rejected http:// + token combination.
		ProvisioningAllowInsecure: true,
	}
}
