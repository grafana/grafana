package playlists

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const collection = "/apis/playlist.grafana.app/v1/namespaces/default/playlists"

type apiRequest struct {
	method string
	path   string
	body   map[string]any
}

// fakeAPI serves the playlists it holds, by name, and records the requests it
// gets.
type fakeAPI struct {
	playlists map[string]map[string]any
	requests  []apiRequest
}

func newFakeAPI(playlists ...map[string]any) *fakeAPI {
	f := &fakeAPI{playlists: map[string]map[string]any{}}
	for _, p := range playlists {
		f.playlists[p["metadata"].(map[string]any)["name"].(string)] = p
	}
	return f
}

func playlistObject(name, title string, rv string) map[string]any {
	return map[string]any{
		"apiVersion": "playlist.grafana.app/v1",
		"kind":       "Playlist",
		"metadata": map[string]any{
			"name":            name,
			"resourceVersion": rv,
			"labels":          map[string]any{"grafana.app/deprecatedInternalID": "7"},
		},
		"spec": map[string]any{
			"title":    title,
			"interval": "5m",
			"items":    []any{map[string]any{"type": "dashboard_by_uid", "value": "abc"}},
		},
	}
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	req := apiRequest{method: r.Method, path: r.URL.Path}
	if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
		_ = json.Unmarshal(raw, &req.body)
	}
	f.requests = append(f.requests, req)

	write := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	name, hasName := strings.CutPrefix(r.URL.Path, collection+"/")
	switch {
	case r.URL.Path == collection && r.Method == http.MethodGet:
		items := make([]any, 0, len(f.playlists))
		for _, p := range f.playlists {
			items = append(items, p)
		}
		write(http.StatusOK, map[string]any{"apiVersion": "playlist.grafana.app/v1", "kind": "PlaylistList", "items": items})
	case r.URL.Path == collection && r.Method == http.MethodPost:
		write(http.StatusCreated, req.body)
	case hasName && f.playlists[name] == nil:
		write(http.StatusNotFound, map[string]any{"kind": "Status", "code": 404, "message": `playlists.playlist.grafana.app "` + name + `" not found`})
	case hasName && r.Method == http.MethodGet:
		write(http.StatusOK, f.playlists[name])
	case hasName && r.Method == http.MethodPut:
		write(http.StatusOK, req.body)
	case hasName && r.Method == http.MethodDelete:
		write(http.StatusOK, map[string]any{"kind": "Status", "status": "Success"})
	default:
		write(http.StatusMethodNotAllowed, nil)
	}
}

// serve answers r with the route the handler's patterns match, as a net/http
// host would.
func serve(t *testing.T, h *Handler, r *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	for _, route := range h.Routes() {
		mux.Handle(route.Method+" "+route.Pattern, route.Handler)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	return rec
}

func newHandler(api http.Handler) *Handler {
	return &Handler{
		API:       api,
		Namespace: func(*http.Request) string { return "default" },
		NewUID:    func() string { return "generated" },
	}
}

func jsonRequest(method, path, body string) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	return r
}

func TestRoutes(t *testing.T) {
	ops := make([]string, 0, 6)
	for _, route := range newHandler(nil).Routes() {
		ops = append(ops, route.Method+" "+route.Pattern+" "+route.OperationID)
	}
	assert.Equal(t, []string{
		"GET /api/playlists searchPlaylists",
		"GET /api/playlists/{uid} getPlaylist",
		"GET /api/playlists/{uid}/items getPlaylistItems",
		"DELETE /api/playlists/{uid} deletePlaylist",
		"PUT /api/playlists/{uid} updatePlaylist",
		"POST /api/playlists createPlaylist",
	}, ops)
}

func TestSearch(t *testing.T) {
	api := newFakeAPI(playlistObject("a", "Morning", "1"), playlistObject("b", "Evening", "1"))

	rec := serve(t, newHandler(api), httptest.NewRequest(http.MethodGet, "/api/playlists?query=morn", nil))

	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `[{"id":7,"uid":"a","name":"Morning","interval":"5m"}]`, rec.Body.String())
	assert.Equal(t, []apiRequest{{method: http.MethodGet, path: collection}}, api.requests)
}

