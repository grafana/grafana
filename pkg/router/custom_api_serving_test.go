package router

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/stretchr/testify/require"
	apidiscoveryv2 "k8s.io/api/apidiscovery/v2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/kube-openapi/pkg/handler3"
)

// Namespace groups in these tests are <name>.<namespace>.ns.test.
const (
	nsGroupSuffix = ".ns.test"
	nsGroup       = "inventory.stacks-1" + nsGroupSuffix
	nsPath        = "/apis/" + nsGroup + "/v1"
)

// fakeCustomAPIs serves the backends set per namespace, and counts the
// reads of each namespace.
type fakeCustomAPIs struct {
	mu       sync.Mutex
	backends map[string][]Backend
	errs     map[string]error
	reads    map[string]int
}

func newFakeCustomAPIs() *fakeCustomAPIs {
	return &fakeCustomAPIs{backends: map[string][]Backend{}, errs: map[string]error{}, reads: map[string]int{}}
}

func (f *fakeCustomAPIs) Namespace(group string) (string, bool) {
	rest, ok := strings.CutSuffix(group, nsGroupSuffix)
	if !ok {
		return "", false
	}
	// The fake owns the whole suffix, as the stored definitions do: a name
	// no group can have is owned, with no namespace.
	_, namespace, ok := strings.Cut(rest, ".")
	if !ok || strings.Contains(namespace, ".") {
		return "", true
	}
	return namespace, true
}

func (f *fakeCustomAPIs) Backends(_ context.Context, namespace string) ([]Backend, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads[namespace]++
	if err := f.errs[namespace]; err != nil {
		return nil, err
	}
	return f.backends[namespace], nil
}

func (f *fakeCustomAPIs) MetricGroup() string { return "ns.test" }

func (f *fakeCustomAPIs) set(namespace string, backends ...Backend) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.backends[namespace] = backends
}

func (f *fakeCustomAPIs) readsOf(namespace string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads[namespace]
}

// nsBackend is a namespace group's backend. Its handlers count requests and
// record whether they were destroyed.
type nsBackend struct {
	key   string
	group metav1.APIGroup
	loads atomic.Int64
	fail  error
	gate  chan struct{} // when set, loads wait for it to close

	mu       sync.Mutex
	handlers []*nsHandler
}

type nsHandler struct {
	hits      atomic.Int64
	destroyed atomic.Bool
	block     chan struct{} // when set, requests wait for it to close
}

