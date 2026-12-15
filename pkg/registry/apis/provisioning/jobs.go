package provisioning

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/open-feature/go-sdk/openfeature"

	"github.com/grafana/grafana/apps/provisioning/pkg/apis/auth"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	appjobs "github.com/grafana/grafana/apps/provisioning/pkg/jobs"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
)

type JobQueueGetter interface {
	GetJobQueue() jobs.Queue
}

type jobsConnector struct {
	repoGetter            RepoGetter
	statusPatcherProvider StatusPatcherProvider
	jobs                  JobQueueGetter
	historic              jobs.HistoryReader
	access                auth.AccessChecker
	clients               resources.ClientFactory
	perfTestingEnabled    func(ctx context.Context) bool
	// maxBodySize caps the size in bytes of a job request body.
	maxBodySize int64
	// modes counts the mode each move or delete job is authorized in; nil
	// counts nothing.
	modes *changeSetAuthzModes
}

func NewJobsConnector(
	repoGetter RepoGetter,
	statusPatcherProvider StatusPatcherProvider,
	jobs JobQueueGetter,
	historic jobs.HistoryReader,
	access auth.AccessChecker,
	clients resources.ClientFactory,
	perfTestingEnabled func(ctx context.Context) bool,
) *jobsConnector {
	return &jobsConnector{
		repoGetter:            repoGetter,
		statusPatcherProvider: statusPatcherProvider,
		jobs:                  jobs,
		historic:              historic,
		access:                access,
		clients:               clients,
		perfTestingEnabled:    perfTestingEnabled,
		maxBodySize:           setting.ProvisioningMaxJobBodySizeDefault,
	}
}

func (c *jobsConnector) SetMaxBodySize(maxBodySize int64) {
	if maxBodySize <= 0 {
		maxBodySize = setting.ProvisioningMaxJobBodySizeDefault
	}
	c.maxBodySize = maxBodySize
}

func (*jobsConnector) New() runtime.Object {
	return &provisioning.Repository{}
}

func (*jobsConnector) Destroy() {}

func (*jobsConnector) ProducesMIMETypes(verb string) []string {
	return []string{"application/json"}
}

func (c *jobsConnector) ProducesObject(verb string) any {
	return &provisioning.Job{}
}

func (*jobsConnector) ConnectMethods() []string {
	return []string{http.MethodPost, http.MethodGet}
}

func (*jobsConnector) NewConnectOptions() (runtime.Object, bool, string) {
	return nil, true, "" // path -> uid
}

func (c *jobsConnector) Connect(
	ctx context.Context,
	name string,
	opts runtime.Object,
	responder rest.Responder,
) (http.Handler, error) {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prefix := fmt.Sprintf("/%s/jobs/", name)
		idx := strings.Index(r.URL.Path, prefix)

		if r.Method == http.MethodGet {
			c.handleGetJob(ctx, r.URL.Path, name, prefix, idx, responder)
			return
		}

		if idx > 0 {
			responder.Error(apierrors.NewBadRequest("can not post to a job UID"))
			return
		}

		spec := provisioning.JobSpec{}
		if err := unmarshalJSON(r, c.maxBodySize, &spec); err != nil {
			logger := logging.FromContext(ctx).With("logger", "jobs-connector", "repository_name", name)
			logger.Warn("failed to decode job request", "error", err, "content_length", r.ContentLength)
			responder.Error(newDecodeError("provisioning.Job", err))
			return
		}
		spec.Repository = name

		if jobs.IsOrphanCleanupAction(spec.Action) {
			c.handleOrphanCleanupJob(ctx, r, name, spec, responder)
			return
		}

		c.handleCreateJob(ctx, r, name, spec, responder)
	}), nil
}

