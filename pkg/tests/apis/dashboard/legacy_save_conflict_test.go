package dashboards

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/tests/testutil"
)

func TestIntegrationLegacyDashboardSaveConflict(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
		DisableAnonymous: true,
	})
	t.Cleanup(helper.Shutdown)
	admin := helper.Org1.Admin

	createLegacyDashboard(t, helper, admin, map[string]any{
		"dashboard": map[string]any{
			"uid":           "save-conflict",
			"title":         "Save conflict",
			"schemaVersion": 41,
		},
	})

	var existing map[string]any
	rsp := apis.DoRequest(helper, apis.RequestParams{
		User:   admin,
		Method: http.MethodGet,
		Path:   "/api/dashboards/uid/save-conflict",
	}, &existing)
	require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))

	dashboard, ok := existing["dashboard"].(map[string]any)
	require.True(t, ok, "expected dashboard in response: %s", string(rsp.Body))
	version, ok := dashboard["version"].(float64)
	require.True(t, ok, "expected dashboard version in response: %s", string(rsp.Body))

	const saves = 20
	statuses := make([]int, saves)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < saves; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start

			body, err := json.Marshal(map[string]any{
				"dashboard": map[string]any{
					"uid":           "save-conflict",
					"title":         fmt.Sprintf("Save conflict %d", i),
					"version":       int64(version),
					"schemaVersion": 41,
				},
				"overwrite": false,
			})
			require.NoError(t, err)

			rsp := apis.DoRequest(helper, apis.RequestParams{
				User:   admin,
				Method: http.MethodPost,
				Path:   "/api/dashboards/db",
				Body:   body,
			})
			statuses[i] = rsp.Response.StatusCode
		}(i)
	}
	close(start)
	wg.Wait()

	succeeded := 0
	for _, status := range statuses {
		if status == http.StatusOK {
			succeeded++
		} else {
			require.Equal(t, http.StatusConflict, status, "statuses: %v", statuses)
		}
	}
	require.Equal(t, 1, succeeded, "statuses: %v", statuses)
}
