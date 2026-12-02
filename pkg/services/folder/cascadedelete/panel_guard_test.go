package cascadedelete

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/sets"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"

	foldersv1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
)

func TestMode1PanelGuard_FinalizerUsesLegacyEvidence(t *testing.T) {
	m := newMemStore()
	m.addFolder("parent", "", foldersv1.CascadeDeleteFinalizer)
	m.addFolder("child", "parent", foldersv1.CascadeDeleteFinalizer)
	m.userDelete("child")
	dyn := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	r := newTestReconciler(m, 10)
	c := NewController(m, r, nil, WithLegacyPanelGuard(dyn, sets.New(testNamespace), time.Second))
	t.Cleanup(c.ShutDown)

	var counts []any
	var readErr error
	dyn.PrependReactor("get", "folders", func(a k8stesting.Action) (bool, runtime.Object, error) {
		require.Equal(t, "counts", a.GetSubresource())
		require.Equal(t, testNamespace, a.GetNamespace())
		require.Equal(t, "child", a.(k8stesting.GetAction).GetName())
		return true, &unstructured.Unstructured{Object: map[string]any{"counts": counts}}, readErr
	})
	legacy := func(n int64) any {
		return map[string]any{"group": "sql-fallback", "resource": "library_elements", "count": n}
	}
	mirror := func(n int64) any {
		return map[string]any{"group": "dashboard.grafana.app", "resource": "librarypanels", "count": n}
	}
	for _, tc := range []struct {
		name  string
		stats []any
		err   error
	}{
		{"panel only, absent from mirror", []any{legacy(1), mirror(0)}, nil},
		{"only mirror reported", []any{mirror(0)}, nil},
		{"incomplete legacy count", []any{map[string]any{"group": "sql-fallback", "resource": "library_elements"}}, nil},
		{"ambiguous legacy count", []any{legacy(0), legacy(1)}, nil},
		{"counts unavailable", nil, errors.New("unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			counts, readErr = tc.stats, tc.err
			res, err := reconcileOnce(t, r, m, "child")
			require.Error(t, err)
			require.False(t, res.Released)
			require.Contains(t, m.folders["child"].finalizers, foldersv1.CascadeDeleteFinalizer)
			require.Equal(t, foldersv1.FolderCascadeDeleteStatusStateFailed, m.folders["child"].status.State)
		})
	}
	// A delayed mirror delete must not overrule an explicit zero from legacy.
	counts, readErr = []any{mirror(1), legacy(0)}, nil
	res, err := reconcileOnce(t, r, m, "child")
	require.NoError(t, err)
	require.True(t, res.Released)
	require.Contains(t, m.folders, "parent")
}

func TestLegacyPanelGuardIgnoresUnselectedNamespaces(t *testing.T) {
	guard := legacyPanelGuard{namespaces: sets.New("stacks-7")}
	require.NoError(t, guard.check(context.Background(), "stacks-8", "folder"))
}
