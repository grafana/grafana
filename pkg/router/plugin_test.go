package router

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/grafana/authlib/authn"
	claims "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-plugin-sdk-go/experimental/pluginschema"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/plugins/manager/pluginfakes"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/actest"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginroute/appsettings"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/kube-openapi/pkg/handler3"
	"k8s.io/kube-openapi/pkg/spec3"
)

func TestPluginLoaderDiscoversManifestAlongsideLegacyApps(t *testing.T) {
	legacy := &plugins.FoundBundle{Primary: plugins.FoundPlugin{
		JSONData: plugins.JSONData{ID: "test-app-with-backend", Type: plugins.TypeApp},
		FS:       plugins.NewFakeFS(),
	}}
	manifest := &plugins.FoundBundle{Primary: plugins.FoundPlugin{
		JSONData: plugins.JSONData{ID: "manifest-app", Type: plugins.TypeApp},
		FS: plugins.NewInMemoryFS(map[string][]byte{
			"app-sdk-manifest.json": []byte(`{
				"apiVersion": "apps.grafana.app/v1alpha2",
				"spec": {"appName": "manifest", "group": "manifest.ext.grafana.app",
					"versions": [{"name": "v1", "served": true, "kinds": [{"kind": "Thing", "plural": "things", "scope": "Namespaced"}]}]}
			}`),
		}),
	}}
	for _, tc := range []struct {
		name    string
		bundles []*plugins.FoundBundle
	}{
		{"legacy first", []*plugins.FoundBundle{legacy, manifest}},
		{"manifest first", []*plugins.FoundBundle{manifest, legacy}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			discoveries := 0
			sources := &pluginfakes.FakeSourceRegistry{ListFunc: func(context.Context) []plugins.PluginSource {
				return []plugins.PluginSource{&pluginfakes.FakePluginSource{DiscoverFunc: func(context.Context) ([]*plugins.FoundBundle, error) {
					discoveries++
					return tc.bundles, nil
				}}}
			}}
			roles := &recordingManifestRoleService{}
			loader, err := ProvideRoutesLoader(setting.NewCfg(), PluginLoaderDependencies{
				PluginSources: sources,
				ACService:     roles,
				PluginDependencies: PluginDependencies{
					PluginClient: struct{ plugins.Client }{},
					ContextProvider: struct {
						appsettings.PluginContextWrapper
					}{},
					Unified:       &resource.MockResourceClient{},
					AccessControl: &actest.FakeAccessControl{ExpectedEvaluate: true},
					Features:      featuremgmt.WithFeatures(featuremgmt.FlagGrafanaUseRouterMiddleware),
				},
			}, nil, nil)
			require.NoError(t, err)
			require.Equal(t, 1, roles.calls, "roles must be declared before startup registers fixed roles")
			require.Equal(t, 1, discoveries, "construction needs only one role discovery pass")
			registered := byName(t, roles.roles)
			require.Len(t, registered, 2)
			require.Contains(t, registered, "fixed:manifest.ext.grafana.app:reader")
			require.Contains(t, registered, "fixed:manifest.ext.grafana.app:writer")
			_, err = loader.Load(t.Context())
			require.NoError(t, err)
			router := NewGrafanaRouter(loader, nil)
			require.NoError(t, router.reconcile(t.Context()))
			for _, entry := range router.served {
				t.Cleanup(entry.handler.(interface{ Destroy() }).Destroy)
			}
			require.Len(t, router.served, 1)
			require.Equal(t, 1, roles.calls, "reconciliation must not redeclare roles")
			require.Equal(t, 3, discoveries, "each Load must discover backends afresh")

			req := httptest.NewRequest(http.MethodGet, "/openapi/v3", nil)
			req = req.WithContext(identity.WithRequester(req.Context(), &identity.StaticRequester{
				Type: claims.TypeUser, OrgID: 1, Namespace: "default",
			}))
			res := httptest.NewRecorder()
			router.HandleFunc(res, req)
			require.Equal(t, http.StatusOK, res.Code, res.Body.String())
			var discovery handler3.OpenAPIV3Discovery
			require.NoError(t, json.Unmarshal(res.Body.Bytes(), &discovery))
			for _, gv := range []string{"manifest.ext.grafana.app/v1"} {
				require.Contains(t, discovery.Paths, "apis/"+gv)
				path := discovery.Paths["apis/"+gv].ServerRelativeURL
				document := httptest.NewRecorder()
				router.HandleFunc(document, httptest.NewRequest(http.MethodGet, path, nil).WithContext(req.Context()))
				require.Equal(t, http.StatusOK, document.Code, document.Body.String())
				require.Contains(t, document.Body.String(), gv)
			}
		})
	}
}

