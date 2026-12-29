package plugins

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/stretchr/testify/require"
	"k8s.io/apiserver/pkg/authorization/authorizer"
)

const metadataPath = "/apis/plugins.grafana.app/v0alpha1/namespaces/default/metas/my-app"

const appMetadata = `{
  "kind":"Meta",
  "spec":{
    "pluginJson":{
      "id":"my-app","name":"My app","type":"app","autoEnabled":false,
      "info":{"version":"1.2.3"},"dependencies":{"grafanaVersion":"*"},
      "includes":[{"name":"Overview","type":"page","defaultNav":true}],
      "extensions":{"addedComponents":[]},
      "routes":[{"url":"private-upstream"}],"iam":{"permissions":[]}
    },
    "module":{"path":"https://cdn.example/module.js","hash":"hash","loadingStrategy":"fetch"},
    "baseURL":"https://cdn.example/",
    "signature":{"status":"valid","type":"community","org":"example"},
    "translations":{"en-US":"https://cdn.example/en-US.json"}
  }
}`

func serveSettings(t *testing.T, api http.Handler, method, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "/api/plugins/my-app/settings", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer caller-token")
	call, ok := ParsePath(r.URL.Path)
	require.True(t, ok)
	w := httptest.NewRecorder()
	r = r.WithContext(identity.WithRequester(r.Context(), &identity.StaticRequester{OrgID: 1, Namespace: "default"}))
	(&Handler{API: api, SettingsWriteAPI: api, SettingsWriteChecker: func(context.Context, identity.Requester, string) (authorizer.Decision, string, error) {
		return authorizer.DecisionAllow, "", nil
	}}).Serve(w, r, "default", call)
	return w
}

func TestSettingsJoinMetadata(t *testing.T) {
	for _, tc := range []struct {
		name           string
		metadata       string
		settingsStatus int
		enabled        bool
	}{
		{"saved", appMetadata, http.StatusOK, true},
		{"unsaved", appMetadata, http.StatusNotFound, false},
		{"auto enabled", strings.Replace(appMetadata, `"autoEnabled":false`, `"autoEnabled":true`, 1), http.StatusNotFound, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var paths []string
			api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				require.Equal(t, "Bearer caller-token", r.Header.Get("Authorization"))
				require.Equal(t, http.MethodGet, r.Method)
				switch r.URL.Path {
				case metadataPath:
					_, _ = w.Write([]byte(tc.metadata))
				case testSettingsPath:
					w.WriteHeader(tc.settingsStatus)
					_, _ = w.Write([]byte(`{"spec":{"key":"value"},"secure":{"token":{"name":"private-reference"}}}`))
				default:
					t.Fatalf("unexpected path %s", r.URL.Path)
				}
			})
			w := serveSettings(t, api, http.MethodGet, "")
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			got := decode(t, w)
			require.Equal(t, "my-app", got["id"])
			require.Equal(t, "My app", got["name"])
			require.Equal(t, "app", got["type"])
			require.Equal(t, tc.enabled, got["enabled"])
			require.Equal(t, "https://cdn.example/module.js", got["module"])
			require.Equal(t, "hash", got["moduleHash"])
			require.Equal(t, "fetch", got["loadingStrategy"])
			require.Equal(t, "https://cdn.example/", got["baseUrl"])
			require.Equal(t, "valid", got["signature"])
			require.Equal(t, "community", got["signatureType"])
			require.Equal(t, "example", got["signatureOrg"])
			require.Equal(t, "/plugins/my-app/page/overview", got["defaultNavUrl"])
			require.Equal(t, "overview", got["includes"].([]any)[0].(map[string]any)["slug"])
			require.Equal(t, map[string]any{"version": "1.2.3"}, got["info"])
			require.Equal(t, map[string]any{"grafanaVersion": "*"}, got["dependencies"])
			require.Equal(t, map[string]any{"en-US": "https://cdn.example/en-US.json"}, got["translations"])
			if tc.settingsStatus == http.StatusOK {
				require.Equal(t, map[string]any{"key": "value"}, got["jsonData"])
				require.Equal(t, map[string]any{"token": true}, got["secureJsonFields"])
			} else {
				require.Empty(t, got["jsonData"])
				require.Equal(t, map[string]any{}, got["secureJsonFields"])
			}
			require.NotContains(t, w.Body.String(), "private-reference")
			require.NotContains(t, w.Body.String(), "private-upstream")
			require.NotContains(t, got, "iam")
			require.Equal(t, []string{metadataPath, testSettingsPath}, paths)
		})
	}
}

func TestSettingsMetadataErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   int
	}{
		{"missing metadata", http.StatusNotFound, `{"message":"Plugin not found"}`, http.StatusNotFound},
		{"forbidden metadata", http.StatusForbidden, `{"message":"Access denied"}`, http.StatusForbidden},
		{"invalid metadata", http.StatusOK, `{}`, http.StatusInternalServerError},
		{"invalid JSON", http.StatusOK, `invalid`, http.StatusInternalServerError},
		{"null include", http.StatusOK, strings.Replace(appMetadata, `{"name":"Overview","type":"page","defaultNav":true}`, `null`, 1), http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, metadataPath, r.URL.Path, "settings must not be read after metadata is refused")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			w := serveSettings(t, api, http.MethodGet, "")
			require.Equal(t, tc.want, w.Code)
		})
	}
	t.Run("settings forbidden", func(t *testing.T) {
		api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == metadataPath {
				_, _ = w.Write([]byte(appMetadata))
				return
			}
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"App access denied"}`))
		})
		w := serveSettings(t, api, http.MethodGet, "")
		require.Equal(t, http.StatusForbidden, w.Code)
		require.Equal(t, map[string]any{"message": "App access denied"}, decode(t, w))
	})
}

func TestStandaloneSettingsWrites(t *testing.T) {
	t.Run("creates settings with the metadata's plugin ID", func(t *testing.T) {
		var paths []string
		api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.Method+" "+r.URL.Path)
			switch len(paths) {
			case 1:
				_, _ = w.Write([]byte(strings.ReplaceAll(appMetadata, "my-app", "canonical-app")))
			case 2:
				w.WriteHeader(http.StatusNotFound)
			case 3:
				var obj map[string]any
				require.NoError(t, json.NewDecoder(r.Body).Decode(&obj))
				require.Equal(t, "canonical-app/v0alpha1", obj["apiVersion"])
				require.Equal(t, map[string]any{"value": "saved"}, obj["spec"])
				w.WriteHeader(http.StatusCreated)
			default:
				t.Fatal("unexpected API call")
			}
		})
		w := serveSettings(t, api, http.MethodPost, `{"enabled":true,"jsonData":{"value":"saved"}}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.Equal(t, map[string]any{"message": "Plugin settings updated"}, decode(t, w))
		require.Equal(t, []string{
			"GET " + metadataPath,
			"GET /apis/canonical-app/v0alpha1/namespaces/default/app/instance",
			"POST /apis/canonical-app/v0alpha1/namespaces/default/app",
		}, paths)
	})
	for _, tc := range []struct{ name, query, sent string }{
		{name: "warns by default", query: "?other=x", sent: "fieldValidation=Warn"},
		{name: "validates strictly on request", query: "?fieldValidation=Strict&other=x", sent: "fieldValidation=Strict"},
		{name: "skips validation on request", query: "?fieldValidation=Ignore", sent: "fieldValidation=Ignore"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			strict := tc.sent == "fieldValidation=Strict"
			var written bool
			api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == metadataPath:
					_, _ = w.Write([]byte(appMetadata))
				case r.Method == http.MethodGet:
					require.Empty(t, r.URL.RawQuery)
					_, _ = w.Write([]byte(`{"spec":{}}`))
				default:
					written = true
					require.Equal(t, tc.sent, r.URL.RawQuery)
					if strict {
						w.WriteHeader(http.StatusUnprocessableEntity)
						_, _ = w.Write([]byte(`{"message":"spec is invalid"}`))
						return
					}
					w.Header().Add("Warning", `299 - "first"`)
					w.Header().Add("Warning", `299 - "second"`)
					w.WriteHeader(http.StatusOK)
				}
			})
			r := httptest.NewRequest(http.MethodPost, "/api/plugins/my-app/settings"+tc.query, strings.NewReader(`{"enabled":true}`))
			r = r.WithContext(identity.WithRequester(r.Context(), &identity.StaticRequester{OrgID: 1, Namespace: "default"}))
			w := httptest.NewRecorder()
			(&Handler{API: api, SettingsWriteAPI: api, SettingsWriteChecker: func(context.Context, identity.Requester, string) (authorizer.Decision, string, error) {
				return authorizer.DecisionAllow, "", nil
			}}).Serve(w, r, "default", Call{PluginID: "my-app", Subresource: Settings})
			require.True(t, written)
			if strict {
				require.Equal(t, http.StatusUnprocessableEntity, w.Code)
				require.Equal(t, "spec is invalid", decode(t, w)["message"])
				return
			}
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.Equal(t, []string{`299 - "first"`, `299 - "second"`}, w.Header().Values("Warning"))
		})
	}
	t.Run("refuses disabling an auto-enabled app", func(t *testing.T) {
		api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, metadataPath, r.URL.Path)
			require.Equal(t, http.MethodGet, r.Method)
			_, _ = w.Write([]byte(strings.Replace(appMetadata, `"autoEnabled":false`, `"autoEnabled":true`, 1)))
		})
		w := serveSettings(t, api, http.MethodPost, `{"enabled":false}`)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.Equal(t, "Cannot disable auto-enabled plugin", decode(t, w)["message"])
	})
	t.Run("unsupported method", func(t *testing.T) {
		api := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("unexpected API call") })
		w := serveSettings(t, api, http.MethodDelete, "")
		require.Equal(t, http.StatusMethodNotAllowed, w.Code)
		require.Equal(t, "GET, POST", w.Header().Get("Allow"))
	})
}