func TestGet(t *testing.T) {
	api := newFakeAPI(playlistObject("a", "Morning", "1"))
	h := newHandler(api)

	rec := serve(t, h, httptest.NewRequest(http.MethodGet, "/api/playlists/a", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"uid":"a","name":"Morning","interval":"5m","items":[{"type":"dashboard_by_uid","value":"abc"}]}`, rec.Body.String())

	rec = serve(t, h, httptest.NewRequest(http.MethodGet, "/api/playlists/a/items", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `[{"type":"dashboard_by_uid","value":"abc"}]`, rec.Body.String())

	rec = serve(t, h, httptest.NewRequest(http.MethodGet, "/api/playlists/missing", nil))
	require.Equal(t, http.StatusNotFound, rec.Code)
	assert.JSONEq(t, `{"message":"playlists.playlist.grafana.app \"missing\" not found"}`, rec.Body.String())
}

func TestCreate(t *testing.T) {
	t.Run("names the playlist when the command has no uid", func(t *testing.T) {
		api := newFakeAPI()
		rec := serve(t, newHandler(api), jsonRequest(http.MethodPost, "/api/playlists",
			`{"name":"Morning","interval":"5m","items":[{"type":"dashboard_by_tag","value":"ops"}]}`))

		require.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t, `{"uid":"generated","name":"Morning","interval":"5m","items":[{"type":"dashboard_by_tag","value":"ops"}]}`, rec.Body.String())
		require.Len(t, api.requests, 1)
		assert.Equal(t, http.MethodPost, api.requests[0].method)
		assert.Equal(t, collection, api.requests[0].path)
		assert.Equal(t, map[string]any{
			"apiVersion": "playlist.grafana.app/v1",
			"kind":       "Playlist",
			"metadata":   map[string]any{"name": "generated"},
			"spec": map[string]any{
				"title":    "Morning",
				"interval": "5m",
				"items":    []any{map[string]any{"type": "dashboard_by_tag", "value": "ops"}},
			},
		}, api.requests[0].body)
	})

	t.Run("keeps the uid of the command", func(t *testing.T) {
		rec := serve(t, newHandler(newFakeAPI()), jsonRequest(http.MethodPost, "/api/playlists", `{"uid":"mine","name":"Morning"}`))

		require.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), `"uid":"mine"`)
	})

	t.Run("generates a uid that starts with a letter without NewUID", func(t *testing.T) {
		h := newHandler(newFakeAPI())
		h.NewUID = nil
		rec := serve(t, h, jsonRequest(http.MethodPost, "/api/playlists", `{"name":"Morning"}`))

		require.Equal(t, http.StatusOK, rec.Code)
		var dto PlaylistDTO
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &dto))
		assert.Regexp(t, `^[a-z][a-z0-9]{13}$`, dto.Uid)
	})

	for name, r := range map[string]*http.Request{
		"no name":      jsonRequest(http.MethodPost, "/api/playlists", `{"interval":"5m"}`),
		"no body":      jsonRequest(http.MethodPost, "/api/playlists", ``),
		"invalid json": jsonRequest(http.MethodPost, "/api/playlists", `{`),
		"not json":     httptest.NewRequest(http.MethodPost, "/api/playlists", strings.NewReader(`{"name":"Morning"}`)),
	} {
		t.Run("refuses a command with "+name, func(t *testing.T) {
			api := newFakeAPI()
			rec := serve(t, newHandler(api), r)

			require.Equal(t, http.StatusBadRequest, rec.Code)
			assert.JSONEq(t, `{"message":"bad request data"}`, rec.Body.String())
			assert.Empty(t, api.requests)
		})
	}
}

func TestUpdate(t *testing.T) {
	api := newFakeAPI(playlistObject("a", "Morning", "42"))
	rec := serve(t, newHandler(api), jsonRequest(http.MethodPut, "/api/playlists/a", `{"uid":"ignored","name":"Evening","interval":"1m"}`))

	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"uid":"a","name":"Evening","interval":"1m","items":[]}`, rec.Body.String())
	require.Len(t, api.requests, 2)
	assert.Equal(t, apiRequest{method: http.MethodGet, path: collection + "/a"}, api.requests[0])
	assert.Equal(t, http.MethodPut, api.requests[1].method)
	assert.Equal(t, map[string]any{"name": "a", "resourceVersion": "42"}, api.requests[1].body["metadata"],
		"the update is for the playlist in the path, at the version read")

	rec = serve(t, newHandler(api), jsonRequest(http.MethodPut, "/api/playlists/missing", `{"name":"Evening"}`))
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestDelete(t *testing.T) {
	api := newFakeAPI(playlistObject("a", "Morning", "1"))
	rec := serve(t, newHandler(api), httptest.NewRequest(http.MethodDelete, "/api/playlists/a", nil))

	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `""`, rec.Body.String())
	assert.Equal(t, []apiRequest{{method: http.MethodDelete, path: collection + "/a"}}, api.requests)
}

func TestRequestsTheAPIAsTheCaller(t *testing.T) {
	var got *http.Request
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		_, _ = w.Write([]byte(`{"apiVersion":"playlist.grafana.app/v1","kind":"PlaylistList","items":[]}`))
	})
	r := httptest.NewRequest(http.MethodGet, "/api/playlists?query=x", nil)
	r.Header.Set("X-Access-Token", "token")
	r.Header.Set("Accept-Encoding", "gzip")

	rec := serve(t, newHandler(api), r)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "token", got.Header.Get("X-Access-Token"))
	assert.Empty(t, got.Header.Get("Accept-Encoding"))
	assert.False(t, got.URL.Query().Has("query"), "the legacy query is not passed to the API")
}

