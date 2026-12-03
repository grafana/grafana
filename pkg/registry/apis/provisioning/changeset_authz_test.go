package provisioning

import (
	"fmt"
	"testing"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/apps/provisioning/pkg/apis/auth"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
)

// changeSetAuthzFlagValues are the flag configurations every mode test runs with. A nil value
// leaves the flag at its registry default.
var changeSetAuthzFlagValues = map[string]any{
	"default":  nil,
	"disabled": "disabled",
	"shadow":   "shadow",
	"enabled":  "enabled",
	"unknown":  "on",
	"boolean":  true,
}

func withChangeSetAuthzFlag(t *testing.T, value any) {
	t.Helper()
	values := map[string]any{}
	if value != nil {
		values[featuremgmt.FlagProvisioningChangeSetAuthz] = value
	}
	featuremgmt.WithFlagValues(t, values)
}

func TestChangeSetAuthzModeFor(t *testing.T) {
	t.Run("without a provider the mode is disabled", func(t *testing.T) {
		assert.Equal(t, changeSetAuthzDisabled, changeSetAuthzModeFor(t.Context(), "default"))
	})

	tests := []struct {
		name  string
		value any
		want  changeSetAuthzMode
	}{
		{name: "registry default", value: nil, want: changeSetAuthzDisabled},
		{name: "disabled", value: "disabled", want: changeSetAuthzDisabled},
		{name: "shadow", value: "shadow", want: changeSetAuthzShadow},
		{name: "enabled", value: "enabled", want: changeSetAuthzEnabled},
		{name: "unknown string", value: "on", want: changeSetAuthzDisabled},
		{name: "different case", value: "Enabled", want: changeSetAuthzDisabled},
		{name: "empty string", value: "", want: changeSetAuthzDisabled},
		{name: "boolean true", value: true, want: changeSetAuthzDisabled},
		{name: "integer", value: 1, want: changeSetAuthzDisabled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withChangeSetAuthzFlag(t, tt.value)
			assert.Equal(t, tt.want, changeSetAuthzModeFor(t.Context(), "default"))
		})
	}
}

func TestChangeSetAuthzModeFor_TargetsNamespace(t *testing.T) {
	evaluator := func(_ memprovider.InMemoryFlag, flatCtx openfeature.FlattenedContext) (any, openfeature.ProviderResolutionDetail) {
		if flatCtx[openfeature.TargetingKey] == "stacks-1" && flatCtx["namespace"] == "stacks-1" {
			return string(changeSetAuthzShadow), openfeature.ProviderResolutionDetail{Reason: openfeature.TargetingMatchReason}
		}
		return string(changeSetAuthzDisabled), openfeature.ProviderResolutionDetail{Reason: openfeature.DefaultReason}
	}
	provider := memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{
		featuremgmt.FlagProvisioningChangeSetAuthz: {
			Key:              featuremgmt.FlagProvisioningChangeSetAuthz,
			DefaultVariant:   "default",
			Variants:         map[string]any{"default": string(changeSetAuthzDisabled)},
			ContextEvaluator: &evaluator,
		},
	})
	require.NoError(t, openfeature.SetProviderAndWait(provider))
	t.Cleanup(func() {
		_ = openfeature.SetProviderAndWait(openfeature.NoopProvider{})
	})

	requestCtx := openfeature.WithTransactionContext(t.Context(), openfeature.NewEvaluationContext("stacks-2", map[string]any{
		"namespace": "stacks-2",
	}))

	t.Run("the namespace is the targeting key", func(t *testing.T) {
		assert.Equal(t, changeSetAuthzShadow, changeSetAuthzModeFor(t.Context(), "stacks-1"))
		assert.Equal(t, changeSetAuthzDisabled, changeSetAuthzModeFor(t.Context(), "stacks-2"))
	})

	t.Run("the namespace takes precedence over the request context", func(t *testing.T) {
		assert.Equal(t, changeSetAuthzShadow, changeSetAuthzModeFor(requestCtx, "stacks-1"))
	})

	t.Run("an empty namespace keeps the request context", func(t *testing.T) {
		stacks1Ctx := openfeature.WithTransactionContext(t.Context(), openfeature.NewEvaluationContext("stacks-1", map[string]any{
			"namespace": "stacks-1",
		}))
		assert.Equal(t, changeSetAuthzShadow, changeSetAuthzModeFor(stacks1Ctx, ""))
		assert.Equal(t, changeSetAuthzDisabled, changeSetAuthzModeFor(requestCtx, ""))
	})
}

