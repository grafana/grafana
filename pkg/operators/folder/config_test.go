package folder

import (
	"testing"
	"time"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/setting"
)

func TestBuildRESTClientRequiresServerURL(t *testing.T) {
	cfg := setting.NewCfg()
	cfg.SectionWithEnvOverrides("operator").Key("folders_server_url").SetValue("https://localhost:6443")

	_, err := runner.RESTClient(runner.NewClients(cfg), "dashboards_server_url", "dashboard.grafana.app")
	require.ErrorContains(t, err, "dashboards_server_url is required")
}

func TestSearchTarget(t *testing.T) {
	for name, tc := range map[string]struct {
		sections        map[string]map[string]string
		address, search string
	}{
		"reads [grafana-apiserver]": {
			sections: map[string]map[string]string{"grafana-apiserver": {"address": "new:1", "search_server_address": "new:2"}},
			address:  "new:1", search: "new:2",
		},
		"reads the deprecated [unified_storage] keys": {
			sections: map[string]map[string]string{"unified_storage": {"grpc_address": "old:1", "grpc_index_address": "old:2"}},
			address:  "old:1", search: "old:2",
		},
		"keeps explicitly set old keys over new ones": {
			sections: map[string]map[string]string{
				"grafana-apiserver": {"address": "new:1", "search_server_address": "new:2"},
				"unified_storage":   {"grpc_address": "old:1", "grpc_index_address": "old:2"},
			},
			address: "old:1", search: "old:2",
		},
		"keeps search on an old grpc_address without grpc_index_address": {
			sections: map[string]map[string]string{
				"grafana-apiserver": {"address": "new:1", "search_server_address": "new:2"},
				"unified_storage":   {"grpc_address": "old:1"},
			},
			address: "old:1", search: "",
		},
		"falls back key by key": {
			sections: map[string]map[string]string{
				"grafana-apiserver": {"address": "new:1"},
				"unified_storage":   {"grpc_index_address": "old:2"},
			},
			address: "new:1", search: "old:2",
		},
	} {
		t.Run(name, func(t *testing.T) {
			target := searchTarget(newSearchCfg(tc.sections), logging.DefaultLogger)
			require.Equal(t, tc.address, target.Address)
			require.Equal(t, tc.search, target.SearchAddress)
		})
	}
}

func TestBuildSearchClient(t *testing.T) {
	tracer := noop.NewTracerProvider().Tracer("test")

	t.Run("labels the storage and index connections", func(t *testing.T) {
		// Both connections register client metrics on one registry; without distinct labels that would panic.
		cfg := newSearchCfg(map[string]map[string]string{"grafana-apiserver": {"address": "127.0.0.1:1", "search_server_address": "127.0.0.1:2"}})
		client, closeConns, err := buildSearchClient(cfg, logging.DefaultLogger, tracer, prometheus.NewPedanticRegistry())
		require.NoError(t, err)
		require.NotNil(t, client)
		closeConns()
	})

	t.Run("requires an address", func(t *testing.T) {
		_, _, err := buildSearchClient(newSearchCfg(nil), logging.DefaultLogger, tracer, prometheus.NewPedanticRegistry())
		require.ErrorContains(t, err, "[grafana-apiserver]")
	})
}

func newSearchCfg(sections map[string]map[string]string) *setting.Cfg {
	cfg := setting.NewCfg()
	auth := cfg.SectionWithEnvOverrides("grpc_client_authentication")
	auth.Key("token").SetValue("test-token")
	auth.Key("token_exchange_url").SetValue("http://127.0.0.1:3/exchange")
	cfg.SectionWithEnvOverrides("unified_storage").Key("allow_insecure").SetValue("true")
	for section, keys := range sections {
		for k, v := range keys {
			cfg.SectionWithEnvOverrides(section).Key(k).SetValue(v)
		}
	}
	return cfg
}

func TestLegacyPanelGuardNamespaces(t *testing.T) {
	cfg := setting.NewCfg()
	got, err := legacyPanelGuardNamespaces(cfg)
	require.NoError(t, err)
	require.Empty(t, got)
	key := cfg.SectionWithEnvOverrides("operator").Key("legacy_panel_guard_namespaces")
	key.SetValue("stacks-7, stacks-8")
	got, err = legacyPanelGuardNamespaces(cfg)
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.True(t, got.HasAll("stacks-7", "stacks-8"))
	for _, v := range []string{"*", "stacks-07", "stacks-0", "stacks-+7", "stacks-7,"} {
		key.SetValue(v)
		_, err := legacyPanelGuardNamespaces(cfg)
		require.ErrorContains(t, err, "legacy_panel_guard_namespaces")
	}
}

func TestLegacyDBTimeouts(t *testing.T) {
	t.Run("deleting is unbounded by default, so a large folder still finishes", func(t *testing.T) {
		list, del := legacyDBTimeouts(setting.NewCfg())

		require.Equal(t, 10*time.Second, list, "a pass lists first, so this catches an unreachable shard")
		require.Zero(t, del)
	})

	t.Run("both are configurable", func(t *testing.T) {
		cfg := setting.NewCfg()
		sec := cfg.SectionWithEnvOverrides("operator")
		sec.Key("legacy_db_list_timeout").SetValue("3s")
		sec.Key("legacy_db_delete_timeout").SetValue("5m")

		list, del := legacyDBTimeouts(cfg)

		require.Equal(t, 3*time.Second, list)
		require.Equal(t, 5*time.Minute, del)
	})
}
