package router

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	"github.com/grafana/dskit/services"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apidiscoveryv2 "k8s.io/api/apidiscovery/v2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/endpoints/request"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
	"github.com/grafana/grafana/apps/custom/pkg/manifests"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	v3 "github.com/grafana/grafana/pkg/plugins/backendplugin/v3"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

func testCustomAPI(namespace, name string) customv0alpha1.CustomAPI {
	return customv0alpha1.CustomAPI{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       customv0alpha1.CustomAPISpec{Title: "Inventory"},
	}
}

func testCustomKind(namespace, api, kind, resource string) customv0alpha1.CustomKind {
	return customv0alpha1.CustomKind{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: manifests.KindName(api, resource)},
		Spec: customv0alpha1.CustomKindSpec{
			Api: api, Kind: kind, Resource: resource,
			Versions: []customv0alpha1.CustomKindKindVersion{{
				Name: manifests.Version,
				Schema: map[string]any{
					"type":       "object",
					"properties": map[string]any{"title": map[string]any{"type": "string"}},
				},
			}},
		},
	}
}

func newTestStoredCustomAPIs(t *testing.T, read func(context.Context, string) ([]customv0alpha1.CustomAPI, []customv0alpha1.CustomKind, error)) *storedCustomAPIs {
	t.Helper()
	c, err := newStoredCustomAPIs(PluginDependencies{Unified: &resource.MockResourceClient{}}, time.Minute)
	require.NoError(t, err)
	c.read = func(ctx context.Context, namespace string) (manifests.Definitions, error) {
		apis, kinds, err := read(ctx, namespace)
		return manifests.Definitions{APIs: apis, Kinds: kinds}, err
	}
	return c
}

func TestCustomAPIDiscoveryMatchesHandler(t *testing.T) {
	c := newTestStoredCustomAPIs(t, func(context.Context, string) ([]customv0alpha1.CustomAPI, []customv0alpha1.CustomKind, error) {
		return []customv0alpha1.CustomAPI{testCustomAPI("stacks-1", "inventory")},
			[]customv0alpha1.CustomKind{
				testCustomKind("stacks-1", "inventory", "Widget", "widgets"),
				testCustomKind("stacks-1", "inventory", "Gadget", "gadgets"),
			}, nil
	})
	backends, err := c.Backends(t.Context(), "stacks-1")
	require.NoError(t, err)
	require.Len(t, backends, 1)
	backend := backends[0]
	require.Equal(t, "inventory.stacks-1.x.grafana.app", backend.Group().Name)
	require.Equal(t, sourceCustomAPIs, backend.Source())

	handler, err := backend.Load(t.Context())
	require.NoError(t, err)
	t.Cleanup(handler.(destroyer).Destroy)
	req := httptest.NewRequest(http.MethodGet, "/apis", nil)
	req.Header.Set("Accept", aggregatedDiscoveryJSON)
	req = req.WithContext(identity.WithRequester(req.Context(), &identity.StaticRequester{
		Type: types.TypeUser, OrgID: 1, Namespace: "stacks-1",
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var served apidiscoveryv2.APIGroupDiscoveryList
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &served))

	var fromHandler *apidiscoveryv2.APIGroupDiscovery
	for i := range served.Items {
		if served.Items[i].Name == backend.Group().Name {
			fromHandler = &served.Items[i]
		}
	}
	require.NotNil(t, fromHandler, "the handler serves the group")
	synthesized, ok := backend.(DiscoveryProvider).Discovery()
	require.True(t, ok)
	require.Equal(t, fromHandler.Versions, synthesized.Versions)
}

func TestStoredCustomAPIsNamespaceAndMetricGroup(t *testing.T) {
	c := newTestStoredCustomAPIs(t, nil)
	ns, ok := c.Namespace("inventory.org-4.x.grafana.app")
	require.True(t, ok)
	require.Equal(t, "org-4", ns)
	for _, group := range []string{"custom.grafana.app", "x.grafana.app", "widgets.ext.grafana.app"} {
		_, ok := c.Namespace(group)
		require.False(t, ok, group)
	}
	// The whole suffix is owned: a name no group can have has no namespace.
	for _, group := range []string{"a.b.c.x.grafana.app", "inventory.x.grafana.app", "Bad.org-4.x.grafana.app"} {
		ns, ok := c.Namespace(group)
		require.True(t, ok, group)
		require.Empty(t, ns, group)
	}
	require.Equal(t, "custom.grafana.app", c.MetricGroup())
}

func TestStoredCustomAPIsSkipWhatCannotBeServed(t *testing.T) {
	c := newTestStoredCustomAPIs(t, func(context.Context, string) ([]customv0alpha1.CustomAPI, []customv0alpha1.CustomKind, error) {
		return []customv0alpha1.CustomAPI{testCustomAPI("stacks-1", "inventory"), testCustomAPI("stacks-1", "empty")},
			[]customv0alpha1.CustomKind{
				testCustomKind("stacks-1", "inventory", "Widget", "widgets"),
				testCustomKind("stacks-1", "missing", "Orphan", "orphans"),
			}, nil
	})
	backends, err := c.Backends(t.Context(), "stacks-1")
	require.NoError(t, err)
	require.Len(t, backends, 1, "an API without kinds and a kind without its API are left out")
}

// countingReads returns a definitions reader that answers with result and
// counts its calls.
type countingReads struct {
	mu    sync.Mutex
	calls int
	err   error
	kinds []customv0alpha1.CustomKind
}

func (r *countingReads) read(context.Context, string) ([]customv0alpha1.CustomAPI, []customv0alpha1.CustomKind, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	if r.err != nil {
		return nil, nil, r.err
	}
	return []customv0alpha1.CustomAPI{testCustomAPI("stacks-1", "inventory")}, r.kinds, nil
}

func (r *countingReads) set(err error, kinds ...customv0alpha1.CustomKind) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.err, r.kinds = err, kinds
}

