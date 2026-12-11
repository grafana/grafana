package dashboards

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	dashboardV2 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2"
	dashboardV2beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2beta1"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationDashboardElementUniqueness(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
		DisableAnonymous:  true,
		AppModeProduction: true,
	})
	t.Cleanup(helper.Shutdown)

	versions := []schema.GroupVersionResource{
		dashboardV2.DashboardResourceInfo.GroupVersionResource(),
		dashboardV2beta1.DashboardResourceInfo.GroupVersionResource(),
	}

	for _, gvr := range versions {
		t.Run(gvr.Version, func(t *testing.T) {
			ctx := t.Context()
			client := helper.GetResourceClient(apis.ResourceClientArgs{User: helper.Org1.Admin, GVR: gvr})

			newDashboard := func(name string, ids map[string]float64, layout ...string) *unstructured.Unstructured {
				elements := map[string]any{}
				for element, id := range ids {
					elements[element] = panelElement(t, id)
				}
				items := make([]any, 0, len(layout))
				for _, element := range layout {
					items = append(items, map[string]any{
						"kind": "GridLayoutItem",
						"spec": map[string]any{
							"x": 0, "y": 0, "width": 12, "height": 8,
							"element": map[string]any{"kind": "ElementReference", "name": element},
						},
					})
				}
				return &unstructured.Unstructured{Object: map[string]any{
					"apiVersion": gvr.GroupVersion().String(),
					"kind":       "Dashboard",
					"metadata":   map[string]any{"name": fmt.Sprintf("%s-%s", name, gvr.Version)},
					"spec": map[string]any{
						"title":    name,
						"elements": elements,
						"layout":   map[string]any{"kind": "GridLayout", "spec": map[string]any{"items": items}},
					},
				}}
			}

			requireDuplicate := func(t *testing.T, err error, field string) {
				t.Helper()
				require.Error(t, err)
				require.True(t, apierrors.IsInvalid(err), "expected 422, got %v", err)
				var status apierrors.APIStatus
				require.ErrorAs(t, err, &status)
				details := status.Status().Details
				require.NotNil(t, details)
				require.Len(t, details.Causes, 1)
				require.Equal(t, metav1.CauseTypeFieldValueDuplicate, details.Causes[0].Type)
				require.Equal(t, field, details.Causes[0].Field)
			}

			t.Run("create rejects a duplicate element reference", func(t *testing.T) {
				_, err := client.Resource.Create(ctx, newDashboard("duplicate-ref", map[string]float64{"a": 1}, "a", "a"), metav1.CreateOptions{})
				requireDuplicate(t, err, "spec.layout.spec.items[1].spec.element.name")
			})

			t.Run("create rejects two elements that share an id", func(t *testing.T) {
				_, err := client.Resource.Create(ctx, newDashboard("duplicate-id", map[string]float64{"a": 1, "b": 1}, "a", "b"), metav1.CreateOptions{})
				requireDuplicate(t, err, "spec.elements[b].spec.id")
			})

			t.Run("update keeps a duplicate that is already stored", func(t *testing.T) {
				// fieldValidation=Ignore skips validation, which is how such a dashboard could be stored.
				_, err := client.Resource.Create(ctx, newDashboard("stored-duplicate", map[string]float64{"a": 1, "b": 2}, "a", "a", "b"),
					metav1.CreateOptions{FieldValidation: metav1.FieldValidationIgnore})
				require.NoError(t, err)

				stored, err := client.Resource.Get(ctx, "stored-duplicate-"+gvr.Version, metav1.GetOptions{})
				require.NoError(t, err)
				delete(stored.Object, "status")
				require.NoError(t, unstructured.SetNestedField(stored.Object, "renamed", "spec", "title"))
				_, err = client.Resource.Update(ctx, stored, metav1.UpdateOptions{})
				require.NoError(t, err)

				stored, err = client.Resource.Get(ctx, "stored-duplicate-"+gvr.Version, metav1.GetOptions{})
				require.NoError(t, err)
				delete(stored.Object, "status")
				items, _, err := unstructured.NestedSlice(stored.Object, "spec", "layout", "spec", "items")
				require.NoError(t, err)
				require.NoError(t, unstructured.SetNestedSlice(stored.Object, append(items, items[2]), "spec", "layout", "spec", "items"))
				_, err = client.Resource.Update(ctx, stored, metav1.UpdateOptions{})
				requireDuplicate(t, err, "spec.layout.spec.items[3].spec.element.name")
			})
		})
	}
}

func panelElement(t *testing.T, id float64) map[string]any {
	t.Helper()
	panel := dashboardV2.NewDashboardPanelKind()
	panel.Spec.Id = id
	panel.Spec.Title = fmt.Sprintf("Panel %v", id)
	panel.Spec.Links = []dashboardV2.DashboardDataLink{}
	raw, err := json.Marshal(panel)
	require.NoError(t, err)
	out := map[string]any{}
	require.NoError(t, json.Unmarshal(raw, &out))
	return out
}
