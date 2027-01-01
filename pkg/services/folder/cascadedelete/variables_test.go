package cascadedelete

import (
	"context"
	"errors"
	"testing"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"github.com/stretchr/testify/require"

	foldersv1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
)

type recordingDeleter struct{ deleted []string }

func (d *recordingDeleter) Delete(_ context.Context, _, _ string, c Child) (DeleteOutcome, error) {
	d.deleted = append(d.deleted, string(c.Kind)+"/"+c.Name)
	return DeleteOutcomeDeleted, nil
}

func variableReconciler(m *memStore, search *pagedSearcher, deleter ChildDeleter, enabled VariablesEnabled) *Reconciler {
	r := newTestReconciler(m, 10)
	r.Handlers = append(r.Handlers, NewVariableHandler(NewSearchChildLister(search), deleter, enabled))
	return r
}

func TestReconcile_VariablesAreDeletedOnlyWhenEnabled(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		t.Run(map[bool]string{true: "enabled", false: "disabled"}[enabled], func(t *testing.T) {
			m := newMemStore()
			m.addFolder("a", "", foldersv1.CascadeDeleteFinalizer)
			m.userDelete("a")
			namespace := m.get("a").Namespace
			search := &pagedSearcher{byResource: map[string][]string{variableGVR.Resource: {"v1", "v2"}}}
			deleter := &recordingDeleter{}
			var namespaces []string
			r := variableReconciler(m, search, deleter, func(_ context.Context, ns string) (bool, error) {
				namespaces = append(namespaces, ns)
				return enabled, nil
			})

			res, err := reconcileOnce(t, r, m, "a")
			require.NoError(t, err)
			require.NotEmpty(t, namespaces)
			require.Equal(t, namespace, namespaces[0], "the flag is evaluated for the folder's namespace")
			if enabled {
				require.Equal(t, Result{Requeue: true}, res)
				require.Equal(t, []string{"variables/v1", "variables/v2"}, deleter.deleted)
				require.Equal(t, variableGVR.Group, search.requests[0].Options.Key.Group)
				require.Equal(t, []string{"a"}, search.requests[0].Options.Fields[0].Values)
				require.Contains(t, m.folders, "a", "the folder is released only by a pass that finds nothing left")
				return
			}
			require.Equal(t, Result{Released: true}, res)
			require.Empty(t, deleter.deleted)
			require.Empty(t, search.requests, "variables are not searched while disabled")
			require.NotContains(t, m.folders, "a")
		})
	}
}

func TestReconcile_UnevaluatedVariablesFlagKeepsTheFolder(t *testing.T) {
	m := newMemStore()
	m.addFolder("a", "", foldersv1.CascadeDeleteFinalizer)
	m.userDelete("a")
	deleter := &recordingDeleter{}
	r := variableReconciler(m, &pagedSearcher{}, deleter, func(context.Context, string) (bool, error) {
		return false, errors.New("provider unavailable")
	})

	res, err := reconcileOnce(t, r, m, "a")
	require.ErrorContains(t, err, "provider unavailable")
	require.False(t, res.Released)
	require.Empty(t, deleter.deleted)
	require.Contains(t, m.get("a").Finalizers, foldersv1.CascadeDeleteFinalizer)
	require.Equal(t, foldersv1.FolderCascadeDeleteStatusStateFailed, m.folders["a"].status.State)
}

func TestVariablesEnabled(t *testing.T) {
	const namespace = "stacks-123"
	var targeted string
	evaluator := func(this memprovider.InMemoryFlag, flatCtx openfeature.FlattenedContext) (any, openfeature.ProviderResolutionDetail) {
		targeted, _ = flatCtx[openfeature.TargetingKey].(string)
		return this.Variants[this.DefaultVariant], openfeature.ProviderResolutionDetail{Variant: this.DefaultVariant}
	}
	flag := func(variant string) map[string]memprovider.InMemoryFlag {
		return map[string]memprovider.InMemoryFlag{featuremgmt.FlagGrafanaDashboardGlobalVariables: {
			Key:              featuremgmt.FlagGrafanaDashboardGlobalVariables,
			State:            memprovider.Enabled,
			DefaultVariant:   variant,
			Variants:         map[string]any{"on": true, "off": false},
			ContextEvaluator: &evaluator,
		}}
	}
	client := func(t *testing.T, flags map[string]memprovider.InMemoryFlag) *openfeature.Client {
		t.Helper()
		domain := "cascadedelete-" + t.Name()
		require.NoError(t, openfeature.SetNamedProviderAndWait(domain, memprovider.NewInMemoryProvider(flags)))
		return openfeature.NewClient(domain)
	}

	for _, tc := range []struct {
		name  string
		flags map[string]memprovider.InMemoryFlag
		want  bool
	}{
		{"on", flag("on"), true},
		{"off", flag("off"), false},
		{"unknown flag is off", map[string]memprovider.InMemoryFlag{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			targeted = ""
			got, err := variablesEnabled(t.Context(), client(t, tc.flags), namespace)
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
			if tc.flags[featuremgmt.FlagGrafanaDashboardGlobalVariables].ContextEvaluator != nil {
				require.Equal(t, namespace, targeted, "the flag targets the folder's namespace")
			}
		})
	}
}

// startingProvider stays not ready until release is closed.
type startingProvider struct {
	openfeature.NoopProvider
	release chan struct{}
}

func (p startingProvider) Init(openfeature.EvaluationContext) error {
	<-p.release
	return nil
}

func (p startingProvider) Shutdown() {}

// failingProvider fails every boolean evaluation with err.
type failingProvider struct {
	openfeature.NoopProvider
	err openfeature.ResolutionError
}

func (p failingProvider) BooleanEvaluation(_ context.Context, _ string, defaultValue bool, _ openfeature.FlattenedContext) openfeature.BoolResolutionDetail {
	return openfeature.BoolResolutionDetail{Value: defaultValue, ProviderResolutionDetail: openfeature.ProviderResolutionDetail{ResolutionError: p.err}}
}

func TestVariablesEnabled_FailuresThatCanPassAreErrors(t *testing.T) {
	t.Run("provider not ready", func(t *testing.T) {
		domain := "cascadedelete-" + t.Name()
		p := startingProvider{release: make(chan struct{})}
		require.NoError(t, openfeature.SetNamedProvider(domain, p))
		t.Cleanup(func() { close(p.release) })

		_, err := variablesEnabled(t.Context(), openfeature.NewClient(domain), "stacks-123")
		require.Error(t, err)
	})
	for name, resolution := range map[string]openfeature.ResolutionError{
		"malformed provider response":       openfeature.NewParseErrorResolutionError("bad body"),
		"provider response without a value": openfeature.NewTypeMismatchResolutionError("value is not a boolean"),
		"rejected evaluation context":       openfeature.NewInvalidContextResolutionError("bad context"),
		"missing targeting key":             openfeature.NewTargetingKeyMissingResolutionError("no key"),
	} {
		t.Run(name, func(t *testing.T) {
			domain := "cascadedelete-" + t.Name()
			require.NoError(t, openfeature.SetNamedProviderAndWait(domain, failingProvider{err: resolution}))

			_, err := variablesEnabled(t.Context(), openfeature.NewClient(domain), "stacks-123")
			require.Error(t, err)
		})
	}
}
