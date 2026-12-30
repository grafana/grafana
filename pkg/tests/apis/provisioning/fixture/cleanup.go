package fixture

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/restmapper"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
)

const (
	WaitTimeoutDefault  = 60 * time.Second
	WaitIntervalDefault = 100 * time.Millisecond

	// waitTimeoutCleanup is the per-step budget for non-folder steps in
	// CleanupAllResources (repositories, connections, dashboards). It is
	// larger than the default per-operation wait because finalizers and
	// controller reconciliation can briefly hold these resources past the
	// initial delete call.
	waitTimeoutCleanup = 2 * WaitTimeoutDefault

	// waitTimeoutFolderCleanup is the budget for the folders step in
	// CleanupAllResources. Folders are force-deleted, so this is no longer
	// gated on the eventually-consistent empty-folder check; the larger budget
	// is a safety margin for the delete/list round-trips under SQLite write
	// contention when many folders are left over.
	waitTimeoutFolderCleanup = 4 * WaitTimeoutDefault

	orphanCleanupTimeout = 30 * time.Second
)

// CleanProvisioningDir removes all entries from the provisioning directory
// so that leftover files from a previous test don't interfere.
func (h *Helper) CleanProvisioningDir(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(h.ProvisioningPath)
	if err != nil {
		return
	}
	for _, entry := range entries {
		require.NoError(t, os.RemoveAll(filepath.Join(h.ProvisioningPath, entry.Name())),
			"failed to clean provisioning dir entry %s", entry.Name())
	}
}

func isTransientDeleteError(err error) bool {
	return apierrors.IsConflict(err) ||
		apierrors.IsServerTimeout(err) ||
		apierrors.IsTimeout(err) ||
		apierrors.IsTooManyRequests(err) ||
		apierrors.IsServiceUnavailable(err)
}

// isManagerRepositoryNotFound reports whether a NotFound names the repository that manages item.
// A managed resource is deleted through its repository, so the NotFound can be about the
// repository, not the resource. The resource is then orphaned and still there.
func isManagerRepositoryNotFound(err error, item unstructured.Unstructured) bool {
	statusErr, ok := errors.AsType[*apierrors.StatusError](err)
	if !ok || statusErr.ErrStatus.Reason != metav1.StatusReasonNotFound {
		return false
	}
	details := statusErr.ErrStatus.Details
	repo := provisioning.RepositoryResourceInfo.GroupResource()
	return details != nil &&
		details.Group == repo.Group &&
		details.Kind == repo.Resource &&
		details.Name == item.GetAnnotations()[utils.AnnoKeyManagerIdentity]
}

// deleteAndWait deletes all resources from a dynamic client and polls until none remain.
// A NotFound counts as deleted, unless it names the repository that manages the resource.
func deleteAndWait(ctx context.Context, client dynamic.ResourceInterface, timeout time.Duration, deleteOpts metav1.DeleteOptions) error {
	var lastTransient error
	deleteAll := func(items []unstructured.Unstructured) error {
		for _, item := range items {
			err := client.Delete(ctx, item.GetName(), deleteOpts)
			switch {
			case err != nil && isManagerRepositoryNotFound(err, item):
				return fmt.Errorf("deleteAndWait: delete %q: the resource is orphaned, its repository no longer exists: %w", item.GetName(), err)
			case err == nil, apierrors.IsNotFound(err):
			case isTransientDeleteError(err):
				lastTransient = fmt.Errorf("delete %q: %w", item.GetName(), err)
			default:
				return fmt.Errorf("deleteAndWait: delete %q: %w", item.GetName(), err)
			}
		}
		return nil
	}

	list, err := client.List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("deleteAndWait: initial list: %w", err)
	}
	if len(list.Items) == 0 {
		return nil
	}
	if err := deleteAll(list.Items); err != nil {
		return err
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	for {
		remaining, err := client.List(ctx, metav1.ListOptions{})
		if err != nil {
			return fmt.Errorf("deleteAndWait: list while polling: %w", err)
		}
		if len(remaining.Items) == 0 {
			return nil
		}
		if err := deleteAll(remaining.Items); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("deleteAndWait: context cancelled with %d items remaining (last transient error: %v): %w", len(remaining.Items), lastTransient, ctx.Err())
		case <-timer.C:
			return fmt.Errorf("deleteAndWait: timed out with %d items remaining (last transient error: %v)", len(remaining.Items), lastTransient)
		case <-ticker.C:
		}
	}
}

