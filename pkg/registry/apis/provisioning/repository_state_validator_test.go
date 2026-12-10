package provisioning

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/admission"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
)

func repoWith(t *testing.T, healthy, deleting bool) repository.Repository {
	cfg := &provisioning.Repository{ObjectMeta: metav1.ObjectMeta{Name: "my-repo", Namespace: "default"}}
	cfg.Status.Health.Healthy = healthy
	if deleting {
		now := metav1.Now()
		cfg.DeletionTimestamp = &now
	}
	repo := repository.NewMockReaderWriter(t)
	repo.EXPECT().Config().Return(cfg).Maybe()
	return repo
}

func jobAttributes(job, old *provisioning.Job, op admission.Operation) admission.Attributes {
	return admission.NewAttributesRecord(
		job, old, provisioning.JobResourceInfo.GroupVersionKind(),
		job.Namespace, job.Name, provisioning.JobResourceInfo.GroupVersionResource(), "",
		op, nil, false, nil,
	)
}

func TestRepositoryStateValidator(t *testing.T) {
	job := &provisioning.Job{
		ObjectMeta: metav1.ObjectMeta{Name: "job-1", Namespace: "default"},
		Spec:       provisioning.JobSpec{Action: provisioning.JobActionPull, Repository: "my-repo"},
	}
	cleanup := job.DeepCopy()
	cleanup.Spec.Action = provisioning.JobActionDeleteResources

	notFound := apierrors.NewNotFound(provisioning.RepositoryResourceInfo.GroupResource(), "my-repo")
	lookupFailed := apierrors.NewInternalError(context.DeadlineExceeded)

	validate := func(job *provisioning.Job, repos RepoGetter) error {
		return newRepositoryStateValidator(repos).Validate(t.Context(), jobAttributes(job, nil, admission.Create), nil)
	}

	t.Run("normal job", func(t *testing.T) {
		t.Run("healthy repository is accepted", func(t *testing.T) {
			require.NoError(t, validate(job, &fakeRepoGetter{repo: repoWith(t, true, false)}))
		})

		t.Run("unhealthy repository is rejected with 424", func(t *testing.T) {
			err := validate(job, &fakeRepoGetter{repo: repoWith(t, false, false)})
			var statusErr *apierrors.StatusError
			require.ErrorAs(t, err, &statusErr)
			require.Equal(t, int32(http.StatusFailedDependency), statusErr.Status().Code)
		})

		t.Run("repository being deleted is a conflict", func(t *testing.T) {
			err := validate(job, &fakeRepoGetter{repo: repoWith(t, true, true)})
			require.True(t, apierrors.IsConflict(err))
		})

		t.Run("missing repository is not found", func(t *testing.T) {
			err := validate(job, &fakeRepoGetter{err: notFound})
			require.True(t, apierrors.IsNotFound(err))
		})

		t.Run("lookup error is returned", func(t *testing.T) {
			err := validate(job, &fakeRepoGetter{err: lookupFailed})
			require.True(t, apierrors.IsInternalError(err))
		})
	})

	t.Run("orphan cleanup job", func(t *testing.T) {
		t.Run("missing repository is accepted", func(t *testing.T) {
			require.NoError(t, validate(cleanup, &fakeRepoGetter{err: notFound}))
		})

		t.Run("repository being deleted is accepted even when unhealthy", func(t *testing.T) {
			require.NoError(t, validate(cleanup, &fakeRepoGetter{repo: repoWith(t, false, true)}))
		})

		t.Run("repository that is not being deleted is a conflict", func(t *testing.T) {
			err := validate(cleanup, &fakeRepoGetter{repo: repoWith(t, true, false)})
			require.True(t, apierrors.IsConflict(err))
		})

		t.Run("lookup error other than not found is returned", func(t *testing.T) {
			err := validate(cleanup, &fakeRepoGetter{err: lookupFailed})
			require.True(t, apierrors.IsInternalError(err))
		})
	})

	t.Run("only creates are validated", func(t *testing.T) {
		repos := &fakeRepoGetter{err: notFound}
		err := newRepositoryStateValidator(repos).Validate(t.Context(), jobAttributes(job, job, admission.Update), nil)
		require.NoError(t, err)
		require.Zero(t, repos.calls)
	})

	t.Run("service identity is skipped", func(t *testing.T) {
		repos := &fakeRepoGetter{err: notFound}
		ctx, _, err := identity.WithProvisioningIdentity(t.Context(), "default")
		require.NoError(t, err)

		require.NoError(t, newRepositoryStateValidator(repos).Validate(ctx, jobAttributes(job, nil, admission.Create), nil))
		require.Zero(t, repos.calls)
	})
}