// handleGetJob serves GET requests for job history — either a single job by
// UID or the recent jobs list for a repository.
// The namespace is resolved from the request context so that callers can
// retrieve job results even when the repository has been deleted (e.g. orphan
// cleanup jobs).
func (c *jobsConnector) handleGetJob(ctx context.Context, urlPath, name, prefix string, idx int, responder rest.Responder) {
	ns, ok := request.NamespaceFrom(ctx)
	if !ok {
		responder.Error(apierrors.NewBadRequest("missing namespace"))
		return
	}

	if idx > 0 {
		jobUID := urlPath[idx+len(prefix):]
		if !ValidUUID(jobUID) {
			responder.Error(apierrors.NewBadRequest(fmt.Sprintf("invalid job uid: %s", jobUID)))
			return
		}
		job, err := c.historic.GetJob(ctx, ns, name, jobUID)
		if err != nil {
			responder.Error(err)
			return
		}
		responder.Object(http.StatusOK, job)
		return
	}

	recent, err := c.historic.RecentJobs(ctx, ns, name)
	if err != nil {
		responder.Error(err)
		return
	}
	responder.Object(http.StatusOK, recent)
}

// handleCreateJob handles POST requests to create a new job for a healthy repository.
func (c *jobsConnector) handleCreateJob(ctx context.Context, r *http.Request, name string, spec provisioning.JobSpec, responder rest.Responder) {
	repo, err := c.repoGetter.GetHealthyRepository(ctx, name)
	if err != nil {
		responder.Error(err)
		return
	}

	cfg := repo.Config()

	if cfg.DeletionTimestamp != nil && !cfg.DeletionTimestamp.IsZero() {
		responder.Error(apierrors.NewConflict(
			provisioning.RepositoryResourceInfo.GroupResource(),
			"cannot create jobs for a repository marked for deletion",
			fmt.Errorf("cannot create jobs for a repository marked for deletion"),
		))
		return
	}

	// Admission authorizes the job again when Insert creates it. Checking here first
	// returns the authorization error directly, as this endpoint always has.
	if err := c.authorizeJobCreate(ctx, repo, cfg, spec); err != nil {
		responder.Error(err)
		return
	}

	job, err := c.jobs.GetJobQueue().Insert(ctx, cfg.Namespace, spec)
	if err != nil {
		responder.Error(err)
		return
	}

	if spec.Pull != nil {
		err = c.statusPatcherProvider.GetStatusPatcher().Patch(ctx, cfg,
			map[string]interface{}{
				"op":    "replace",
				"path":  "/status/sync/state",
				"value": provisioning.JobStatePending,
			},
			map[string]interface{}{
				"op":    "replace",
				"path":  "/status/sync/started",
				"value": int64(0),
			},
		)
		if err != nil {
			responder.Error(err)
			return
		}
	}

	responder.Object(http.StatusAccepted, job)
}

// AuthorizeJobCreate authorizes a Job on creation. Admission calls it for every
// Job create by a user, so it covers the direct Job CRUD path. The jobs connector
// also checks up front in handleCreateJob.
func (c *jobsConnector) AuthorizeJobCreate(ctx context.Context, job *provisioning.Job) error {
	spec := job.Spec

	adminOnly := func() error {
		return c.authorizeAdminJob(ctx, &provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{Namespace: job.Namespace},
		})
	}
	if jobs.IsOrphanCleanupAction(spec.Action) {
		return adminOnly()
	}

	// Authorization only needs the repository to exist. Health is enforced by the
	// connector and by the driver, which skips jobs for an unhealthy repository.
	repo, err := c.repoGetter.GetRepository(ctx, spec.Repository)
	if apierrors.IsNotFound(err) {
		// There is no repository to check folder permissions against, and one could
		// be created before the job runs, so only an admin may queue this job.
		return adminOnly()
	}
	if err != nil {
		return err
	}
	cfg := repo.Config()
	if cfg.DeletionTimestamp != nil && !cfg.DeletionTimestamp.IsZero() {
		return apierrors.NewConflict(
			provisioning.RepositoryResourceInfo.GroupResource(),
			spec.Repository,
			fmt.Errorf("cannot create jobs for a repository marked for deletion"),
		)
	}
	return c.authorizeJobCreate(ctx, repo, cfg, spec)
}

