package provisioning

import (
	"context"
	"fmt"
	"net/http"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/admission"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
)

// newRepositoryNotHealthyError is the error for creating a job against a repository
// whose health check is failing.
func newRepositoryNotHealthyError() error {
	return &apierrors.StatusError{ErrStatus: metav1.Status{
		Code:    http.StatusFailedDependency,
		Message: "The repository configuration is not healthy",
	}}
}

// repositoryStateValidator checks that the repository is in a state that accepts the
// job: a normal job needs an existing, healthy repository that is not being deleted,
// while an orphan cleanup job needs a repository that is gone or being deleted.
// It validates state only. Permissions are checked by appjobs.AuthzValidator.
type repositoryStateValidator struct {
	repos RepoGetter
}

func newRepositoryStateValidator(repos RepoGetter) *repositoryStateValidator {
	return &repositoryStateValidator{repos: repos}
}

// Validate checks the repository state when a job is created.
func (v *repositoryStateValidator) Validate(ctx context.Context, a admission.Attributes, o admission.ObjectInterfaces) error {
	if a.GetOperation() != admission.Create || identity.IsServiceIdentity(ctx) {
		return nil
	}

	job, ok := a.GetObject().(*provisioning.Job)
	if !ok {
		return fmt.Errorf("expected job, got %T", a.GetObject())
	}
	spec := job.Spec

	repo, err := v.repos.GetRepository(ctx, spec.Repository)
	if jobs.IsOrphanCleanupAction(spec.Action) {
		if apierrors.IsNotFound(err) {
			return nil // Expected that the repo is gone
		}
		if err != nil {
			return err
		}
		if repo.Config().DeletionTimestamp.IsZero() {
			return apierrors.NewConflict(
				provisioning.RepositoryResourceInfo.GroupResource(),
				spec.Repository,
				fmt.Errorf("repository exists and is not being deleted; use the normal delete flow"),
			)
		}
		return nil
	}

	if err != nil {
		return err
	}
	cfg := repo.Config()
	if !cfg.DeletionTimestamp.IsZero() {
		return apierrors.NewConflict(
			provisioning.RepositoryResourceInfo.GroupResource(),
			spec.Repository,
			fmt.Errorf("cannot create jobs for a repository marked for deletion"),
		)
	}
	if !cfg.Status.Health.Healthy {
		return newRepositoryNotHealthyError()
	}
	return nil
}
