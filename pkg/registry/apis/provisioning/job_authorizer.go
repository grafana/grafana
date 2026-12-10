package provisioning

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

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
)

// jobAuthorizer checks that the requesting user may queue a job. Admission uses it for
// every Job create, so the same checks apply to the Job resource and to the jobs connector.
// It reads the repository once and checks both its state and the user's permissions.
type jobAuthorizer struct {
	repoGetter         RepoGetter
	access             auth.AccessChecker
	clients            resources.ClientFactory
	perfTestingEnabled func(ctx context.Context) bool
}

func NewJobAuthorizer(
	repoGetter RepoGetter,
	access auth.AccessChecker,
	clients resources.ClientFactory,
	perfTestingEnabled func(ctx context.Context) bool,
) *jobAuthorizer {
	return &jobAuthorizer{
		repoGetter:         repoGetter,
		access:             access,
		clients:            clients,
		perfTestingEnabled: perfTestingEnabled,
	}
}

var _ appjobs.CreateAuthorizer = (*jobAuthorizer)(nil)

// AuthorizeJobCreate is called during Admission for every
// Job create by a user.
func (a *jobAuthorizer) AuthorizeJobCreate(ctx context.Context, job *provisioning.Job) error {
	spec := job.Spec

	adminOnly := func() error {
		return a.authorizeAdminJob(ctx, &provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{Namespace: job.Namespace},
		})
	}

	// Orphan cleanup jobs are admin only. Their repository may no longer exist so we check this before we get the repo
	if jobs.IsOrphanCleanupAction(spec.Action) {
		if err := adminOnly(); err != nil {
			return err
		}
		repo, err := a.repoGetter.GetRepository(ctx, spec.Repository)
		return validateOrphanCleanupTarget(spec, repo, err)
	}

	repo, err := a.repoGetter.GetRepository(ctx, spec.Repository)
	if apierrors.IsNotFound(err) {
		// There is no repository to check permissions against, so only an admin may continue.
		// Other users get 403 and do not learn whether the repository exists.
		if aerr := adminOnly(); aerr != nil {
			return aerr
		}
		return err
	}
	if err != nil {
		return err
	}

	if err := validateRepositoryState(spec, repo.Config()); err != nil {
		return err
	}

	return a.authorizeJobCreate(ctx, repo, repo.Config(), spec)
}

// authorizeJobCreate runs every authorization check required to queue a job for a repository.
// Orphan cleanup jobs are excluded because their repository
// is deleted
func (a *jobAuthorizer) authorizeJobCreate(ctx context.Context, repo repository.Repository, cfg *provisioning.Repository, spec provisioning.JobSpec) error {
	if spec.Action == provisioning.JobActionPull ||
		spec.Action == provisioning.JobActionTest ||
		spec.Action == provisioning.JobActionPush ||
		spec.Action == provisioning.JobActionMigrate {
		if err := a.authorizeAdminJob(ctx, cfg); err != nil {
			return err
		}
	}

	if err := a.validateWriteAccess(cfg, spec); err != nil {
		return err
	}

	return a.authorizeJob(ctx, repo, cfg, spec)
}