// authorizeJobCreate runs every authorization check required to queue a job for a repository.
func (c *jobsConnector) authorizeJobCreate(ctx context.Context, repo repository.Repository, cfg *provisioning.Repository, spec provisioning.JobSpec) error {
	if spec.Action == provisioning.JobActionPull || spec.Action == provisioning.JobActionTest ||
		spec.Action == provisioning.JobActionPush || spec.Action == provisioning.JobActionMigrate {
		if err := c.authorizeAdminJob(ctx, cfg); err != nil {
			return err
		}
	}

	if err := c.validateWriteAccess(cfg, spec); err != nil {
		return err
	}

	if spec.Action == provisioning.JobActionMove || spec.Action == provisioning.JobActionDelete {
		return c.authorizeChangeJob(ctx, repo, cfg, spec)
	}
	return c.authorizeJob(ctx, repo, cfg, spec)
}

// authorizeChangeJob authorizes a move or delete job for the mode of the
// provisioning.changeSetAuthz feature flag, and records the mode it runs in.
// Admission (AuthorizeJobCreate) and the jobs connector (handleCreateJob) both
// reach it through authorizeJobCreate.
func (c *jobsConnector) authorizeChangeJob(ctx context.Context, repo repository.Repository, cfg *provisioning.Repository, spec provisioning.JobSpec) error {
	mode, reason := changeSetAuthzModeFor(ctx, cfg.Namespace)
	switch mode {
	case changeSetAuthzShadow, changeSetAuthzEnabled:
		// The change set authorizer is not wired in yet, so these modes run the
		// existing checks, as disabled does.
		c.modes.record(changeSetAuthzJobs, changeSetAuthzDisabled, changeSetAuthzReasonNotAvailable)
	default:
		c.modes.record(changeSetAuthzJobs, mode, reason)
	}
	return c.authorizeJob(ctx, repo, cfg, spec)
}

// validateWriteAccess checks if a write operation is allowed for the given
// repository and job spec. Returns nil for read-only actions.
func (c *jobsConnector) validateWriteAccess(cfg *provisioning.Repository, spec provisioning.JobSpec) error {
	var targetRef string
	switch spec.Action {
	case provisioning.JobActionDelete:
		if spec.Delete != nil {
			targetRef = spec.Delete.Ref
		}
	case provisioning.JobActionMove:
		if spec.Move != nil {
			targetRef = spec.Move.Ref
		}
	case provisioning.JobActionPush:
		if spec.Push != nil {
			targetRef = spec.Push.Branch
		}
	case provisioning.JobActionFixFolderMetadata:
		if spec.FixFolderMetadata != nil {
			targetRef = spec.FixFolderMetadata.Ref
		}
	case provisioning.JobActionMigrate:
		if spec.Migrate != nil {
			// An empty branch, or one equal to the configured branch, is a direct
			// write with takeover (not a pull request); a different branch is the
			// branch workflow. IsWriteAllowed normalizes the equal-to-configured
			// case, so pass the branch straight through.
			targetRef = spec.Migrate.Branch
		}
	default:
		return nil
	}
	return repository.IsWriteAllowed(cfg, targetRef)
}

var (
	_ rest.Connecter       = (*jobsConnector)(nil)
	_ rest.Storage         = (*jobsConnector)(nil)
	_ rest.StorageMetadata = (*jobsConnector)(nil)

	_ appjobs.CreateAuthorizer = (*jobsConnector)(nil)
)

// handleOrphanCleanupJob handles job creation for releaseResources and deleteResources
// actions. These have inverted validation compared to normal jobs: they are only allowed
// when the repository does NOT exist or is stuck in Terminating state.
func (c *jobsConnector) handleOrphanCleanupJob(ctx context.Context, r *http.Request, name string, spec provisioning.JobSpec, responder rest.Responder) {
	ns, ok := request.NamespaceFrom(ctx)
	if !ok {
		responder.Error(apierrors.NewBadRequest("missing namespace"))
		return
	}

	repo, err := c.repoGetter.GetRepository(ctx, name)
	if err == nil {
		cfg := repo.Config()
		if cfg.DeletionTimestamp == nil || cfg.DeletionTimestamp.IsZero() {
			responder.Error(apierrors.NewConflict(
				provisioning.RepositoryResourceInfo.GroupResource(),
				name,
				fmt.Errorf("repository exists and is not being deleted; use the normal delete flow"),
			))
			return
		}
	} else if !apierrors.IsNotFound(err) {
		responder.Error(err)
		return
	}

	if err := c.authorizeAdminJob(ctx, &provisioning.Repository{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns},
	}); err != nil {
		responder.Error(err)
		return
	}

	job, err := c.jobs.GetJobQueue().Insert(ctx, ns, spec)
	if err != nil {
		responder.Error(err)
		return
	}
	responder.Object(http.StatusAccepted, job)
}

