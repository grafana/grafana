package resource

import (
	"context"
	"net/http"
	"testing"
	"time"

	authnlib "github.com/grafana/authlib/authn"
	authzlib "github.com/grafana/authlib/authz"
	"github.com/grafana/grafana-app-sdk/app"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"k8s.io/utils/ptr"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/vector"
)

type serviceReadRequester struct {
	*identity.StaticRequester
	identities []string
}

func (u *serviceReadRequester) GetExtra() map[string][]string {
	return map[string][]string{authnlib.ServiceIdentityKey: u.identities}
}

func serviceReadContext(subject authlib.IdentityType, identities ...string) context.Context {
	requester := &identity.StaticRequester{Type: subject, Namespace: "ns"}
	if subject == authlib.TypeUser {
		requester.AccessToken = "verified-access-token"
		requester.AccessTokenClaims = &authnlib.Claims[authnlib.AccessTokenClaims]{Rest: authnlib.AccessTokenClaims{
			DelegatedPermissions: []string{"g/r:get"},
		}}
	}
	return authlib.WithAuthInfo(context.Background(), &serviceReadRequester{
		StaticRequester: requester,
		identities:      identities,
	})
}

func TestHybridSearch_AllowedReadServices(t *testing.T) {
	for _, shared := range []bool{false, true} {
		for _, tc := range []struct {
			name       string
			subject    authlib.IdentityType
			identities []string
			policy     map[string][]string
			wantDenied bool
		}{
			{name: "another service", subject: authlib.TypeAccessPolicy, identities: []string{"other"}, policy: map[string][]string{"g/r": {"assistant"}}, wantDenied: true},
			{name: "missing identity", subject: authlib.TypeAccessPolicy, policy: map[string][]string{"g/r": {"assistant"}}, wantDenied: true},
			{name: "multiple identities", subject: authlib.TypeAccessPolicy, identities: []string{"assistant", "other"}, policy: map[string][]string{"g/r": {"assistant"}}, wantDenied: true},
			{name: "user with assistant claim and delegated grant", subject: authlib.TypeUser, identities: []string{"assistant"}, policy: map[string][]string{"g/r": {"assistant"}}, wantDenied: true},
			{name: "unconfigured user", subject: authlib.TypeUser},
		} {
			name := tc.name
			if shared {
				name += " shared"
			}
			t.Run(name, func(t *testing.T) {
				backend := &fakeVectorBackend{results: []vector.VectorSearchResult{{UID: "memory", Title: "Memory", Score: 0.1}}}
				s, index, embedder := newHybridTestServer(lexFieldValueResponse(), backend)
				if shared {
					backend.collection = &vector.Collection{Group: "g", Resource: "r", PartitionKey: "r_external", IsExternal: true, Scope: vector.ScopeShared}
					s.sharedCollectionAllowlist = vector.NewCollectionAllowlist(nil, []string{"g/r"})
					s.collectionAllowlist = vector.NewCollectionAllowlist(nil, nil)
					s.externalLexical = &fakeLexicalSearcher{hits: []vector.LexicalHit{{UID: "memory", Title: "Memory"}}}
				}
				s.allowedReadServices = tc.policy
				resp, err := s.HybridSearch(serviceReadContext(tc.subject, tc.identities...), &resourcepb.HybridSearchRequest{Key: validKey(), Query: "memory"})
				if tc.wantDenied {
					require.Equal(t, codes.PermissionDenied, status.Code(err))
					require.Nil(t, resp)
					require.Zero(t, backend.resolveCalls)
					require.Nil(t, index.gotReq)
					require.Empty(t, embedder.gotIn.Texts)
					return
				}
				require.NoError(t, err)
				require.NotNil(t, resp)
				if shared {
					require.Nil(t, index.gotReq)
					require.Len(t, resp.Results, 1)
				} else {
					require.NotNil(t, index.gotReq)
				}
			})
		}
	}
}

func TestVectorSearch_AllowedReadServices(t *testing.T) {
	for _, shared := range []bool{false, true} {
		for _, tc := range []struct {
			name       string
			subject    authlib.IdentityType
			identity   string
			restricted bool
			wantDenied bool
		}{
			{name: "other service with get grant", subject: authlib.TypeAccessPolicy, identity: "other", restricted: true, wantDenied: true},
			{name: "allowed service with get grant", subject: authlib.TypeAccessPolicy, identity: "assistant", restricted: true},
			{name: "user with assistant identity and get grant", subject: authlib.TypeUser, identity: "assistant", restricted: true, wantDenied: true},
			{name: "unconfigured user", subject: authlib.TypeUser},
		} {
			name := tc.name
			if shared {
				name += " shared"
			}
			t.Run(name, func(t *testing.T) {
				backend := &fakeVectorBackend{
					collection: &vector.Collection{Group: "g", Resource: "r", PartitionKey: "r_external", IsExternal: true},
					results:    []vector.VectorSearchResult{{UID: "memory", Title: "Memory", Score: 0.1}},
				}
				access := NewAuthzLimitedClient(authzlib.NewClient(nil), AuthzOptions{Registry: prometheus.NewRegistry()})
				embedder := &fakeTextEmbedder{dim: 4}
				s := newTestSearchServer(newTestEmbedder(embedder), backend, access)
				if shared {
					backend.collection.Scope = vector.ScopeShared
					s.sharedCollectionAllowlist = vector.NewCollectionAllowlist(nil, []string{"g/r"})
					s.collectionAllowlist = vector.NewCollectionAllowlist(nil, nil)
				}
				if tc.restricted {
					s.allowedReadServices = map[string][]string{"g/r": {"assistant"}}
				}
				caller := &identity.StaticRequester{
					Type: tc.subject, Namespace: "ns", AccessToken: "verified-access-token",
					AccessTokenClaims: &authnlib.Claims[authnlib.AccessTokenClaims]{Rest: authnlib.AccessTokenClaims{
						ServiceIdentity: tc.identity, Permissions: []string{"g/r:get"},
					}},
				}
				resp, err := s.VectorSearch(authlib.WithAuthInfo(t.Context(), caller), &resourcepb.VectorSearchRequest{Key: validKey(), Query: "memory"})
				if tc.wantDenied {
					require.Equal(t, codes.PermissionDenied, status.Code(err))
					require.Nil(t, resp)
					require.Zero(t, backend.resolveCalls)
					require.Empty(t, embedder.gotIn.Texts)
					return
				}
				require.NoError(t, err)
				require.Len(t, resp.Results, 1)
				require.Equal(t, "memory", resp.Results[0].Name)
			})
		}
	}
}

