package logsdrilldown

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/grafana/grafana/apps/logsdrilldown/pkg/apis/logsdrilldown/v1alpha1"
	"github.com/grafana/grafana/apps/logsdrilldown/pkg/apis/logsdrilldown/v1beta1"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/tests/testsuite"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

func TestIntegrationLogsDrilldown(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	h := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
		AppModeProduction:    false,
		DisableAnonymous:     true,
		EnableFeatureToggles: []string{featuremgmt.FlagKubernetesLogsDrilldown},
	})

	t.Run("default columns are stored, listed, and their status updated", func(t *testing.T) {
		gvr := v1beta1.LogsDrilldownDefaultColumnsKind().GroupVersionResource()
		client := h.GetResourceClient(apis.ResourceClientArgs{User: h.Org1.Admin, GVR: gvr})
		spec := map[string]any{
			"records": []any{
				map[string]any{
					"columns": []any{"level", "service"},
					"labels":  []any{map[string]any{"key": "job", "value": "api"}},
				},
			},
		}
		created, err := client.Resource.Create(t.Context(), &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": gvr.GroupVersion().String(),
			"kind":       "LogsDrilldownDefaultColumns",
			"metadata":   map[string]any{"name": "loki-uid"},
			"spec":       spec,
		}}, metav1.CreateOptions{})
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = client.Resource.Delete(context.WithoutCancel(t.Context()), created.GetName(), metav1.DeleteOptions{})
		})
		require.Equal(t, spec, created.Object["spec"])

		found, err := client.Resource.Get(t.Context(), "loki-uid", metav1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, spec, found.Object["spec"])

		list, err := client.Resource.List(t.Context(), metav1.ListOptions{})
		require.NoError(t, err)
		require.Len(t, list.Items, 1)

		withStatus := found.DeepCopy()
		withStatus.Object["status"] = map[string]any{"additionalFields": map[string]any{"checked": true}}
		withStatus.Object["spec"] = map[string]any{"records": []any{}}
		updated, err := client.Resource.UpdateStatus(t.Context(), withStatus, metav1.UpdateOptions{})
		require.NoError(t, err)
		require.Equal(t, map[string]any{"additionalFields": map[string]any{"checked": true}}, updated.Object["status"])
		require.Equal(t, spec, updated.Object["spec"], "a status update keeps the spec")
	})

	t.Run("the app's authorizer still applies", func(t *testing.T) {
		gvr := v1beta1.LogsDrilldownDefaultColumnsKind().GroupVersionResource()
		client := h.GetResourceClient(apis.ResourceClientArgs{User: h.Org1.Viewer, GVR: gvr})
		_, err := client.Resource.Create(t.Context(), &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": gvr.GroupVersion().String(),
			"kind":       "LogsDrilldownDefaultColumns",
			"metadata":   map[string]any{"name": "viewer"},
			"spec":       map[string]any{"records": []any{}},
		}}, metav1.CreateOptions{})
		require.True(t, apierrors.IsForbidden(err), "a viewer without plugins:write cannot create default columns: %v", err)
	})

	t.Run("v1alpha1 kinds are served", func(t *testing.T) {
		gvr := v1alpha1.LogsDrilldownDefaultsKind().GroupVersionResource()
		client := h.GetResourceClient(apis.ResourceClientArgs{User: h.Org1.Admin, GVR: gvr})
		spec := map[string]any{
			"defaultFields":      []any{"level"},
			"prettifyJSON":       true,
			"wrapLogMessage":     false,
			"interceptDismissed": false,
		}
		created, err := client.Resource.Create(t.Context(), &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": gvr.GroupVersion().String(),
			"kind":       "LogsDrilldownDefaults",
			"metadata":   map[string]any{"name": "default"},
			"spec":       spec,
		}}, metav1.CreateOptions{})
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = client.Resource.Delete(context.WithoutCancel(t.Context()), created.GetName(), metav1.DeleteOptions{})
		})
		require.Equal(t, spec, created.Object["spec"])
	})
}