func TestPluginBackendKey(t *testing.T) {
	plugin := definition.PluginDefinition{
		JSONData: plugins.JSONData{ID: "test-app", Info: plugins.Info{Version: "1.0.0"}},
		Manifests: []*app.ManifestData{{
			AppName: "test", Group: "test.ext.grafana.app",
			Versions: []app.ManifestVersion{{Name: "v1alpha1", Served: true}},
		}},
	}
	key := func(plugin definition.PluginDefinition) string {
		t.Helper()
		backend, err := testPluginBackend(t, plugin, nil, PluginDependencies{})
		require.NoError(t, err)
		return backend.Key()
	}
	original := key(plugin)
	require.Equal(t, original, key(plugin), "unchanged definitions must not reload")

	t.Run("plugin routes", func(t *testing.T) {
		changed := plugin
		changed.JSONData.Routes = []*plugins.Route{{Path: "api", URL: "https://example.com"}}
		require.NotEqual(t, original, key(changed))
	})
	t.Run("settings schema", func(t *testing.T) {
		changed := plugin
		changed.Schemas = map[string]*pluginschema.PluginSchema{"v0alpha1": {
			SettingsSchema: &pluginschema.Settings{SecureValues: []pluginschema.SecureValueInfo{{Key: "token"}}},
		}}
		require.NotEqual(t, original, key(changed))
	})
	t.Run("plugin ID and version boundaries", func(t *testing.T) {
		changed := plugin
		changed.JSONData.ID += "1"
		changed.JSONData.Info.Version = ".0.0"
		require.NotEqual(t, original, key(changed))
	})
}

func TestPluginBackendLoad(t *testing.T) {
	plugin := definition.PluginDefinition{
		JSONData: plugins.JSONData{ID: "test-app"},
		Manifests: []*app.ManifestData{{
			AppName: "test", Group: "test.ext.grafana.app", PreferredVersion: "v1alpha1",
			Versions: []app.ManifestVersion{
				{Name: "v1alpha1", Served: true, Kinds: []app.ManifestVersionKind{{Kind: "Thing", Plural: "things", Resource: "things", Scope: "Namespaced"}}},
				{Name: "v2alpha1", Served: false},
			},
		}},
	}
	t.Run("loads an API handler using the plugin's clients", func(t *testing.T) {
		calls := 0
		backend, err := testPluginBackend(t, plugin, func(ctx context.Context, id string) (plugins.Client, clientv3.Client, error) {
			calls++
			require.Equal(t, plugin.JSONData.ID, id)
			return nil, nil, nil
		}, PluginDependencies{
			Unified:       &resource.MockResourceClient{},
			AccessControl: &actest.FakeAccessControl{ExpectedEvaluate: true},
		})
		require.NoError(t, err)
		require.Zero(t, calls)
		handler, err := backend.Load(t.Context())
		require.NoError(t, err)
		require.Equal(t, 1, calls)
		spans := setupRouterTracing(t)
		t.Cleanup(handler.(interface{ Destroy() }).Destroy)
		req := httptest.NewRequest(http.MethodGet, "/apis/"+plugin.Manifests[0].Group, nil)
		req = req.WithContext(identity.WithRequester(req.Context(), &identity.StaticRequester{
			Type: claims.TypeUser, OrgID: 1, Namespace: "default",
		}))
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var found bool
		for _, span := range spans.Ended() {
			if span.Name() == "router.plugin" {
				found = true
				require.Contains(t, span.Attributes(), attribute.String("grafana.plugin.id", plugin.JSONData.ID))
				require.Contains(t, span.Attributes(), attribute.String("grafana.router.group", plugin.Manifests[0].Group))
				require.Contains(t, span.Attributes(), attribute.Int("http.response.status_code", http.StatusOK))
			}
		}
		require.True(t, found, "loaded plugin routes must emit a plugin span")
		var group metav1.APIGroup
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &group))
		require.Equal(t, backend.Group().Versions, group.Versions)
		require.Equal(t, backend.Group().PreferredVersion, group.PreferredVersion)
	})
	t.Run("authenticates a core app, which has no plugin ID, by its API group", func(t *testing.T) {
		core := definition.PluginDefinition{Manifests: []*app.ManifestData{{
			AppName: "playlist", Group: "playlist.grafana.app",
			Versions: []app.ManifestVersion{{Name: "v1", Served: true}},
		}}}
		group, err := core.APIGroup("playlist.grafana.app")
		require.NoError(t, err)
		backend, err := buildPluginBackend("", group, func(context.Context, string) (plugins.Client, clientv3.Client, error) {
			return nil, struct{ clientv3.Client }{}, nil
		}, PluginDependencies{
			Unified:        &resource.MockResourceClient{},
			AccessControl:  &actest.FakeAccessControl{ExpectedEvaluate: true},
			TokenExchanger: authn.NewStaticTokenExchanger("token"),
		}, nil, true)
		require.NoError(t, err)
		handler, err := backend.Load(t.Context())
		require.NoError(t, err)
		t.Cleanup(handler.(interface{ Destroy() }).Destroy)
	})
	t.Run("propagates client errors", func(t *testing.T) {
		failure := errors.New("plugin unavailable")
		backend, err := testPluginBackend(t, plugin, func(context.Context, string) (plugins.Client, clientv3.Client, error) {
			return nil, nil, failure
		}, PluginDependencies{})
		require.NoError(t, err)
		handler, err := backend.Load(t.Context())
		require.ErrorIs(t, err, failure)
		require.Nil(t, handler)
	})
}

func TestPluginBackendHybridSearchConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name       string
		ini        string
		wantSearch bool
		wantHybrid bool
	}{
		{name: "defaults enable opted-in hybrid", wantSearch: true, wantHybrid: true},
		{name: "hybrid can be disabled independently", ini: "enable_hybrid_api = false", wantSearch: true},
		{name: "removed search setting is ignored", ini: "enable_search_api = false", wantSearch: true, wantHybrid: true},
		{name: "removed trash setting is ignored", ini: "enable_trash_api = false", wantSearch: true, wantHybrid: true},
		{name: "both removed settings are ignored", ini: "enable_search_api = false\nenable_trash_api = false", wantSearch: true, wantHybrid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := setting.NewCfgFromBytes([]byte("[grafana-apiserver]\n" + tc.ini))
			require.NoError(t, err)
			hybrid := true
			plugin := definition.PluginDefinition{
				JSONData: plugins.JSONData{ID: "test-app"},
				Manifests: []*app.ManifestData{{
					AppName: "test", Group: "test.ext.grafana.app", PreferredVersion: "v1alpha1",
					Versions: []app.ManifestVersion{{
						Name: "v1alpha1", Served: true,
						Kinds: []app.ManifestVersionKind{{
							Kind: "Thing", Plural: "things", Resource: "things", Scope: "Namespaced",
							Search: &app.ManifestVersionKindSearch{Hybrid: &hybrid},
						}},
					}},
				}},
			}
			backend, err := testPluginBackend(t, plugin, func(context.Context, string) (plugins.Client, clientv3.Client, error) {
				return nil, nil, nil
			}, PluginDependencies{
				Cfg: cfg, Unified: &resource.MockResourceClient{},
				AccessControl: &actest.FakeAccessControl{ExpectedEvaluate: true},
			})
			require.NoError(t, err)
			handler, err := backend.Load(t.Context())
			require.NoError(t, err)
			t.Cleanup(handler.(interface{ Destroy() }).Destroy)
			req := httptest.NewRequest(http.MethodGet, "/openapi/v3/apis/test.ext.grafana.app/v1alpha1", nil)
			req = req.WithContext(identity.WithRequester(req.Context(), &identity.StaticRequester{
				Type: claims.TypeUser, OrgID: 1, Namespace: "default",
			}))
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			require.Equal(t, http.StatusOK, res.Code, res.Body.String())
			var oas spec3.OpenAPI
			require.NoError(t, json.Unmarshal(res.Body.Bytes(), &oas))
			root := "/apis/test.ext.grafana.app/v1alpha1/namespaces/{namespace}/things"
			_, search := oas.Paths.Paths[root+"/search"]
			_, hybridRoute := oas.Paths.Paths[root+"/search/hybrid"]
			require.Equal(t, tc.wantSearch, search)
			require.Equal(t, tc.wantHybrid, hybridRoute)
		})
	}
}

func TestPluginOpenAPIAuthorizationAfterSuccessfulRequest(t *testing.T) {
	access := &actest.FakeAccessControl{ExpectedEvaluate: true}
	backend, err := testPluginBackend(t, definition.PluginDefinition{
		JSONData:  plugins.JSONData{ID: "test-app", Type: plugins.TypeApp},
		Manifests: []*app.ManifestData{{AppName: "test", Group: "test.ext.grafana.app", Versions: []app.ManifestVersion{{Name: "v1", Served: true}}}},
	}, func(context.Context, string) (plugins.Client, clientv3.Client, error) {
		return nil, nil, nil
	}, PluginDependencies{Unified: &resource.MockResourceClient{}, AccessControl: access})
	require.NoError(t, err)
	handler, err := backend.Load(t.Context())
	require.NoError(t, err)
	t.Cleanup(handler.(interface{ Destroy() }).Destroy)
	router := buildRouterWithBackend(backend.Group().Name, backend.Key(), handler)
	req := httptest.NewRequest(http.MethodGet, "/openapi/v3/apis/test.ext.grafana.app/v1", nil)
	req = req.WithContext(identity.WithRequester(req.Context(), &identity.StaticRequester{
		Type: claims.TypeUser, OrgID: 1, Namespace: "default",
	}))
	res := httptest.NewRecorder()
	router.HandleFunc(res, req)
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	require.Contains(t, res.Header().Get("Cache-Control"), "private")

	access.ExpectedEvaluate = false
	for _, etag := range []string{"", res.Header().Get("ETag")} {
		req.Header.Set("If-None-Match", etag)
		denied := httptest.NewRecorder()
		router.HandleFunc(denied, req)
		require.Equal(t, http.StatusForbidden, denied.Code, denied.Body.String())
	}
}

