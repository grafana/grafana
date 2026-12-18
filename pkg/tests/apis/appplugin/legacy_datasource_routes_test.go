package appplugin

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationLegacyDatasourcePluginRoutes(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	const pluginID = "grafana-testdata-datasource"
	type result struct {
		Status int
		Body   string
	}
	var baseline map[string]result
	for _, proxy := range []bool{false, true} {
		name := "legacy"
		var flags []string
		if proxy {
			name = "app proxy enabled"
			flags = []string{featuremgmt.FlagApppluginsRewriteLegacyAPIs, featuremgmt.FlagApppluginsHandleProxyRequests}
		}
		t.Run(name, func(t *testing.T) {
			helper := setupHelperWithPlugin(t, rest.Mode0, testAppSetup{noBackend: true, noSettingsAPI: !proxy}, flags...)
			got := map[string]result{}
			for _, stage := range []string{"unsaved", "enabled", "disabled"} {
				if stage != "unsaved" {
					body, err := json.Marshal(map[string]any{
						"enabled": stage == "enabled", "jsonData": map[string]any{"stage": stage},
						"secureJsonData": map[string]string{"token": "datasource-secret"},
					})
					require.NoError(t, err)
					rsp := apis.DoRequest(helper, apis.RequestParams{
						User: helper.Org1.Admin, Method: http.MethodPost, Path: "/api/plugins/" + pluginID + "/settings", Body: body,
					}, new(any))
					require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
					got[stage+"write"] = result{rsp.Response.StatusCode, string(rsp.Body)}
				}
				for role, user := range map[string]apis.User{"admin": helper.Org1.Admin, "viewer": helper.Org1.Viewer} {
					for _, path := range []string{
						"/api/plugins/" + pluginID + "/settings",
						"/api/plugins/" + pluginID + "/health",
						"/api/plugins/" + pluginID + "/resources",
						"/api/plugins/" + pluginID + "/resources/",
						"/api/plugins/" + pluginID + "/resources/items",
						"/api/plugin-proxy/" + pluginID,
						"/api/plugin-proxy/" + pluginID + "/",
						"/api/plugin-proxy/" + pluginID + "/items",
					} {
						rsp := apis.DoRequest(helper, apis.RequestParams{User: user, Path: path}, new(any))
						got[stage+role+path] = result{rsp.Response.StatusCode, string(rsp.Body)}
						if path == "/api/plugins/"+pluginID+"/settings" {
							require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
							settings := (*rsp.Result).(map[string]any)
							require.Equal(t, "datasource", settings["type"])
							require.Equal(t, stage == "enabled", settings["enabled"])
							if stage != "unsaved" {
								require.Equal(t, map[string]any{"stage": stage}, settings["jsonData"])
								require.Equal(t, map[string]any{"token": true}, settings["secureJsonFields"])
							}
							require.NotContains(t, string(rsp.Body), "datasource-secret")
						}
						if path == "/api/plugins/"+pluginID+"/health" {
							require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
							require.JSONEq(t, `{"status":"OK","message":"Data source is working"}`, string(rsp.Body))
						}
					}
				}
			}
			if proxy {
				require.Equal(t, baseline, got)
			} else {
				baseline = got
			}
		})
	}
}
