package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	apidiscoveryv2 "k8s.io/api/apidiscovery/v2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const splitGroup = "folder.grafana.app"

func splitVersionDiscovery(version, resource string) apidiscoveryv2.APIVersionDiscovery {
	return apidiscoveryv2.APIVersionDiscovery{
		Version:   version,
		Freshness: apidiscoveryv2.DiscoveryFreshnessCurrent,
		Resources: []apidiscoveryv2.APIResourceDiscovery{{
			Resource: resource, Scope: apidiscoveryv2.ScopeNamespace, Verbs: []string{"get", "list"},
			ResponseKind: &metav1.GroupVersionKind{Group: splitGroup, Version: version, Kind: "Folder"},
		}},
	}
}

func splitGroupVersions(versions ...string) metav1.APIGroup {
	group := metav1.APIGroup{Name: splitGroup}
	for _, v := range versions {
		group.Versions = append(group.Versions, metav1.GroupVersionForDiscovery{GroupVersion: splitGroup + "/" + v, Version: v})
	}
	group.PreferredVersion = group.Versions[0]
	return group
}

// servedBy answers every request with a header naming who served it, and
// counts them.
type servedBy struct {
	name   string
	status int
	calls  atomic.Int32
}

func (s *servedBy) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	s.calls.Add(1)
	w.Header().Set("X-Served-By", s.name)
	w.WriteHeader(s.status)
}

// splitEmbeddedServer is an embedded API server serving folder.grafana.app in
// v1 and v1beta1, as Grafana does.
func splitEmbeddedServer(served *servedBy) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != APIsPrefix {
			served.ServeHTTP(w, req)
			return
		}
		list := apidiscoveryv2.APIGroupDiscoveryList{
			TypeMeta: metav1.TypeMeta{Kind: "APIGroupDiscoveryList", APIVersion: "apidiscovery.k8s.io/v2"},
			Items: []apidiscoveryv2.APIGroupDiscovery{{
				ObjectMeta: metav1.ObjectMeta{Name: splitGroup},
				Versions:   []apidiscoveryv2.APIVersionDiscovery{splitVersionDiscovery("v1", "folders"), splitVersionDiscovery("v1beta1", "folders")},
			}},
		}
		w.Header().Set("Content-Type", aggregatedDiscoveryJSON)
		_ = json.NewEncoder(w).Encode(list)
	})
}

// discoveringBackend is a fakeBackend that knows its group's resources, as an
// aggregate backend does.
type discoveringBackend struct {
	fakeBackend
	discovery apidiscoveryv2.APIGroupDiscovery
}

func (b *discoveringBackend) Discovery() (apidiscoveryv2.APIGroupDiscovery, bool) {
	return b.discovery, true
}

// remoteFolders is a remote service serving folder.grafana.app in v1 only, as
// CAP does.
func remoteFolders(handler http.Handler, versions ...string) *discoveringBackend {
	discovery := apidiscoveryv2.APIGroupDiscovery{ObjectMeta: metav1.ObjectMeta{Name: splitGroup}}
	for _, v := range versions {
		discovery.Versions = append(discovery.Versions, splitVersionDiscovery(v, "remotefolders"))
	}
	return &discoveringBackend{
		fakeBackend: fakeBackend{group: splitGroupVersions(versions...), key: "remote", handler: handler},
		discovery:   discovery,
	}
}

func splitRouter(t *testing.T, remote Backend, embedded *servedBy) *GrafanaRouter {
	t.Helper()
	router := NewGrafanaRouter(newEmbeddedLoader(&mutableLoader{backends: []Backend{remote}}, embeddedUpstreamFor(splitEmbeddedServer(embedded))), nil)
	require.NoError(t, router.reconcile(t.Context()))
	return router
}

func serveSplit(router *GrafanaRouter, target, accept string) *httptest.ResponseRecorder {
	req := newAuthenticatedRequest(http.MethodGet, target, nil)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	router.HandleFunc(rec, req)
	return rec
}