// authorizeJob dispatches pre-flight validation and authorization checks based on the job action.
func (c *jobsConnector) authorizeJob(ctx context.Context, repo repository.Repository, cfg *provisioning.Repository, spec provisioning.JobSpec) error {
	if spec.Action == provisioning.JobActionPullRequest {
		return apierrors.NewBadRequest("pull request jobs cannot be created via the API; they are triggered by webhooks")
	}
	if spec.Action == provisioning.JobActionTest && (c.perfTestingEnabled == nil || !c.perfTestingEnabled(ctx)) {
		return apierrors.NewBadRequest("test jobs require the provisioning.performance feature flag")
	}

	exportEnabled := openfeature.NewDefaultClient().Boolean(ctx, featuremgmt.FlagProvisioningExport, false, openfeature.TransactionContext(ctx))
	// Reject export (push) and migrate jobs up front when the feature is disabled,
	// so the API user gets a clear error at creation time instead of a job that is
	// created only to complete as a no-op.
	if spec.Action == provisioning.JobActionPush && !exportEnabled {
		return apierrors.NewBadRequest("push jobs require the provisioningExport feature flag")
	}
	if spec.Action == provisioning.JobActionMigrate && !exportEnabled {
		return apierrors.NewBadRequest("migrate jobs require the provisioningExport feature flag")
	}

	switch spec.Action {
	case provisioning.JobActionPush:
		return c.authorizePushJob(ctx, repo, cfg)
	case provisioning.JobActionMigrate:
		return c.authorizeMigrateJob(ctx, repo, cfg, spec)
	case provisioning.JobActionDelete:
		if spec.Delete != nil {
			return c.authorizeDeleteJob(ctx, repo, cfg, spec.Delete.Paths, spec.Delete.Resources)
		}
	case provisioning.JobActionMove:
		if spec.Move != nil {
			return c.authorizeMoveJob(ctx, repo, cfg, spec.Move)
		}
	case provisioning.JobActionPull, provisioning.JobActionPullRequest, provisioning.JobActionFixFolderMetadata, provisioning.JobActionTest:
		// Read-only / no-op operations don't require pre-flight resource authorization.
		// Pull and test are admin-only. authorizeJobCreate checks this.
	case provisioning.JobActionReleaseResources, provisioning.JobActionDeleteResources:
		// Orphan cleanup actions are handled separately via handleOrphanCleanupJob
		// and never reach authorizeJob.
	}
	return nil
}

// newJobAuthorizer creates an Authorizer for the given repository. Returns an error
// if the repository does not implement ReaderWriter.
func (c *jobsConnector) newJobAuthorizer(ctx context.Context, repo repository.Repository, cfg *provisioning.Repository) (resources.Authorizer, error) {
	rw, ok := repo.(repository.ReaderWriter)
	if !ok {
		return nil, apierrors.NewBadRequest("repository does not support reading and writing")
	}
	clients, err := c.clients.Clients(ctx, cfg.Namespace)
	if err != nil {
		return nil, fmt.Errorf("create clients for authorization: %w", err)
	}
	folderClient, folderGVK, err := clients.Folder(ctx)
	if err != nil {
		return nil, fmt.Errorf("get folder client for authorization: %w", err)
	}
	folders := resources.NewFolderManager(rw, folderClient, resources.NewEmptyFolderTree(), folderGVK)
	return resources.NewAuthorizer(cfg, rw, c.access, clients, folders), nil
}

