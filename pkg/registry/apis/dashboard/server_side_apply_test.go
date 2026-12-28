package dashboard

import (
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/managedfields"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	dashv1beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1beta1"
	dashv2 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2"
	dashv2alpha1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2alpha1"
	dashv2beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2beta1"
	"github.com/grafana/grafana/apps/dashboard/pkg/migration"
	"github.com/grafana/grafana/apps/dashboard/pkg/migration/testutil"
	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

func TestServerSideApply(t *testing.T) {
	migration.ResetForTesting()
	migration.Initialize(testutil.NewDataSourceProvider(testutil.StandardTestConfig), testutil.NewLibraryElementProvider(), migration.DefaultCacheTTL)

	scheme := runtime.NewScheme()
	require.NoError(t, (&DashboardsAPIBuilder{}).InstallSchema(scheme))

	apply := func(t *testing.T, gvk schema.GroupVersionKind, live runtime.Object, manager string) (runtime.Object, error) {
		t.Helper()
		fieldManager, err := managedfields.NewDefaultFieldManager(
			managedfields.NewDeducedTypeConverter(),
			runtime.UnsafeObjectConvertor(scheme),
			scheme,
			scheme,
			gvk,
			schema.GroupVersion{Group: gvk.Group, Version: runtime.APIVersionInternal},
			"",
			nil,
		)
		require.NoError(t, err)
		return fieldManager.Apply(live, &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": gvk.GroupVersion().String(),
			"kind":       gvk.Kind,
			"metadata":   map[string]any{"name": "applied", "labels": map[string]any{"owner": manager}},
		}}, manager, false)
	}

	for _, info := range []utils.ResourceInfo{
		dashv0.DashboardResourceInfo,
		dashv1beta1.DashboardResourceInfo,
		dashv1.DashboardResourceInfo,
		dashv2alpha1.DashboardResourceInfo,
		dashv2beta1.DashboardResourceInfo,
		dashv2.DashboardResourceInfo,
		dashv0.LibraryPanelResourceInfo,
		dashv2beta1.VariableResourceInfo,
		dashv2.VariableResourceInfo,
		dashv2beta1.NotebookResourceInfo,
		dashv2beta1.DashboardPreferencesResourceInfo,
	} {
		gvk := info.GroupVersionKind()
		t.Run(gvk.String(), func(t *testing.T) {
			applied, err := apply(t, gvk, info.NewFunc(), "first")
			require.NoError(t, err)
			require.IsType(t, info.NewFunc(), applied, "the apply converted the object to another version")

			accessor, err := meta.Accessor(applied)
			require.NoError(t, err)
			require.Len(t, accessor.GetManagedFields(), 1)
			require.Equal(t, "first", accessor.GetManagedFields()[0].Manager)
			require.Equal(t, gvk.GroupVersion().String(), accessor.GetManagedFields()[0].APIVersion)

			_, err = apply(t, gvk, applied, "second")
			require.Truef(t, apierrors.IsConflict(err), "expected a conflict over the label the first manager owns, got %v", err)
		})
	}

	t.Run("an apply through another version conflicts with the fields owned through the stored one", func(t *testing.T) {
		applied, err := apply(t, dashv1.DashboardResourceInfo.GroupVersionKind(), &dashv1.Dashboard{
			Spec: common.Unstructured{Object: map[string]any{"title": "applied", "schemaVersion": 42}},
		}, "first")
		require.NoError(t, err)

		asV0 := &dashv0.Dashboard{}
		require.NoError(t, scheme.Convert(applied, asV0, nil))

		_, err = apply(t, dashv0.DashboardResourceInfo.GroupVersionKind(), asV0, "second")
		require.Truef(t, apierrors.IsConflict(err), "expected a conflict with the manager that applied through v1, got %v", err)
	})
}