func TestSettingsDatasourceMetadata(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, metadataPath, r.URL.Path, "datasource IDs must not address an app settings API")
		_, _ = w.Write([]byte(strings.Replace(appMetadata, `"type":"app"`, `"type":"datasource"`, 1)))
	})
	w := serveSettings(t, api, http.MethodGet, "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	got := decode(t, w)
	require.Equal(t, "datasource", got["type"])
	require.Equal(t, "My app", got["name"])
	require.Equal(t, "https://cdn.example/module.js", got["module"])
	require.False(t, got["enabled"].(bool))
	require.False(t, got["autoEnabled"].(bool))
	require.Nil(t, got["jsonData"])
	require.Equal(t, map[string]any{}, got["secureJsonFields"])
	require.Empty(t, got["defaultNavUrl"])
}

func TestSettingsNavigationSubpath(t *testing.T) {
	for _, tc := range []struct{ name, include, want, slug string }{
		{"page", `{"name":"Overview","type":"page","defaultNav":true}`, "/grafana/plugins/my-app/page/overview", "overview"},
		{"explicit page slug", `{"name":"Overview","slug":"home","type":"page","defaultNav":true}`, "/grafana/plugins/my-app/page/home", "home"},
		{"empty page slug", `{"name":"Overview","slug":"","type":"page","defaultNav":true}`, "/grafana/plugins/my-app/page/overview", "overview"},
		{"dashboard", `{"name":"Overview","type":"dashboard","uid":"overview","defaultNav":true}`, "/grafana/d/overview", "overview"},
		{"no default navigation", `{"name":"Overview","type":"page"}`, "/grafana", "overview"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == metadataPath {
					_, _ = w.Write([]byte(strings.Replace(appMetadata, `{"name":"Overview","type":"page","defaultNav":true}`, tc.include, 1)))
				} else {
					w.WriteHeader(http.StatusNotFound)
				}
			})
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodGet, "/grafana/api/plugins/my-app/settings", nil)
			(&Handler{API: api}).Serve(w, r, "default", Call{PluginID: "my-app", Subresource: Settings})
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			got := decode(t, w)
			require.Equal(t, tc.want, got["defaultNavUrl"])
			require.Equal(t, tc.slug, got["includes"].([]any)[0].(map[string]any)["slug"])
		})
	}
}

func TestSettingsMetadataFallback(t *testing.T) {
	for _, tc := range []struct {
		name                                 string
		metadataStatus, settingsStatus, want int
		fallback                             bool
	}{
		{"missing plugin record", http.StatusNotFound, http.StatusNotFound, http.StatusOK, true},
		{"settings access still required", http.StatusNotFound, http.StatusForbidden, http.StatusForbidden, true},
		{"metadata permission denied", http.StatusForbidden, 0, http.StatusForbidden, false},
		{"metadata unavailable", http.StatusServiceUnavailable, 0, http.StatusServiceUnavailable, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			h := &Handler{
				API: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == metadataPath {
						w.WriteHeader(tc.metadataStatus)
						return
					}
					require.Equal(t, testSettingsPath, r.URL.Path)
					w.WriteHeader(tc.settingsStatus)
				}),
				MetadataFallback: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					called = true
					require.Equal(t, metadataPath, r.URL.Path)
					_, _ = w.Write([]byte(appMetadata))
				}),
			}
			w := httptest.NewRecorder()
			h.Serve(w, httptest.NewRequest(http.MethodGet, "/api/plugins/my-app/settings", nil), "default", Call{PluginID: "my-app", Subresource: Settings})
			require.Equal(t, tc.want, w.Code, w.Body.String())
			require.Equal(t, tc.fallback, called)
		})
	}
}
