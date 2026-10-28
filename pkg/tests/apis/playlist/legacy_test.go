package playlist

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	playlist "github.com/grafana/grafana/pkg/registry/apps/playlist"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/apiserver"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

// The legacy endpoints call the playlist API as their caller, in the caller's
// org, and answer with the API's errors.
func TestIntegrationPlaylistLegacyAPI(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Cleanup(apiserver.RestoreFeatureProvider)

	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
		AppModeProduction:    true,
		DisableAnonymous:     true,
		EnableFeatureToggles: []string{"playlistsRBAC"},
	})
	legacy := func(user apis.User, method, path, body string) apis.K8sResponse[any] {
		t.Helper()
		params := apis.RequestParams{User: user, Method: method, Path: path}
		if body != "" {
			params.Body = []byte(body)
		}
		return apis.DoRequest(helper, params, new(any))
	}

	create := legacy(helper.OrgB.Editor, http.MethodPost, "/api/playlists",
		`{"name":"Morning","interval":"5m","items":[{"type":"dashboard_by_tag","value":"ops"}]}`)
	require.Equal(t, http.StatusOK, create.Response.StatusCode, string(create.Body))
	uid := (*create.Result).(map[string]any)["uid"].(string)

	t.Run("the playlist is created in the caller's org", func(t *testing.T) {
		orgB := helper.GetResourceClient(apis.ResourceClientArgs{User: helper.OrgB.Editor, GVR: gvr})
		found, err := orgB.Resource.Get(t.Context(), uid, metav1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, helper.Namespacer(helper.OrgB.Admin.Identity.GetOrgID()), found.GetNamespace())

		search := legacy(helper.Org1.Editor, http.MethodGet, "/api/playlists", "")
		require.Equal(t, http.StatusOK, search.Response.StatusCode)
		require.Equal(t, []any{}, *search.Result, "other orgs do not see it")
	})

	t.Run("search filters by name", func(t *testing.T) {
		rsp := apis.DoRequest(helper, apis.RequestParams{User: helper.OrgB.Viewer, Path: "/api/playlists?query=MORN"}, &playlist.Playlists{})
		require.Equal(t, http.StatusOK, rsp.Response.StatusCode)
		require.Len(t, *rsp.Result, 1)
		require.Equal(t, uid, (*rsp.Result)[0].UID)

		rsp = apis.DoRequest(helper, apis.RequestParams{User: helper.OrgB.Viewer, Path: "/api/playlists?query=evening"}, &playlist.Playlists{})
		require.Equal(t, http.StatusOK, rsp.Response.StatusCode)
		require.Empty(t, *rsp.Result)
	})

	t.Run("items are the playlist's items", func(t *testing.T) {
		rsp := legacy(helper.OrgB.Viewer, http.MethodGet, "/api/playlists/"+uid+"/items", "")
		require.Equal(t, http.StatusOK, rsp.Response.StatusCode)
		require.JSONEq(t, `[{"type":"dashboard_by_tag","value":"ops"}]`, string(rsp.Body))
	})

	t.Run("API errors keep their status and message", func(t *testing.T) {
		rsp := legacy(helper.OrgB.Viewer, http.MethodPut, "/api/playlists/"+uid, `{"name":"Evening"}`)
		require.Equal(t, http.StatusForbidden, rsp.Response.StatusCode, string(rsp.Body))
		require.NotEmpty(t, (*rsp.Result).(map[string]any)["message"])

		rsp = legacy(helper.Org1.Editor, http.MethodGet, "/api/playlists/"+uid, "")
		require.Equal(t, http.StatusNotFound, rsp.Response.StatusCode, "another org's playlist is not found")
		require.NotEmpty(t, (*rsp.Result).(map[string]any)["message"])
	})

	t.Run("a command without a name is refused", func(t *testing.T) {
		rsp := legacy(helper.OrgB.Editor, http.MethodPost, "/api/playlists", `{"interval":"5m"}`)
		require.Equal(t, http.StatusBadRequest, rsp.Response.StatusCode)
		require.Equal(t, map[string]any{"message": "bad request data"}, *rsp.Result)
	})
}
