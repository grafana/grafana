package folder

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

// TestIntegrationFolderCountsAreDirectOnly checks whether GET folders/{uid}/counts counts only
// what sits directly in the folder, or everything in its subfolders too.
func TestIntegrationFolderCountsAreDirectOnly(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	if !db.IsTestDbSQLite() {
		t.Skip("test only on sqlite for now")
	}

	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
		AppModeProduction:    true,
		DisableAnonymous:     true,
		APIServerStorageType: "unified",
	})
	user := helper.Org1.Admin
	client := helper.GetResourceClient(apis.ResourceClientArgs{User: user, GVR: gvr})

	// Tree: parent (1 dashboard) > child (2 dashboards) > grandchild (4 dashboards).
	// The counts differ per level so a direct count cannot be mistaken for a recursive one.
	createTestFolder(t, helper, client, "counts-parent", "Counts parent", "")
	createTestFolder(t, helper, client, "counts-child", "Counts child", "counts-parent")
	createTestFolder(t, helper, client, "counts-grandchild", "Counts grandchild", "counts-child")

	dashboardsPerFolder := map[string]int{
		"counts-parent":     1,
		"counts-child":      2,
		"counts-grandchild": 4,
	}
	for folderUID, n := range dashboardsPerFolder {
		for i := range n {
			rsp := apis.DoRequest(helper, apis.RequestParams{
				User:   user,
				Method: http.MethodPost,
				Path:   "/api/dashboards/db",
				Body: fmt.Appendf(nil, `{
					"dashboard": {"title": "%s dashboard %d"},
					"folderUid": "%s",
					"overwrite": false
				}`, folderUID, i, folderUID),
			}, &map[string]any{})
			require.NotNil(t, rsp.Response)
			require.Equal(t, http.StatusOK, rsp.Response.StatusCode)
		}
	}

	dashboardCount := func(folderUID string) int64 {
		rsp := apis.DoRequest(helper, apis.RequestParams{
			User:   user,
			Method: http.MethodGet,
			Path: fmt.Sprintf("/apis/%s/namespaces/%s/folders/%s/counts",
				gvr.GroupVersion().String(), helper.Namespacer(user.Identity.GetOrgID()), folderUID),
		}, &folders.DescendantCounts{})
		require.NotNil(t, rsp.Response)
		require.Equal(t, http.StatusOK, rsp.Response.StatusCode)
		require.NotNil(t, rsp.Result)
		for _, c := range rsp.Result.Counts {
			if c.Resource == "dashboards" {
				return c.Count
			}
		}
		return 0
	}

	// The search index can lag behind the writes, so wait for the deepest folder to settle.
	require.Eventually(t, func() bool {
		return dashboardCount("counts-grandchild") == int64(dashboardsPerFolder["counts-grandchild"])
	}, 15*time.Second, 250*time.Millisecond, "grandchild count never settled")

	parent := dashboardCount("counts-parent")
	child := dashboardCount("counts-child")
	grandchild := dashboardCount("counts-grandchild")
	t.Logf("dashboard counts: parent=%d child=%d grandchild=%d", parent, child, grandchild)

	// Direct only: 1 / 2 / 4. Recursive would be 7 / 6 / 4.
	require.Equal(t, int64(1), parent, "parent count includes subfolders")
	require.Equal(t, int64(2), child, "child count includes subfolders")
	require.Equal(t, int64(4), grandchild)
}
