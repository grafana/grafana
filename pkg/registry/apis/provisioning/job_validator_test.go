package provisioning

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/admission"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	appjobs "github.com/grafana/grafana/apps/provisioning/pkg/jobs"
)

type fakeCreateAuthorizer struct {
	err   error
	calls int
}

func (f *fakeCreateAuthorizer) AuthorizeJobCreate(context.Context, *provisioning.Job) error {
	f.calls++
	return f.err
}

func TestNewJobValidator_Order(t *testing.T) {
	job := &provisioning.Job{
		ObjectMeta: metav1.ObjectMeta{Name: "job-1", Namespace: "default"},
		Spec: provisioning.JobSpec{
			Action:     provisioning.JobActionPull,
			Repository: "my-repo",
			Pull:       &provisioning.SyncJobOptions{},
		},
	}
	forbidden := apierrors.NewForbidden(provisioning.JobResourceInfo.GroupResource(), "job-1", nil)
	notFound := apierrors.NewNotFound(provisioning.RepositoryResourceInfo.GroupResource(), "my-repo")

	newValidatorWith := func(repos RepoGetter, newAuthorizer func(RepoGetter) appjobs.CreateAuthorizer) func(*provisioning.Job) error {
		v := newJobValidator(func() []provisioning.SupportedResource { return nil }, nil, nil, repos, newAuthorizer)
		return func(j *provisioning.Job) error {
			return v.Validate(t.Context(), jobAttributes(j, nil, admission.Create), nil)
		}
	}
	newValidator := func(repos RepoGetter, authz *fakeCreateAuthorizer) func(*provisioning.Job) error {
		return newValidatorWith(repos, func(RepoGetter) appjobs.CreateAuthorizer { return authz })
	}

	t.Run("an invalid spec is rejected before the repository is read", func(t *testing.T) {
		repos := &fakeRepoGetter{repo: repoWith(t, true, false)}
		authz := &fakeCreateAuthorizer{}
		invalid := job.DeepCopy()
		invalid.Spec.Repository = ""

		require.True(t, apierrors.IsInvalid(newValidator(repos, authz)(invalid)))
		require.Zero(t, repos.calls)
		require.Zero(t, authz.calls)
	})

	t.Run("permissions are checked before the repository state", func(t *testing.T) {
		repos := &fakeRepoGetter{err: notFound}
		authz := &fakeCreateAuthorizer{err: forbidden}

		require.True(t, apierrors.IsForbidden(newValidator(repos, authz)(job)))
		require.Equal(t, 1, authz.calls)
		require.Zero(t, repos.calls)
	})

	t.Run("the repository state is checked once the job is authorized", func(t *testing.T) {
		repos := &fakeRepoGetter{err: notFound}
		authz := &fakeCreateAuthorizer{}

		require.True(t, apierrors.IsNotFound(newValidator(repos, authz)(job)))
		require.Equal(t, 1, authz.calls)
	})

	t.Run("the authorizer and the state check read the repository once", func(t *testing.T) {
		repos := &fakeRepoGetter{repo: repoWith(t, true, false)}
		validate := newValidatorWith(repos, func(repos RepoGetter) appjobs.CreateAuthorizer {
			return &readingAuthorizer{repos: repos}
		})

		require.NoError(t, validate(job))
		require.Equal(t, 1, repos.calls)
	})

	t.Run("each job is validated with a fresh read of the repository", func(t *testing.T) {
		repos := &fakeRepoGetter{repo: repoWith(t, true, false)}
		validate := newValidatorWith(repos, func(repos RepoGetter) appjobs.CreateAuthorizer {
			return &readingAuthorizer{repos: repos}
		})

		require.NoError(t, validate(job))
		require.NoError(t, validate(job))
		require.Equal(t, 2, repos.calls)
	})
}

// readingAuthorizer reads the repository, like the real authorizer does.
type readingAuthorizer struct {
	repos RepoGetter
}

func (a *readingAuthorizer) AuthorizeJobCreate(ctx context.Context, job *provisioning.Job) error {
	_, err := a.repos.GetRepository(ctx, job.Spec.Repository)
	return err
}