func TestHybridSearch_ExternalServiceStillNeedsGetPermission(t *testing.T) {
	const group, resource = "assistant.inframemories.ext.grafana.app", "inframemories"
	const collection = group + "/" + resource
	for _, tc := range []struct {
		name, permission, namespace string
		wantAuthzError              bool
	}{
		{name: "missing get permission", permission: "folder.grafana.app/folders:get", wantAuthzError: true},
		{name: "wrong verb", permission: collection + ":update", wantAuthzError: true},
		{name: "direct get permission", permission: collection + ":get"},
		{name: "cross tenant", permission: collection + ":get", namespace: "other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := &fakeVectorBackend{
				collection: &vector.Collection{Group: group, Resource: resource, PartitionKey: resource, IsExternal: true},
				results:    []vector.VectorSearchResult{{UID: "memory", Title: "Memory", Score: 0.1}},
			}
			lexical := &fakeLexicalSearcher{hits: []vector.LexicalHit{{UID: "memory", Title: "Memory"}}}
			// Direct service grants resolve locally. A user-mapper RPC through this nil connection fails.
			access := NewAuthzLimitedClient(authzlib.NewClient(nil), AuthzOptions{Registry: prometheus.NewRegistry()})
			s, index, _ := newHybridTestServer(lexFieldValueResponse(), backend, access)
			s.externalLexical = lexical
			s.collectionAllowlist = vector.NewCollectionAllowlist(nil, []string{collection})
			s.allowedReadServices = map[string][]string{collection: {"assistant"}}
			caller := &identity.StaticRequester{
				Type: authlib.TypeAccessPolicy, Namespace: "ns", AccessToken: "verified-access-token",
				AccessTokenClaims: &authnlib.Claims[authnlib.AccessTokenClaims]{Rest: authnlib.AccessTokenClaims{
					ServiceIdentity: "assistant", Permissions: []string{tc.permission},
				}},
			}
			key := &resourcepb.ResourceKey{Namespace: "ns", Group: group, Resource: resource}
			if tc.namespace != "" {
				key.Namespace = tc.namespace
			}
			resp, err := s.HybridSearch(authlib.WithAuthInfo(t.Context(), caller), &resourcepb.HybridSearchRequest{Key: key, Query: "memory"})
			if tc.namespace != "" {
				require.Equal(t, codes.PermissionDenied, status.Code(err))
				require.Nil(t, resp)
				require.Zero(t, backend.resolveCalls)
				require.False(t, lexical.called)
				return
			}
			if tc.wantAuthzError {
				res := rpcErrorResult(t, err)
				require.Equal(t, codes.PermissionDenied, status.Code(err))
				require.Equal(t, int32(http.StatusForbidden), res.GetCode())
				require.Contains(t, res.GetMessage(), collection+":get")
				require.Nil(t, resp, "failed authorization must not return a partial response")
				require.Positive(t, backend.resolveCalls)
				return
			}
			require.NoError(t, err)
			require.Len(t, resp.Results, 1)
			require.Equal(t, "memory", resp.Results[0].Key.Name)
			require.True(t, lexical.called)
			require.Nil(t, index.gotReq, "external search must not use the resource index")
		})
	}
}

func TestHybridSearch_RestrictedLaterTargetRejectsWholeRequest(t *testing.T) {
	for _, shared := range []bool{false, true} {
		for _, lexicalOnly := range []bool{false, true} {
			name := map[bool]string{false: "semantic", true: "lexical fallback"}[lexicalOnly]
			if shared {
				name += " with shared first target"
			}
			t.Run(name, func(t *testing.T) {
				backend := &fakeVectorBackend{}
				s, index, embedder := newHybridTestServer(lexFieldValueResponse(), backend)
				if shared {
					backend.collection = &vector.Collection{Group: "g", Resource: "r", PartitionKey: "r_external", IsExternal: true, Scope: vector.ScopeShared}
					s.sharedCollectionAllowlist = vector.NewCollectionAllowlist(nil, []string{"g/r"})
					s.collectionAllowlist = vector.NewCollectionAllowlist(nil, nil)
					s.externalLexical = &fakeLexicalSearcher{}
				}
				s.allowedReadServices = map[string][]string{"g/secret": {"assistant"}}
				if lexicalOnly {
					s.embedder, s.vectorBackend = nil, nil
				}
				resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
					Namespace: "ns", Query: "memory",
					Resources: []*resourcepb.HybridSearchRequest_Resource{{Group: "g", Resource: "r"}, {Group: "g", Resource: "secret"}},
				})
				require.Equal(t, codes.PermissionDenied, status.Code(err))
				require.Nil(t, resp)
				require.Nil(t, index.gotReq)
				require.Empty(t, embedder.gotIn.Texts)
				require.Zero(t, backend.resolveCalls)
			})
		}
	}
}

