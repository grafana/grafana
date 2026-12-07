package router

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/setting"
)

func TestRemoteServiceFlag(t *testing.T) {
	require.Equal(t, "aggregation.secret-grafana-app.enabled", remoteServiceFlag("secret.grafana.app"))
}

func TestReadRemoteServicesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "svc.yaml")
	require.NoError(t, os.WriteFile(path, []byte("- group: secret.grafana.app\n  version: v1beta1\n  host: h\n  port: 6444\n"), 0o600))
	got, err := readRemoteServicesFile(path)
	require.NoError(t, err)
	require.Equal(t, []remoteService{{Group: "secret.grafana.app", Version: "v1beta1", Host: "h", Port: 6444}}, got)

	_, err = readRemoteServicesFile(filepath.Join(t.TempDir(), "missing.yaml"))
	require.Error(t, err)
}

// The aggregator parses the same file into group, version, host and port only,
// so an entry with a router block still reads for it. The router reads the block.
func TestReadRemoteServicesFileRouterBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "svc.yaml")
	require.NoError(t, os.WriteFile(path, []byte(`- group: pathfinderbackend.ext.grafana.app
  version: v1alpha1
  host: mt-aggregator.example
  port: 443
  router:
    host: mt-router.example
    port: 6460
`), 0o600))
	got, err := readRemoteServicesFile(path)
	require.NoError(t, err)
	require.Equal(t, []remoteService{{
		Group: "pathfinderbackend.ext.grafana.app", Version: "v1alpha1",
		Host: "mt-aggregator.example", Port: 443,
		Router: &remoteServiceRouter{Host: "mt-router.example", Port: 6460},
	}}, got)
}

func TestRemoteServiceTargetsViaRouter(t *testing.T) {
	router := &remoteServiceRouter{Host: "router", Port: 6460}
	svcs := []remoteService{
		{Group: "secret.grafana.app", Version: "v1beta1", Host: "mt", Port: 443},
		{Group: "pathfinderbackend.ext.grafana.app", Version: "v1alpha1", Host: "mt", Port: 443, Router: router},
		{Group: "other.ext.grafana.app", Version: "v1", Host: "mt", Port: 443, Router: router},
		{Group: "empty.ext.grafana.app", Version: "v1", Host: "mt", Port: 443, Router: &remoteServiceRouter{}}, // no router host: uses host
	}
	optedIn := func(context.Context, string) bool { return true }
	o := remoteServiceOptions{audience: "aud", routerAudience: "router-aud", tokenNamespace: "stacks-1", insecure: true}
	got := remoteServiceTargets(t.Context(), svcs, optedIn, o)
	require.Equal(t, []aggregateTargetConfig{
		{Name: "remote_mt:443", URL: "https://mt:443", PollInterval: defaultAggregatePollInterval, DiscoveryAuth: discoveryAuthBearer, Audience: "aud", TokenNamespace: "stacks-1",
			GroupPatterns: []string{"secret.grafana.app", "empty.ext.grafana.app"}, InsecureSkipVerify: true},
		{Name: "remote_router:6460", URL: "https://router:6460", PollInterval: defaultAggregatePollInterval, DiscoveryAuth: discoveryAuthCAPToken, Audience: "router-aud", TokenNamespace: "stacks-1",
			GroupPatterns: []string{"pathfinderbackend.ext.grafana.app", "other.ext.grafana.app"}, InsecureSkipVerify: true},
	}, got)
	require.True(t, got[0].bearerDiscovery())
	require.False(t, got[1].bearerDiscovery(), "the MT router reads the discovery token from X-Access-Token")
}