func TestPluginLoaderSkipsInvalidManifest(t *testing.T) {
	valid := &plugins.FoundBundle{Primary: plugins.FoundPlugin{
		JSONData: plugins.JSONData{ID: "valid-app", Type: plugins.TypeApp},
		FS:       plugins.NewFakeFS(),
	}}
	// Claims a core group, which a local plugin may never serve.
	invalid := &plugins.FoundBundle{Primary: plugins.FoundPlugin{
		JSONData: plugins.JSONData{ID: "invalid-app", Type: plugins.TypeApp},
		FS: plugins.NewInMemoryFS(map[string][]byte{
			"app-sdk-manifest.json": []byte(`{
				"apiVersion": "apps.grafana.app/v1alpha2",
				"spec": {"appName": "invalid", "group": "dashboard.grafana.app",
					"versions": [{"name": "v1", "served": true, "kinds": [{"kind": "Thing", "plural": "things", "scope": "Namespaced"}]}]}
			}`),
		}),
	}}
	sources := &pluginfakes.FakeSourceRegistry{ListFunc: func(context.Context) []plugins.PluginSource {
		return []plugins.PluginSource{&pluginfakes.FakePluginSource{DiscoverFunc: func(context.Context) ([]*plugins.FoundBundle, error) {
			return []*plugins.FoundBundle{invalid, valid}, nil
		}}}
	}}
	loader, err := ProvideRoutesLoader(setting.NewCfg(), PluginLoaderDependencies{
		PluginSources: sources,
		PluginDependencies: PluginDependencies{
			PluginClient: struct{ plugins.Client }{},
			ContextProvider: struct {
				appsettings.PluginContextWrapper
			}{},
		},
	}, nil, nil)
	require.NoError(t, err)
	backends, err := loader.Load(t.Context())
	require.NoError(t, err)
	require.Empty(t, backends, "legacy settings and invalid manifests are not routed")
}

type recordingManifestRoleService struct {
	accesscontrol.Service
	roles []accesscontrol.RoleRegistration
	calls int
	err   error
}

func (s *recordingManifestRoleService) DeclareFixedRoles(roles ...accesscontrol.RoleRegistration) error {
	s.calls++
	s.roles = append(s.roles, roles...)
	return s.err
}

func TestInitPluginRolesDeclarationFailure(t *testing.T) {
	failure := errors.New("role registration failed")
	for _, missingService := range []bool{false, true} {
		t.Run(fmt.Sprintf("missingService=%t", missingService), func(t *testing.T) {
			source := &pluginfakes.FakeSourceRegistry{ListFunc: func(context.Context) []plugins.PluginSource {
				return []plugins.PluginSource{&pluginfakes.FakePluginSource{DiscoverFunc: func(context.Context) ([]*plugins.FoundBundle, error) {
					return []*plugins.FoundBundle{{Primary: plugins.FoundPlugin{
						JSONData: plugins.JSONData{ID: "manifest-app", Type: plugins.TypeApp},
						FS: plugins.NewInMemoryFS(map[string][]byte{
							"app-sdk-manifest.json": []byte(`{"apiVersion":"apps.grafana.app/v1alpha2","spec":{"appName":"manifest","group":"manifest.ext.grafana.app","versions":[{"name":"v1","served":true,"kinds":[{"kind":"Thing","plural":"things","scope":"Namespaced"}]}]}}`),
						}),
					}}}, nil
				}}}
			}}
			var service accesscontrol.Service = &recordingManifestRoleService{err: failure}
			if missingService {
				service = nil
			}
			err := initLocalPlugins(t.Context(), PluginLoaderDependencies{PluginSources: source, ACService: service})
			require.ErrorContains(t, err, "error declaring roles for manifest-app")
			if !missingService {
				require.ErrorIs(t, err, failure)
			}
		})
	}
}

func TestPluginBackendCoreGroups(t *testing.T) {
	plugin := func(group string) definition.PluginDefinition {
		return definition.PluginDefinition{
			JSONData:  plugins.JSONData{ID: "core-app"},
			Manifests: []*app.ManifestData{{AppName: "core", Group: group, Versions: []app.ManifestVersion{{Name: "v1", Served: true}}}},
		}
	}
	newBackend := func(group string) (*PluginBackend, error) {
		return testPluginBackend(t, plugin(group), nil, PluginDependencies{})
	}

	for _, group := range []string{"playlist.grafana.app", "dashboard.grafana.app"} {
		_, err := newBackend(group)
		require.ErrorContains(t, err, "must end in .ext.grafana.app", "a plugin never serves a core group")
	}

	core := plugin("dashboard.grafana.app")
	group, err := core.APIGroup("dashboard.grafana.app")
	require.NoError(t, err)
	backend, err := buildPluginBackend("core-app", group, nil, PluginDependencies{}, nil, true)
	require.NoError(t, err)
	require.Equal(t, "dashboard.grafana.app", backend.Group().Name, "a trusted source may serve a core group")
	_, err = newBackend(".ext.grafana.app")
	require.Error(t, err)
}

func TestPluginBackendManifestGroupValidation(t *testing.T) {
	for _, group := range []string{"example.ext.grafana.app", "", "example.ext.grafana.com", "folder.grafana.app", "example-app"} {
		t.Run(group, func(t *testing.T) {
			backend, err := testPluginBackend(t, definition.PluginDefinition{
				JSONData:  plugins.JSONData{ID: "example-app"},
				Manifests: []*app.ManifestData{{AppName: "example", Group: group, Versions: []app.ManifestVersion{{Name: "v1", Served: true}}}},
			}, nil, PluginDependencies{})
			if group == "example.ext.grafana.app" {
				require.NoError(t, err)
				require.Equal(t, group, backend.Group().Name)
			} else {
				require.Error(t, err)
				require.Nil(t, backend)
			}
		})
	}
}