func TestNewSearchServerEnforcesAllowedReadServices(t *testing.T) {
	index := &hybridFakeIndex{resp: lexFieldValueResponse()}
	s, err := newSearchServer(SearchOptions{
		Backend:             &fakeSearchBackend{idx: index},
		Resources:           &countingBuilderSupplier{},
		AllowedReadServices: map[string][]string{"g/r": {"assistant"}},
	}, nil, nil, nil, nil, authlib.FixedAccessClient(true), nil, nil, nil, nil)
	require.NoError(t, err)
	require.NotNil(t, s)
	req := &resourcepb.HybridSearchRequest{Key: validKey(), Query: "memory"}
	resp, err := s.HybridSearch(authedCtx(), req)
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	require.Nil(t, resp)
	require.Nil(t, index.gotReq)

	resp, err = s.HybridSearch(serviceReadContext(authlib.TypeAccessPolicy, "assistant"), req)
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.NotNil(t, index.gotReq)
}

func TestHybridSearch_MetricLabels(t *testing.T) {
	const group = "catalog.example.com"
	const optedOutResource = "archives"
	manifests := []*app.ManifestData{{
		Group: group, Versions: []app.ManifestVersion{{Name: "v1", Served: true, Kinds: []app.ManifestVersionKind{
			{Kind: "Widget", Resource: "widgets", Scope: "Cluster", Search: &app.ManifestVersionKindSearch{Hybrid: ptr.To(true)}},
			{Kind: "Gadget", Resource: "gadgets", Scope: "Cluster", Search: &app.ManifestVersionKindSearch{Hybrid: ptr.To(true)}},
			{Kind: "Archive", Resource: optedOutResource, Scope: "Cluster", Search: &app.ManifestVersionKindSearch{Hybrid: ptr.To(false)}},
			{Kind: "Report", Resource: "reports", Scope: "Namespaced"},
		}}},
	}}
	config := NewHybridSearchConfigRegistry(manifests)

	t.Run("global requests share labels", func(t *testing.T) {
		s, _ := newHybridResourcesTestServer(nil)
		for _, name := range []string{"widgets", "gadgets"} {
			_, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
				Namespace: "ns", Query: "cpu", RequireHybridEnabled: true,
				Resources: []*resourcepb.HybridSearchRequest_Resource{{Group: name + ".example.com", Resource: name}},
			})
			require.Equal(t, codes.InvalidArgument, status.Code(err))
		}
		requireHybridSearchMetric(t, s.vectorMetrics.HybridSearchDuration, GlobalSearchGroup, GlobalSearchResource, codes.InvalidArgument, 2)
	})

	t.Run("cluster requests share metric labels and preserve span attributes", func(t *testing.T) {
		s, _ := newHybridResourcesTestServer(nil)
		s.collectionAllowlist = vector.NewCollectionAllowlist([]string{group + "/widgets", group + "/gadgets"}, nil)
		s.hybridSearchConfig = config
		recorder := tracetest.NewSpanRecorder()
		provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
		originalTracer := tracer
		tracer = provider.Tracer("hybrid-search-test")
		t.Cleanup(func() {
			tracer = originalTracer
			require.NoError(t, provider.Shutdown(context.WithoutCancel(t.Context())))
		})
		for i, name := range []string{"widgets", "gadgets"} {
			_, err := s.HybridSearch(t.Context(), &resourcepb.HybridSearchRequest{
				Query: "cpu", RequireHybridEnabled: i == 0,
				Resources: []*resourcepb.HybridSearchRequest_Resource{{Group: group, Resource: name}},
			})
			require.Equal(t, codes.Unauthenticated, status.Code(err))
		}
		spans := recorder.Ended()
		require.Len(t, spans, 2)
		assert.Contains(t, spans[0].Attributes(), attribute.String("group", GlobalSearchGroup))
		assert.Contains(t, spans[0].Attributes(), attribute.String("resource", GlobalSearchResource))
		assert.Contains(t, spans[1].Attributes(), attribute.String("group", group))
		assert.Contains(t, spans[1].Attributes(), attribute.String("resource", "gadgets"))
		requireHybridSearchMetric(t, s.vectorMetrics.HybridSearchDuration, "search.grafana.app", "cluster_search", codes.Unauthenticated, 2)
	})

	t.Run("namespace validation and metrics use the same manifest snapshot", func(t *testing.T) {
		s, _ := newHybridResourcesTestServer(nil)
		s.collectionAllowlist = vector.NewCollectionAllowlist([]string{group + "/widgets"}, nil)
		registry := NewHybridSearchConfigRegistry(manifests)
		lookups := 0
		s.hybridSearchConfig = hybridSearchConfigLookupFunc(func(group, resource string) hybridSearchConfig {
			current := registry.lookup(group, resource)
			lookups++
			if lookups == 1 {
				registry.Reload(nil)
			}
			return current
		})

		_, err := s.HybridSearch(t.Context(), &resourcepb.HybridSearchRequest{
			Query: "cpu", Resources: []*resourcepb.HybridSearchRequest_Resource{{Group: group, Resource: "widgets"}},
		})
		require.Equal(t, codes.Unauthenticated, status.Code(err))
		require.Equal(t, 1, lookups)
		requireHybridSearchMetric(t, s.vectorMetrics.HybridSearchDuration, "search.grafana.app", "cluster_search", codes.Unauthenticated, 1)
	})

	optedOutTarget := []*resourcepb.HybridSearchRequest_Resource{{Group: group, Resource: optedOutResource}}
	t.Run("cluster opt-out counts as a cluster error", func(t *testing.T) {
		s, _ := newHybridResourcesTestServer(nil)
		s.hybridSearchConfig = config
		s.collectionAllowlist = vector.NewCollectionAllowlist([]string{group + "/" + optedOutResource}, nil)
		s.embeddingBuilders = embeddingBuilderProvider{has: func(g, r string) bool { return g == group && r == optedOutResource }}
		ctx := authlib.WithAuthInfo(t.Context(), &identity.StaticRequester{
			Type: authlib.TypeAccessPolicy, Namespace: "*", AccessToken: "verified",
			AccessTokenClaims: &authnlib.Claims[authnlib.AccessTokenClaims]{Rest: authnlib.AccessTokenClaims{
				Permissions: []string{group + "/" + optedOutResource + ":get"},
			}},
		})
		_, err := s.HybridSearch(ctx, &resourcepb.HybridSearchRequest{Resources: optedOutTarget, Query: "cpu", RequireHybridEnabled: true})
		require.Equal(t, codes.NotFound, status.Code(err))
		require.Equal(t, "cluster collection not enabled", status.Convert(err).Message())
		requireHybridSearchMetric(t, s.vectorMetrics.HybridSearchDuration, "search.grafana.app", "cluster_search", codes.NotFound, 1)
	})

	targets := []*resourcepb.HybridSearchRequest_Resource{{Group: group, Resource: "widgets"}}
	for _, tc := range []struct {
		name        string
		req         *resourcepb.HybridSearchRequest
		wantMessage string
		namespaced  bool
	}{
		{name: "unenrolled opted-out cluster target", req: &resourcepb.HybridSearchRequest{Resources: optedOutTarget, Query: "cpu"}, wantMessage: "missing namespace"},
		{name: "empty query", req: &resourcepb.HybridSearchRequest{Resources: targets}, wantMessage: "query must not be empty"},
		{name: "legacy key", req: &resourcepb.HybridSearchRequest{Key: &resourcepb.ResourceKey{Group: group, Resource: "widgets"}}, wantMessage: "query must not be empty"},
		{name: "namespaced target missing namespace", req: &resourcepb.HybridSearchRequest{Resources: []*resourcepb.HybridSearchRequest_Resource{{Group: group, Resource: "reports"}}, Query: "cpu"}, namespaced: true, wantMessage: "missing namespace"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newHybridResourcesTestServer(nil)
			s.hybridSearchConfig = config
			if tc.namespaced {
				s.collectionAllowlist = vector.NewCollectionAllowlist([]string{group + "/reports"}, nil)
			}
			_, err := s.HybridSearch(t.Context(), tc.req)
			require.Equal(t, codes.InvalidArgument, status.Code(err))
			require.Equal(t, tc.wantMessage, status.Convert(err).Message())
			wantGroup, wantResource := "search.grafana.app", "cluster_search"
			if tc.namespaced {
				wantGroup, wantResource = "unknown", "unknown"
			}
			requireHybridSearchMetric(t, s.vectorMetrics.HybridSearchDuration, wantGroup, wantResource, codes.InvalidArgument, 1)
		})
	}
}