func TestRemoteServiceTargets(t *testing.T) {
	svcs := []remoteService{
		{Group: "secret.grafana.app", Version: "v1beta1", Host: "mt", Port: 443},
		{Group: "secret.grafana.app", Version: "v1", Host: "other", Port: 1}, // first entry wins
		{Group: "folder.grafana.app", Version: "v1", Host: "mt", Port: 443},
		{Group: "off.grafana.app", Version: "v1", Host: "mt", Port: 443},
		{Group: "x.example.com", Version: "v1", Host: "x"},
		{Group: "nohost.grafana.app", Version: "v1"},
	}
	optedIn := func(_ context.Context, g string) bool { return g != "off.grafana.app" }
	o := remoteServiceOptions{audience: "aud", tokenNamespace: "stacks-1", caFile: "ca.pem", insecure: true}
	got := remoteServiceTargets(t.Context(), svcs, optedIn, o)
	require.Equal(t, []aggregateTargetConfig{
		{Name: "remote_mt:443", URL: "https://mt:443", PollInterval: defaultAggregatePollInterval, DiscoveryAuth: discoveryAuthBearer, Audience: "aud", TokenNamespace: "stacks-1",
			GroupPatterns: []string{"secret.grafana.app", "folder.grafana.app"}, CAFile: "ca.pem", InsecureSkipVerify: true},
		{Name: "remote_x", URL: "https://x", PollInterval: defaultAggregatePollInterval, DiscoveryAuth: discoveryAuthBearer, Audience: "aud", TokenNamespace: "stacks-1",
			GroupPatterns: []string{"x.example.com"}, CAFile: "ca.pem", InsecureSkipVerify: true},
	}, got)
}

func TestRemoteServiceOptedIn(t *testing.T) {
	ctx := t.Context()
	// No flag provider is set, so grafana.app groups default to off.
	require.False(t, remoteServiceOptedIn(ctx, "secret.grafana.app"))
	require.False(t, remoteServiceOptedIn(ctx, "foo.ext.grafana.app"))
	require.True(t, remoteServiceOptedIn(ctx, "features.grafana.app"))
	require.True(t, remoteServiceOptedIn(ctx, "foo.example.com"))
}

type fakeBackendLoader struct {
	backends []Backend
	err      error
}

func (f fakeBackendLoader) Load(context.Context) ([]Backend, error) { return f.backends, f.err }
func (f fakeBackendLoader) Notify(context.Context) (<-chan struct{}, error) {
	return make(chan struct{}), nil
}

func TestOverlayLoaderServesBaseUntilRemotesPoll(t *testing.T) {
	remote, err := newCloudLoader(nil, []*aggregateTarget{{polledSource: polledSource{source: "remote"}}}, nil, nil)
	require.NoError(t, err)
	l := newOverlayLoader(fakeBackendLoader{}, remote)

	got, err := l.Load(t.Context())
	require.NoError(t, err, "a remote that has not polled must not fail the base groups")
	require.Empty(t, got)

	_, err = newOverlayLoader(fakeBackendLoader{err: errors.New("boom")}, remote).Load(t.Context())
	require.Error(t, err, "a base failure still fails the load")
}

func TestRemoteServiceOptionsCAFile(t *testing.T) {
	for _, tc := range []struct {
		name, shared, own, want string
	}{
		{name: "defaults to the shared bundle", shared: "/shared.crt", want: "/shared.crt"},
		{name: "its own bundle wins", shared: "/shared.crt", own: "/remotes.crt", want: "/remotes.crt"},
		{name: "neither", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := setting.NewCfg()
			section := cfg.Raw.Section(remoteServicesSection)
			if tc.shared != "" {
				section.Key("apiservice_ca_bundle_file").SetValue(tc.shared)
			}
			if tc.own != "" {
				section.Key("remote_services_ca_file").SetValue(tc.own)
			}
			require.Equal(t, tc.want, newRemoteServiceOptions(cfg, "stacks-1").caFile)
		})
	}
}

