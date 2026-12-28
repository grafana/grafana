package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	apidiscoveryv2 "k8s.io/api/apidiscovery/v2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func staticGroup(name string, versions ...string) metav1.APIGroup {
	group := metav1.APIGroup{Name: name}
	for _, v := range versions {
		group.Versions = append(group.Versions, metav1.GroupVersionForDiscovery{GroupVersion: name + "/" + v, Version: v})
	}
	if len(group.Versions) > 0 {
		group.PreferredVersion = group.Versions[0]
	}
	return group
}

func TestNewAggregateBackend(t *testing.T) {
	group := staticGroup("folder.grafana.app", "v1", "v1beta1")
	b, err := NewAggregateBackend(AggregateBackendOptions{Name: "remote_mt:443", URL: "https://mt:443/", Group: group})
	require.NoError(t, err)
	require.Equal(t, group, b.Group())
	require.Equal(t, "aggregate:remote_mt:443", b.Source())
	require.True(t, strings.HasPrefix(b.Key(), "aggregate:remote_mt:443:"), b.Key())
	_, provided := b.(DiscoveryProvider).Discovery()
	require.False(t, provided, "the router reads the group's resources when a client asks")

	again, err := NewAggregateBackend(AggregateBackendOptions{Name: "remote_mt:443", URL: "https://mt:443/", Group: group})
	require.NoError(t, err)
	require.Equal(t, b.Key(), again.Key(), "the same group keeps its key, so a reload keeps its route")

	other, err := NewAggregateBackend(AggregateBackendOptions{Name: "remote_mt:443", URL: "https://mt:443/", Group: staticGroup("folder.grafana.app", "v1")})
	require.NoError(t, err)
	require.NotEqual(t, b.Key(), other.Key(), "a change of versions is a new key")
}

func TestNewAggregateBackendRefusesInvalidOptions(t *testing.T) {
	noPreferred := staticGroup("folder.grafana.app", "v1")
	noPreferred.PreferredVersion = metav1.GroupVersionForDiscovery{GroupVersion: "folder.grafana.app/v2", Version: "v2"}
	for name, opts := range map[string]AggregateBackendOptions{
		"relative url":            {URL: "/apis", Group: staticGroup("folder.grafana.app", "v1")},
		"no group":                {URL: "https://mt", Group: staticGroup("", "v1")},
		"group with a slash":      {URL: "https://mt", Group: staticGroup("folder/x", "v1")},
		"no versions":             {URL: "https://mt", Group: staticGroup("folder.grafana.app")},
		"unlisted preferred vers": {URL: "https://mt", Group: noPreferred},
	} {
		t.Run(name, func(t *testing.T) {
			opts.Name = "remote"
			_, err := NewAggregateBackend(opts)
			require.Error(t, err)
		})
	}
}

// A static overlay of aggregate backends sends nothing upstream until a
// client calls: the group serves from the first load, its requests are
// proxied, and its discovery is read from the upstream only when a client
// asks for it, then cached.
func TestStaticAggregateBackendsReachTheUpstreamOnlyWhenAsked(t *testing.T) {
	const group = "folder.grafana.app"
	discovery := &countingDiscoveryBackend{group: group}
	var proxied []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/apis" {
			discovery.ServeHTTP(w, r)
			return
		}
		proxied = append(proxied, r.URL.Path)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)

	b, err := NewAggregateBackend(AggregateBackendOptions{
		Name:           "remote",
		URL:            upstream.URL,
		Group:          staticGroup(group, "v1"),
		ProxyTransport: upstream.Client().Transport,
	})
	require.NoError(t, err)
	router := NewGrafanaRouter(NewStaticOverlayLoader(fakeBackendLoader{}, []Backend{b}), nil)
	require.NoError(t, router.reconcile(t.Context()))
	require.True(t, router.KnownGroup(group))
	require.Zero(t, discovery.calls.Load(), "nothing polls the upstream")

	rec := httptest.NewRecorder()
	router.HandleFunc(rec, newAuthenticatedRequest(http.MethodGet, "/apis/"+group+"/v1/namespaces/default/folders", nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, []string{"/apis/" + group + "/v1/namespaces/default/folders"}, proxied)
	require.Zero(t, discovery.calls.Load(), "a request for a resource does not read discovery")

	for range 2 {
		groups := aggregatedDiscovery(t, router)
		require.Equal(t, thingsDiscovery(group), groups[group])
	}
	require.Equal(t, int32(1), discovery.calls.Load(), "discovery is read once, then cached")
	require.Equal(t, apidiscoveryv2.DiscoveryFreshnessCurrent, aggregatedDiscovery(t, router)[group].Versions[0].Freshness)
}
