package provisioning

import (
	"context"
	"fmt"
	"testing"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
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
		mode, reason := changeSetAuthzModeFor(t.Context(), "default")
		assert.Equal(t, changeSetAuthzDisabled, mode)
		assert.Equal(t, changeSetAuthzReasonFlag, reason)
	})

	tests := []struct {
		name   string
		value  any
		want   changeSetAuthzMode
		reason changeSetAuthzReason
	}{
		{name: "registry default", value: nil, want: changeSetAuthzDisabled, reason: changeSetAuthzReasonFlag},
		{name: "disabled", value: "disabled", want: changeSetAuthzDisabled, reason: changeSetAuthzReasonFlag},
		{name: "shadow", value: "shadow", want: changeSetAuthzShadow, reason: changeSetAuthzReasonFlag},
		{name: "enabled", value: "enabled", want: changeSetAuthzEnabled, reason: changeSetAuthzReasonFlag},
		{name: "unknown string", value: "on", want: changeSetAuthzDisabled, reason: changeSetAuthzReasonUnexpectedValue},
		{name: "different case", value: "Enabled", want: changeSetAuthzDisabled, reason: changeSetAuthzReasonUnexpectedValue},
		{name: "empty string", value: "", want: changeSetAuthzDisabled, reason: changeSetAuthzReasonUnexpectedValue},
		{name: "boolean true", value: true, want: changeSetAuthzDisabled, reason: changeSetAuthzReasonFlagError},
		{name: "integer", value: 1, want: changeSetAuthzDisabled, reason: changeSetAuthzReasonFlagError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withChangeSetAuthzFlag(t, tt.value)
			mode, reason := changeSetAuthzModeFor(t.Context(), "default")
			assert.Equal(t, tt.want, mode)
			assert.Equal(t, tt.reason, reason)
		})
	}
}

// modeOf returns the mode that changeSetAuthzModeFor gives namespace.
func modeOf(ctx context.Context, namespace string) changeSetAuthzMode {
	mode, _ := changeSetAuthzModeFor(ctx, namespace)
	return mode
}

// recordedModes returns the count of each surface, mode and reason in modes.
func recordedModes(t *testing.T, modes *changeSetAuthzModes) map[string]float64 {
	t.Helper()
	got := map[string]float64{}
	for _, surface := range []changeSetAuthzSurface{changeSetAuthzFiles, changeSetAuthzJobs} {
		for _, mode := range []changeSetAuthzMode{changeSetAuthzDisabled, changeSetAuthzShadow, changeSetAuthzEnabled} {
			for _, reason := range []changeSetAuthzReason{changeSetAuthzReasonFlag, changeSetAuthzReasonFlagError, changeSetAuthzReasonUnexpectedValue, changeSetAuthzReasonNotAvailable, changeSetAuthzReasonMissingAccessClient} {
				if n := testutil.ToFloat64(modes.requests.WithLabelValues(string(surface), string(mode), string(reason))); n > 0 {
					got[fmt.Sprintf("%s/%s/%s", surface, mode, reason)] = n
				}
			}
		}
	}
	return got
}

// wantModes is the recorded mode and reason of surface for each flag
// configuration in changeSetAuthzFlagValues, while no mode is wired in.
func wantModes(surface changeSetAuthzSurface) map[string]string {
	return map[string]string{
		"default":  string(surface) + "/disabled/flag",
		"disabled": string(surface) + "/disabled/flag",
		"shadow":   string(surface) + "/disabled/not_available",
		"enabled":  string(surface) + "/disabled/not_available",
		"unknown":  string(surface) + "/disabled/unexpected_value",
		"boolean":  string(surface) + "/disabled/flag_error",
	}
}

func TestChangeSetAuthzModes(t *testing.T) {
	t.Run("a nil recorder records nothing", func(t *testing.T) {
		var modes *changeSetAuthzModes
		modes.record(changeSetAuthzFiles, changeSetAuthzDisabled, changeSetAuthzReasonFlag)
	})

	t.Run("collectors register on the registry", func(t *testing.T) {
		reg := prometheus.NewPedanticRegistry()
		modes := newChangeSetAuthzModes(reg)
		modes.record(changeSetAuthzJobs, changeSetAuthzDisabled, changeSetAuthzReasonFlagError)
		n, err := testutil.GatherAndCount(reg, "grafana_provisioning_change_set_authz_requests_total")
		require.NoError(t, err)
		require.Equal(t, 1, n)
	})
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
		assert.Equal(t, changeSetAuthzShadow, modeOf(t.Context(), "stacks-1"))
		assert.Equal(t, changeSetAuthzDisabled, modeOf(t.Context(), "stacks-2"))
	})

	t.Run("the namespace takes precedence over the request context", func(t *testing.T) {
		assert.Equal(t, changeSetAuthzShadow, modeOf(requestCtx, "stacks-1"))
	})

	t.Run("an empty namespace keeps the request context", func(t *testing.T) {
		stacks1Ctx := openfeature.WithTransactionContext(t.Context(), openfeature.NewEvaluationContext("stacks-1", map[string]any{
			"namespace": "stacks-1",
		}))
		assert.Equal(t, changeSetAuthzShadow, modeOf(stacks1Ctx, ""))
		assert.Equal(t, changeSetAuthzDisabled, modeOf(requestCtx, ""))
	})
}

func TestFilesAuthorizerProvider(t *testing.T) {
	cfg := newTestRepo("my-repo", "default")

	for name, value := range changeSetAuthzFlagValues {
		t.Run(name+" uses the existing files authorizer and records its mode", func(t *testing.T) {
			withChangeSetAuthzFlag(t, value)
			access := auth.NewMockAccessChecker(t)
			fallback := auth.NewMockAccessChecker(t)
			readWriter := repository.NewMockReaderWriter(t)
			clients := resources.NewMockResourceClients(t)
			folders := resources.NewFolderManager(readWriter, &mockDynamic{}, resources.NewEmptyFolderTree(), resources.FolderKind)
			modes := newChangeSetAuthzModes(nil)
			p := &filesAuthorizerProvider{access: access, fallback: fallback, modes: modes}

			got := p.FilesAuthorizer(t.Context(), cfg, readWriter, clients, folders)

			want := resources.NewFilesAuthorizer(cfg, readWriter, access, fallback, clients, folders)
			assert.Equal(t, want, got)
			wantMode := wantModes(changeSetAuthzFiles)
			// The provider has no change set authorizer, as without an access client.
			wantMode["shadow"] = "files/disabled/missing_access_client"
			assert.Equal(t, map[string]float64{wantMode[name]: 1}, recordedModes(t, modes))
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
				c := newConnector(t, nil)
				c.modes = newChangeSetAuthzModes(nil)
				require.NoError(t, c.AuthorizeJobCreate(t.Context(), deleteJob))
				assert.Equal(t, map[string]float64{wantModes(changeSetAuthzJobs)[name]: 1}, recordedModes(t, c.modes))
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