func TestPluginLoaderStartupDiscoveryRequiresMiddleware(t *testing.T) {
	for _, tc := range []struct {
		name            string
		targets         []string
		features        []any
		initializeRoles bool
	}{
		{name: "disabled"},
		{name: "unrelated target", targets: []string{"all"}},
		{name: "middleware", features: []any{featuremgmt.FlagGrafanaUseRouterMiddleware}, initializeRoles: true},
		{name: "router target without middleware", targets: []string{"router"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failure := errors.New("plugin discovery failed")
			calls := 0
			source := &pluginfakes.FakeSourceRegistry{ListFunc: func(context.Context) []plugins.PluginSource {
				calls++
				return []plugins.PluginSource{&pluginfakes.FakePluginSource{DiscoverFunc: func(context.Context) ([]*plugins.FoundBundle, error) {
					return nil, failure
				}}}
			}}
			cfg := setting.NewCfg()
			cfg.Target = tc.targets
			loader, err := ProvideRoutesLoader(cfg, PluginLoaderDependencies{
				PluginSources:      source,
				PluginDependencies: PluginDependencies{Features: featuremgmt.WithFeatures(tc.features...)},
			}, nil, nil)
			if tc.initializeRoles {
				require.ErrorIs(t, err, failure)
				require.Nil(t, loader)
				require.Equal(t, 1, calls)
			} else {
				require.NoError(t, err)
				require.Zero(t, calls, "without middleware, construction must not touch plugin sources")
				_, err = loader.Load(t.Context())
				require.ErrorIs(t, err, failure, "discovery remains deferred until Load")
				require.Equal(t, 1, calls)
			}
		})
	}
}

func TestInitPluginRolesSkipsRoutableCoreGroups(t *testing.T) {
	source := &pluginfakes.FakeSourceRegistry{ListFunc: func(context.Context) []plugins.PluginSource {
		return []plugins.PluginSource{&pluginfakes.FakePluginSource{DiscoverFunc: func(context.Context) ([]*plugins.FoundBundle, error) {
			return []*plugins.FoundBundle{{Primary: plugins.FoundPlugin{
				JSONData: plugins.JSONData{ID: "playlist-app", Type: plugins.TypeApp},
				FS: plugins.NewInMemoryFS(map[string][]byte{
					"app-sdk-manifest.json": []byte(`{"apiVersion":"apps.grafana.app/v1alpha2","spec":{"appName":"playlist","group":"playlist.grafana.app","versions":[{"name":"v1","served":true,"kinds":[{"kind":"Playlist","plural":"playlists","scope":"Namespaced"}]}]}}`),
				}),
			}}}, nil
		}}}
	}}
	service := &recordingManifestRoleService{}
	require.NoError(t, initLocalPlugins(t.Context(), PluginLoaderDependencies{PluginSources: source, ACService: service}))
	require.Zero(t, service.calls, "a core group keeps the roles its own app declares")
}

func TestInitPluginRolesDoesNotLoadSchemas(t *testing.T) {
	ctx := t.Context()
	roles := &recordingManifestRoleService{}
	source := &pluginfakes.FakeSourceRegistry{ListFunc: func(got context.Context) []plugins.PluginSource {
		require.Same(t, ctx, got)
		return []plugins.PluginSource{&pluginfakes.FakePluginSource{DiscoverFunc: func(context.Context) ([]*plugins.FoundBundle, error) {
			return []*plugins.FoundBundle{{Primary: plugins.FoundPlugin{
				JSONData: plugins.JSONData{ID: "manifest-app", Type: plugins.TypeApp},
				FS: plugins.NewInMemoryFS(map[string][]byte{
					"schema/v0alpha1.json":  []byte(`{"targetApiVersion":`),
					"app-sdk-manifest.json": []byte(`{"apiVersion":"apps.grafana.app/v1alpha2","spec":{"appName":"manifest","group":"manifest.ext.grafana.app","versions":[{"name":"v1","served":true,"kinds":[{"kind":"Thing","plural":"things","scope":"Namespaced"}]}]}}`),
				}),
			}}}, nil
		}}}
	}}
	deps := PluginLoaderDependencies{PluginSources: source, ACService: roles}
	err := initLocalPlugins(ctx, deps)
	require.NoError(t, err, "schema failures must not prevent role declaration")
	require.Equal(t, 1, roles.calls)
	require.Len(t, roles.roles, 2)
	loader := &PluginLoader{deps: deps, settings: true}
	_, err = loader.Load(ctx)
	require.ErrorContains(t, err, "error loading schema manifest-app")
	require.Equal(t, 1, roles.calls, "Load must not redeclare roles")
}