func (h *nsHandler) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	h.hits.Add(1)
	if h.block != nil {
		select {
		case <-h.block:
		case <-req.Context().Done():
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{}`))
}

func (h *nsHandler) Destroy() { h.destroyed.Store(true) }

func newNSBackend(group, key string) *nsBackend {
	return &nsBackend{key: key, group: testAPIGroup(group, "v1")}
}

func (b *nsBackend) Key() string            { return b.key }
func (b *nsBackend) Source() string         { return "test" }
func (b *nsBackend) Group() metav1.APIGroup { return b.group }

func (b *nsBackend) Load(context.Context) (http.Handler, error) {
	b.loads.Add(1)
	if b.gate != nil {
		<-b.gate
	}
	if b.fail != nil {
		return nil, b.fail
	}
	h := &nsHandler{}
	b.mu.Lock()
	b.handlers = append(b.handlers, h)
	b.mu.Unlock()
	return h, nil
}

func (b *nsBackend) handler(i int) *nsHandler {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.handlers[i]
}

func (b *nsBackend) GroupDefinition() (manifest.GroupDefinition, bool) {
	return testGroupDefinition(&app.ManifestData{AppName: "inventory", Group: b.group.Name, PreferredVersion: "v1",
		Versions: []app.ManifestVersion{{Name: "v1", Served: true}}}), true
}

func (b *nsBackend) Discovery() (apidiscoveryv2.APIGroupDiscovery, bool) {
	return apidiscoveryv2.APIGroupDiscovery{
		ObjectMeta: metav1.ObjectMeta{Name: b.group.Name},
		Versions: []apidiscoveryv2.APIVersionDiscovery{{Version: "v1", Freshness: apidiscoveryv2.DiscoveryFreshnessCurrent,
			Resources: []apidiscoveryv2.APIResourceDiscovery{{Resource: "widgets", Scope: apidiscoveryv2.ScopeNamespace}}}},
	}, true
}

type nsFixture struct {
	router  *GrafanaRouter
	apis    *fakeCustomAPIs
	backend *nsBackend
	shared  *visibilityBackend
}

// newNSFixture serves publicGroup from the loader and nsGroup in stacks-1.
func newNSFixture(t *testing.T, limits CustomAPILimits) *nsFixture {
	t.Helper()
	f := &nsFixture{apis: newFakeCustomAPIs(), backend: newNSBackend(nsGroup, "k1"), shared: newVisibilityBackend(publicGroup)}
	f.apis.set("stacks-1", f.backend)
	f.router = NewGrafanaRouter(staticLoader{backends: []Backend{f.shared}}, nil)
	f.router.SetCustomAPIs(f.apis, limits)
	require.NoError(t, f.router.reconcile(t.Context()))
	return f
}

func (f *nsFixture) serve(req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	f.router.HandleFunc(rec, req)
	return rec
}

var (
	userIn1Admin2 = &identity.StaticRequester{Type: types.TypeUser, UserUID: "admin", OrgID: 2, Namespace: "stacks-2", IsGrafanaAdmin: true}
)

func TestCustomAPIsServeOnlyTheirNamespace(t *testing.T) {
	for _, tc := range []struct {
		name      string
		requester identity.Requester
		path      string
		want      int
	}{
		{"a resource in the group's namespace", userIn1, nsPath + "/namespaces/stacks-1/widgets", http.StatusOK},
		{"group discovery", userIn1, "/apis/" + nsGroup, http.StatusOK},
		{"version discovery", userIn1, nsPath, http.StatusOK},
		{"a wildcard service identity", policyWildcard, nsPath + "/namespaces/stacks-1/widgets", http.StatusOK},
		{"another namespace's user", userIn2, "/apis/" + nsGroup, http.StatusNotFound},
		{"a Grafana admin in another namespace", userIn1Admin2, nsPath + "/namespaces/stacks-1/widgets", http.StatusNotFound},
		{"a user without a namespace", userWithoutNS, "/apis/" + nsGroup, http.StatusNotFound},
		{"a list across namespaces", userIn1, nsPath + "/widgets", http.StatusNotFound},
		{"another namespace in the path", policyWildcard, nsPath + "/namespaces/stacks-2/widgets", http.StatusNotFound},
		{"a group the namespace doesn't have", userIn1, "/apis/missing.stacks-1" + nsGroupSuffix, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newNSFixture(t, CustomAPILimits{})
			rec := f.serve(newRequestAs(http.MethodGet, tc.path, tc.requester))
			require.Equal(t, tc.want, rec.Code, rec.Body.String())
			if tc.want != http.StatusOK {
				require.Zero(t, f.backend.loads.Load(), "a request that isn't served must not load the group")
				return
			}
			require.Equal(t, int64(1), f.backend.handler(0).hits.Load())
		})
	}
}

func TestCustomAPIsMalformedNamesAreHidden(t *testing.T) {
	for _, path := range []string{
		"/apis/inventory" + nsGroupSuffix + "/v1/namespaces/stacks-1/widgets",
		"/apis/a.b.stacks-1" + nsGroupSuffix + "/v1/namespaces/stacks-1/widgets",
		"/apis/a.b.stacks-1" + nsGroupSuffix,
		"/openapi/v3/apis/inventory" + nsGroupSuffix + "/v1",
	} {
		t.Run(path, func(t *testing.T) {
			f := newNSFixture(t, CustomAPILimits{})
			var fellBack atomic.Bool
			f.router.unregisteredGroupHandler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				fellBack.Store(true)
				w.WriteHeader(http.StatusTeapot)
			})
			rec := f.serve(newRequestAs(http.MethodGet, path, policyWildcard))
			require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
			require.False(t, fellBack.Load(), "a name under the owned suffix never reaches the fallback")
			require.Zero(t, f.apis.readsOf(""), "a malformed name never reads a namespace")
		})
	}
}

func TestCustomAPIsAreNotReadForOtherNamespaces(t *testing.T) {
	f := newNSFixture(t, CustomAPILimits{})
	rec := f.serve(newRequestAs(http.MethodGet, "/apis/"+nsGroup, userIn2))
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Zero(t, f.apis.readsOf("stacks-1"), "another namespace's request must not read the group's namespace")
}

func TestCustomAPIsUnavailableWhenTheirNamespaceCannotBeRead(t *testing.T) {
	f := newNSFixture(t, CustomAPILimits{})
	f.apis.errs["stacks-1"] = errors.New("storage unavailable")
	rec := f.serve(newRequestAs(http.MethodGet, nsPath+"/namespaces/stacks-1/widgets", userIn1))
	require.Equal(t, http.StatusServiceUnavailable, rec.Code, "a read failure must not look like a deleted group")

	// Root discovery leaves them out, and still lists every other group.
	rec = f.serve(newRequestAs(http.MethodGet, "/apis", userIn1))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, withDiscovery(publicGroup), apiGroupNames(t, rec))
}

func TestCustomAPIsListedForTheirNamespace(t *testing.T) {
	f := newNSFixture(t, CustomAPILimits{})
	for _, tc := range []struct {
		name      string
		requester identity.Requester
		want      []string
	}{
		{"a user in the namespace", userIn1, []string{nsGroup, publicGroup}},
		{"a user in another namespace", userIn2, []string{publicGroup}},
		{"a wildcard service identity", policyWildcard, []string{publicGroup}},
		{"a user without a namespace", userWithoutNS, []string{publicGroup}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := f.serve(newRequestAs(http.MethodGet, "/apis", tc.requester))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Equal(t, "private", rec.Header().Get("Cache-Control"))
			require.Equal(t, withDiscovery(tc.want...), apiGroupNames(t, rec))

			req := newRequestAs(http.MethodGet, "/apis", tc.requester)
			req.Header.Set("Accept", aggregatedDiscoveryJSON)
			rec = f.serve(req)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Equal(t, "private", rec.Header().Get("Cache-Control"))
			var aggregated apidiscoveryv2.APIGroupDiscoveryList
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &aggregated))
			names := make([]string, 0, len(aggregated.Items))
			for _, g := range aggregated.Items {
				names = append(names, g.Name)
			}
			require.Equal(t, withDiscovery(tc.want...), names)

			rec = f.serve(newRequestAs(http.MethodGet, "/openapi/v3", tc.requester))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			var index handler3.OpenAPIV3Discovery
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &index))
			_, listed := index.Paths["apis/"+nsGroup+"/v1"]
			require.Equal(t, len(tc.want) == 2, listed)

			rec = f.serve(newRequestAs(http.MethodGet, manifestDiscoveryList, tc.requester))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Equal(t, len(tc.want) == 2, strings.Contains(rec.Body.String(), `"name":"`+nsGroup+`"`))

			rec = f.serve(newRequestAs(http.MethodGet, manifestDiscoveryGroups+nsGroup, tc.requester))
			if len(tc.want) == 2 {
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			} else {
				require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
			}
		})
	}
	require.Zero(t, f.backend.loads.Load(), "listing a group must not load it")
}

func TestCustomAPIsHiddenByTheNamespaceFilter(t *testing.T) {
	f := newNSFixture(t, CustomAPILimits{})
	namespaces := &fakeNamespaceGroups{installed: map[string][]string{"stacks-1": {publicGroup}}}
	require.NoError(t, f.router.SetGroupVisibility(nil, namespaces))
	f.router.SetCustomAPIs(f.apis, CustomAPILimits{})

	rec := f.serve(newRequestAs(http.MethodGet, "/apis", userIn1))
	require.Equal(t, withDiscovery(publicGroup), apiGroupNames(t, rec))
	rec = f.serve(newRequestAs(http.MethodGet, nsPath+"/namespaces/stacks-1/widgets", userIn1))
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestCustomAPIsOpenAPIIsPrivate(t *testing.T) {
	f := newNSFixture(t, CustomAPILimits{})
	rec := f.serve(newRequestAs(http.MethodGet, "/openapi/v3/apis/"+nsGroup+"/v1?hash=k1", userIn1))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "private", rec.Header().Get("Cache-Control"))
	_, cached := f.router.openapiDocs.Load(nsGroup + "/v1")
	require.False(t, cached)

	rec = f.serve(newRequestAs(http.MethodGet, "/openapi/v3/apis/"+nsGroup+"/v1", userIn2))
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestCustomAPIsRecordedUnderTheirMetricGroup(t *testing.T) {
	f := newNSFixture(t, CustomAPILimits{})
	label, ok := f.router.customAPIMetricGroup(nsGroup)
	require.True(t, ok)
	require.Equal(t, "ns.test", label)
	_, ok = f.router.customAPIMetricGroup(publicGroup)
	require.False(t, ok)
}

func TestCustomAPIHandlersReloadWhenTheKeyChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newNSFixture(t, CustomAPILimits{})
		get := func() int {
			return f.serve(newRequestAs(http.MethodGet, nsPath+"/namespaces/stacks-1/widgets", userIn1)).Code
		}
		require.Equal(t, http.StatusOK, get())
		require.Equal(t, http.StatusOK, get())
		require.Equal(t, int64(1), f.backend.loads.Load(), "a handler is reused while its key is unchanged")

		changed := newNSBackend(nsGroup, "k2")
		f.apis.set("stacks-1", changed)
		require.Equal(t, http.StatusOK, get())
		require.Equal(t, int64(1), changed.loads.Load())
		synctest.Wait()
		require.True(t, f.backend.handler(0).destroyed.Load(), "the replaced handler is destroyed once drained")
	})
}

func TestCustomAPIHandlerWatchEndsWhenReplaced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newNSFixture(t, CustomAPILimits{})
		// Load the handler, then block its next request, a watch.
		require.Equal(t, http.StatusOK, f.serve(newRequestAs(http.MethodGet, nsPath+"/namespaces/stacks-1/widgets", userIn1)).Code)
		h := f.backend.handler(0)
		h.block = make(chan struct{})

		done := make(chan *httptest.ResponseRecorder)
		go func() {
			done <- f.serve(newRequestAs(http.MethodGet, nsPath+"/namespaces/stacks-1/widgets?watch=true", userIn1))
		}()
		synctest.Wait()
		require.Equal(t, int64(2), h.hits.Load())

		f.apis.set("stacks-1", newNSBackend(nsGroup, "k2"))
		require.Equal(t, http.StatusOK, f.serve(newRequestAs(http.MethodGet, nsPath+"/namespaces/stacks-1/widgets", userIn1)).Code)
		<-done
		synctest.Wait()
		require.True(t, h.destroyed.Load())
	})
}

func TestCustomAPIHandlersEvictIdleAndExcess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newNSFixture(t, CustomAPILimits{MaxHandlers: 1, Idle: time.Minute})
		now := time.Now()
		f.router.customAPIHandlers.now = func() time.Time { return now }
		other := newNSBackend("other.stacks-1"+nsGroupSuffix, "o1")
		f.apis.set("stacks-1", f.backend, other)

		require.Equal(t, http.StatusOK, f.serve(newRequestAs(http.MethodGet, nsPath+"/namespaces/stacks-1/widgets", userIn1)).Code)
		require.Equal(t, http.StatusOK, f.serve(newRequestAs(http.MethodGet, "/apis/other.stacks-1"+nsGroupSuffix+"/v1/namespaces/stacks-1/widgets", userIn1)).Code)
		synctest.Wait()
		require.True(t, f.backend.handler(0).destroyed.Load(), "past MaxHandlers, the least recently used handler is retired")
		require.Equal(t, 1, f.router.customAPIHandlers.stats().Handlers)

		now = now.Add(2 * time.Minute)
		require.Equal(t, http.StatusOK, f.serve(newRequestAs(http.MethodGet, nsPath+"/namespaces/stacks-1/widgets", userIn1)).Code)
		synctest.Wait()
		require.True(t, other.handler(0).destroyed.Load(), "an idle handler is retired")
	})
}

func TestCustomAPIHandlersKeepHandlersServingWatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newNSFixture(t, CustomAPILimits{MaxHandlers: 2, Idle: time.Minute})
		now := time.Now()
		f.router.customAPIHandlers.now = func() time.Time { return now }
		other := newNSBackend("other.stacks-1"+nsGroupSuffix, "o1")
		third := newNSBackend("third.stacks-1"+nsGroupSuffix, "t1")
		f.apis.set("stacks-1", f.backend, other, third)
		serve := func(group string) int {
			return f.serve(newRequestAs(http.MethodGet, "/apis/"+group+"/v1/namespaces/stacks-1/widgets", userIn1)).Code
		}

		// Start a watch on nsGroup, then load other.
		require.Equal(t, http.StatusOK, serve(nsGroup))
		watched := f.backend.handler(0)
		watched.block = make(chan struct{})
		done := make(chan *httptest.ResponseRecorder)
		go func() {
			done <- f.serve(newRequestAs(http.MethodGet, nsPath+"/namespaces/stacks-1/widgets?watch=true", userIn1))
		}()
		synctest.Wait()
		now = now.Add(time.Second)
		require.Equal(t, http.StatusOK, serve(other.group.Name))

		// Past MaxHandlers, the idle handler goes, though the watched one is
		// older.
		now = now.Add(time.Second)
		require.Equal(t, http.StatusOK, serve(third.group.Name))
		synctest.Wait()
		require.True(t, other.handler(0).destroyed.Load(), "an idle handler is evicted before a busy one")
		require.False(t, watched.destroyed.Load())

		// Long past Idle, a sweep keeps the handler while its watch runs.
		now = now.Add(10 * time.Minute)
		require.Equal(t, http.StatusOK, serve(third.group.Name))
		synctest.Wait()
		require.False(t, watched.destroyed.Load(), "a handler serving a watch is not idle")
		select {
		case <-done:
			t.Fatal("the watch ended")
		default:
		}

		// Once the watch ends, the handler is idle from that moment.
		close(watched.block)
		<-done
		now = now.Add(30 * time.Second)
		require.Equal(t, http.StatusOK, serve(third.group.Name))
		synctest.Wait()
		require.False(t, watched.destroyed.Load(), "idle time counts from the end of the last request")
		now = now.Add(2 * time.Minute)
		require.Equal(t, http.StatusOK, serve(third.group.Name))
		synctest.Wait()
		require.True(t, watched.destroyed.Load())
	})
}

func TestCustomAPIHandlersSharedLoadOutlivesItsFirstCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newNSFixture(t, CustomAPILimits{MaxConcurrentLoads: 1})
		// busy holds the only load slot until released.
		busy := newNSBackend("busy.stacks-1"+nsGroupSuffix, "b1")
		busy.gate = make(chan struct{})
		f.apis.set("stacks-1", f.backend, busy)
		handlers := f.router.customAPIHandlers

		go func() { _, _ = handlers.get(t.Context(), busy) }()
		synctest.Wait()

		// Two requests for nsGroup share one load waiting for the slot. The
		// first gives up; the second must still get the handler.
		first, cancel := context.WithCancel(t.Context())
		firstErr := make(chan error)
		go func() {
			_, err := handlers.get(first, f.backend)
			firstErr <- err
		}()
		synctest.Wait()
		second := make(chan error)
		go func() {
			h, err := handlers.get(t.Context(), f.backend)
			if err == nil && h == nil {
				err = errors.New("no handler")
			}
			second <- err
		}()
		synctest.Wait()

		cancel()
		require.ErrorIs(t, <-firstErr, context.Canceled, "the caller that gave up gets its own error")
		close(busy.gate)
		require.NoError(t, <-second, "the other caller still gets the shared load")
		require.Equal(t, int64(1), f.backend.loads.Load(), "the group is loaded once")
	})
}

func TestCustomAPIHandlersExpireFailuresWithoutSuccessfulLoads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := newCustomAPIHandlers(DefaultCustomAPILimits)
		for _, key := range []string{"first", "second", "third"} {
			b := newNSBackend(nsGroup, key)
			b.fail = errors.New("cannot load")
			_, err := cache.get(t.Context(), b)
			require.ErrorIs(t, err, errLoadFailed)
			require.Len(t, cache.failures, 1, "expired fingerprints must be removed even when every load fails")
			time.Sleep(time.Minute)
		}
	})
}

func TestCustomAPIHandlersRememberLoadFailures(t *testing.T) {
	f := newNSFixture(t, CustomAPILimits{LoadRetry: time.Minute})
	now := time.Now()
	f.router.customAPIHandlers.now = func() time.Time { return now }
	f.backend.fail = errors.New("invalid manifest")
	get := func() int {
		return f.serve(newRequestAs(http.MethodGet, nsPath+"/namespaces/stacks-1/widgets", userIn1)).Code
	}
	require.Equal(t, http.StatusServiceUnavailable, get())
	require.Equal(t, http.StatusServiceUnavailable, get())
	require.Equal(t, int64(1), f.backend.loads.Load(), "a failed load is not retried before LoadRetry")

	f.backend.fail = nil
	now = now.Add(2 * time.Minute)
	require.Equal(t, http.StatusOK, get())
	require.Equal(t, int64(2), f.backend.loads.Load())
}

func TestWithoutCustomAPIsNothingChanges(t *testing.T) {
	r := NewGrafanaRouter(staticLoader{backends: []Backend{newVisibilityBackend(publicGroup)}}, nil)
	require.NoError(t, r.reconcile(t.Context()))
	require.False(t, r.visibilityScoped)
	_, ok := r.customAPI(nsGroup)
	require.False(t, ok)
	rec := httptest.NewRecorder()
	r.HandleFunc(rec, newRequestAs(http.MethodGet, "/apis", userIn1))
	require.Empty(t, rec.Header().Get("Cache-Control"))
}

type blockedCustomAPIBackend struct {
	*nsBackend
	started chan struct{}
	resume  chan struct{}
}

func (b *blockedCustomAPIBackend) Load(ctx context.Context) (http.Handler, error) {
	close(b.started)
	<-b.resume
	return b.nsBackend.Load(ctx)
}

func TestCustomAPIHandlerLoadCannotOutliveSnapshot(t *testing.T) {
	for _, change := range []string{"removed", "replaced", "shutdown"} {
		t.Run(change, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, err := newStoredCustomAPIs(PluginDependencies{}, time.Minute)
				require.NoError(t, err)
				r := NewGrafanaRouter(staticLoader{}, nil)
				r.SetCustomAPIs(c, CustomAPILimits{})
				group := "inventory.stacks-1.x.grafana.app"
				b := &blockedCustomAPIBackend{nsBackend: newNSBackend(group, "old"), started: make(chan struct{}), resume: make(chan struct{})}
				publish := func(backends ...Backend) {
					c.cache.Add("stacks-1", &storedNamespace{backends: backends, readAt: time.Now()})
					c.onChange(t.Context(), "stacks-1", backends)
				}
				publish(b)
				done := make(chan error, 1)
				go func() { _, err := r.customAPIHandlers.get(t.Context(), b); done <- err }()
				<-b.started
				switch change {
				case "removed":
					publish()
				case "replaced":
					next := newNSBackend(group, "new")
					publish(next)
					_, err := r.customAPIHandlers.get(t.Context(), next)
					require.NoError(t, err)
				case "shutdown":
					r.closeWatches()
				}
				close(b.resume)
				require.ErrorIs(t, <-done, errCustomAPIChanged)
				require.True(t, b.handler(0).destroyed.Load())
				if change == "replaced" {
					require.Equal(t, "new", r.customAPIHandlers.entries[group].key)
				} else {
					require.Zero(t, r.customAPIHandlers.stats().Handlers)
				}
				r.closeWatches()
			})
		})
	}
}

func TestCustomAPIDeletedGroupRetiresHandlerOnLookup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newNSFixture(t, CustomAPILimits{})
		path := nsPath + "/namespaces/stacks-1/widgets"
		require.Equal(t, http.StatusOK, f.serve(newRequestAs(http.MethodGet, path, userIn1)).Code)
		f.apis.set("stacks-1")
		require.Equal(t, http.StatusNotFound, f.serve(newRequestAs(http.MethodGet, path, userIn1)).Code)
		synctest.Wait()
		require.True(t, f.backend.handler(0).destroyed.Load())
	})
}

// The standalone router authenticates the access token itself and serves the
// runtime groups ahead of the single-tenant fallback, which gets only the
// groups the router doesn't serve.
func TestCustomAPIsServedByTheStandaloneRouter(t *testing.T) {
	f := newNSFixture(t, CustomAPILimits{})
	viewer := &identity.StaticRequester{Type: types.TypeUser, UserUID: "viewer", OrgID: 1, OrgRole: types.RoleViewer, Namespace: "stacks-1"}
	f.router.authn = tokenAuthenticatorFunc(func(context.Context, string) (identity.Requester, error) {
		return viewer, nil
	})
	var fallback []string
	f.router.unregisteredGroupHandler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		fallback = append(fallback, req.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"kind":"APIGroupList","apiVersion":"v1","groups":[{"name":"stack.grafana.app","versions":[{"groupVersion":"stack.grafana.app/v1","version":"v1"}]}]}`))
	})
	request := func(path string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set(accessTokenHeader, "token")
		return req
	}

	rec := f.serve(request(nsPath + "/namespaces/stacks-1/widgets"))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, int64(1), f.backend.handler(0).hits.Load())
	require.Empty(t, fallback, "the router serves its runtime groups itself")

	rec = f.serve(request("/apis/stack.grafana.app/v1/namespaces/stacks-1/things"))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, []string{"/apis/stack.grafana.app/v1/namespaces/stacks-1/things"}, fallback, "other groups go to the stack")

	rec = f.serve(request("/apis"))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "private", rec.Header().Get("Cache-Control"))
	var list metav1.APIGroupList
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
	names := make([]string, 0, len(list.Groups))
	for _, g := range list.Groups {
		names = append(names, g.Name)
	}
	require.Contains(t, names, nsGroup, "listed for callers in its namespace")
	require.Contains(t, names, "stack.grafana.app", "the stack's groups are kept")
}