type hybridSearchConfigLookupFunc func(group, resource string) hybridSearchConfig

func (f hybridSearchConfigLookupFunc) lookup(group, resource string) hybridSearchConfig {
	return f(group, resource)
}

func requireHybridSearchMetric(t *testing.T, duration *prometheus.HistogramVec, group, resource string, code codes.Code, samples uint64) {
	t.Helper()
	registry := prometheus.NewRegistry()
	registry.MustRegister(duration)
	metrics, err := registry.Gather()
	require.NoError(t, err)
	require.Len(t, metrics, 1)
	require.Len(t, metrics[0].Metric, 1)
	metric := metrics[0].Metric[0]
	labels := make(prometheus.Labels, len(metric.Label))
	for _, label := range metric.Label {
		labels[label.GetName()] = label.GetValue()
	}
	require.Equal(t, prometheus.Labels{
		"group": group, "resource": resource, "status_code": code.String(), "source": "unknown",
	}, labels)
	require.Equal(t, samples, metric.GetHistogram().GetSampleCount())
}

func TestHybridSearch_RequiresManifestOptIn(t *testing.T) {
	for _, tc := range []struct {
		name        string
		enabled     bool
		require     bool
		external    bool
		extSuffix   bool
		disallowed  bool
		lexicalOnly bool
		target      *resourcepb.HybridSearchRequest_Resource
		want        codes.Code
	}{
		{name: "internal enabled", enabled: true, require: true},
		{name: "internal disabled", require: true, want: codes.InvalidArgument},
		{name: "app group suffix does not bypass opt-in", extSuffix: true, require: true, want: codes.InvalidArgument},
		{name: "pushed collection needs no manifest", external: true, require: true},
		{name: "pushed collection still needs enrollment", external: true, require: true, disallowed: true, want: codes.NotFound},
		{name: "lexical fallback enabled", lexicalOnly: true, enabled: true, require: true},
		{name: "lexical fallback disabled", lexicalOnly: true, require: true, want: codes.InvalidArgument},
		{name: "lexical fallback rejects group case variant", lexicalOnly: true, enabled: true, require: true, target: &resourcepb.HybridSearchRequest_Resource{Group: "G", Resource: "r"}, want: codes.InvalidArgument},
		{name: "lexical fallback rejects resource case variant", lexicalOnly: true, enabled: true, require: true, target: &resourcepb.HybridSearchRequest_Resource{Group: "g", Resource: "R"}, want: codes.InvalidArgument},
		{name: "custom RPC caller keeps existing behavior"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := validKey()
			if tc.extSuffix {
				key.Group = "example.ext.grafana.app"
			}
			backend := &fakeVectorBackend{collection: &vector.Collection{
				Group: key.Group, Resource: key.Resource, PartitionKey: "r", IsExternal: tc.external,
			}}
			s, index, embedder := newHybridTestServer(lexFieldValueResponse(), backend)
			lexical := &fakeLexicalSearcher{}
			s.externalLexical = lexical
			if tc.lexicalOnly {
				s.embedder, s.vectorBackend = nil, nil
			}
			if tc.disallowed {
				s.collectionAllowlist = vector.NewCollectionAllowlist(nil, nil)
			} else {
				allowed := []string{key.Group + "/" + key.Resource}
				s.collectionAllowlist = vector.NewCollectionAllowlist(allowed, allowed)
			}
			manifest := hybridConfigManifest(hybridConfigVersion("v1", &tc.enabled))
			manifest.Group = key.Group
			manifest.Versions[0].Kinds[0].Plural = key.Resource
			manifest.Versions[0].Kinds[0].Resource = key.Resource
			s.hybridSearchConfig = NewHybridSearchConfigRegistry([]*app.ManifestData{manifest})
			target := tc.target
			if target == nil {
				target = &resourcepb.HybridSearchRequest_Resource{Group: key.Group, Resource: key.Resource}
			}
			response, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{
				Namespace: key.Namespace, Query: "cpu", RequireHybridEnabled: tc.require,
				Resources: []*resourcepb.HybridSearchRequest_Resource{target},
			})
			require.Equal(t, tc.want, status.Code(err), err)
			if tc.want != codes.OK {
				assert.Nil(t, response)
				assert.Nil(t, index.gotReq)
				assert.False(t, lexical.called)
				assert.Empty(t, embedder.gotIn.Texts)
				return
			}
			require.NotNil(t, response)
		})
	}
}

