package dashboards

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	dashboardV1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationDashboardServerSideApply(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
		DisableAnonymous:     true,
		AppModeProduction:    true,
		APIServerStorageType: "unified",
	})
	t.Cleanup(helper.Shutdown)

	ctx := t.Context()
	apply := func(version, name, title, manager string, force bool) (*unstructured.Unstructured, error) {
		client := helper.GetResourceClient(apis.ResourceClientArgs{
			User: helper.Org1.Admin,
			GVR:  schema.GroupVersionResource{Group: dashboardV1.GROUP, Version: version, Resource: "dashboards"},
		})
		return client.Resource.Apply(ctx, name, &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": dashboardV1.GROUP + "/" + version,
			"kind":       "Dashboard",
			"metadata":   map[string]any{"name": name},
			"spec":       map[string]any{"title": title, "schemaVersion": 42},
		}}, metav1.ApplyOptions{FieldManager: manager, Force: force})
	}
	storedAPIVersion := func(t *testing.T, obj *unstructured.Unstructured) string {
		t.Helper()
		read, err := helper.GetEnv().ResourceClient.Read(identity.WithServiceIdentityContext(ctx, helper.Org1.Admin.Identity.GetOrgID()), &resourcepb.ReadRequest{
			Key: &resourcepb.ResourceKey{Namespace: obj.GetNamespace(), Group: dashboardV1.GROUP, Resource: "dashboards", Name: obj.GetName()},
		})
		require.NoError(t, err)
		stored := metav1.TypeMeta{}
		require.NoError(t, json.Unmarshal(read.Value, &stored))
		return stored.APIVersion
	}
	managers := func(obj *unstructured.Unstructured) []string {
		names := make([]string, 0, len(obj.GetManagedFields()))
		for _, entry := range obj.GetManagedFields() {
			names = append(names, entry.Manager+"@"+entry.APIVersion)
		}
		return names
	}

	for _, version := range []string{"v0alpha1", "v1beta1", "v1"} {
		t.Run(version, func(t *testing.T) {
			name := "apply-" + version
			apiVersion := dashboardV1.GROUP + "/" + version

			created, err := apply(version, name, "created", "gitops", false)
			require.NoError(t, err)
			require.Equal(t, apiVersion, storedAPIVersion(t, created))

			updated, err := apply(version, name, "updated", "gitops", false)
			require.NoError(t, err)
			require.Equal(t, "updated", updated.Object["spec"].(map[string]any)["title"])
			require.Equal(t, []string{"gitops@" + apiVersion}, managers(updated))

			_, err = apply(version, name, "edited", "someone-else", false)
			require.Truef(t, apierrors.IsConflict(err), "expected a conflict with gitops, got %v", err)

			forced, err := apply(version, name, "edited", "someone-else", true)
			require.NoError(t, err)
			require.Equal(t, "edited", forced.Object["spec"].(map[string]any)["title"])
			require.ElementsMatch(t, []string{"gitops@" + apiVersion, "someone-else@" + apiVersion}, managers(forced))
			require.Equal(t, apiVersion, storedAPIVersion(t, forced))
		})
	}

	t.Run("through another version", func(t *testing.T) {
		_, err := apply("v1", "apply-across-versions", "from v1", "gitops", false)
		require.NoError(t, err)

		_, err = apply("v0alpha1", "apply-across-versions", "from v0alpha1", "someone-else", false)
		require.Truef(t, apierrors.IsConflict(err), "expected a conflict with the manager that applied through v1, got %v", err)

		forced, err := apply("v0alpha1", "apply-across-versions", "from v0alpha1", "someone-else", true)
		require.NoError(t, err)
		require.Equal(t, []string{"someone-else@" + dashboardV1.GROUP + "/v0alpha1"}, managers(forced))
		require.Equal(t, dashboardV1.GROUP+"/v0alpha1", storedAPIVersion(t, forced))
	})
}