func TestRequestedVersion(t *testing.T) {
	for _, tc := range []struct {
		path      string
		version   string
		groupRoot bool
	}{
		{path: "/apis/folder.grafana.app", groupRoot: true},
		{path: "/apis/folder.grafana.app/", groupRoot: true},
		{path: "/apis/folder.grafana.app/v1beta1", version: "v1beta1"},
		{path: "/apis/folder.grafana.app/v1beta1/", version: "v1beta1"},
		{path: "/apis/folder.grafana.app/v1beta1/namespaces/default/folders/abc", version: "v1beta1"},
		{path: "/openapi/v3/apis/folder.grafana.app/v1beta1", version: "v1beta1"},
		{path: "/apis"},
		{path: "/apis/"},
		{path: "/openapi/v3"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			version, groupRoot := requestedVersion(tc.path)
			require.Equal(t, tc.version, version)
			require.Equal(t, tc.groupRoot, groupRoot)
		})
	}
}

// A remote service serves only its own versions of a group: the embedded
// server keeps the others, as it did behind the kube-aggregator.
func TestRemoteServiceKeepsTheEmbeddedServersOtherVersions(t *testing.T) {
	remote := &servedBy{name: "remote", status: http.StatusOK}
	embedded := &servedBy{name: "embedded", status: http.StatusOK}
	router := splitRouter(t, markRemoteService(remoteFolders(remote, "v1")), embedded)

	t.Run("requests go to the backend that serves their version", func(t *testing.T) {
		for path, want := range map[string]string{
			"/apis/" + splitGroup + "/v1/namespaces/default/folders":          "remote",
			"/apis/" + splitGroup + "/v1beta1/namespaces/default/folders":     "embedded",
			"/apis/" + splitGroup + "/v1beta1/namespaces/default/folders/abc": "embedded",
			"/apis/" + splitGroup + "/v1beta1":                                "embedded",
			"/apis/" + splitGroup + "/v2/namespaces/default/folders":          "remote",
			"/openapi/v3/apis/" + splitGroup + "/v1beta1":                     "embedded",
			"/openapi/v3/apis/" + splitGroup + "/v1":                          "remote",
		} {
			rec := serveSplit(router, path, "")
			require.Equal(t, want, rec.Header().Get("X-Served-By"), path)
		}
	})

	t.Run("the group document lists both, the remote's preferred", func(t *testing.T) {
		rec := serveSplit(router, "/apis/"+splitGroup, "")
		require.Equal(t, http.StatusOK, rec.Code)
		require.Empty(t, rec.Header().Get("X-Served-By"), "the router answers it")
		require.NotEmpty(t, rec.Header().Get("ETag"))
		var group metav1.APIGroup
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &group))
		require.Equal(t, "APIGroup", group.Kind)
		require.Equal(t, splitGroupVersions("v1", "v1beta1"), metav1.APIGroup{Name: group.Name, Versions: group.Versions, PreferredVersion: group.PreferredVersion})
	})

	t.Run("root discovery lists both, each with its own resources", func(t *testing.T) {
		var list apidiscoveryv2.APIGroupDiscoveryList
		require.NoError(t, json.Unmarshal(serveSplit(router, APIsPrefix, aggregatedDiscoveryJSON).Body.Bytes(), &list))
		var versions []apidiscoveryv2.APIVersionDiscovery
		for _, item := range list.Items {
			if item.Name == splitGroup {
				versions = item.Versions
			}
		}
		require.Equal(t, []apidiscoveryv2.APIVersionDiscovery{splitVersionDiscovery("v1", "remotefolders"), splitVersionDiscovery("v1beta1", "folders")}, versions)

		var legacy metav1.APIGroupList
		require.NoError(t, json.Unmarshal(serveSplit(router, APIsPrefix, "application/json").Body.Bytes(), &legacy))
		for _, group := range legacy.Groups {
			if group.Name == splitGroup {
				require.Equal(t, splitGroupVersions("v1", "v1beta1"), group)
			}
		}
	})

	t.Run("the group is the remote's", func(t *testing.T) {
		entry := router.served[splitGroup]
		require.Equal(t, "test", entry.backend.Source())
		require.Equal(t, "remote+"+router.served[splitGroup].backend.(*versionSplitBackend).embedded.Key(), entry.backend.Key())
		_, scope := breakerStatus((*router.snapshot.Load())[splitGroup])
		require.Equal(t, "requests", scope.Scope)
	})
}