func TestPluginLoaderDoesNotLoadSchemasWithoutSettings(t *testing.T) {
	source := &pluginfakes.FakeSourceRegistry{ListFunc: func(context.Context) []plugins.PluginSource {
		return []plugins.PluginSource{&pluginfakes.FakePluginSource{DiscoverFunc: func(context.Context) ([]*plugins.FoundBundle, error) {
			return []*plugins.FoundBundle{{Primary: plugins.FoundPlugin{
				JSONData: plugins.JSONData{ID: "manifest-app", Type: plugins.TypeApp},
				FS: plugins.NewInMemoryFS(map[string][]byte{
					"schema/v0alpha1.json":  []byte(`{"targetApiVersion":`),
					"app-sdk-manifest.json": []byte(`{"apiVersion":"apps.grafana.app/v1alpha2","spec":{"appName":"manifest","group":"manifest.ext.grafana.app","versions":[{"name":"v1","served":true,"kinds":[{"kind":"Thing","plural":"things","scope":"Namespaced"}]}]}}`),
				}),
			}}}, nil
		}}}
	}}
	deps := PluginLoaderDependencies{PluginSources: source}

	backends, err := (PluginLoader{deps: deps}).Load(t.Context())
	require.NoError(t, err, "without settings, the schema is not read")
	require.Len(t, backends, 1)
	require.Equal(t, "manifest.ext.grafana.app", backends[0].Group().Name)
}

func TestInitLocalPluginsResolvesSettingsStorageWildcard(t *testing.T) {
	source := &pluginfakes.FakeSourceRegistry{ListFunc: func(context.Context) []plugins.PluginSource {
		return []plugins.PluginSource{&pluginfakes.FakePluginSource{DiscoverFunc: func(context.Context) ([]*plugins.FoundBundle, error) {
			return []*plugins.FoundBundle{
				{Primary: plugins.FoundPlugin{JSONData: plugins.JSONData{ID: "wildcard-app", Type: plugins.TypeApp}, FS: plugins.NewInMemoryFS(nil)}},
				{Primary: plugins.FoundPlugin{JSONData: plugins.JSONData{ID: "explicit-app", Type: plugins.TypeApp}, FS: plugins.NewInMemoryFS(nil)}},
			}, nil
		}}}
	}}
	cfg := setting.NewCfg()
	cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
		"app.*-app":        {DualWriterMode: 1},
		"app.explicit-app": {DualWriterMode: 3},
	}
	err := initLocalPlugins(t.Context(), PluginLoaderDependencies{PluginSources: source, PluginDependencies: PluginDependencies{Cfg: cfg}})
	require.NoError(t, err)
	require.EqualValues(t, 1, cfg.UnifiedStorage["app.wildcard-app"].DualWriterMode, "the shared dual-write service must see the wildcard default")
	require.EqualValues(t, 3, cfg.UnifiedStorage["app.explicit-app"].DualWriterMode, "explicit config wins over the wildcard")
}

// testPluginBackend builds the backend of the plugin's first API group.
func testPluginBackend(t *testing.T, plugin definition.PluginDefinition, client PluginClientProvider, deps PluginDependencies) (*PluginBackend, error) {
	t.Helper()
	var name string
	if names := plugin.APIGroupNames(); len(names) > 0 {
		name = names[0]
	}
	return newPluginBackend(plugin, name, client, deps)
}

func TestPluginLoaderPreparesMultipleManifests(t *testing.T) {
	first := &app.ManifestData{AppName: "example", Group: "first.ext.grafana.app",
		Versions: []app.ManifestVersion{{Name: "v1", Served: true}}}
	second := &app.ManifestData{AppName: "example", Group: "second.ext.grafana.app",
		Versions: []app.ManifestVersion{{Name: "v2", Served: true}}}
	defs := []definition.PluginDefinition{{
		JSONData:  plugins.JSONData{ID: "example-app"},
		Manifests: []*app.ManifestData{first, nil, {Group: "dashboard.grafana.app"}, second},
	}, {JSONData: plugins.JSONData{ID: "legacy-app"}}}
	loader := PluginLoader{}
	backends, err := loader.prepareBackends(t.Context(), defs)
	require.NoError(t, err)
	require.Len(t, backends, 2)
	require.Equal(t, first.Group, backends[0].Group().Name)
	require.Equal(t, second.Group, backends[1].Group().Name)
	require.NotEqual(t, backends[0].Key(), backends[1].Key())
	for _, backend := range backends {
		require.Equal(t, "example-app", backend.(*PluginBackend).pluginID)
	}

	again, err := loader.prepareBackends(t.Context(), defs)
	require.NoError(t, err)
	for i := range backends {
		require.Equal(t, backends[i].Key(), again[i].Key())
	}

	// Definition changes invalidate every group, even when the group names stay put.
	defs[0].JSONData.Info.Version = "2"
	updated, err := loader.prepareBackends(t.Context(), defs)
	require.NoError(t, err)
	for i := range backends {
		require.NotEqual(t, backends[i].Key(), updated[i].Key())
		require.Equal(t, "2", updated[i].(*PluginBackend).info.Version)
	}
	second.Versions = append(second.Versions, app.ManifestVersion{Name: "v3", Served: true})
	changed, err := loader.prepareBackends(t.Context(), defs)
	require.NoError(t, err)
	require.Equal(t, updated[0].Key(), changed[0].Key())
	require.NotEqual(t, updated[1].Key(), changed[1].Key())
}

