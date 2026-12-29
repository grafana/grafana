package plugins

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParsePath(t *testing.T) {
	tests := []struct {
		path string
		want Call
		ok   bool
	}{
		{"/api/plugins/my-app/health", Call{PluginID: "my-app", Subresource: Health}, true},
		{"/api/plugins/my-app/resources", Call{PluginID: "my-app", Subresource: Resources}, true},
		{"/api/plugins/my-app/resources/", Call{PluginID: "my-app", Subresource: Resources}, true},
		{"/api/plugins/my-app/resources/a/b", Call{PluginID: "my-app", Subresource: Resources, Path: "a/b"}, true},
		{"/api/plugin-proxy/my-app", Call{PluginID: "my-app", Subresource: Proxy}, true},
		{"/api/plugin-proxy/my-app/", Call{PluginID: "my-app", Subresource: Proxy}, true},
		{"/api/plugin-proxy/my-app/a/b", Call{PluginID: "my-app", Subresource: Proxy, Path: "a/b"}, true},
		{"/api/plugin-proxy/", Call{}, false},
		{"/api/plugin-proxy/../a", Call{}, false},
		{"/api/plugin-proxy/my-app/a/../b", Call{}, false},
		{"/api/plugins/my-app/health/extra", Call{}, false},
		{"/api/plugins/my-app/settings", Call{PluginID: "my-app", Subresource: Settings}, true},
		{"/api/plugins/my-app/settings/extra", Call{}, false},
		{"/api/plugins/my-app", Call{}, false},
		{"/api/plugins//health", Call{}, false},
		{"/api/plugins/../health", Call{}, false},
		{"/api/plugins/my-app/resources/a/../../../other", Call{}, false},
		{"/api/plugins/my-app/resources/./a", Call{}, false},
		{"/api/datasources/my-app/health", Call{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			got, ok := ParsePath(tt.path)
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestCallAPIPath(t *testing.T) {
	assert.Equal(t, "/apis/my-app/v0alpha1/namespaces/stacks-1/app/instance",
		settingsPath("stacks-1", "my-app"))
	assert.Equal(t, "/apis/my-app/v0alpha1/namespaces/stacks-1/app/instance/health",
		Call{PluginID: "my-app", Subresource: Health}.apiPath("stacks-1"))
	assert.Equal(t, "/apis/my-app/v0alpha1/namespaces/default/app/instance/resources",
		Call{PluginID: "my-app", Subresource: Resources}.apiPath("default"))
	assert.Equal(t, "/apis/my-app/v0alpha1/namespaces/default/app/instance/resources/a/b",
		Call{PluginID: "my-app", Subresource: Resources, Path: "a/b"}.apiPath("default"))
	assert.Equal(t, "/apis/my-app/v0alpha1/namespaces/default/app/instance/proxy/a/b",
		Call{PluginID: "my-app", Subresource: Proxy, Path: "a/b"}.apiPath("default"))
}

const testSettingsPath = "/apis/my-app/v0alpha1/namespaces/default/app/instance"

// fakeAPI serves the settings subresources of my-app, refusing them like the
// API does when the app is not enabled, and records the requests it gets.
type fakeAPI struct {
	enabled  bool
	health   func(w http.ResponseWriter)
	settings string
	requests []*http.Request
	bodies   []string
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.requests = append(f.requests, r)
	f.bodies = append(f.bodies, string(body))
	switch {
	case !f.enabled && strings.HasPrefix(r.URL.Path, testSettingsPath+"/"):
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"kind":"Status","message":"plugin is not enabled","code":400}`))
	case r.URL.Path == testSettingsPath && f.settings != "":
		_, _ = w.Write([]byte(f.settings))
	case r.URL.Path == testSettingsPath+"/health":
		f.health(w)
	case strings.HasPrefix(r.URL.Path, testSettingsPath+"/resources"):
		w.Header().Set("X-Plugin", "yes")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("resource " + r.Method + " " + r.URL.Path + "?" + r.URL.RawQuery)) //nolint:gosec // the fake echoes the request it got
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func serve(t *testing.T, api *fakeAPI, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	call, ok := ParsePath(req.URL.Path)
	require.True(t, ok)
	rec := httptest.NewRecorder()
	(&Handler{API: api}).Serve(rec, req, "default", call)
	return rec
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	return out
}

func TestHandlerResources(t *testing.T) {
	t.Run("forwards the call to the resources subresource", func(t *testing.T) {
		api := &fakeAPI{enabled: true}
		req := httptest.NewRequest(http.MethodPost, "/api/plugins/my-app/resources/items/1?q=x", strings.NewReader("payload"))
		req.Header.Set("Accept-Encoding", "gzip")
		rec := serve(t, api, req)

		assert.Equal(t, http.StatusCreated, rec.Code)
		assert.Equal(t, "yes", rec.Header().Get("X-Plugin"))
		assert.Equal(t, "resource POST "+testSettingsPath+"/resources/items/1?q=x", rec.Body.String())

		require.Len(t, api.requests, 1)
		resource := api.requests[0]
		assert.Equal(t, testSettingsPath+"/resources/items/1?q=x", resource.RequestURI)
		assert.Equal(t, "gzip", resource.Header.Get("Accept-Encoding"), "the resource call is passed on as is")
		assert.Equal(t, "payload", api.bodies[0])
	})

	t.Run("passes on the API refusing an app that is not enabled", func(t *testing.T) {
		rec := serve(t, &fakeAPI{}, httptest.NewRequest(http.MethodGet, "/api/plugins/my-app/resources/items", nil))

		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Equal(t, "plugin is not enabled", decode(t, rec)["message"])
	})

	t.Run("passes on API errors", func(t *testing.T) {
		api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"kind":"Status","message":"app access denied","code":403}`))
		})
		rec := httptest.NewRecorder()
		(&Handler{API: api}).Serve(rec, httptest.NewRequest(http.MethodGet, "/api/plugins/my-app/resources", nil), "default",
			Call{PluginID: "my-app", Subresource: Resources})

		assert.Equal(t, http.StatusForbidden, rec.Code)
		assert.Equal(t, "app access denied", decode(t, rec)["message"])
	})

	t.Run("refuses invalid calls", func(t *testing.T) {
		api := &fakeAPI{enabled: true}
		rec := httptest.NewRecorder()
		(&Handler{API: api}).Serve(rec, httptest.NewRequest(http.MethodGet, "/api/plugins/my-app/resources", nil), "default",
			Call{PluginID: "my-app", Subresource: Resources, Path: "../../other"})

		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Empty(t, api.requests)
	})
}