func TestHybridSearch_LiveOptOutRejectsWholeRequest(t *testing.T) {
	manifest := hybridConfigManifest(hybridConfigVersion("v1", ptr.To(true)))
	manifest.Versions[0].Kinds = append(manifest.Versions[0].Kinds, app.ManifestVersionKind{
		Kind: "Gadget", Plural: "Gadgets", Resource: "gadgets", Scope: "Namespaced", Search: &app.ManifestVersionKindSearch{Hybrid: ptr.To(true)},
	})
	options := SearchOptions{HybridSearchConfig: NewHybridSearchConfigRegistry(nil)}
	s, index := newHybridResourcesTestServer(nil)
	s.hybridSearchConfig = options.HybridSearchConfig
	req := &resourcepb.HybridSearchRequest{
		Namespace: "ns", Query: "cpu", RequireHybridEnabled: true,
		Resources: []*resourcepb.HybridSearchRequest_Resource{
			{Group: manifest.Group, Resource: "widgets"},
			{Group: manifest.Group, Resource: "gadgets"},
		},
	}
	for _, enabled := range []bool{true, false, true} {
		manifest.Versions[0].Kinds[1].Search.Hybrid = ptr.To(enabled)
		require.NoError(t, options.ReloadManifests(nil, []*app.ManifestData{manifest}))
		clear(index.requests)
		response, err := s.HybridSearch(authedCtx(), req)
		if !enabled {
			require.Equal(t, codes.InvalidArgument, status.Code(err))
			assert.ErrorContains(t, err, manifest.Group+"/gadgets")
			assert.Nil(t, response)
			assert.Empty(t, index.requests, "reject all targets before either search starts")
			continue
		}
		require.NoError(t, err)
		assert.NotNil(t, response)
		assert.Len(t, index.requests, 2)
	}
}

