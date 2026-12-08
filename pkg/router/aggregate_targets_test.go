package router

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	authnlib "github.com/grafana/authlib/authn"
	"github.com/stretchr/testify/require"
	"gopkg.in/ini.v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana/pkg/setting"
)

func TestAggregateTargetsGetOwnHTTPClients(t *testing.T) {
	cfg := setting.NewCfg()
	addAggregateSection(t, cfg, "baas_apiserver", map[string]string{"url": "https://baas.invalid", "audience": "baas"})
	addAggregateSection(t, cfg, "cloud_app_platform_apiserver", map[string]string{"url": "https://cap.invalid", "audience": "cap"})
	configs, err := parseAggregateTargets(cfg)
	require.NoError(t, err)
	targets, err := buildAggregateTargets(configs, authnlib.NewStaticTokenExchanger("token"))
	require.NoError(t, err)
	require.Len(t, targets, 2)

	first, second := targets[0], targets[1]
	require.NotNil(t, first.client)
	require.NotNil(t, second.client)
	require.NotSame(t, first.client, second.client)
	require.NotSame(t, http.DefaultClient, first.client)
	// rest.HTTPClientFor only builds a dedicated client when the transport
	// isn't http.DefaultTransport (or a timeout is set), so a non-nil
	// per-client Transport is the observable trace of the per-target clone.
	require.NotNil(t, first.client.Transport)
	require.NotSame(t, http.DefaultTransport, first.client.Transport)
}

// Aggregate targets take priority in the order of their sections, whatever
// their names or the order their polls complete in.
func TestAggregateSectionPriority(t *testing.T) {
	newUpstream := func(version string) *httptest.Server {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, "/apis", r.URL.Path)
			require.Equal(t, "Bearer fake-token", r.Header.Get("X-Access-Token"))
			_ = json.NewEncoder(w).Encode(metav1.APIGroupList{Groups: []metav1.APIGroup{{
				Name:     "shared.ext.grafana.app",
				Versions: []metav1.GroupVersionForDiscovery{{GroupVersion: "shared.ext.grafana.app/" + version, Version: version}},
			}}})
		}))
		t.Cleanup(upstream.Close)
		return upstream
	}
	first, second := newUpstream("v1"), newUpstream("v2")
	cfg := setting.NewCfg()
	var err error
	cfg.Raw, err = ini.Load(fmt.Appendf(nil, `
[router.aggregate.z_first]
url = %s
audience = first
[router.aggregate.a_second]
url = %s
audience = second
`, first.URL, second.URL))
	require.NoError(t, err)
	targets, err := ParseAggregateTargets(cfg)
	require.NoError(t, err)
	require.True(t, targets.NeedsTokenExchange())
	sources, err := targets.Sources(authnlib.NewStaticTokenExchanger("fake-token"))
	require.NoError(t, err)
	require.Len(t, sources, 2)
	loader := newSourcesLoader(SourcesLoaderOptions{Sources: sources})

	dirty := make(chan struct{}, 1)
	assertWinner := func(name, version string) {
		t.Helper()
		backends, err := loader.Load(t.Context())
		require.NoError(t, err)
		require.Len(t, backends, 1)
		require.Equal(t, "aggregate:"+name, backends[0].Source())
		require.Equal(t, []metav1.GroupVersionForDiscovery{{GroupVersion: "shared.ext.grafana.app/" + version, Version: version}}, backends[0].Group().Versions)
	}
	// Poll completion order must not determine priority or merge group
	// versions. The loader serves nothing until every target has polled once.
	sources[1].poll(t.Context(), dirty)
	_, err = loader.Load(t.Context())
	require.ErrorIs(t, err, errFirstPollPending)
	sources[0].poll(t.Context(), dirty)
	assertWinner("z_first", "v1")
	require.Equal(t, []shadowedGroup{{Group: "shared.ext.grafana.app", Source: "aggregate:a_second", By: "aggregate:z_first"}}, loader.shadowedGroups())
	// A failed poll keeps the target's last-known-good groups, and its priority.
	first.Close()
	sources[0].poll(t.Context(), dirty)
	assertWinner("z_first", "v1")
}

func TestPollIntervalHasAFloor(t *testing.T) {
	for _, value := range []string{"1ns", "10ms", "999ms"} {
		t.Run(value, func(t *testing.T) {
			cfg := setting.NewCfg()
			addAggregateSection(t, cfg, "custom", map[string]string{"url": "https://example.invalid", "poll_interval": value})
			_, err := parseAggregateTargets(cfg)
			require.ErrorContains(t, err, "poll_interval must be a positive duration of at least 1s")
		})
	}
	cfg := setting.NewCfg()
	addAggregateSection(t, cfg, "custom", map[string]string{"url": "https://example.invalid", "poll_interval": "1s"})
	_, err := parseAggregateTargets(cfg)
	require.NoError(t, err)
}