// The settings manifest is served only by the settings backend, so changing it
// must not rebuild the plugin's other groups and end their watches.
func TestPluginManifestKeyDataLeavesOutSettings(t *testing.T) {
	manifest := &app.ManifestData{AppName: "example", Group: "example.ext.grafana.app",
		Versions: []app.ManifestVersion{{Name: "v1", Served: true}}}
	plugin := definition.PluginDefinition{
		JSONData:  plugins.JSONData{ID: "example-app", Type: plugins.TypeApp},
		Manifests: []*app.ManifestData{manifest},
		Settings:  &app.ManifestData{Group: "example-app", Versions: []app.ManifestVersion{{Name: "v0alpha1", Served: true}}},
	}
	group, err := plugin.APIGroup(manifest.Group)
	require.NoError(t, err)
	before, err := pluginManifestKeyData(plugin, &group, "")
	require.NoError(t, err)
	settingsBefore, err := pluginManifestKeyData(plugin, nil, "")
	require.NoError(t, err)

	plugin.Settings = &app.ManifestData{Group: "example-app", Versions: []app.ManifestVersion{{Name: "v0alpha1", Served: true,
		OpenAPI: app.ManifestVersionOpenAPI{Paths: map[string]spec3.PathProps{definition.SettingsResourcesRoot + "/things": {}}}}}}
	after, err := pluginManifestKeyData(plugin, &group, "")
	require.NoError(t, err)
	settingsAfter, err := pluginManifestKeyData(plugin, nil, "")
	require.NoError(t, err)

	require.Equal(t, before, after, "the manifest's group is unchanged")
	require.NotEqual(t, settingsBefore, settingsAfter, "the settings API is rebuilt")
}

func TestPluginLoaderIsolatesFingerprintFailure(t *testing.T) {
	good := &app.ManifestData{AppName: "example", Group: "good.ext.grafana.app",
		Versions: []app.ManifestVersion{{Name: "v1", Served: true}}}
	goodGroup, err := definition.GroupFromAppManifest(good)
	require.NoError(t, err)
	// A plugin manifest is not converted, so only fingerprinting reaches the
	// value that cannot be encoded.
	bad := goodGroup
	bad.Group = "bad.ext.grafana.app"
	bad.Versions = append([]manifest.VersionDefinition(nil), goodGroup.Versions...)
	path := spec3.PathProps{Post: &spec3.Operation{}}
	path.Post.AddExtension("x-unencodable", func() {})
	bad.Versions[0].OpenAPI.Paths = map[string]spec3.PathProps{"/namespaces/{namespace}/bad": path}
	defs := []definition.PluginDefinition{
		{JSONData: plugins.JSONData{ID: "example-app"},
			Plugin: &manifest.PluginManifest{ID: "example-app", APIs: []manifest.GroupDefinition{bad, goodGroup}}},
		{JSONData: plugins.JSONData{ID: "other-app"}, Manifests: []*app.ManifestData{good}},
	}
	group, err := defs[0].APIGroup(bad.Group)
	require.NoError(t, err)
	_, err = pluginManifestKeyData(defs[0], &group, "")
	require.Error(t, err)
	backends, err := (PluginLoader{}).prepareBackends(t.Context(), defs)
	require.NoError(t, err)
	require.Len(t, backends, 2)
	require.Equal(t, "example-app", backends[0].(*PluginBackend).pluginID)
	require.Equal(t, "other-app", backends[1].(*PluginBackend).pluginID)
}

func TestPluginLoaderServesSettingsUnderPluginID(t *testing.T) {
	manifest := &app.ManifestData{AppName: "example", Group: "example.ext.grafana.app",
		Versions: []app.ManifestVersion{{Name: "v1", Served: true}}}
	defs := []definition.PluginDefinition{
		{JSONData: plugins.JSONData{ID: "example-app"}, Manifests: []*app.ManifestData{manifest}},
		{JSONData: plugins.JSONData{ID: "legacy-app"}},
		{JSONData: plugins.JSONData{ID: "Invalid-App"}},
	}
	groups := func(backends []Backend) []string {
		out := make([]string, 0, len(backends))
		for _, backend := range backends {
			out = append(out, backend.Group().Name)
		}
		return out
	}

	backends, err := (PluginLoader{}).prepareBackends(t.Context(), defs)
	require.NoError(t, err)
	require.Equal(t, []string{"example.ext.grafana.app"}, groups(backends), "a loader without settings serves only manifests")
	manifestKey := backends[0].Key()

	backends, err = (PluginLoader{settings: true}).prepareBackends(t.Context(), defs)
	require.NoError(t, err)
	require.Equal(t, []string{"example-app", "example.ext.grafana.app", "legacy-app"}, groups(backends),
		"every valid app plugin serves its settings, with or without a manifest")
	require.Equal(t, manifestKey, backends[1].Key(), "serving settings must not reload the manifest group")
	settings := backends[0].(*PluginBackend)
	require.Equal(t, "example-app", settings.pluginID)
	_, ok := backendManifest(settings)
	require.False(t, ok, "a plugin without a settings group publishes no app manifest")
	require.Equal(t, "example-app/v0alpha1", settings.Group().PreferredVersion.GroupVersion)

	// Settings do not depend on the manifest, so a manifest change keeps the settings group serving.
	manifest.Versions = append(manifest.Versions, app.ManifestVersion{Name: "v2", Served: true})
	changed, err := (PluginLoader{settings: true}).prepareBackends(t.Context(), defs)
	require.NoError(t, err)
	require.Equal(t, settings.Key(), changed[0].Key())
	require.NotEqual(t, manifestKey, changed[1].Key())
}