func (r *countingReads) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

func TestStoredCustomAPIsCacheANamespaceForTheTTL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reads := &countingReads{kinds: []customv0alpha1.CustomKind{testCustomKind("stacks-1", "inventory", "Widget", "widgets")}}
		c := newTestStoredCustomAPIs(t, reads.read)
		c.ttl = time.Minute

		first, err := c.Backends(t.Context(), "stacks-1")
		require.NoError(t, err)
		_, err = c.Backends(t.Context(), "stacks-1")
		require.NoError(t, err)
		require.Equal(t, 1, reads.count(), "within the TTL, the cached groups are served")

		// After the TTL, the cached groups keep being served while one read
		// refreshes them.
		reads.set(nil, testCustomKind("stacks-1", "inventory", "Widget", "widgets"), testCustomKind("stacks-1", "inventory", "Gadget", "gadgets"))
		time.Sleep(time.Minute)
		stale, err := c.Backends(t.Context(), "stacks-1")
		require.NoError(t, err)
		require.Equal(t, first[0].Key(), stale[0].Key())
		synctest.Wait()
		require.Equal(t, 2, reads.count())
		fresh, err := c.Backends(t.Context(), "stacks-1")
		require.NoError(t, err)
		require.NotEqual(t, first[0].Key(), fresh[0].Key(), "a changed group gets a new key")

		// A failed refresh keeps the last groups read.
		reads.set(errors.New("storage unavailable"))
		time.Sleep(time.Minute)
		kept, err := c.Backends(t.Context(), "stacks-1")
		require.NoError(t, err)
		synctest.Wait()
		require.Equal(t, fresh[0].Key(), kept[0].Key())
	})
}

func TestStoredCustomAPIsFirstReadFailure(t *testing.T) {
	reads := &countingReads{err: errors.New("storage unavailable")}
	c := newTestStoredCustomAPIs(t, reads.read)
	_, err := c.Backends(t.Context(), "stacks-1")
	require.ErrorContains(t, err, "storage unavailable")
}

func TestStoredCustomAPIsRefreshBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		attempts := 0
		release := make(chan struct{})
		c := newTestStoredCustomAPIs(t, func(context.Context, string) ([]customv0alpha1.CustomAPI, []customv0alpha1.CustomKind, error) {
			attempts++
			if attempts == 1 {
				return []customv0alpha1.CustomAPI{testCustomAPI("stacks-1", "inventory")},
					[]customv0alpha1.CustomKind{testCustomKind("stacks-1", "inventory", "Widget", "widgets")}, nil
			}
			<-release
			return nil, nil, errors.New("storage unavailable")
		})
		first, err := c.Backends(t.Context(), "stacks-1")
		require.NoError(t, err)
		time.Sleep(c.ttl)
		burst := func() {
			for range 100 {
				got, err := c.Backends(t.Context(), "stacks-1")
				require.NoError(t, err)
				require.Equal(t, first, got)
			}
			synctest.Wait()
		}
		burst()
		require.Equal(t, 2, attempts, "all stale requests share the blocked refresh")
		burst()
		require.Equal(t, 2, attempts)
		close(release)
		synctest.Wait()
		burst()
		require.Equal(t, 2, attempts, "failed refreshes must not retry on every request")
		time.Sleep(c.ttl)
		burst()
		require.Equal(t, 3, attempts, "retry after the cooldown, retaining the last good snapshot")
	})
}