// A failing remote opens the group breaker, which the embedded server's
// versions bypass: it runs in this process.
func TestRemoteServiceBreakerLeavesTheEmbeddedVersions(t *testing.T) {
	remote := &servedBy{name: "remote", status: http.StatusServiceUnavailable}
	embedded := &servedBy{name: "embedded", status: http.StatusOK}
	router := splitRouter(t, markRemoteService(remoteFolders(remote, "v1")), embedded)

	for range breakerOpenAfter + 5 {
		require.Equal(t, http.StatusServiceUnavailable, serveSplit(router, "/apis/"+splitGroup+"/v1/namespaces/default/folders", "").Code)
	}
	require.Equal(t, int32(breakerOpenAfter), remote.calls.Load(), "the breaker opened")
	for range 3 {
		require.Equal(t, http.StatusOK, serveSplit(router, "/apis/"+splitGroup+"/v1beta1/namespaces/default/folders", "").Code)
	}
	require.Equal(t, int32(3), embedded.calls.Load())
}

func TestVersionSplitOnlyWhenNeeded(t *testing.T) {
	embedded := &servedBy{name: "embedded", status: http.StatusOK}

	t.Run("a remote serving every embedded version takes the group", func(t *testing.T) {
		remote := markRemoteService(remoteFolders(&servedBy{name: "remote", status: http.StatusOK}, "v1", "v1beta1"))
		router := splitRouter(t, remote, embedded)
		require.Same(t, remote.(remoteServiceBackend).wrappedBackend, router.served[splitGroup].backend.(remoteServiceBackend).wrappedBackend)
		require.Equal(t, "remote", serveSplit(router, "/apis/"+splitGroup+"/v1beta1/namespaces/default/folders", "").Header().Get("X-Served-By"))
	})

	t.Run("another source takes every version", func(t *testing.T) {
		remote := remoteFolders(&servedBy{name: "plugin", status: http.StatusOK}, "v1")
		router := splitRouter(t, remote, embedded)
		require.Same(t, Backend(remote), router.served[splitGroup].backend)
		require.Equal(t, "plugin", serveSplit(router, "/apis/"+splitGroup+"/v1beta1/namespaces/default/folders", "").Header().Get("X-Served-By"))
	})
}

// When the remote starts serving a version, it takes that version over.
func TestRemoteServiceTakesOverAVersionItStartsServing(t *testing.T) {
	remote := &servedBy{name: "remote", status: http.StatusOK}
	embedded := &servedBy{name: "embedded", status: http.StatusOK}
	base := &mutableLoader{backends: []Backend{markRemoteService(remoteFolders(remote, "v1"))}}
	router := NewGrafanaRouter(newEmbeddedLoader(base, embeddedUpstreamFor(splitEmbeddedServer(embedded))), nil)
	require.NoError(t, router.reconcile(t.Context()))
	path := "/apis/" + splitGroup + "/v1beta1/namespaces/default/folders"
	require.Equal(t, "embedded", serveSplit(router, path, "").Header().Get("X-Served-By"))

	both := remoteFolders(remote, "v1", "v1beta1")
	both.key = "remote-v2"
	base.backends = []Backend{markRemoteService(both)}
	require.NoError(t, router.reconcile(t.Context()))
	require.Equal(t, "remote", serveSplit(router, path, "").Header().Get("X-Served-By"))
}