// Remote services are for cloud ST stack pods only: the standalone router and
// a server without a stack ID refuse the file, before reading it.
func TestRemoteServicesLoaderOnlyForCloudStacks(t *testing.T) {
	file := filepath.Join(t.TempDir(), "missing.yaml")
	for _, tc := range []struct {
		name    string
		stackID string
		target  []string
		want    string
	}{
		{name: "no stack", target: []string{"all"}, want: "stack_id"},
		{name: "standalone router", stackID: "1", target: []string{"router"}, want: "standalone router"},
		{name: "a stack's pod", stackID: "1", target: []string{"all"}, want: "reading remote services file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := setting.NewCfg()
			cfg.StackID, cfg.Target = tc.stackID, tc.target
			cfg.Raw.Section(remoteServicesSection).Key("remote_services_file").SetValue(file)
			_, err := newRemoteServicesLoader(t.Context(), cfg, noRoutesLoader{})
			require.ErrorContains(t, err, tc.want)
		})
	}

	base := noRoutesLoader{}
	got, err := newRemoteServicesLoader(t.Context(), setting.NewCfg(), base)
	require.NoError(t, err)
	require.Equal(t, RoutesLoader(base), got, "no file, nothing mounted")
}

// An ST pod's router reports the remote services' polls as its own, so they
// show in grafana_router_source_* and on the status page.
func TestOverlayLoaderReportsRemoteSources(t *testing.T) {
	const name = "remote_apiserver.example:443"
	target := testAggregateTarget(name)
	storeBackends(&target.polledSource, priorityBackend("folder.grafana.app", "1"))
	target.status.recordSuccess(time.Now())
	target.status.recordFailure()
	remote, err := newCloudLoader(nil, []*aggregateTarget{target}, nil, nil)
	require.NoError(t, err)
	l := newOverlayLoader(fakeBackendLoader{}, remote)

	statuses := l.sourceStatuses()
	require.Len(t, statuses, 1)
	require.Equal(t, aggregateSource(name), statuses[0].Source)
	require.Equal(t, uint64(1), statuses[0].Successes)
	require.Equal(t, uint64(1), statuses[0].Failures)

	reg := prometheus.NewRegistry()
	svc := newService(NewGrafanaRouter(l, nil), reg)
	require.NoError(t, svc.router.reconcile(t.Context()))
	families, err := reg.Gather()
	require.NoError(t, err)
	polls := map[string]float64{}
	for _, family := range families {
		if family.GetName() != "grafana_router_source_polls_total" {
			continue
		}
		for _, m := range family.GetMetric() {
			labels := map[string]string{}
			for _, lp := range m.GetLabel() {
				labels[lp.GetName()] = lp.GetValue()
			}
			require.Equal(t, aggregateSource(name), labels["source"])
			polls[labels["result"]] = m.GetCounter().GetValue()
		}
	}
	require.Equal(t, map[string]float64{"success": 1, "failure": 1}, polls)
}

// A base group the remote services also serve is taken over by them, and
// reported as shadowed, as the cloud loader reports a group two sources offer.
func TestOverlayLoaderReportsBaseGroupsItTakesOver(t *testing.T) {
	target := testAggregateTarget("remote")
	storeBackends(&target.polledSource, priorityBackend("pathfinder.ext.grafana.app", "remote"), priorityBackend("folder.grafana.app", "remote"))
	target.status.recordSuccess(time.Now())
	remote, err := newCloudLoader(nil, []*aggregateTarget{target}, nil, nil)
	require.NoError(t, err)
	base := fakeBackendLoader{backends: []Backend{
		priorityBackend("pathfinder.ext.grafana.app", "local"),
		priorityBackend("dashboard.grafana.app", "local"),
	}}
	l := newOverlayLoader(base, remote)

	require.Empty(t, l.shadowedGroups(), "nothing is shadowed before a load")
	got, err := l.Load(t.Context())
	require.NoError(t, err)
	require.Len(t, got, 4)
	require.Equal(t, []shadowedGroup{{Group: "pathfinder.ext.grafana.app", Source: "test", By: "test"}}, l.shadowedGroups())
}