func TestWithCustomAPIs(t *testing.T) {
	base := noRoutesLoader{}
	cfg := func(ini string) *setting.Cfg {
		t.Helper()
		c, err := setting.NewCfgFromBytes([]byte(ini))
		require.NoError(t, err)
		return c
	}
	middleware := PluginDependencies{Features: featuremgmt.WithFeatures(featuremgmt.FlagGrafanaUseRouterMiddleware)}

	loader, err := WithCustomAPIs(t.Context(), cfg(""), middleware, nil, base)
	require.NoError(t, err)
	_, ok := loader.(customAPIsSource)
	require.False(t, ok, "off by default")

	loader, err = WithCustomAPIs(t.Context(), cfg("[router]\ncustom_apis_enabled = true"), middleware, nil, base)
	require.NoError(t, err)
	source, ok := loader.(customAPIsSource)
	require.True(t, ok)
	require.NotNil(t, source.CustomAPIs())
	backends, err := loader.Load(t.Context())
	require.NoError(t, err)
	require.Len(t, backends, 1, "the router serves custom.grafana.app itself")
	require.Equal(t, "custom.grafana.app", backends[0].Group().Name)
	require.Equal(t, sourceCustomAPIs, backends[0].Source())

	loader, err = WithCustomAPIs(t.Context(), cfg("[router]\ncustom_apis_enabled = true"), PluginDependencies{Features: featuremgmt.WithFeatures()}, nil, base)
	require.NoError(t, err)
	_, ok = loader.(customAPIsSource)
	require.False(t, ok, "Grafana serves them only in middleware mode")

	standalone := cfg("[router]\ncustom_apis_enabled = true")
	standalone.Target = []string{"router"}
	loader, err = WithCustomAPIs(t.Context(), standalone, PluginDependencies{Features: featuremgmt.WithFeatures()}, nil, base)
	require.NoError(t, err)
	_, ok = loader.(customAPIsSource)
	require.True(t, ok, "the standalone router serves them")
	backends, err = loader.Load(t.Context())
	require.NoError(t, err)
	require.Len(t, backends, 1)
	require.Equal(t, "custom.grafana.app", backends[0].Group().Name)

	_, err = WithCustomAPIs(t.Context(), cfg("[router]\ncustom_apis_enabled = true\ncustom_apis_ttl = -1s"), middleware, nil, base)
	require.ErrorContains(t, err, "custom_apis_ttl")
}

func TestCustomAPIsPreserveLoaderLifecycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg, err := setting.NewCfgFromBytes([]byte("[router]\ncustom_apis_enabled = true"))
		require.NoError(t, err)
		features := featuremgmt.WithFeatures(featuremgmt.FlagGrafanaUseRouterMiddleware)
		remote := newSourcesLoader(SourcesLoaderOptions{})
		base := newOverlayLoader(noRoutesLoader{}, remote)
		loader, err := WithCustomAPIs(t.Context(), cfg, PluginDependencies{Features: features}, nil, base)
		require.NoError(t, err)
		router, err := ProvideGrafanaRouter(cfg, nil)
		require.NoError(t, err)
		svc, err := ProvideService(cfg, features, loader, prometheus.NewRegistry(), router)
		require.NoError(t, err)
		svc.SetUpstream(&fakeEmbeddedAPIServer{groups: []string{"legacy.grafana.app"}, status: http.StatusOK})
		require.NoError(t, services.StartAndAwaitRunning(t.Context(), svc))
		t.Cleanup(func() { require.NoError(t, services.StopAndAwaitTerminated(context.WithoutCancel(t.Context()), svc)) })
		synctest.Wait()
		require.Equal(t, services.Running, remote.State())
		require.Equal(t, services.Running, base.State())
		require.Equal(t, base.sourceStatuses(), loader.(loaderStatus).sourceStatuses())
		require.Equal(t, base.durations(), loader.(loaderDurations).durations())
		require.NoError(t, services.StopAndAwaitTerminated(t.Context(), svc))
		require.Equal(t, services.Terminated, remote.State())
	})
}