func TestFilesConnector_NewFilesAuthorizer(t *testing.T) {
	cfg := newTestRepo("my-repo", "default")

	for name, value := range changeSetAuthzFlagValues {
		t.Run(name+" uses the existing files authorizer", func(t *testing.T) {
			withChangeSetAuthzFlag(t, value)
			access := auth.NewMockAccessChecker(t)
			strictAccess := auth.NewMockAccessChecker(t)
			readWriter := repository.NewMockReaderWriter(t)
			clients := resources.NewMockResourceClients(t)
			folders := resources.NewFolderManager(readWriter, &mockDynamic{}, resources.NewEmptyFolderTree(), resources.FolderKind)
			c := &filesConnector{access: access, strictAccess: strictAccess}

			got := c.newFilesAuthorizer(t.Context(), cfg, readWriter, clients, folders)

			want := resources.NewFilesAuthorizer(cfg, readWriter, strictAccess, access, clients, folders)
			assert.Equal(t, want, got)
		})
	}
}

func TestJobsConnector_AuthorizeJobCreate_ChangeSetAuthzModes(t *testing.T) {
	cfg := newTestRepo("my-repo", "default")
	cfg.Spec.Workflows = []provisioning.Workflow{provisioning.WriteWorkflow}
	forbidden := apierrors.NewForbidden(schema.GroupResource{Group: "test", Resource: "test"}, "test", fmt.Errorf("forbidden"))
	deleteJob := &provisioning.Job{
		ObjectMeta: metav1.ObjectMeta{Name: "job-1", Namespace: "default"},
		Spec: provisioning.JobSpec{
			Action:     provisioning.JobActionDelete,
			Repository: "my-repo",
			Delete:     &provisioning.DeleteJobOptions{Paths: []string{"team-a/dashboard.json"}},
		},
	}
	moveJob := &provisioning.Job{
		ObjectMeta: metav1.ObjectMeta{Name: "job-2", Namespace: "default"},
		Spec: provisioning.JobSpec{
			Action:     provisioning.JobActionMove,
			Repository: "my-repo",
			Move:       &provisioning.MoveJobOptions{Paths: []string{"team-a/dashboard.json"}, TargetPath: "team-b/"},
		},
	}

	newConnector := func(t *testing.T, checkErr error) *jobsConnector {
		access := auth.NewMockAccessChecker(t)
		access.EXPECT().Check(mock.Anything, mock.Anything, mock.Anything).Return(checkErr)
		repo := repository.NewMockReaderWriter(t)
		repo.EXPECT().Config().Return(cfg).Maybe()
		repo.On("Read", mock.Anything, "team-a/dashboard.json", "").Return(testDashboardFileInfo(), nil).Maybe()
		repo.On("Read", mock.Anything, mock.Anything, mock.Anything).Return(nil, repository.ErrFileNotFound).Maybe()
		return &jobsConnector{repoGetter: &fakeRepoGetter{repo: repo}, access: access, clients: newJobAuthClients(t)}
	}

	for name, value := range changeSetAuthzFlagValues {
		t.Run(name, func(t *testing.T) {
			withChangeSetAuthzFlag(t, value)

			t.Run("allowed delete job", func(t *testing.T) {
				require.NoError(t, newConnector(t, nil).AuthorizeJobCreate(t.Context(), deleteJob))
			})

			t.Run("denied delete job", func(t *testing.T) {
				err := newConnector(t, forbidden).AuthorizeJobCreate(t.Context(), deleteJob)
				require.True(t, apierrors.IsForbidden(err), "expected forbidden, got %v", err)
				require.ErrorContains(t, err, "authorize delete")
			})

			t.Run("denied move job", func(t *testing.T) {
				err := newConnector(t, forbidden).AuthorizeJobCreate(t.Context(), moveJob)
				require.True(t, apierrors.IsForbidden(err), "expected forbidden, got %v", err)
				require.ErrorContains(t, err, "authorize move")
			})
		})
	}
}