func TestClusterSearchRPCsRequireWildcardResourceReadGrant(t *testing.T) {
	const group, plural = "catalog.example.test", "systemschemas"
	backend := &fakeVectorBackend{
		collection: &vector.Collection{Group: group, Resource: plural, PartitionKey: plural, Scope: vector.CollectionScope("cluster")},
		results:    []vector.VectorSearchResult{{UID: "database", Title: "Database", Content: "connection pooling"}},
	}
	access := NewAuthzLimitedClient(authlib.FixedAccessClient(true), AuthzOptions{ExemptionEnabled: true, ExemptResources: []string{group + "/" + plural}})
	s, index, _ := newHybridTestServer(lexFieldValueResponse(), backend, access)
	s.collectionAllowlist = vector.NewCollectionAllowlist([]string{group + "/" + plural}, nil)
	s.embeddingBuilders = embeddingBuilderProvider{has: func(g, r string) bool { return g == group && r == plural }}
	manifest := []*app.ManifestData{{
		Group: group, Versions: []app.ManifestVersion{{Name: "v1alpha1", Served: true, Kinds: []app.ManifestVersionKind{{
			Kind: "SystemSchema", Resource: plural, Scope: "Cluster", Search: &app.ManifestVersionKindSearch{Hybrid: ptr.To(true)},
		}}}},
	}}
	config := NewHybridSearchConfigRegistry(manifest)
	s.hybridSearchConfig = config
	lexical := &fakeLexicalSearcher{hits: []vector.LexicalHit{{
		UID: "network-policy", Title: "Network policy", Subresource: "description", Content: "database connectivity rules",
	}}}
	s.externalLexical = lexical

	const get = group + "/" + plural + ":get"
	const update = group + "/" + plural + ":update"
	for _, tc := range []struct {
		name, identityNamespace, requestedNamespace string
		identity                                    authlib.IdentityType
		direct, delegated                           []string
		tokenless                                   bool
		want                                        codes.Code
		wantMissingGrant                            bool
	}{
		{name: "allowed", identityNamespace: "*", identity: authlib.TypeAccessPolicy, direct: []string{get}, want: codes.OK},
		{name: "missing read grant", identityNamespace: "*", identity: authlib.TypeAccessPolicy, direct: []string{update}, want: codes.PermissionDenied, wantMissingGrant: true},
		{name: "missing delegated grant", identityNamespace: "*", identity: authlib.TypeUser, direct: []string{get}, delegated: []string{update}, want: codes.PermissionDenied},
		{name: "tokenless caller", identityNamespace: "*", identity: authlib.TypeAccessPolicy, tokenless: true, want: codes.PermissionDenied},
		{name: "verified token without grants", identityNamespace: "*", identity: authlib.TypeAccessPolicy, want: codes.PermissionDenied, wantMissingGrant: true},
		{name: "namespaced caller", identityNamespace: "stacks-1", identity: authlib.TypeAccessPolicy, direct: []string{get}, want: codes.PermissionDenied},
		{name: "user cannot call directly", identityNamespace: "*", identity: authlib.TypeUser, delegated: []string{get}, want: codes.PermissionDenied},
		{name: "private marker", identityNamespace: "*", requestedNamespace: "**cluster**", identity: authlib.TypeAccessPolicy, direct: []string{get}, want: codes.PermissionDenied},
		{name: "private quota key", identityNamespace: "*", requestedNamespace: "**cluster**:service-hash", identity: authlib.TypeAccessPolicy, direct: []string{get}, want: codes.PermissionDenied},
		{name: "tenant query cannot see cluster", identityNamespace: "*", requestedNamespace: "stacks-1", identity: authlib.TypeAccessPolicy, direct: []string{get}, want: codes.NotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requester := &identity.StaticRequester{Type: tc.identity, Namespace: tc.identityNamespace, UserID: 42}
			if !tc.tokenless {
				requester.AccessToken = "verified"
				requester.AccessTokenClaims = &authnlib.Claims[authnlib.AccessTokenClaims]{Rest: authnlib.AccessTokenClaims{
					Permissions: tc.direct, DelegatedPermissions: tc.delegated,
				}}
			}
			ctx := authlib.WithAuthInfo(t.Context(), requester)
			req := &resourcepb.HybridSearchRequest{
				Namespace: tc.requestedNamespace, Resources: []*resourcepb.HybridSearchRequest_Resource{{Group: group, Resource: plural}},
				Query: "database connectivity", SkipRerank: true,
			}
			logger := &permissionTestLogger{}
			s.log = logger
			counter := s.indexMetrics.SearchServicePermissionFailures
			counter.Reset()
			resolveCalls := backend.resolveCalls
			lexical.called = false
			checkMetric := func() {
				t.Helper()
				var want []prometheus.Labels
				if tc.wantMissingGrant {
					want = append(want, permissionFailureLabels(group, plural, "get", "direct", false))
					require.Contains(t, logger.WarnLogs.Ctx, group+"/"+plural+":get")
					fields := map[any]any{}
					for i := 0; i < len(logger.WarnLogs.Ctx); i += 2 {
						fields[logger.WarnLogs.Ctx[i]] = logger.WarnLogs.Ctx[i+1]
					}
					require.Equal(t, requester.GetSubject(), fields["subject"])
				}
				require.Equal(t, len(want), logger.WarnLogs.Calls)
				requirePermissionFailures(t, counter, "grafana_index_server_search_service_permission_failures_total", want...)
				if tc.want == codes.PermissionDenied {
					require.Equal(t, resolveCalls, backend.resolveCalls)
					require.False(t, lexical.called)
				}
			}
			s.vectorMetrics.HybridSearchDuration.Reset()
			hybrid, err := s.HybridSearch(ctx, req)
			require.Equal(t, tc.want, status.Code(err), "%v", err)
			checkMetric()
			logger = &permissionTestLogger{}
			s.log = logger
			counter.Reset()
			result, err := s.VectorSearch(ctx, &resourcepb.VectorSearchRequest{
				Key: &resourcepb.ResourceKey{Namespace: tc.requestedNamespace, Group: group, Resource: plural}, Query: req.Query,
			})
			require.Equal(t, tc.want, status.Code(err), "%v", err)
			checkMetric()
			if tc.want == codes.OK {
				requireHybridSearchMetric(t, s.vectorMetrics.HybridSearchDuration, "search.grafana.app", "cluster_search", codes.OK, 1)
				require.Len(t, hybrid.GetResults(), 2)
				require.Equal(t, "database", hybrid.GetResults()[0].GetKey().GetName())
				require.Empty(t, hybrid.GetResults()[0].GetKey().GetNamespace())
				require.Equal(t, "connection pooling", hybrid.GetResults()[0].GetChunks()[0].GetContent())
				lexicalHit := hybrid.GetResults()[1]
				require.Equal(t, "network-policy", lexicalHit.GetKey().GetName())
				require.Empty(t, lexicalHit.GetKey().GetNamespace())
				require.Len(t, lexicalHit.GetChunks(), 1)
				require.Equal(t, "description", lexicalHit.GetChunks()[0].GetSubresource())
				require.Equal(t, "database connectivity rules", lexicalHit.GetChunks()[0].GetContent())
				require.Equal(t, "SystemSchema", hybrid.GetKinds()[group+"/"+plural])
				require.Len(t, result.GetResults(), 1)
				require.Equal(t, "database", result.GetResults()[0].GetName())
				require.Nil(t, index.gotReq)
				require.Equal(t, "**cluster**", lexical.gotQ.Namespace)
				require.Equal(t, "**cluster**", backend.gotNamespace)
			}
		})
	}
	t.Run("only uid filters reach cluster backends", func(t *testing.T) {
		ctx := authlib.WithAuthInfo(t.Context(), &identity.StaticRequester{
			Type: authlib.TypeAccessPolicy, Namespace: "*", AccessToken: "verified",
			AccessTokenClaims: &authnlib.Claims[authnlib.AccessTokenClaims]{Rest: authnlib.AccessTokenClaims{
				Permissions: []string{group + "/" + plural + ":get"},
			}},
		})
		uid := []*resourcepb.Requirement{{Key: "uid", Operator: "in", Values: []string{"database"}}}
		hybrid := &resourcepb.HybridSearchRequest{
			Resources: []*resourcepb.HybridSearchRequest_Resource{{Group: group, Resource: plural}},
			Query:     "database", SkipRerank: true, Filters: uid,
		}
		semantic := &resourcepb.VectorSearchRequest{
			Key: &resourcepb.ResourceKey{Group: group, Resource: plural}, Query: "database", Filters: uid,
		}
		want := []vector.SearchFilter{{Field: "uid", Values: []string{"database"}}}

		_, err := s.HybridSearch(ctx, hybrid)
		require.NoError(t, err)
		require.Equal(t, want, backend.gotFilters)
		require.Equal(t, want, lexical.gotQ.Filters)
		backend.gotFilters = nil
		_, err = s.VectorSearch(ctx, semantic)
		require.NoError(t, err)
		require.Equal(t, want, backend.gotFilters)

		folder := []*resourcepb.Requirement{{Key: "folder", Operator: "in", Values: []string{"folder-one"}}}
		hybrid.Filters, semantic.Filters = folder, folder
		resolveCalls := backend.resolveCalls
		_, err = s.HybridSearch(ctx, hybrid)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		require.ErrorContains(t, err, "cluster search supports only the uid filter")
		_, err = s.VectorSearch(ctx, semantic)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		require.ErrorContains(t, err, "cluster search supports only the uid filter")
		require.Equal(t, resolveCalls, backend.resolveCalls)

		emptyUID := []*resourcepb.Requirement{{Key: "uid", Operator: "in"}}
		hybrid.Filters, semantic.Filters = emptyUID, emptyUID
		_, err = s.HybridSearch(ctx, hybrid)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		_, err = s.VectorSearch(ctx, semantic)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		require.Equal(t, resolveCalls, backend.resolveCalls)
	})
	t.Run("quota is shared across RPCs and isolated by service", func(t *testing.T) {
		limiter := &perBucketRateLimiter{counts: map[string]int64{}}
		s.rateLimiter = limiter
		s.rateLimitPerTenant = 1
		s.rateLimitWindow = time.Minute
		t.Cleanup(func() { s.rateLimiter = nil })

		serviceContext := func(service string) context.Context {
			return authlib.WithAuthInfo(t.Context(), &identity.StaticRequester{
				Type: authlib.TypeAccessPolicy, Namespace: "*", AccessToken: "verified",
				AccessTokenClaims: &authnlib.Claims[authnlib.AccessTokenClaims]{Rest: authnlib.AccessTokenClaims{
					ServiceIdentity: service,
					Permissions:     []string{group + "/" + plural + ":get"},
				}},
			})
		}
		key := &resourcepb.ResourceKey{Group: group, Resource: plural}
		hybridSearch := func(ctx context.Context) error {
			_, err := s.HybridSearch(ctx, &resourcepb.HybridSearchRequest{
				Resources: []*resourcepb.HybridSearchRequest_Resource{{Group: group, Resource: plural}},
				Query:     "database", SkipRerank: true,
			})
			return err
		}
		vectorSearch := func(ctx context.Context) error {
			_, err := s.VectorSearch(ctx, &resourcepb.VectorSearchRequest{Key: key, Query: "database"})
			return err
		}

		require.NoError(t, hybridSearch(serviceContext("schema-reader")))
		require.Equal(t, codes.ResourceExhausted, status.Code(vectorSearch(serviceContext("schema-reader"))))
		require.NoError(t, vectorSearch(serviceContext("another-reader")))
		require.Equal(t, codes.ResourceExhausted, status.Code(hybridSearch(serviceContext("another-reader"))))
		require.NoError(t, hybridSearch(serviceContext("")))
		require.Equal(t, codes.ResourceExhausted, status.Code(vectorSearch(serviceContext(""))))
		require.Equal(t, int64(2), limiter.counts[ClusterNamespace])
	})
	t.Run("proxy tenant quota protects the shared service budget", func(t *testing.T) {
		const proxy = "search-proxy"
		limiter := &perBucketRateLimiter{counts: map[string]int64{}}
		s.rateLimiter, s.rateLimitPerTenant, s.rateLimitWindow = limiter, 3, time.Minute
		t.Cleanup(func() {
			s.rateLimiter = nil
			s.allowedReadServices = nil
		})
		search := func(service, resourceNamespace, quotaTenant, grant string) error {
			ctx := authlib.WithAuthInfo(t.Context(), &identity.StaticRequester{
				Type: authlib.TypeAccessPolicy, Namespace: "*", AccessToken: "verified",
				AccessTokenClaims: &authnlib.Claims[authnlib.AccessTokenClaims]{Rest: authnlib.AccessTokenClaims{
					ServiceIdentity: service, Permissions: []string{group + "/" + plural + ":" + grant},
				}},
			})
			_, err := s.HybridSearch(ctx, &resourcepb.HybridSearchRequest{
				Namespace: resourceNamespace, QuotaTenantNamespace: quotaTenant,
				Resources: []*resourcepb.HybridSearchRequest_Resource{{Group: group, Resource: plural}},
				Query:     "database", SkipRerank: true,
			})
			return err
		}

		require.Equal(t, codes.PermissionDenied, status.Code(search(proxy, "", "stacks-1", "get")), "attribution requires an explicit collection reader")
		s.allowedReadServices = map[string][]string{group + "/" + plural: {proxy, "another-reader"}}
		require.Equal(t, codes.PermissionDenied, status.Code(search("unlisted-reader", "", "stacks-1", "get")))
		require.Equal(t, codes.PermissionDenied, status.Code(search(proxy, "", "stacks-1", "update")))
		require.Equal(t, codes.InvalidArgument, status.Code(search(proxy, "", "*", "get")))
		require.Equal(t, codes.InvalidArgument, status.Code(search(proxy, "stacks-1", "stacks-2", "get")))
		require.Empty(t, limiter.counts)

		require.NoError(t, search(proxy, "", "stacks-1", "get"))
		require.Equal(t, codes.ResourceExhausted, status.Code(search(proxy, "", "stacks-001", "get")))
		require.Equal(t, codes.ResourceExhausted, status.Code(search(proxy, "", "stacks-1", "get")))
		require.NoError(t, search(proxy, "", "stacks-2", "get"))
		require.NoError(t, search(proxy, "", "", "get"), "unattributed calls use the existing shared service quota")
		require.Equal(t, codes.ResourceExhausted, status.Code(search(proxy, "", "stacks-3", "get")))
		require.NoError(t, search("another-reader", "", "", "get"))

		s.rateLimitPerTenant = 10
		require.NoError(t, search(proxy, "", "stacks-4", "get"))
		require.NoError(t, search(proxy, "", "stacks-4", "get"))
		require.Equal(t, codes.ResourceExhausted, status.Code(search(proxy, "", "stacks-4", "get")))

		s.rateLimitPerTenant = 1
		require.Equal(t, codes.FailedPrecondition, status.Code(search(proxy, "", "stacks-4", "get")))
		s.rateLimiter = nil
		require.NoError(t, search(proxy, "", "stacks-4", "get"))
		require.Equal(t, codes.PermissionDenied, status.Code(search("unlisted-reader", "", "stacks-4", "get")))
		require.Equal(t, codes.InvalidArgument, status.Code(search(proxy, "", "*", "get")))
	})
	t.Run("removed opt-in disables both RPCs", func(t *testing.T) {
		manifest[0].Versions[0].Kinds[0].Search.Hybrid = ptr.To(false)
		config.Reload(manifest)
		ctx := authlib.WithAuthInfo(t.Context(), &identity.StaticRequester{
			Type: authlib.TypeAccessPolicy, Namespace: "*", AccessToken: "verified",
			AccessTokenClaims: &authnlib.Claims[authnlib.AccessTokenClaims]{Rest: authnlib.AccessTokenClaims{
				Permissions: []string{group + "/" + plural + ":get"},
			}},
		})
		key := &resourcepb.ResourceKey{Group: group, Resource: plural}
		_, err := s.HybridSearch(ctx, &resourcepb.HybridSearchRequest{Key: key, Query: "database"})
		require.Equal(t, codes.NotFound, status.Code(err), "%v", err)
		_, err = s.VectorSearch(ctx, &resourcepb.VectorSearchRequest{Key: key, Query: "database"})
		require.Equal(t, codes.NotFound, status.Code(err), "%v", err)
	})
}

