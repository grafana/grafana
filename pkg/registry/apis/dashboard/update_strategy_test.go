package dashboard

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	dashv1beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1beta1"
	dashv2 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2"
	grafanaregistry "github.com/grafana/grafana/pkg/apiserver/registry/generic"
)

func TestDashboardUpdateStrategyKeepsOnlyManagersOfTheServedVersion(t *testing.T) {
	strategy := dashboardUpdateStrategy{
		grafanaregistry.NewStrategy(runtime.NewScheme(), dashv2.DashboardResourceInfo.GroupVersion()),
		dashv2.APIVERSION,
	}

	old := &dashv2.Dashboard{}
	old.ManagedFields = []metav1.ManagedFieldsEntry{
		{Manager: "terraform", Operation: metav1.ManagedFieldsOperationApply, APIVersion: dashv1.APIVERSION},
		{Manager: "ui", Operation: metav1.ManagedFieldsOperationUpdate, APIVersion: dashv2.APIVERSION},
		{Manager: "legacy", Operation: metav1.ManagedFieldsOperationUpdate, APIVersion: dashv0.APIVERSION},
		{Manager: "gitops", Operation: metav1.ManagedFieldsOperationApply, APIVersion: dashv2.APIVERSION},
		{Manager: "older-ui", Operation: metav1.ManagedFieldsOperationUpdate, APIVersion: dashv1beta1.APIVERSION},
	}
	oldManagers := slices.Clone(old.ManagedFields)

	updated := old.DeepCopy()
	updated.ManagedFields = old.ManagedFields
	updated.Status.Conversion = &dashv2.DashboardConversionStatus{StoredVersion: new(dashv1.VERSION)}

	strategy.PrepareForUpdate(t.Context(), updated, old)

	managers := make([]string, 0, len(updated.ManagedFields))
	for _, entry := range updated.ManagedFields {
		managers = append(managers, entry.Manager)
	}
	require.Equal(t, []string{"ui", "gitops"}, managers)
	require.Equal(t, oldManagers, old.ManagedFields, "the stored object must not change")
	require.Nil(t, updated.Status.Conversion)
}

func TestDashboardUpdateStrategyKeepsAllManagersWhenNoneUseTheServedVersion(t *testing.T) {
	strategy := dashboardUpdateStrategy{
		grafanaregistry.NewStrategy(runtime.NewScheme(), dashv2.DashboardResourceInfo.GroupVersion()),
		dashv2.APIVERSION,
	}

	updated := &dashv2.Dashboard{}
	updated.ManagedFields = []metav1.ManagedFieldsEntry{
		{Manager: "terraform", Operation: metav1.ManagedFieldsOperationApply, APIVersion: dashv1.APIVERSION},
		{Manager: "legacy", Operation: metav1.ManagedFieldsOperationUpdate, APIVersion: dashv0.APIVERSION},
	}
	managers := slices.Clone(updated.ManagedFields)

	strategy.PrepareForUpdate(t.Context(), updated, updated.DeepCopy())

	require.Equal(t, managers, updated.ManagedFields)
}
