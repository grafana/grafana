package provisioning

import (
	"fmt"
	"net/http"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
)

// newRepositoryNotHealthyError is the error for creating a job against a repository
// whose health check is failing.
func newRepositoryNotHealthyError() error {
	return &apierrors.StatusError{ErrStatus: metav1.Status{
		Code:    http.StatusFailedDependency,
		Message: "The repository configuration is not healthy",
	}}
}

// validateOrphanCleanupTarget checks that an orphan cleanup job targets a repository
// that is gone or being deleted. err is the error from reading the repository.
func validateOrphanCleanupTarget(spec provisioning.JobSpec, repo repository.Repository, err error) error {
	if apierrors.IsNotFound(err) {
		return nil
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

// validateRepositoryState checks that a repository accepts new jobs: it must be
// healthy and not being deleted.
func validateRepositoryState(spec provisioning.JobSpec, cfg *provisioning.Repository) error {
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
