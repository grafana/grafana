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

func notebookReconciler(m *memStore, search *pagedSearcher, deleter ChildDeleter, enabled NotebooksEnabled) *Reconciler {
	r := newTestReconciler(m, 10)
	r.Handlers = append(r.Handlers, NewNotebookHandler(NewSearchChildLister(search), deleter, enabled))
	return r
}

func TestReconcile_NotebooksAreDeletedOnlyWhenEnabled(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		t.Run(map[bool]string{true: "enabled", false: "disabled"}[enabled], func(t *testing.T) {
			m := newMemStore()
			m.addFolder("a", "", foldersv1.CascadeDeleteFinalizer)
			m.userDelete("a")
			namespace := m.get("a").Namespace
			search := &pagedSearcher{byResource: map[string][]string{notebookGVR.Resource: {"n1", "n2"}}}
			deleter := &recordingDeleter{}
			var namespaces []string
			r := notebookReconciler(m, search, deleter, func(_ context.Context, ns string) (bool, error) {
				namespaces = append(namespaces, ns)
				return enabled, nil
			})

			res, err := reconcileOnce(t, r, m, "a")
			require.NoError(t, err)
			require.NotEmpty(t, namespaces)
			require.Equal(t, namespace, namespaces[0], "the flag is evaluated for the folder's namespace")
			if enabled {
				require.Equal(t, Result{Requeue: true}, res)
				require.Equal(t, []string{"notebooks/n1", "notebooks/n2"}, deleter.deleted)
				require.Equal(t, notebookGVR.Group, search.requests[0].Options.Key.Group)
				require.Equal(t, []string{"a"}, search.requests[0].Options.Fields[0].Values)
				require.Contains(t, m.folders, "a", "the folder is released only by a pass that finds nothing left")
				return
			}
			require.Equal(t, Result{Released: true}, res)
			require.Empty(t, deleter.deleted)
			require.Empty(t, search.requests, "notebooks are not searched while disabled")
			require.NotContains(t, m.folders, "a")
		})
	}
}

func TestReconcile_NotebooksEnabledDuringCascade(t *testing.T) {
	m := newMemStore()
	m.addFolder("a", "", foldersv1.CascadeDeleteFinalizer)
	m.addDashboards("a", "dashboard")
	m.userDelete("a")
	enabled := false
	search := &pagedSearcher{byResource: map[string][]string{notebookGVR.Resource: {"n1"}}}
	deleter := &recordingDeleter{}
	r := notebookReconciler(m, search, deleter, func(context.Context, string) (bool, error) {
		return enabled, nil
	})

	res, err := reconcileOnce(t, r, m, "a")
	require.NoError(t, err)
	require.True(t, res.Requeue, "dashboard cleanup keeps the folder pending")
	require.Empty(t, search.requests)
	require.Empty(t, deleter.deleted)

	enabled = true
	res, err = reconcileOnce(t, r, m, "a")
	require.NoError(t, err)
	require.True(t, res.Requeue)
	require.Equal(t, []string{"notebooks/n1"}, deleter.deleted)

	delete(search.byResource, notebookGVR.Resource)
	res, err = reconcileOnce(t, r, m, "a")
	require.NoError(t, err)
	require.True(t, res.Released)
}

func TestReconcile_UnevaluatedNotebooksFlagKeepsTheFolder(t *testing.T) {
	m := newMemStore()
	m.addFolder("a", "", foldersv1.CascadeDeleteFinalizer)
	m.userDelete("a")
	deleter := &recordingDeleter{}
	r := notebookReconciler(m, &pagedSearcher{}, deleter, func(context.Context, string) (bool, error) {
		return false, errors.New("provider unavailable")
	})

	res, err := reconcileOnce(t, r, m, "a")
	require.ErrorContains(t, err, "provider unavailable")
	require.False(t, res.Released)
	require.Empty(t, deleter.deleted)
	require.Contains(t, m.get("a").Finalizers, foldersv1.CascadeDeleteFinalizer)
}

func TestNotebooksEnabled(t *testing.T) {
	const namespace = "stacks-123"
	var targeted string
	evaluator := func(this memprovider.InMemoryFlag, flatCtx openfeature.FlattenedContext) (any, openfeature.ProviderResolutionDetail) {
		targeted, _ = flatCtx[openfeature.TargetingKey].(string)
		return this.Variants[this.DefaultVariant], openfeature.ProviderResolutionDetail{Variant: this.DefaultVariant}
	}
	flag := func(variant string) map[string]memprovider.InMemoryFlag {
		return map[string]memprovider.InMemoryFlag{featuremgmt.FlagDashboardNotebooks: {
			Key:              featuremgmt.FlagDashboardNotebooks,
			State:            memprovider.Enabled,
			DefaultVariant:   variant,
			Variants:         map[string]any{"on": true, "off": false},
			ContextEvaluator: &evaluator,
		}}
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
			domain := "cascadedelete-" + t.Name()
			require.NoError(t, openfeature.SetNamedProviderAndWait(domain, memprovider.NewInMemoryProvider(tc.flags)))
			got, err := notebooksEnabled(t.Context(), openfeature.NewClient(domain), namespace)
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
			if tc.flags[featuremgmt.FlagDashboardNotebooks].ContextEvaluator != nil {
				require.Equal(t, namespace, targeted, "the flag targets the folder's namespace")
			}
		})
	}
}