// validateWriteAccess checks if a write operation is allowed for the given
// repository and job spec. Returns nil for read-only actions.
func (a *jobAuthorizer) validateWriteAccess(cfg *provisioning.Repository, spec provisioning.JobSpec) error {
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

// authorizeJob dispatches pre-flight validation and authorization checks based on the job action.
func (a *jobAuthorizer) authorizeJob(ctx context.Context, repo repository.Repository, cfg *provisioning.Repository, spec provisioning.JobSpec) error {
	if spec.Action == provisioning.JobActionPullRequest {
		return apierrors.NewBadRequest("pull request jobs cannot be created via the API; they are triggered by webhooks")
	}

	if spec.Action == provisioning.JobActionTest && (a.perfTestingEnabled == nil || !a.perfTestingEnabled(ctx)) {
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
		return a.authorizePushJob(ctx, repo, cfg)
	case provisioning.JobActionMigrate:
		return a.authorizeMigrateJob(ctx, repo, cfg, spec)
	case provisioning.JobActionDelete:
		if spec.Delete != nil {
			return a.authorizeDeleteJob(ctx, repo, cfg, spec.Delete.Paths, spec.Delete.Resources)
		}
	case provisioning.JobActionMove:
		if spec.Move != nil {
			return a.authorizeMoveJob(ctx, repo, cfg, spec.Move)
		}
	case provisioning.JobActionPull, provisioning.JobActionPullRequest, provisioning.JobActionFixFolderMetadata, provisioning.JobActionTest:
		// Read-only / no-op operations don't require pre-flight resource authorization.
		// Pull and test are admin-only. authorizeJobCreate checks this.
	case provisioning.JobActionReleaseResources, provisioning.JobActionDeleteResources:
		// AuthorizeJobCreate handles orphan cleanup actions before this point.
		logging.FromContext(ctx).Error("orphan cleanup job reached authorizeJob", "action", spec.Action, "repository", spec.Repository)
		return apierrors.NewInternalError(fmt.Errorf("unexpected action %q in job authorization", spec.Action))
	}
	return nil
}

// newResourceAuthorizer creates an Authorizer for the given repository. Returns an error
// if the repository does not implement ReaderWriter.
func (a *jobAuthorizer) newResourceAuthorizer(ctx context.Context, repo repository.Repository, cfg *provisioning.Repository) (resources.Authorizer, error) {
	rw, ok := repo.(repository.ReaderWriter)
	if !ok {
		return nil, apierrors.NewBadRequest("repository does not support reading and writing")
	}
	clients, err := a.clients.Clients(ctx, cfg.Namespace)
	if err != nil {
		return nil, fmt.Errorf("create clients for authorization: %w", err)
	}
	folderClient, folderGVK, err := clients.Folder(ctx)
	if err != nil {
		return nil, fmt.Errorf("get folder client for authorization: %w", err)
	}
	folders := resources.NewFolderManager(rw, folderClient, resources.NewEmptyFolderTree(), folderGVK)
	return resources.NewAuthorizer(cfg, rw, a.access, clients, folders), nil
}

// authorizeResourceRefs fetches each referenced resource and checks that the user
// has the given verb permission on it. Resources that no longer exist are skipped.
func (a *jobAuthorizer) authorizeResourceRefs(ctx context.Context, authorizer resources.Authorizer, namespace string, refs []provisioning.ResourceRef, verb, action string) error {
	if len(refs) == 0 {
		return nil
	}

	clients, err := a.clients.Clients(ctx, namespace)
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
func (a *jobAuthorizer) authorizeAdminJob(ctx context.Context, cfg *provisioning.Repository) error {
	return a.access.WithFallbackRole(authlib.RoleAdmin).Check(ctx, authlib.CheckRequest{
		Verb:      utils.VerbUpdate,
		Group:     provisioning.GROUP,
		Resource:  provisioning.RepositoryResourceInfo.GetName(),
		Namespace: cfg.Namespace,
	}, "")
}

// authorizePushJob checks that the requesting user may read every supported
// resource type. It runs at job creation time, while the user's identity is
// still in the request context.
func (a *jobAuthorizer) authorizePushJob(ctx context.Context, repo repository.Repository, cfg *provisioning.Repository) error {
	authorizer, err := a.newResourceAuthorizer(ctx, repo, cfg)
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
func (a *jobAuthorizer) authorizeResourceJob(ctx context.Context, repo repository.Repository, cfg *provisioning.Repository, spec provisioning.JobSpec) error {
	authorizer, err := a.newResourceAuthorizer(ctx, repo, cfg)
	if err != nil {
		return err
	}
	if err := authorizer.AuthorizeReadAllSupported(ctx); err != nil {
		return err
	}
	return authorizer.AuthorizeCreateAllSupported(ctx)
}

func (a *jobAuthorizer) authorizeMigrateJob(ctx context.Context, repo repository.Repository, cfg *provisioning.Repository, spec provisioning.JobSpec) error {
	if spec.Migrate == nil {
		return nil
	}

	if err := a.authorizeResourceJob(ctx, repo, cfg, spec); err != nil {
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
			return a.authorizeDeleteJob(ctx, repo, cfg, nil, spec.Migrate.Resources)
		default:
			// A full branch migration deletes every exported resource.
			return a.authorizeDeleteAllSupported(ctx, repo, cfg)
		}
	default:
		// Instance (and an unset target, which defaults to instance) always wipes
		// the namespace.
		return a.authorizeDeleteAllSupported(ctx, repo, cfg)
	}
}

// authorizeDeleteAllSupported checks that the user may delete every supported
// resource type (used before migrations that remove all instance resources).
func (a *jobAuthorizer) authorizeDeleteAllSupported(ctx context.Context, repo repository.Repository, cfg *provisioning.Repository) error {
	authorizer, err := a.newResourceAuthorizer(ctx, repo, cfg)
	if err != nil {
		return err
	}
	return authorizer.AuthorizeDeleteAllSupported(ctx)
}

// authorizeDeleteJob checks delete permissions on targeted paths and resources.
func (a *jobAuthorizer) authorizeDeleteJob(ctx context.Context, repo repository.Repository, cfg *provisioning.Repository, paths []string, resources []provisioning.ResourceRef) error {
	authorizer, err := a.newResourceAuthorizer(ctx, repo, cfg)
	if err != nil {
		return err
	}

	for _, path := range paths {
		if err := authorizer.AuthorizeDeleteByPath(ctx, path); err != nil {
			return fmt.Errorf("authorize delete %q: %w", path, err)
		}
	}

	return a.authorizeResourceRefs(ctx, authorizer, cfg.Namespace, resources, utils.VerbDelete, "delete")
}

// authorizeMoveJob checks update permission on sources and create permission on targets.
func (a *jobAuthorizer) authorizeMoveJob(ctx context.Context, repo repository.Repository, cfg *provisioning.Repository, opts *provisioning.MoveJobOptions) error {
	authorizer, err := a.newResourceAuthorizer(ctx, repo, cfg)
	if err != nil {
		return err
	}

	for _, path := range opts.Paths {
		if err := authorizer.AuthorizeMoveByPath(ctx, path, opts.TargetPath); err != nil {
			return fmt.Errorf("authorize move %q: %w", path, err)
		}
	}

	return a.authorizeResourceRefs(ctx, authorizer, cfg.Namespace, opts.Resources, utils.VerbUpdate, "move")
}