func TestRefusals(t *testing.T) {
	t.Run("dot segments as the uid", func(t *testing.T) {
		api := newFakeAPI()
		r := httptest.NewRequest(http.MethodGet, "/api/playlists/x", nil)
		r.SetPathValue("uid", "..")
		rec := httptest.NewRecorder()
		newHandler(api).get(rec, r)

		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Empty(t, api.requests)
	})

	t.Run("a caller without a namespace", func(t *testing.T) {
		api := newFakeAPI()
		h := newHandler(api)
		h.Namespace = func(*http.Request) string { return "" }
		rec := serve(t, h, httptest.NewRequest(http.MethodGet, "/api/playlists", nil))

		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.Empty(t, api.requests)
	})
}

func TestSearchPages(t *testing.T) {
	const token = "next+/=&"
	calls := 0
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		params := r.URL.Query()
		limit, err := strconv.Atoi(params.Get("limit"))
		require.NoError(t, err)
		require.Positive(t, limit)
		require.Equal(t, r.URL.RequestURI(), r.RequestURI)
		require.False(t, params.Has("query"))
		switch calls {
		case 1:
			require.Empty(t, params.Get("continue"))
			require.NoError(t, json.NewEncoder(w).Encode(map[string]any{
				"kind": "PlaylistList", "metadata": map[string]string{"continue": token},
				"items": []any{playlistObject("a", "Morning", "1"), playlistObject("b", "Evening", "1")},
			}))
		case 2:
			require.Equal(t, token, params.Get("continue"))
			require.NoError(t, json.NewEncoder(w).Encode(map[string]any{
				"kind": "PlaylistList", "items": []any{playlistObject("c", "Morning news", "1")},
			}))
		default:
			t.Fatal("unexpected extra page")
		}
	})
	rec := serve(t, newHandler(api), httptest.NewRequest(http.MethodGet, "/api/playlists?query=morn", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, `[{"id":7,"uid":"a","name":"Morning","interval":"5m"},{"id":7,"uid":"c","name":"Morning news","interval":"5m"}]`, rec.Body.String())
}

func TestSearchLaterPageError(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("continue") == "" {
			_, _ = io.WriteString(w, `{"kind":"PlaylistList","metadata":{"continue":"next"},"items":[]}`)
			return
		}
		w.WriteHeader(http.StatusGone)
		_, _ = io.WriteString(w, `{"message":"expired"}`)
	})
	rec := serve(t, newHandler(api), httptest.NewRequest(http.MethodGet, "/api/playlists", nil))
	require.Equal(t, http.StatusGone, rec.Code)
	require.JSONEq(t, `{"message":"expired"}`, rec.Body.String())
}

func TestRejectInvalidUID(t *testing.T) {
	for _, uid := range []string{"a%2Fb", "a%252Fb", "a%5Cb", "%2e%2e"} {
		api := newFakeAPI()
		rec := serve(t, newHandler(api), httptest.NewRequest(http.MethodDelete, "/api/playlists/"+uid, nil))
		require.Equal(t, http.StatusBadRequest, rec.Code, uid)
		require.Empty(t, api.requests)
	}
}

func TestDeleteUpstreamResponse(t *testing.T) {
	for _, tc := range []struct{ status, want int }{{0, http.StatusInternalServerError}, {http.StatusNoContent, http.StatusOK}} {
		api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if tc.status != 0 {
				w.WriteHeader(tc.status)
			}
		})
		rec := serve(t, newHandler(api), httptest.NewRequest(http.MethodDelete, "/api/playlists/a", nil))
		require.Equal(t, tc.want, rec.Code)
	}
}