// supportedResourceClients returns a client for every resource that provisioning can manage
func (h *Helper) supportedResourceClients() (map[string]dynamic.ResourceInterface, error) {
	cfg := h.Org1.Admin.NewRestConfig()
	discoveryClient, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("create discovery client: %w", err)
	}
	groupResources, err := restmapper.GetAPIGroupResources(discoveryClient)
	if err != nil {
		return nil, fmt.Errorf("discover API resources: %w", err)
	}
	mapper := restmapper.NewDiscoveryRESTMapper(groupResources)
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("create dynamic client: %w", err)
	}

	clients := make(map[string]dynamic.ResourceInterface, len(resources.SupportedProvisioningResources))
	for _, supported := range resources.SupportedProvisioningResources {
		mapping, err := mapper.RESTMapping(supported.GroupKind)
		if err != nil {
			return nil, fmt.Errorf("resolve supported resource %s: %w", supported.GroupKind, err)
		}
		clients[supported.String()] = dyn.Resource(mapping.Resource).Namespace(h.Namespace)
	}
	return clients, nil
}

// orphanedResources returns, per repository that no longer exists, the supported resources it still
// manages, as "kind/name".
func (h *Helper) orphanedResources(ctx context.Context, clients map[string]dynamic.ResourceInterface) (orphanedByRepo map[string][]string, err error) {
	repos, err := h.Repositories.Resource.List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list repositories: %w", err)
	}
	existing := make(map[string]struct{}, len(repos.Items))
	for _, repo := range repos.Items {
		existing[repo.GetName()] = struct{}{}
	}

	orphanedByRepo = map[string][]string{}
	for kind, client := range clients {
		list, err := client.List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", kind, err)
		}
		for _, item := range list.Items {
			annotations := item.GetAnnotations()
			if annotations[utils.AnnoKeyManagerKind] != string(utils.ManagerKindRepo) {
				continue
			}
			manager := annotations[utils.AnnoKeyManagerIdentity]
			if _, ok := existing[manager]; manager != "" && !ok {
				orphanedByRepo[manager] = append(orphanedByRepo[manager], kind+"/"+item.GetName())
			}
		}
	}
	for _, resources := range orphanedByRepo {
		slices.Sort(resources)
	}
	return orphanedByRepo, nil
}

// describeOrphans formats orphanedResources for an error message.
func describeOrphans(orphaned map[string][]string) string {
	repos := make([]string, 0, len(orphaned))
	for repo := range orphaned {
		repos = append(repos, repo)
	}
	slices.Sort(repos)
	parts := make([]string, 0, len(repos))
	for _, repo := range repos {
		parts = append(parts, fmt.Sprintf("repository %q: %s", repo, strings.Join(orphaned[repo], ", ")))
	}
	return strings.Join(parts, "; ")
}

// cleanupOrphanedResources deletes resources where their
// repository has been deleted but the resource themselves were left behind.
func (h *Helper) cleanupOrphanedResources(ctx context.Context, timeout time.Duration) error {
	clients, err := h.supportedResourceClients()
	if err != nil {
		return err
	}
	orphaned, err := h.orphanedResources(ctx, clients)
	if err != nil {
		return err
	}
	if len(orphaned) == 0 {
		return nil
	}

	for name := range orphaned {
		var status int
		result := h.AdminREST.Post().
			Namespace(h.Namespace).
			Resource("repositories").
			Name(name).
			SubResource("jobs").
			Body(AsJSON(provisioning.JobSpec{Action: provisioning.JobActionDeleteResources})).
			SetHeader("Content-Type", "application/json").
			Do(ctx).StatusCode(&status)
		// The job name is fixed per repository. AlreadyExists means a cleanup job is still in flight, and
		// the wait below ends when its work is done.
		if err := result.Error(); err != nil && !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("create the orphan cleanup job for repository %q: %w", name, err)
		}
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		remaining, err := h.orphanedResources(ctx, clients)
		if err != nil {
			return err
		}
		if len(remaining) == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("context cancelled while the orphan cleanup job ran; still managed by a missing repository: %s: %w", describeOrphans(remaining), ctx.Err())
		case <-timer.C:
			return fmt.Errorf("the orphan cleanup job did not remove everything within %s; still managed by a missing repository: %s", timeout, describeOrphans(remaining))
		case <-ticker.C:
		}
	}
}

// CleanupAllResources deletes resources in dependency order: repositories
// reference connections, so they go first; dashboards/folders are cleaned last.
// It also clears the shared provisioning directory so leftover files from
// a previous test don't leak into the next one.
// Failures are fatal because cleanup is the primary test-isolation mechanism.
//
// Repositories, connections, and dashboards can be briefly blocked by an
// eventually-consistent signal (finalizers draining orphans, the search index
// catching up), so they get waitTimeoutCleanup.
//
// Folders are force-deleted (gracePeriodSeconds=0, enabled by
// FlagKubernetesFolderCascadeDelete). The default folder delete is rejected
// until the search index reflects that the folder is empty, and that index lag
// is unbounded under SQLite write contention — repeatedly bumping the timeout
// (see git history) only masks it. Cleanup deletes every folder anyway, so the
// empty-folder check serves no purpose here; bypassing it makes folder cleanup
// deterministic instead of racing the index.
func (h *Helper) CleanupAllResources(t *testing.T) {
	t.Helper()
	// t.Context() is cancelled before test cleanups run. Each wait has its own timeout.
	if err := h.cleanupAllResources(context.WithoutCancel(t.Context())); err != nil {
		t.Fatal(err)
	}
	h.CleanProvisioningDir(t)
}