// A remote that nothing polls has no discovery of its own, so the router reads
// the group's from its handler when a client asks: the remote's /apis, with
// the embedded server's other versions added, rather than the remote's
// versions alone.
func TestRemoteServiceWithoutDiscoveryKeepsTheEmbeddedVersionsInDiscovery(t *testing.T) {
	var remoteDiscoveryCalls atomic.Int32
	remote := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != APIsPrefix {
			w.Header().Set("X-Served-By", "remote")
			w.WriteHeader(http.StatusOK)
			return
		}
		remoteDiscoveryCalls.Add(1)
		w.Header().Set("Content-Type", aggregatedDiscoveryJSON)
		_ = json.NewEncoder(w).Encode(apidiscoveryv2.APIGroupDiscoveryList{
			TypeMeta: metav1.TypeMeta{Kind: "APIGroupDiscoveryList", APIVersion: "apidiscovery.k8s.io/v2"},
			Items: []apidiscoveryv2.APIGroupDiscovery{{
				ObjectMeta: metav1.ObjectMeta{Name: splitGroup},
				// The remote also has v1beta1, but serves only the v1 it lists.
				Versions: []apidiscoveryv2.APIVersionDiscovery{splitVersionDiscovery("v1", "remotefolders"), splitVersionDiscovery("v1beta1", "remotefolders")},
			}},
		})
	})
	backend := &fakeBackend{group: splitGroupVersions("v1"), key: "remote", handler: remote}
	embedded := &servedBy{name: "embedded", status: http.StatusOK}
	router := splitRouter(t, markRemoteService(backend), embedded)
	require.Zero(t, remoteDiscoveryCalls.Load())

	for range 2 {
		var list apidiscoveryv2.APIGroupDiscoveryList
		require.NoError(t, json.Unmarshal(serveSplit(router, APIsPrefix, aggregatedDiscoveryJSON).Body.Bytes(), &list))
		var versions []apidiscoveryv2.APIVersionDiscovery
		for _, item := range list.Items {
			if item.Name == splitGroup {
				versions = item.Versions
			}
		}
		require.Equal(t, []apidiscoveryv2.APIVersionDiscovery{splitVersionDiscovery("v1", "remotefolders"), splitVersionDiscovery("v1beta1", "folders")}, versions)
	}
	require.Equal(t, int32(1), remoteDiscoveryCalls.Load(), "read once, then cached")
	require.Zero(t, embedded.calls.Load(), "the embedded versions come from its startup discovery")
	require.Equal(t, "remote", serveSplit(router, "/apis/"+splitGroup+"/v1/namespaces/default/folders", "").Header().Get("X-Served-By"))
	require.Equal(t, "embedded", serveSplit(router, "/apis/"+splitGroup+"/v1beta1/namespaces/default/folders", "").Header().Get("X-Served-By"))
}

func TestRemoteServiceWithOversizedDiscoveryReadsEachVersion(t *testing.T) {
	var versionReads atomic.Int32
	remote := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case APIsPrefix:
			w.Header().Set("Content-Type", aggregatedDiscoveryJSON)
			_, _ = w.Write(make([]byte, maxDiscoveryDocBytes+1))
		case APIsPrefix + "/" + splitGroup + "/v1":
			versionReads.Add(1)
			_ = json.NewEncoder(w).Encode(metav1.APIResourceList{
				TypeMeta:     metav1.TypeMeta{Kind: "APIResourceList", APIVersion: "v1"},
				GroupVersion: splitGroup + "/v1",
				APIResources: []metav1.APIResource{{Name: "remotefolders", Namespaced: true, Kind: "Folder", Verbs: []string{"get", "list"}}},
			})
		default:
			w.WriteHeader(http.StatusOK)
		}
	})
	backend := &fakeBackend{group: splitGroupVersions("v1"), key: "remote", handler: remote}
	router := splitRouter(t, markRemoteService(backend), &servedBy{name: "embedded", status: http.StatusOK})

	var list apidiscoveryv2.APIGroupDiscoveryList
	require.NoError(t, json.Unmarshal(serveSplit(router, APIsPrefix, aggregatedDiscoveryJSON).Body.Bytes(), &list))
	var versions []string
	for _, item := range list.Items {
		if item.Name != splitGroup {
			continue
		}
		for _, v := range item.Versions {
			versions = append(versions, v.Version)
			if v.Version == "v1" {
				require.Equal(t, apidiscoveryv2.DiscoveryFreshnessCurrent, v.Freshness)
				require.Equal(t, "remotefolders", v.Resources[0].Resource)
			}
		}
	}
	require.ElementsMatch(t, []string{"v1", "v1beta1"}, versions)
	require.Equal(t, int32(1), versionReads.Load(), "falls back to the version's own discovery")
	counts := (*router.snapshot.Load())[splitGroup].breaker.Counts()
	require.Zero(t, counts.TotalFailures, "the remote answered")
}