func TestHandlerHealth(t *testing.T) {
	t.Run("answers in the legacy shape", func(t *testing.T) {
		api := &fakeAPI{enabled: true, health: func(w http.ResponseWriter) {
			_, _ = w.Write([]byte(`{"apiVersion":"my-app/v0alpha1","kind":"HealthCheckResult","status":"OK","code":1,"message":"all good","details":{"a":1}}`))
		}}
		rec := serve(t, api, httptest.NewRequest(http.MethodGet, "/api/plugins/my-app/health", nil))

		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, map[string]any{"status": "OK", "message": "all good", "details": map[string]any{"a": float64(1)}}, decode(t, rec))
	})

	t.Run("answers 400 when the plugin is not healthy", func(t *testing.T) {
		api := &fakeAPI{enabled: true, health: func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"kind":"HealthCheckResult","status":"ERROR","code":2,"message":"broken"}`))
		}}
		rec := serve(t, api, httptest.NewRequest(http.MethodGet, "/api/plugins/my-app/health", nil))

		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Equal(t, map[string]any{"status": "ERROR", "message": "broken"}, decode(t, rec))
	})

	t.Run("passes on API errors", func(t *testing.T) {
		rec := serve(t, &fakeAPI{}, httptest.NewRequest(http.MethodGet, "/api/plugins/my-app/health", nil))

		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Equal(t, map[string]any{"message": "plugin is not enabled"}, decode(t, rec))
	})

	t.Run("refuses a response that is not a health check result", func(t *testing.T) {
		api := &fakeAPI{enabled: true, health: func(w http.ResponseWriter) {
			_, _ = w.Write([]byte(`not json`))
		}}
		rec := serve(t, api, httptest.NewRequest(http.MethodGet, "/api/plugins/my-app/health", nil))

		assert.Equal(t, http.StatusInternalServerError, rec.Code)
	})
}

func TestHandlerGetSettings(t *testing.T) {
	get := func(api *fakeAPI) (*appSettings, error) {
		return (&Handler{API: api}).getSettings(httptest.NewRequest(http.MethodGet, "/api/plugins/my-app/settings", nil), "default", "my-app")
	}

	t.Run("reads saved settings", func(t *testing.T) {
		settings, err := get(&fakeAPI{settings: `{"spec":{"a":1},"secure":{"token":{"name":"x"}}}`})
		require.NoError(t, err)
		assert.Equal(t, &appSettings{Exists: true, JSONData: map[string]any{"a": float64(1)}, SecureFields: []string{"token"}}, settings)
	})

	t.Run("reports settings that were not saved", func(t *testing.T) {
		settings, err := get(&fakeAPI{})
		require.NoError(t, err)
		assert.Equal(t, &appSettings{}, settings)
	})

	t.Run("returns API refusals", func(t *testing.T) {
		api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"kind":"Status","message":"app access denied","code":403}`))
		})
		_, err := (&Handler{API: api}).getSettings(httptest.NewRequest(http.MethodGet, "/", nil), "default", "my-app")
		var apiErr *apiError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusForbidden, apiErr.Status)
		assert.Equal(t, "app access denied", apiErr.Message)
	})

	t.Run("refuses an invalid plugin ID", func(t *testing.T) {
		api := &fakeAPI{}
		_, err := (&Handler{API: api}).getSettings(httptest.NewRequest(http.MethodGet, "/", nil), "default", "../x")
		require.Error(t, err)
		assert.Empty(t, api.requests)
	})
}

