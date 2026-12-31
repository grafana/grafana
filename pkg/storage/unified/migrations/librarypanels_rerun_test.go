package migrations_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	authzlib "github.com/grafana/authlib/authz"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/registry/apis/dashboard"
	"github.com/grafana/grafana/pkg/registry/apis/dashboard/legacy"
	dashboardmigrator "github.com/grafana/grafana/pkg/registry/apis/dashboard/migrator"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	acmock "github.com/grafana/grafana/pkg/services/accesscontrol/mock"
	"github.com/grafana/grafana/pkg/services/libraryelements"
	"github.com/grafana/grafana/pkg/services/libraryelements/model"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/storage/unified/migrations"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationLibraryPanelMigrationRerun(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Run("SQL", func(t *testing.T) { testLibraryPanelMigrationRerun(t, false) })
	t.Run("KV", func(t *testing.T) { testLibraryPanelMigrationRerun(t, true) })
}

func testLibraryPanelMigrationRerun(t *testing.T, enableKV bool) {
	t.Helper()
	if db.IsTestDbSQLite() {
		t.Setenv("SQLITE_TEST_DB", filepath.Join(t.TempDir(), "librarypanel-rerun.db"))
		// Other tests in this package start servers against a different SQLite file.
		t.Cleanup(db.CleanupTestDB)
	}
	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
		APIServerStorageType: "unified",
		EnableSQLKVBackend:   enableKV,
		UnifiedStorageConfig: map[string]setting.UnifiedStorageConfig{
			setting.LibraryPanelResource: {DualWriterMode: grafanarest.Mode5},
		},
	})
	env := helper.GetEnv()
	ac := acmock.New() // nolint:staticcheck
	ac.EvaluateFunc = func(context.Context, identity.Requester, accesscontrol.Evaluator) (bool, error) { return true, nil }
	library := libraryelements.ProvideService(env.Cfg, env.SQLStore, nil, nil, nil, ac, nil, nil, nil, nil)
	createNeighbor := func(uid string) {
		t.Helper()
		_, err := library.CreateElement(t.Context(), helper.Org1.Admin.Identity, model.CreateLibraryElementCommand{
			UID: uid, Name: uid, Kind: 1, Model: json.RawMessage(`{"type":"text","title":"Neighbor"}`),
		})
		require.NoError(t, err)
	}
	createNeighbor("before")
	panel, err := library.CreateElement(t.Context(), helper.Org1.Admin.Identity, model.CreateLibraryElementCommand{
		UID:  "rerun-panel",
		Name: "Library title",
		Kind: 1,
		Model: json.RawMessage(`{"type":"text","title":"Display title",
			"options":{"content":"from SQL"},"additionalProperties":"plugin setting",
			"targets":[{"refId":"A","maxDataPoints":null}],
			"maxDataPoints":200,"repeat":"host","hideTimeOverride":false}`),
	})
	require.NoError(t, err)
	createNeighbor("after")
	alphaInfo := dashv0.LibraryPanelResourceInfo
	alpha := helper.GetResourceClient(apis.ResourceClientArgs{
		User: helper.Org1.Admin, Namespace: "default", GVR: alphaInfo.GroupVersionResource(),
	})
	beta := helper.GetResourceClient(apis.ResourceClientArgs{
		User: helper.Org1.Admin, Namespace: "default", GVR: dashv1beta1.LibraryPanelResourceInfo.GroupVersionResource(),
	})
	var previouslyMigrated unstructured.Unstructured
	require.NoError(t, json.Unmarshal([]byte(`{
		"apiVersion":"dashboard.grafana.app/v0alpha1","kind":"LibraryPanel",
		"metadata":{"name":"rerun-panel"},
		"spec":{"title":"Library title","panelTitle":"Display title","type":"text","options":{},"fieldConfig":{}},
		"status":{"missing":{"maxDataPoints":100}}
	}`), &previouslyMigrated))
	_, err = alpha.Resource.Create(t.Context(), &previouslyMigrated, metav1.CreateOptions{})
	require.NoError(t, err)

	getSetting := func() int64 {
		t.Helper()
		got, err := beta.Resource.Get(t.Context(), panel.UID, metav1.GetOptions{})
		require.NoError(t, err)
		value, found, err := unstructured.NestedInt64(got.Object, "spec", "panel", "maxDataPoints")
		require.NoError(t, err)
		require.True(t, found)
		return value
	}
	require.EqualValues(t, 100, getSetting())

	registry := migrations.NewMigrationRegistry()
	migrator := dashboardmigrator.ProvideFoldersDashboardsMigrator(legacy.NewMigratorAccess(legacysql.NewDatabaseProvider(env.SQLStore), nil, authzlib.NewClient(nil)))
	registry.Register(dashboard.LibraryPanelsMigration(migrator))
	unified := migrations.NewUnifiedMigrator(env.ResourceClient, registry)
	ctx := identity.WithServiceIdentityForSingleNamespaceContext(t.Context(), "default")
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for range 2 {
		result, err := unified.Migrate(ctx, migrations.MigrateOptions{
			Namespace: "default",
			Resources: []schema.GroupResource{alphaInfo.GroupResource()},
		})
		require.NoError(t, err)
		require.Empty(t, result.Rejected)
		require.EqualValues(t, 3, result.Processed)
		require.EqualValues(t, 200, getSetting())

		got, err := alpha.Resource.Get(t.Context(), panel.UID, metav1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, dashv0.APIVERSION, got.GetAPIVersion())
		wantTargets := []any{map[string]any{"refId": "A"}}
		require.Equal(t, wantTargets, got.Object["spec"].(map[string]any)["targets"])
		settings, found, err := unstructured.NestedMap(got.Object, "spec", "additionalProperties")
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, map[string]any{
			"maxDataPoints": int64(200), "repeat": "host", "hideTimeOverride": false,
			"additionalProperties": "plugin setting",
		}, settings)
		fallback, found, err := unstructured.NestedMap(got.Object, "status", "missing")
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, settings, fallback)
		items, err := beta.Resource.List(t.Context(), metav1.ListOptions{})
		require.NoError(t, err)
		names := make([]string, 0, len(items.Items))
		for _, item := range items.Items {
			names = append(names, item.GetName())
			value, found, err := unstructured.NestedString(item.Object, "spec", "panel", "additionalProperties")
			require.NoError(t, err)
			require.Equal(t, item.GetName() == panel.UID, found)
			if found {
				require.Equal(t, "plugin setting", value)
				targets, _, err := unstructured.NestedSlice(item.Object, "spec", "panel", "targets")
				require.NoError(t, err)
				require.Equal(t, wantTargets, targets)
			}
		}
		require.ElementsMatch(t, []string{"before", panel.UID, "after"}, names)
	}
}