// activeJobs describes the jobs that have not finished, as "name (action, state)".
func (h *Helper) activeJobs(ctx context.Context) ([]string, error) {
	list, err := h.Jobs.Resource.List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list jobs: %w", err)
	}
	active := make([]string, 0, len(list.Items))
	for _, job := range list.Items {
		action, _, _ := unstructured.NestedString(job.Object, "spec", "action")
		state, _, _ := unstructured.NestedString(job.Object, "status", "state")
		active = append(active, fmt.Sprintf("%s (%s, state %q)", job.GetName(), action, state))
	}
	return active, nil
}

// waitForJobsToFinish waits until no job is active and returns the jobs that still were when the time ran
// out. It never fails the test, so a cleanup can report the stuck jobs and carry on. A failed list is
// retried until the time runs out, and is returned only if the last list also failed.
func (h *Helper) waitForJobsToFinish(ctx context.Context, timeout time.Duration) ([]string, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(WaitIntervalDefault)
	defer ticker.Stop()
	var active []string
	var listErr error
	for {
		active, listErr = h.activeJobs(ctx)
		if listErr == nil && len(active) == 0 {
			return nil, nil
		}
		select {
		case <-ctx.Done():
			return active, ctx.Err()
		case <-timer.C:
			return active, listErr
		case <-ticker.C:
		}
	}
}

// cleanupAllResources removes everything a test can leave behind. When WaitForJobsBeforeCleanup is set it
// first waits for the active jobs to finish, because a job still running would write resources while they
// are being deleted. A job that does not finish is reported, but the resources are still deleted.
func (h *Helper) cleanupAllResources(ctx context.Context) error {
	var jobsErr error
	if h.WaitForJobsBeforeCleanup {
		stuck, err := h.waitForJobsToFinish(ctx, WaitTimeoutDefault)
		switch {
		case err != nil:
			jobsErr = fmt.Errorf("wait for the jobs to finish: %w", err)
		case len(stuck) > 0:
			jobsErr = fmt.Errorf("jobs still active: %s", strings.Join(stuck, ", "))
		}
	}
	return errors.Join(jobsErr, h.deleteAllResources(ctx))
}

// deleteAllResources removes everything a test can leave behind, in dependency order:
//  1. repositories, which also run their finalizers, and the connections they reference;
//  2. anything still managed by a repository that is gone. Every repository is deleted by now, anything left is an orphaned. We get orphaned resources if a sync
//
// job that creates a folder is running at the same time as the finalizer.
//  3. the remaining non-repo managed dashboards and folders.
func (h *Helper) deleteAllResources(ctx context.Context) error {
	type step struct {
		name       string
		client     dynamic.ResourceInterface
		timeout    time.Duration
		deleteOpts metav1.DeleteOptions
	}
	deleteSteps := func(steps ...step) error {
		for _, c := range steps {
			if err := deleteAndWait(ctx, c.client, c.timeout, c.deleteOpts); err != nil {
				return fmt.Errorf("CleanupAllResources(%s): %w", c.name, err)
			}
		}
		return nil
	}

	if err := deleteSteps(
		step{"repositories", h.Repositories.Resource, waitTimeoutCleanup, metav1.DeleteOptions{}},
		step{"connections", h.Connections.Resource, waitTimeoutCleanup, metav1.DeleteOptions{}},
	); err != nil {
		return err
	}

	if err := h.cleanupOrphanedResources(ctx, orphanCleanupTimeout); err != nil {
		return fmt.Errorf("CleanupAllResources(orphaned resources): %w", err)
	}

	forceDelete := metav1.DeleteOptions{GracePeriodSeconds: new(int64)}
	return deleteSteps(
		step{"dashboards", h.DashboardsV1.Resource, waitTimeoutCleanup, metav1.DeleteOptions{}},
		// Folders normally have to be empty before being deleted
		// However since we already deleted the contents (dashboards),
		// there may be a delay in the search index seeing these as deleted
		// Therefore we forceDelete folders
		step{"folders", h.Folders.Resource, waitTimeoutFolderCleanup, forceDelete},
	)
}
