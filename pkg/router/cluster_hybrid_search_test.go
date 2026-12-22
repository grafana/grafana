package router

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/grafana/authlib/authn"
	claims "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"k8s.io/kube-openapi/pkg/spec3"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	searchv0 "github.com/grafana/grafana/pkg/apis/search/v0alpha1"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/services/accesscontrol/actest"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginaccesscontrol"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

func TestRouterClusterHybridSearch(t *testing.T) {
	const group = "catalog.ext.grafana.app"
	const root = "/apis/" + group + "/v1"
	const path = root + "/references/search/hybrid"
	const body = `{"apiVersion":"search.grafana.app/v0alpha1","kind":"HybridSearchQuery","query":"infrastructure","limit":3,"filters":[{"field":"uid","values":["first"]}]}`

	for _, tc := range []struct {
		name         string
		hybrid       bool
		userReadable bool
		disabled     bool
		localStorage bool
		middleware   bool
		stackScoped  bool
		custom       bool
		permission   string
		wildcard     bool
		pathSuffix   string
		wantStatus   int
		wantSearch   bool
	}{
		{name: "tenant user searches a readable kind", hybrid: true, userReadable: true, wantStatus: http.StatusOK, wantSearch: true},
		{name: "tenant user cannot search a restricted kind", hybrid: true, wantStatus: http.StatusForbidden},
		{name: "access policy can search with parent get", hybrid: true, permission: group + "/references:get", wantStatus: http.StatusOK, wantSearch: true},
		{name: "wildcard access policy searches without tenant quota", hybrid: true, permission: group + "/references:get", wildcard: true, wantStatus: http.StatusOK, wantSearch: true},
		{name: "access policy cannot search with create alone", hybrid: true, permission: group + "/references:create", wantStatus: http.StatusForbidden},
		{name: "an extra path segment is not the generated route", hybrid: true, userReadable: true, pathSuffix: "/extra", wantStatus: http.StatusForbidden},
		{name: "manifest opt-out", userReadable: true, wantStatus: http.StatusForbidden},
		{name: "hybrid API disabled", hybrid: true, userReadable: true, disabled: true, wantStatus: http.StatusForbidden},
		{name: "in-process storage does not expose cluster search", hybrid: true, userReadable: true, localStorage: true, wantStatus: http.StatusForbidden},
		{name: "middleware does not expose cluster search", hybrid: true, userReadable: true, middleware: true, wantStatus: http.StatusForbidden},
		{name: "stack-scoped storage token does not expose cluster search", hybrid: true, userReadable: true, stackScoped: true, wantStatus: http.StatusForbidden},
		{name: "custom route at the same path keeps its authorization", hybrid: true, custom: true, wantStatus: http.StatusMethodNotAllowed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &identity.StaticRequester{Type: claims.TypeUser, UserID: 1, OrgID: 1, Namespace: "stacks-13"}
			if tc.permission != "" {
				caller.Type = claims.TypeAccessPolicy
				caller.AccessTokenClaims = &authn.Claims[authn.AccessTokenClaims]{}
				caller.AccessTokenClaims.Rest.Permissions = []string{tc.permission}
			}
			if tc.wildcard {
				caller.Namespace = "*"
			}
			manifest := &app.ManifestData{AppName: "catalog", Group: group,
				Versions: []app.ManifestVersion{{
					Name: "v1", Served: true,
					Kinds: []app.ManifestVersionKind{{
						Kind: "Reference", Plural: "references", Resource: "references", Scope: "Cluster",
						UserReadable: tc.userReadable, Search: &app.ManifestVersionKindSearch{Hybrid: &tc.hybrid},
					}},
				}},
			}
			if tc.custom {
				manifest.Versions[0].OpenAPI.Paths = map[string]spec3.PathProps{
					"/references/{name}/hybrid": {Get: &spec3.Operation{}},
				}
			}
			cfg := setting.NewCfg()
			cfg.StackID = "13"
			if !tc.stackScoped {
				cfg.Raw.Section("grpc_client_authentication").Key("token_namespace").SetValue("*")
			}
			if !tc.middleware {
				cfg.Target = []string{"router"}
			}
			if !tc.localStorage {
				cfg.Raw.Section("grafana-apiserver").Key("storage_type").SetValue("unified-grpc")
			}
			if tc.disabled {
				cfg.Raw.Section("grafana-apiserver").Key("enable_hybrid_api").SetValue("false")
			}
			storage := &clusterHybridRecordingClient{}
			remote, err := NewRemotePlugins("bridge", PluginGRPCConfig{}, PluginDependencies{Cfg: cfg, Unified: storage},
				pluginaccesscontrol.NewAppAccessChecker(&actest.FakeAccessControl{ExpectedEvaluate: true}))
			require.NoError(t, err)
			t.Cleanup(remote.Close)
			entry := definition.PluginDeployment{Definition: definition.PluginDefinition{Manifests: []*app.ManifestData{manifest}}}
			backend, err := remote.Backend(entry, manifest, true)
			require.NoError(t, err)

			r := NewGrafanaRouter(staticLoader{[]Backend{backend}}, nil)
			t.Cleanup(r.endWatches)
			require.NoError(t, r.reconcile(t.Context()))
			t.Cleanup(r.served[group].handler.(interface{ Destroy() }).Destroy)
			ctx := identity.WithRequester(t.Context(), caller)
			req := httptest.NewRequest(http.MethodPost, path+tc.pathSuffix, strings.NewReader(body)).WithContext(ctx)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			r.HandleFunc(rec, req)
			require.Equal(t, tc.wantStatus, rec.Code, rec.Body.String())
			if !tc.hybrid || tc.disabled || tc.localStorage || tc.middleware || tc.stackScoped {
				openAPI := httptest.NewRecorder()
				r.HandleFunc(openAPI, httptest.NewRequest(http.MethodGet, "/openapi/v3"+root, nil).WithContext(ctx))
				require.Equal(t, http.StatusOK, openAPI.Code, openAPI.Body.String())
				var document spec3.OpenAPI
				require.NoError(t, json.Unmarshal(openAPI.Body.Bytes(), &document))
				require.NotContains(t, document.Paths.Paths, path)
			}
			if !tc.wantSearch {
				require.Nil(t, storage.request, "request must not reach hybrid search")
				return
			}
			require.NotNil(t, storage.request)
			require.True(t, identity.IsServiceIdentityAuth(storage.caller))
			require.Equal(t, "*", storage.caller.GetNamespace())
			require.Empty(t, storage.request.GetNamespace())
			if tc.wildcard {
				require.Empty(t, storage.request.GetQuotaTenantNamespace())
			} else {
				require.Equal(t, "stacks-13", storage.request.GetQuotaTenantNamespace())
			}
			require.True(t, storage.request.GetRequireHybridEnabled())
			require.Equal(t, []*resourcepb.HybridSearchRequest_Resource{{Group: group, Resource: "references"}}, storage.request.GetResources())
			require.Equal(t, []*resourcepb.Requirement{{Key: "uid", Operator: "in", Values: []string{"first"}}}, storage.request.GetFilters())

			var results searchv0.HybridSearchResults
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &results))
			require.Len(t, results.Items, 1)
			require.Equal(t, "first", results.Items[0].Resource.Name)
			require.Equal(t, group, results.Items[0].Resource.Group)
			require.Equal(t, "Reference", results.Items[0].Resource.Kind)
			require.Equal(t, "Infrastructure reference", results.Items[0].Chunks[0].Content)

			openAPI := httptest.NewRecorder()
			r.HandleFunc(openAPI, httptest.NewRequest(http.MethodGet, "/openapi/v3"+root, nil).WithContext(ctx))
			require.Equal(t, http.StatusOK, openAPI.Code, openAPI.Body.String())
			var document spec3.OpenAPI
			require.NoError(t, json.Unmarshal(openAPI.Body.Bytes(), &document))
			require.Contains(t, document.Paths.Paths, path)
			require.NotNil(t, document.Paths.Paths[path].Post)
		})
	}
}

type clusterHybridRecordingClient struct {
	resource.ResourceClient
	caller  claims.AuthInfo
	request *resourcepb.HybridSearchRequest
}

func (c *clusterHybridRecordingClient) HybridSearch(ctx context.Context, req *resourcepb.HybridSearchRequest, _ ...grpc.CallOption) (*resourcepb.HybridSearchResponse, error) {
	c.caller, _ = claims.AuthInfoFrom(ctx)
	c.request = req
	target := req.GetResources()[0]
	return &resourcepb.HybridSearchResponse{Results: []*resourcepb.HybridSearchResult{{
		Key:    &resourcepb.ResourceKey{Group: target.GetGroup(), Resource: target.GetResource(), Name: "first"},
		Chunks: []*resourcepb.HybridSearchChunk{{Content: "Infrastructure reference"}},
	}}}, nil
}