// authorizeResourceRefs fetches each referenced resource and checks that the user
// has the given verb permission on it. Resources that no longer exist are skipped.
func (c *jobsConnector) authorizeResourceRefs(ctx context.Context, authorizer resources.Authorizer, namespace string, refs []provisioning.ResourceRef, verb, action string) error {
	if len(refs) == 0 {
		return nil
	}

	clients, err := c.clients.Clients(ctx, namespace)
	if err != nil {
		return fmt.Errorf("create clients for authorization: %w", err)
	}

	for _, ref := range refs {
		gvk := schema.GroupVersionKind{Group: ref.Group, Kind: ref.Kind}
		client, gvr, err := clients.ForKind(ctx, gvk)
		if err != nil {
			return fmt.Errorf("get client for %s/%s: %w", ref.Group, ref.Kind, err)
		}

		obj, err := client.Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return fmt.Errorf("authorize %s resource %s/%s/%s: %w", action, ref.Group, ref.Kind, ref.Name, err)
		}

		meta, err := utils.MetaAccessor(obj)
		if err != nil {
			return fmt.Errorf("get metadata for %s/%s/%s: %w", ref.Group, ref.Kind, ref.Name, err)
		}

		parsed := &resources.ParsedResource{
			Existing: obj,
			Obj:      obj,
			Meta:     meta,
			GVR:      gvr,
		}
		if err := authorizer.AuthorizeResource(ctx, parsed, verb); err != nil {
			return fmt.Errorf("authorize %s %s/%s/%s: %w", action, ref.Group, ref.Kind, ref.Name, err)
		}
	}
	return nil
}

// authorizeAdminJob checks that the requesting user has admin privileges.
// Used for job types that are restricted to administrators.
//
// We check repositories:write (an admin-only RBAC action) rather than
// jobs:create, because jobs:create is granted to Editor and would let editors
// trigger admin-restricted jobs (pull, test, push, migrate, releaseResources,
// deleteResources).
// The fallback role still allows admins whose RBAC isn't explicitly set up.
func (c *jobsConnector) authorizeAdminJob(ctx context.Context, cfg *provisioning.Repository) error {
	return c.access.WithFallbackRole(authlib.RoleAdmin).Check(ctx, authlib.CheckRequest{
		Verb:      utils.VerbUpdate,
		Group:     provisioning.GROUP,
		Resource:  provisioning.RepositoryResourceInfo.GetName(),
		Namespace: cfg.Namespace,
	}, "")
}

// authorizePushJob checks that the requesting user may read every supported
// resource type. It runs at job creation time, while the user's identity is
// still in the request context.
func (c *jobsConnector) authorizePushJob(ctx context.Context, repo repository.Repository, cfg *provisioning.Repository) error {
	authorizer, err := c.newJobAuthorizer(ctx, repo, cfg)
	if err != nil {
		return err
	}
	return authorizer.AuthorizeReadAllSupported(ctx)
}

// authorizeResourceJob checks that the requesting user has the required permissions
// for a migration, which reads and writes all supported resource types.
// This runs at job creation time while the user's identity is still in the request
// context, since the job executes later as the provisioning service identity.
//
// Delegates to the resources.Authorizer which checks:
//  1. Read permission on all supported resource types at root level.
//  2. Create permission on all supported resource types in the target folder.
func (c *jobsConnector) authorizeResourceJob(ctx context.Context, repo repository.Repository, cfg *provisioning.Repository, spec provisioning.JobSpec) error {
	authorizer, err := c.newJobAuthorizer(ctx, repo, cfg)
	if err != nil {
		return err
	}
	if err := authorizer.AuthorizeReadAllSupported(ctx); err != nil {
		return err
	}
	return authorizer.AuthorizeCreateAllSupported(ctx)
}