func TestHandlerUpdateSettings(t *testing.T) {
	for _, exists := range []bool{false, true} {
		t.Run(map[bool]string{false: "create", true: "update"}[exists], func(t *testing.T) {
			calls := 0
			api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if calls == 1 {
					require.Equal(t, http.MethodGet, r.Method)
					require.Equal(t, testSettingsPath, r.URL.Path)
					if !exists {
						w.WriteHeader(http.StatusNotFound)
						return
					}
					_, _ = w.Write([]byte(`{"apiVersion":"my-app/v0alpha1","kind":"Settings","metadata":{"name":"instance","resourceVersion":"123"},"spec":{"old":true},"secure":{"keep":{"name":"ref"},"replace":{"name":"old"},"remove":{"name":"old"}}}`))
					return
				}
				var obj map[string]any
				require.NoError(t, json.NewDecoder(r.Body).Decode(&obj))
				require.Equal(t, "my-app/v0alpha1", obj["apiVersion"])
				require.Equal(t, "Settings", obj["kind"])
				require.Equal(t, map[string]any{"new": true}, obj["spec"])
				secure := obj["secure"].(map[string]any)
				require.Equal(t, map[string]any{"create": "secret"}, secure["replace"])
				require.Equal(t, map[string]any{"remove": true}, secure["remove"])
				if exists {
					require.Equal(t, http.MethodPut, r.Method)
					require.Equal(t, testSettingsPath, r.URL.Path)
					require.Equal(t, "123", obj["metadata"].(map[string]any)["resourceVersion"])
					require.Equal(t, map[string]any{"name": "ref"}, secure["keep"])
				} else {
					require.Equal(t, http.MethodPost, r.Method)
					require.Equal(t, strings.TrimSuffix(testSettingsPath, "/instance"), r.URL.Path)
				}
				w.WriteHeader(http.StatusOK)
			})
			err := (&Handler{API: api, SettingsWriteAPI: api}).updateSettings(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil), "default", "my-app", true,
				map[string]any{"new": true}, map[string]string{"replace": "secret", "remove": ""})
			require.NoError(t, err)
			require.Equal(t, 2, calls)
		})
	}
	t.Run("disable is idempotent", func(t *testing.T) {
		for _, status := range []int{http.StatusOK, http.StatusNotFound, http.StatusForbidden} {
			api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, http.MethodDelete, r.Method)
				require.Equal(t, testSettingsPath, r.URL.Path)
				w.WriteHeader(status)
			})
			err := (&Handler{API: api, SettingsWriteAPI: api}).updateSettings(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil), "default", "my-app", false, nil, nil)
			if status == http.StatusForbidden {
				var apiErr *apiError
				require.ErrorAs(t, err, &apiErr)
				require.Equal(t, status, apiErr.Status)
			} else {
				require.NoError(t, err)
			}
		}
	})
}

func TestHandlerPreservesEscapedPaths(t *testing.T) {
	for _, endpoint := range []string{
		"/api/plugins/my-app/resources/items/a%2Fb?q=x%2Fy",
		"/api/plugin-proxy/my-app/items/a%2Fb?q=x%2Fy",
	} {
		for _, prefix := range []string{"", "/grafana", "/api/gateway"} {
			for _, stripped := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s%s/stripped=%t", prefix, endpoint, stripped), func(t *testing.T) {
					r := httptest.NewRequest(http.MethodPost, prefix+endpoint, strings.NewReader("payload"))
					call, ok := ParsePath(strings.TrimPrefix(r.URL.Path, prefix))
					require.True(t, ok)
					if stripped {
						r.URL.Path = strings.TrimPrefix(r.URL.Path, prefix)
					}
					originalURL, originalURI := r.URL.RequestURI(), r.RequestURI
					api := http.HandlerFunc(func(w http.ResponseWriter, forwarded *http.Request) {
						require.Equal(t, testSettingsPath+"/"+string(call.Subresource)+"/items/a%2Fb?q=x%2Fy", forwarded.RequestURI)
						require.Equal(t, testSettingsPath+"/"+string(call.Subresource)+"/items/a%2Fb", forwarded.URL.EscapedPath())
						w.WriteHeader(http.StatusNoContent)
					})
					w := httptest.NewRecorder()
					(&Handler{API: api}).Serve(w, r, "default", call)
					require.Equal(t, http.StatusNoContent, w.Code)
					require.Equal(t, originalURL, r.URL.RequestURI(), "the original URL is unchanged")
					require.Equal(t, originalURI, r.RequestURI, "the original request URI is unchanged")
				})
			}
		}
	}
}

func TestHandlerRejectsMalformedSettings(t *testing.T) {
	for _, body := range []string{`null`, `{}`, `{"spec":null}`, `{"spec":[]}`, `{"spec":{},"secure":[]}`} {
		t.Run(body, func(t *testing.T) {
			api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, http.MethodGet, r.Method, "invalid settings must never be written back")
				_, _ = w.Write([]byte(body))
			})
			h := &Handler{API: api, SettingsWriteAPI: api}
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			_, err := h.getSettings(r, "default", "my-app")
			require.Error(t, err)
			require.NotPanics(t, func() {
				require.Error(t, h.updateSettings(httptest.NewRecorder(), r, "default", "my-app", true, nil, nil))
			})
		})
	}
}
