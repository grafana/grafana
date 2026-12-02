package cascadedelete

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"

	foldersv1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
)

func TestPanelGuard_FinalizerRequiresAuthoritativeZero(t *testing.T) {
	m := newMemStore()
	m.addFolder("child", "", foldersv1.CascadeDeleteFinalizer)
	m.userDelete("child")
	dyn := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	r := newTestReconciler(m, 10)
	c := NewController(m, r, nil, WithPanelGuard(dyn, time.Second))
	t.Cleanup(c.ShutDown)

	var counts []any
	var readErr error
	dyn.PrependReactor("get", "folders", func(a k8stesting.Action) (bool, runtime.Object, error) {
		require.Equal(t, "librarypanelcount", a.GetSubresource())
		require.Equal(t, testNamespace, a.GetNamespace())
		require.Equal(t, "child", a.(k8stesting.GetAction).GetName())
		return true, &unstructured.Unstructured{Object: map[string]any{"counts": counts}}, readErr
	})
	panel := func(n int64) any {
		return map[string]any{"group": "dashboard.grafana.app", "resource": "librarypanels", "count": n}
	}
	for _, tc := range []struct {
		name  string
		stats []any
		err   error
	}{
		{"panel remains", []any{panel(1)}, nil},
		{"missing", nil, nil},
		{"invalid", []any{panel(-1)}, nil},
		{"ambiguous", []any{panel(0), panel(1)}, nil},
		{"unavailable", nil, errors.New("unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			counts, readErr = tc.stats, tc.err
			res, err := reconcileOnce(t, r, m, "child")
			require.Error(t, err)
			require.False(t, res.Released)
			require.Contains(t, m.folders["child"].finalizers, foldersv1.CascadeDeleteFinalizer)
		})
	}
	counts, readErr = []any{panel(0)}, nil
	res, err := reconcileOnce(t, r, m, "child")
	require.NoError(t, err)
	require.True(t, res.Released)
}