func (c *jobsConnector) authorizeMigrateJob(ctx context.Context, repo repository.Repository, cfg *provisioning.Repository, spec provisioning.JobSpec) error {
	if spec.Migrate == nil {
		return nil
	}

	if err := c.authorizeResourceJob(ctx, repo, cfg, spec); err != nil {
		return err
	}

	// When deletion is skipped the migration removes nothing, so no delete
	// permission is required (read + create above is enough).
	if spec.Migrate.SkipResourceDeletion {
		return nil
	}

	// Require delete permission only for what the migration will actually remove,
	// mirroring the migrate job's MigrationWorker:
	//   - instance/unset targets always clean the whole namespace → delete-all.
	//   - folder/folderless coexist with unmanaged resources and only delete on a
	//     branch migration (the exported resources); a configured-branch migration
	//     just exports and pulls, so it needs no delete permission.
	branchMigration := spec.Migrate.Branch != "" && spec.Migrate.Branch != cfg.Branch()
	selective := len(spec.Migrate.Resources) > 0

	switch cfg.Spec.Sync.Target {
	case provisioning.SyncTargetTypeFolder, provisioning.SyncTargetTypeFolderless:
		switch {
		case !branchMigration:
			// Export + pull (takeover) only; nothing is deleted from the instance.
			return nil
		case selective:
			// Deletes only the chosen resources.
			return c.authorizeDeleteJob(ctx, repo, cfg, nil, spec.Migrate.Resources)
		default:
			// A full branch migration deletes every exported resource.
			return c.authorizeDeleteAllSupported(ctx, repo, cfg)
		}
	default:
		// Instance (and an unset target, which defaults to instance) always wipes
		// the namespace.
		return c.authorizeDeleteAllSupported(ctx, repo, cfg)
	}
}

// authorizeDeleteAllSupported checks that the user may delete every supported
// resource type (used before migrations that remove all instance resources).
func (c *jobsConnector) authorizeDeleteAllSupported(ctx context.Context, repo repository.Repository, cfg *provisioning.Repository) error {
	authorizer, err := c.newJobAuthorizer(ctx, repo, cfg)
	if err != nil {
		return err
	}
	return authorizer.AuthorizeDeleteAllSupported(ctx)
}

// authorizeDeleteJob checks delete permissions on targeted paths and resources.
func (c *jobsConnector) authorizeDeleteJob(ctx context.Context, repo repository.Repository, cfg *provisioning.Repository, paths []string, resources []provisioning.ResourceRef) error {
	authorizer, err := c.newJobAuthorizer(ctx, repo, cfg)
	if err != nil {
		return err
	}

	for _, path := range paths {
		if err := authorizer.AuthorizeDeleteByPath(ctx, path); err != nil {
			return fmt.Errorf("authorize delete %q: %w", path, err)
		}
	}

	return c.authorizeResourceRefs(ctx, authorizer, cfg.Namespace, resources, utils.VerbDelete, "delete")
}

// authorizeMoveJob checks update permission on sources and create permission on targets.
func (c *jobsConnector) authorizeMoveJob(ctx context.Context, repo repository.Repository, cfg *provisioning.Repository, opts *provisioning.MoveJobOptions) error {
	authorizer, err := c.newJobAuthorizer(ctx, repo, cfg)
	if err != nil {
		return err
	}

	for _, path := range opts.Paths {
		if err := authorizer.AuthorizeMoveByPath(ctx, path, opts.TargetPath); err != nil {
			return fmt.Errorf("authorize move %q: %w", path, err)
		}
	}

	return c.authorizeResourceRefs(ctx, authorizer, cfg.Namespace, opts.Resources, utils.VerbUpdate, "move")
}

// ValidUUID ensures the ID is valid for a blob.
// The ID is always a UUID. As such, this checks for something that can resemble a UUID.
// This does not check for the ID to be an actual UUID, as the blob store may change their ID format, which we do not wish to stand in the way of.
func ValidUUID(id string) bool {
	for _, c := range id {
		// [a-zA-Z0-9\-] are valid characters.
		az := c >= 'a' && c <= 'z'
		AZ := c >= 'A' && c <= 'Z'
		digit := c >= '0' && c <= '9'
		if !az && !AZ && !digit && c != '-' {
			return false
		}
	}
	return true
}