// A load that hangs holds its slot. A request queued behind it must give up
// after LoadTimeout, and the backend it was loading must not be remembered as
// failed, since its load never started.
func TestCustomAPIHandlersGiveUpWaitingForASlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newNSFixture(t, CustomAPILimits{MaxConcurrentLoads: 1, LoadTimeout: time.Minute})
		busy := newNSBackend("busy.stacks-1"+nsGroupSuffix, "b1")
		busy.gate = make(chan struct{})
		f.apis.set("stacks-1", f.backend, busy)
		handlers := f.router.customAPIHandlers

		go func() { _, _ = handlers.get(t.Context(), busy) }()
		synctest.Wait()

		waiting := make(chan error)
		go func() {
			_, err := handlers.get(t.Context(), f.backend)
			waiting <- err
		}()
		synctest.Wait()
		time.Sleep(time.Minute)
		require.ErrorIs(t, <-waiting, errLoadFailed)
		require.Zero(t, f.backend.loads.Load(), "the load never started")

		close(busy.gate)
		synctest.Wait()
		_, err := handlers.get(t.Context(), f.backend)
		require.NoError(t, err, "the timeout was not remembered as a failure of the backend")
	})
}

// ctxTimingBackend records how long its build had left when it started.
type ctxTimingBackend struct {
	*nsBackend
	remaining chan time.Duration
}