type perBucketRateLimiter struct {
	counts map[string]int64
}

func (r *perBucketRateLimiter) Allow(_ context.Context, key string, _ time.Duration, limit int) (bool, int64, error) {
	r.counts[key]++
	count := r.counts[key]
	return count <= int64(limit), count, nil
}

func (r *perBucketRateLimiter) SweepOlderThan(context.Context, time.Time) (int64, error) {
	return 0, nil
}

func TestHybridSearch_LexicalLegKeepsMissingServicePermission(t *testing.T) {
	key := validKey()
	// No semantic results, so the outcome comes from the lexical leg's search preflight.
	s, index, _ := newHybridTestServer(lexFieldValueResponse(), &fakeVectorBackend{})
	caller := &identity.StaticRequester{
		Type: authlib.TypeAccessPolicy, Namespace: key.Namespace, AccessToken: "verified-access-token",
		AccessTokenClaims: &authnlib.Claims[authnlib.AccessTokenClaims]{Rest: authnlib.AccessTokenClaims{
			Permissions: []string{"folder.grafana.app/folders:get"},
		}},
	}

	resp, err := s.HybridSearch(authlib.WithAuthInfo(t.Context(), caller), &resourcepb.HybridSearchRequest{Key: key, Query: "q"})

	require.Nil(t, resp)
	res := rpcErrorResult(t, err)
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	require.Equal(t, int32(http.StatusForbidden), res.GetCode())
	require.Contains(t, res.GetMessage(), key.Group+"/"+key.Resource+":get")
	require.Nil(t, index.gotReq, "the preflight must reject before the index is queried")
}
