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

	// A slice keeps the creation order fixed, so a failure always reproduces the same way.
	tree := []struct {
		uid        string
		dashboards int
	}{
		{"counts-parent", 1},
		{"counts-child", 2},
		{"counts-grandchild", 4},
	}
	for _, folder := range tree {
		for i := range folder.dashboards {
			rsp := apis.DoRequest(helper, apis.RequestParams{
				User:   user,
				Method: http.MethodPost,
				Path:   "/api/dashboards/db",
				Body: fmt.Appendf(nil, `{
					"dashboard": {"title": "%s dashboard %d"},
					"folderUid": "%s",
					"overwrite": false
				}`, folder.uid, i, folder.uid),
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

	// The search index can lag behind the writes. Poll on the test goroutine, because the helpers
	// above call require, which must not run on another goroutine. A folder is settled once it
	// counts at least its own dashboards. A count that is too high, which would mean subfolders
	// are included, is a result to assert on below, not something to wait out.
	got := map[string]int64{}
	deadline := time.Now().Add(15 * time.Second)
	for {
		settled := true
		for _, folder := range tree {
			got[folder.uid] = dashboardCount(folder.uid)
			settled = settled && got[folder.uid] >= int64(folder.dashboards)
		}
		if settled {
			break
		}
		require.True(t, time.Now().Before(deadline), "dashboard counts never settled: %v", got)
		time.Sleep(250 * time.Millisecond)
	}

	// Direct only: 1 / 2 / 4. Recursive would be 7 / 6 / 4.
	for _, folder := range tree {
		require.Equal(t, int64(folder.dashboards), got[folder.uid], "count for %s includes subfolders", folder.uid)
	}
}