func (b *ctxTimingBackend) Load(ctx context.Context) (http.Handler, error) {
	deadline, _ := ctx.Deadline()
	b.remaining <- time.Until(deadline)
	return b.nsBackend.Load(ctx)
}

// The time a load spent waiting for a slot must not come out of its build's
// time, or a build that waited long would fail on a window the queue used up,
// and that failure would be remembered for its backend.
func TestCustomAPIHandlersBuildGetsTheWholeTimeoutAfterWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const timeout = time.Minute
		f := newNSFixture(t, CustomAPILimits{MaxConcurrentLoads: 1, LoadTimeout: timeout})
		busy := newNSBackend("busy.stacks-1"+nsGroupSuffix, "b1")
		busy.gate = make(chan struct{})
		queued := &ctxTimingBackend{nsBackend: f.backend, remaining: make(chan time.Duration, 1)}
		f.apis.set("stacks-1", queued, busy)
		handlers := f.router.customAPIHandlers

		go func() { _, _ = handlers.get(t.Context(), busy) }()
		synctest.Wait()
		done := make(chan error)
		go func() {
			_, err := handlers.get(t.Context(), queued)
			done <- err
		}()
		synctest.Wait()

		time.Sleep(timeout - time.Second) // nearly all of the wait
		close(busy.gate)
		require.NoError(t, <-done)
		require.Equal(t, timeout, <-queued.remaining, "the build starts with a full timeout")
	})
}

