package jobs

import (
	"testing"

	authlib "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/admission"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
)

func TestAdmissionMutator_Mutate(t *testing.T) {
	userRequester := &identity.StaticRequester{
		Type:    authlib.TypeUser,
		Name:    "Test User",
		Email:   "test@example.com",
		UserUID: "abc123",
	}

	tests := []struct {
		name        string
		operation   admission.Operation
		requester   identity.Requester
		annotations map[string]string
		expected    map[string]string
	}{
		{
			name:      "user sets author annotations",
			operation: admission.Create,
			requester: userRequester,
			expected: map[string]string{
				AnnoAuthor:       "Test User",
				AnnoAuthorEmail:  "test@example.com",
				AnnoAuthorID:     "user:abc123",
				AnnoAuthorOrigin: "Grafana",
			},
		},
		{
			name:        "client-supplied annotations are overwritten by the requester",
			operation:   admission.Create,
			requester:   userRequester,
			annotations: map[string]string{AnnoAuthor: "Spoofed", AnnoAuthorEmail: "spoof@evil.com"},
			expected: map[string]string{
				AnnoAuthor:       "Test User",
				AnnoAuthorEmail:  "test@example.com",
				AnnoAuthorID:     "user:abc123",
				AnnoAuthorOrigin: "Grafana",
			},
		},
		{
			name:      "missing requester strips client-supplied annotations",
			operation: admission.Create,
			annotations: map[string]string{
				AnnoAuthor:       "Spoofed",
				AnnoAuthorEmail:  "spoof@evil.com",
				AnnoAuthorID:     "user:someone-else",
				AnnoAuthorOrigin: "GitHub",
			},
			expected: map[string]string{},
		},
		{
			name:      "service identity strips client-supplied annotations",
			operation: admission.Create,
			requester: &identity.StaticRequester{
				Type: authlib.TypeAccessPolicy,
				Name: "provisioning",
			},
			annotations: map[string]string{AnnoAuthor: "Spoofed"},
			expected:    map[string]string{},
		},
		{
			name:        "user cannot spoof the author id and origin",
			operation:   admission.Create,
			requester:   userRequester,
			annotations: map[string]string{AnnoAuthorID: "user:someone-else", AnnoAuthorOrigin: "GitHub"},
			expected: map[string]string{
				AnnoAuthor:       "Test User",
				AnnoAuthorEmail:  "test@example.com",
				AnnoAuthorID:     "user:abc123",
				AnnoAuthorOrigin: "Grafana",
			},
		},
		{
			name:        "user whose token carries the provisioning service identity is still attributed",
			operation:   admission.Create,
			requester:   withProvisioningServiceIdentity(*userRequester),
			annotations: map[string]string{AnnoAuthor: "Spoofed", AnnoAuthorOrigin: "GitHub"},
			expected: map[string]string{
				AnnoAuthor:       "Test User",
				AnnoAuthorEmail:  "test@example.com",
				AnnoAuthorID:     "user:abc123",
				AnnoAuthorOrigin: "Grafana",
			},
		},
		{
			name:      "provisioning service identity keeps webhook attribution but not email",
			operation: admission.Create,
			requester: &identity.StaticRequester{
				Type:    authlib.TypeAccessPolicy,
				UserUID: "provisioning",
			},
			annotations: map[string]string{
				AnnoAuthor:       "grot",
				AnnoAuthorEmail:  "spoof@evil.com",
				AnnoAuthorID:     "123",
				AnnoAuthorOrigin: "GitHub",
			},
			expected: map[string]string{
				AnnoAuthor:       "grot",
				AnnoAuthorID:     "123",
				AnnoAuthorOrigin: "GitHub",
			},
		},
		{
			name:      "provisioning service identity without attribution records Grafana as the origin",
			operation: admission.Create,
			requester: &identity.StaticRequester{
				Type:    authlib.TypeAccessPolicy,
				UserUID: "provisioning",
			},
			expected: map[string]string{AnnoAuthorOrigin: "Grafana"},
		},
		{
			name:        "non-create operation is left untouched",
			operation:   admission.Update,
			requester:   userRequester,
			annotations: map[string]string{AnnoAuthor: "Existing"},
			expected:    map[string]string{AnnoAuthor: "Existing"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			if tt.requester != nil {
				ctx = identity.WithRequester(ctx, tt.requester)
			}

			job := &provisioning.Job{
				ObjectMeta: metav1.ObjectMeta{Annotations: tt.annotations},
			}
			attrs := admission.NewAttributesRecord(
				job, nil,
				schema.GroupVersionKind{},
				"default", "test-job",
				provisioning.JobResourceInfo.GroupVersionResource(),
				"", tt.operation, nil, false, nil,
			)

			mutator := NewAdmissionMutator()
			require.NoError(t, mutator.Mutate(ctx, attrs, nil))

			// The mutator only ever touches the attribution annotations; assert
			// on exactly those to confirm none are left stray.
			got := map[string]string{}
			for _, k := range []string{AnnoAuthor, AnnoAuthorEmail, AnnoAuthorID, AnnoAuthorOrigin} {
				if v, ok := job.Annotations[k]; ok {
					got[k] = v
				}
			}
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestAdmissionMutator_Mutate_RejectsNonJob(t *testing.T) {
	attrs := admission.NewAttributesRecord(
		&provisioning.Repository{}, nil,
		schema.GroupVersionKind{},
		"default", "test",
		provisioning.JobResourceInfo.GroupVersionResource(),
		"", admission.Create, nil, false, nil,
	)
	mutator := NewAdmissionMutator()
	require.Error(t, mutator.Mutate(t.Context(), attrs, nil))
}

func mutateJob(t *testing.T, job *provisioning.Job) {
	t.Helper()
	attrs := admission.NewAttributesRecord(
		job, nil,
		schema.GroupVersionKind{},
		"default", "",
		provisioning.JobResourceInfo.GroupVersionResource(),
		"", admission.Create, nil, false, nil,
	)
	require.NoError(t, NewAdmissionMutator().Mutate(t.Context(), attrs, nil))
}

func TestAdmissionMutator_Mutate_SetsName(t *testing.T) {
	tests := []struct {
		name string
		spec provisioning.JobSpec
		want string
	}{
		{
			name: "pull and migrate share one name",
			spec: provisioning.JobSpec{Repository: "repo", Action: provisioning.JobActionPull},
			want: "repo-sync",
		},
		{
			name: "migrate uses the same name as pull",
			spec: provisioning.JobSpec{Repository: "repo", Action: provisioning.JobActionMigrate},
			want: "repo-sync",
		},
		{
			name: "pull request jobs have one name for each pull request",
			spec: provisioning.JobSpec{
				Repository:  "repo",
				Action:      provisioning.JobActionPullRequest,
				PullRequest: &provisioning.PullRequestJobOptions{PR: 12},
			},
			want: "repo-pr-12",
		},
		{
			name: "other actions have one name for each action",
			spec: provisioning.JobSpec{Repository: "repo", Action: provisioning.JobActionDelete},
			want: "repo-delete",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			job := &provisioning.Job{Spec: tt.spec}
			mutateJob(t, job)
			assert.Equal(t, tt.want, job.Name)
		})
	}

	t.Run("a name from the client is replaced", func(t *testing.T) {
		job := &provisioning.Job{
			ObjectMeta: metav1.ObjectMeta{Name: "chosen-by-client"},
			Spec:       provisioning.JobSpec{Repository: "repo", Action: provisioning.JobActionPull},
		}
		mutateJob(t, job)
		assert.Equal(t, "repo-sync", job.Name)
	})

	t.Run("test jobs get a different name each time", func(t *testing.T) {
		first := &provisioning.Job{Spec: provisioning.JobSpec{Repository: "repo", Action: provisioning.JobActionTest}}
		second := &provisioning.Job{Spec: provisioning.JobSpec{Repository: "repo", Action: provisioning.JobActionTest}}
		mutateJob(t, first)
		mutateJob(t, second)
		assert.NotEqual(t, first.Name, second.Name)
		assert.Contains(t, first.Name, "repo-test-")
		assert.Contains(t, second.Name, "repo-test-")
	})

	t.Run("a job without a repository keeps its name for the validator to reject", func(t *testing.T) {
		job := &provisioning.Job{
			ObjectMeta: metav1.ObjectMeta{Name: "chosen-by-client"},
			Spec:       provisioning.JobSpec{Action: provisioning.JobActionPull},
		}
		mutateJob(t, job)
		assert.Equal(t, "chosen-by-client", job.Name)
		assert.NotContains(t, job.Labels, LabelRepository)
	})
}

func TestAdmissionMutator_Mutate_SetsRepositoryLabel(t *testing.T) {
	t.Run("the label is set from the spec", func(t *testing.T) {
		job := &provisioning.Job{Spec: provisioning.JobSpec{Repository: "repo", Action: provisioning.JobActionPull}}
		mutateJob(t, job)
		assert.Equal(t, "repo", job.Labels[LabelRepository])
	})

	t.Run("a label from the client is replaced and other labels stay", func(t *testing.T) {
		job := &provisioning.Job{
			ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{LabelRepository: "other", "keep": "me"}},
			Spec:       provisioning.JobSpec{Repository: "repo", Action: provisioning.JobActionPull},
		}
		mutateJob(t, job)
		assert.Equal(t, map[string]string{LabelRepository: "repo", "keep": "me"}, job.Labels)
	})
}