func TestPluginSettingsBackendLoad(t *testing.T) {
	plugin := definition.PluginDefinition{JSONData: plugins.JSONData{ID: "example-app", Type: plugins.TypeApp}}
	deps := PluginDependencies{
		ContextProvider: struct {
			appsettings.PluginContextWrapper
		}{},
		Unified:       &resource.MockResourceClient{},
		AccessControl: &actest.FakeAccessControl{ExpectedEvaluate: true},
		AccessClient:  claims.FixedAccessClient(true),
		Settings:      SettingsDependencies{AccessChecker: localSettingsAccessChecker(claims.FixedAccessClient(true), &actest.FakeAccessControl{ExpectedEvaluate: true})},
	}
	client := func(context.Context, string) (plugins.Client, clientv3.Client, error) {
		return struct{ plugins.Client }{}, nil, nil
	}

	t.Run("serves the app resource and its subresources", func(t *testing.T) {
		backend, err := newPluginSettingsBackend(plugin, client, deps)
		require.NoError(t, err)
		handler, err := backend.Load(t.Context())
		require.NoError(t, err)
		t.Cleanup(handler.(interface{ Destroy() }).Destroy)

		req := httptest.NewRequest(http.MethodGet, "/apis/example-app/v0alpha1", nil)
		req = req.WithContext(identity.WithRequester(req.Context(), &identity.StaticRequester{
			Type: claims.TypeUser, OrgID: 1, Namespace: "default",
		}))
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var resources metav1.APIResourceList
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &resources))
		names := make([]string, 0, len(resources.APIResources))
		for _, r := range resources.APIResources {
			names = append(names, r.Name)
		}
		require.Equal(t, []string{"app"}, names, "the subresources are plain handlers, not API resources")

		// Only the subresource handler answers this way, so it runs behind the
		// chain's request info.
		req = httptest.NewRequest(http.MethodGet, "/apis/example-app/v0alpha1/namespaces/default/app/other/health", nil).
			WithContext(req.Context())
		res = httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		require.Equal(t, http.StatusBadRequest, res.Code, res.Body.String())
		require.Contains(t, res.Body.String(), "name can only be: instance")

		for _, sub := range []string{"health", "resources/api", "proxy"} {
			req = httptest.NewRequest(http.MethodGet, "/apis/example-app/v1/namespaces/default/app/instance/"+sub, nil).
				WithContext(req.Context())
			res = httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			require.Equal(t, http.StatusNotFound, res.Code, "%s under an unserved version: %s", sub, res.Body.String())
		}
	})

	t.Run("requires a plugin client", func(t *testing.T) {
		backend, err := newPluginSettingsBackend(plugin, func(context.Context, string) (plugins.Client, clientv3.Client, error) {
			return nil, nil, nil
		}, deps)
		require.NoError(t, err)
		_, err = backend.Load(t.Context())
		require.ErrorContains(t, err, "settings require a plugin client")
	})

	t.Run("rejects plugin IDs that are not DNS labels", func(t *testing.T) {
		for _, id := range []string{"Invalid-App", "example", "example.ext-app", "under_score-app"} {
			_, err := newPluginSettingsBackend(definition.PluginDefinition{JSONData: plugins.JSONData{ID: id}}, client, deps)
			require.Error(t, err, id)
		}
	})
}

// The standalone router has no SQL settings store or dual writer, so its
// local plugin loader never serves settings, whatever the feature flag says.
func TestProvideRoutesLoaderServesSettingsOnlyInGrafana(t *testing.T) {
	sources := &pluginfakes.FakeSourceRegistry{ListFunc: func(context.Context) []plugins.PluginSource { return nil }}
	for _, tc := range []struct {
		name     string
		target   []string
		settings bool
	}{
		{"grafana", nil, true},
		{"standalone router", []string{"router"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			featuremgmt.WithEnabledFlags(t, featuremgmt.FlagApppluginsRegisterAPIServer)
			cfg := setting.NewCfg()
			cfg.Target = tc.target
			loader, err := ProvideRoutesLoader(cfg, PluginLoaderDependencies{
				PluginSources: sources,
				PluginDependencies: PluginDependencies{
					Features: featuremgmt.WithFeatures(),
				},
			}, nil, nil)
			require.NoError(t, err)
			pl, ok := loader.(*PluginLoader)
			require.True(t, ok, "expected the local plugin loader, got %T", loader)
			require.Equal(t, tc.settings, pl.settings)
		})
	}
}