// shiftingCustomAPIs answers the first read of a namespace with its backends
// and every later one with others, as a source does when it refreshes between
// two reads of one request.
type shiftingCustomAPIs struct {
	*fakeCustomAPIs
	others []Backend
	reads  atomic.Int64
}

func (s *shiftingCustomAPIs) Backends(ctx context.Context, namespace string) ([]Backend, error) {
	if s.reads.Add(1) > 1 {
		return s.others, nil
	}
	return s.fakeCustomAPIs.Backends(ctx, namespace)
}

// The agents index is built into the entry for the groups the caller saw. It
// must describe those groups, not the ones a second read of the source
// returns, or the entry would keep an index of other groups until its key
// changed.
func TestAgentsIndexDescribesTheGroupsItsEntryIsKeyedBy(t *testing.T) {
	f := newNSFixture(t, CustomAPILimits{})
	other := newNSBackend("other.stacks-1"+nsGroupSuffix, "k2")
	f.router.customAPIs = &shiftingCustomAPIs{fakeCustomAPIs: f.apis, others: []Backend{other}}
	require.NoError(t, f.router.SetGroupVisibility(nil, &fakeNamespaceGroups{installed: map[string][]string{}}))

	rec := f.serve(newRequestAs(http.MethodGet, discoveryAgentsMD, userIn1))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), nsGroup)
	require.NotContains(t, rec.Body.String(), "other.stacks-1")
}