func TestCustomAPISnapshotRefreshRetiresWatches(t *testing.T) {
	for _, change := range []string{"unchanged", "removed", "changed", "read failure"} {
		t.Run(change, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				widget := testCustomKind("stacks-1", "inventory", "Widget", "widgets")
				reads := &countingReads{kinds: []customv0alpha1.CustomKind{widget}}
				c := newTestStoredCustomAPIs(t, reads.read)
				r := NewGrafanaRouter(staticLoader{}, nil)
				r.SetCustomAPIs(c, CustomAPILimits{})
				require.NoError(t, r.reconcile(t.Context()))
				backends, err := c.Backends(t.Context(), "stacks-1")
				require.NoError(t, err)
				backend := newNSBackend(backends[0].Group().Name, backends[0].Key())
				loaded, err := r.customAPIHandlers.get(t.Context(), backend)
				require.NoError(t, err)
				h := backend.handler(0)
				h.block = make(chan struct{})
				done := make(chan struct{})
				go func() {
					r.HandleFunc(httptest.NewRecorder(), newRequestAs(http.MethodGet,
						"/apis/"+backend.Group().Name+"/v0alpha1/namespaces/stacks-1/widgets?watch=true", userIn1))
					close(done)
				}()
				synctest.Wait()
				require.Equal(t, int64(1), h.hits.Load())
				switch change {
				case "removed":
					reads.set(nil)
				case "changed":
					reads.set(nil, widget, testCustomKind("stacks-1", "inventory", "Gadget", "gadgets"))
				case "read failure":
					reads.set(errors.New("unavailable"))
				}
				time.Sleep(c.ttl)
				// Root discovery is enough to refresh the namespace; no request to
				// the changed group is needed to end its watch.
				r.HandleFunc(httptest.NewRecorder(), newRequestAs(http.MethodGet, "/apis", userIn1))
				synctest.Wait()
				retired := change == "removed" || change == "changed"
				require.Equal(t, retired, h.destroyed.Load())
				require.Equal(t, retired, loaded.watches.Err() != nil)
				if retired {
					select {
					case <-done:
					default:
						t.Error("watch did not end")
					}
					_, err := r.customAPIHandlers.get(t.Context(), backend)
					require.ErrorIs(t, err, errCustomAPIChanged, "an older lookup cannot reinstall the handler")
				}
				r.closeWatches()
				<-done
			})
		})
	}
}

func TestAuthorizeCustomAPI(t *testing.T) {
	viewer := &identity.StaticRequester{Type: types.TypeUser, OrgID: 1, Namespace: "stacks-1", OrgRole: types.RoleViewer}
	editor := &identity.StaticRequester{Type: types.TypeUser, OrgID: 1, Namespace: "stacks-1", OrgRole: types.RoleEditor}
	none := &identity.StaticRequester{Type: types.TypeUser, OrgID: 1, Namespace: "stacks-1", OrgRole: types.RoleNone}
	policy := &identity.StaticRequester{Type: types.TypeAccessPolicy, UserUID: "policy", Namespace: "stacks-1"}
	pluginPolicy := func(id string) *identity.StaticRequester {
		return &identity.StaticRequester{
			Type: types.TypeAccessPolicy, UserUID: id, Namespace: "stacks-1",
			AccessTokenClaims: &authn.Claims[authn.AccessTokenClaims]{Rest: authn.AccessTokenClaims{ServiceIdentity: v3.LocalServiceIdentity(id)}},
		}
	}
	owner := pluginPolicy("test-delegate-app")
	_, service := identity.WithServiceIdentity(t.Context(), 1)
	widgets := "/apis/inventory.stacks-1.x.grafana.app/v0alpha1/namespaces/stacks-1/widgets"
	runtime := types.RoleEditor

	for _, tc := range []struct {
		name      string
		writeRole types.RoleType
		owner     string
		requester identity.Requester
		method    string
		path      string
		want      bool
	}{
		{"a viewer lists", runtime, "", viewer, http.MethodGet, widgets, true},
		{"a viewer watches", runtime, "", viewer, http.MethodGet, widgets + "?watch=true", true},
		{"a viewer can't create", runtime, "", viewer, http.MethodPost, widgets, false},
		{"an editor creates", runtime, "", editor, http.MethodPost, widgets, true},
		{"an editor deletes", runtime, "", editor, http.MethodDelete, widgets + "/first", true},
		{"no basic role can't read", runtime, "", none, http.MethodGet, widgets, false},
		{"no basic role reads discovery", runtime, "", none, http.MethodGet, "/apis/inventory.stacks-1.x.grafana.app/v0alpha1", true},
		{"an access policy can't read", runtime, "", policy, http.MethodGet, widgets, false},
		{"Grafana's service identity writes", runtime, "", service, http.MethodPost, widgets, true},
		{"the owning plugin reads", runtime, "test-delegate-app", owner, http.MethodGet, widgets, true},
		{"the owning plugin writes", runtime, "test-delegate-app", owner, http.MethodPost, widgets, true},
		{"the owning plugin deletes", runtime, "test-delegate-app", owner, http.MethodDelete, widgets + "/first", true},
		{"another plugin can't read", runtime, "test-delegate-app", pluginPolicy("other-app"), http.MethodGet, widgets, false},
		{"a plugin can't use an API it doesn't own", runtime, "", owner, http.MethodGet, widgets, false},
		{"another access policy can't read an owned API", runtime, "test-delegate-app", policy, http.MethodGet, widgets, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			info, err := utils.NewRequestInfo(req)
			require.NoError(t, err)
			req = req.WithContext(request.WithRequestInfo(identity.WithRequester(req.Context(), tc.requester), info))
			served := false
			h := &customAPIAuthorizedHandler{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served = true }), writeRole: tc.writeRole, owner: tc.owner}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			require.Equal(t, tc.want, served)
			if !tc.want {
				require.Equal(t, http.StatusForbidden, rec.Code)
			}
		})
	}
}

func TestStoredCustomAPIsReadsHaveADeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newTestStoredCustomAPIs(t, func(ctx context.Context, _ string) ([]customv0alpha1.CustomAPI, []customv0alpha1.CustomKind, error) {
			<-ctx.Done() // storage that never answers
			return nil, nil, context.Cause(ctx)
		})
		result := make(chan error)
		go func() {
			_, err := c.Backends(t.Context(), "stacks-1")
			result <- err
		}()
		synctest.Wait()
		time.Sleep(customAPIReadTimeout)
		require.ErrorIs(t, <-result, context.DeadlineExceeded)

		// The namespace can be read again once storage answers.
		c.read = func(context.Context, string) (manifests.Definitions, error) { return manifests.Definitions{}, nil }
		_, err := c.Backends(t.Context(), "stacks-1")
		require.NoError(t, err)
	})
}

func TestStoredCustomAPIsColdReadStopsWaitingForItsCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		c := newTestStoredCustomAPIs(t, func(context.Context, string) ([]customv0alpha1.CustomAPI, []customv0alpha1.CustomKind, error) {
			<-release
			return nil, nil, nil
		})
		ctx, cancel := context.WithCancel(t.Context())
		result := make(chan error)
		go func() {
			_, err := c.Backends(ctx, "stacks-1")
			result <- err
		}()
		synctest.Wait()
		cancel()
		require.ErrorIs(t, <-result, context.Canceled, "a caller that leaves does not wait for the read")
		close(release)
		synctest.Wait()
	})
}

func TestCustomAPISearchEndpointOptOut(t *testing.T) {
	c := newTestStoredCustomAPIs(t, func(context.Context, string) ([]customv0alpha1.CustomAPI, []customv0alpha1.CustomKind, error) {
		widgets := testCustomKind("stacks-1", "inventory", "Widget", "widgets")
		widgets.Spec.Search = &customv0alpha1.CustomKindKindSearch{Endpoint: new(false)}
		return []customv0alpha1.CustomAPI{testCustomAPI("stacks-1", "inventory")},
			[]customv0alpha1.CustomKind{widgets, testCustomKind("stacks-1", "inventory", "Gadget", "gadgets")}, nil
	})
	backends, err := c.Backends(t.Context(), "stacks-1")
	require.NoError(t, err)
	require.Len(t, backends, 1)
	handler, err := backends[0].Load(t.Context())
	require.NoError(t, err)
	t.Cleanup(handler.(destroyer).Destroy)

	req := httptest.NewRequest(http.MethodGet, "/openapi/v3/apis/inventory.stacks-1.x.grafana.app/v0alpha1", nil)
	req = req.WithContext(identity.WithRequester(req.Context(), &identity.StaticRequester{
		Type: types.TypeUser, OrgID: 1, Namespace: "stacks-1",
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var doc struct {
		Paths map[string]json.RawMessage `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &doc))

	const prefix = "/apis/inventory.stacks-1.x.grafana.app/v0alpha1/namespaces/{namespace}/"
	assert.NotContains(t, doc.Paths, prefix+"widgets/search")
	assert.Contains(t, doc.Paths, prefix+"widgets")
	assert.Contains(t, doc.Paths, prefix+"gadgets/search")
}
