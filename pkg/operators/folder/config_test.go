package folder

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/grafana/grafana/pkg/operators/operator"
	"github.com/grafana/grafana/pkg/setting"
)

func TestBuildRESTClientRequiresServerURL(t *testing.T) {
	cfg := setting.NewCfg()
	cfg.SectionWithEnvOverrides("operator").Key("folders_server_url").SetValue("https://localhost:6443")

	_, err := operator.NewClients(cfg).RESTClient("dashboards_server_url", "dashboard.grafana.app")
	require.ErrorContains(t, err, "dashboards_server_url is required")
}

func TestBuildSearchClient(t *testing.T) {
	newCfg := func(sections map[string]map[string]string) *setting.Cfg {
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
	tracer := noop.NewTracerProvider().Tracer("test")

	for name, sections := range map[string]map[string]map[string]string{
		"reads [grafana-apiserver]":       {"grafana-apiserver": {"address": "127.0.0.1:1", "search_server_address": "127.0.0.1:2"}},
		"falls back to [unified_storage]": {"unified_storage": {"grpc_address": "127.0.0.1:1", "grpc_index_address": "127.0.0.1:2"}},
	} {
		t.Run(name, func(t *testing.T) {
			// Both connections share one set of client metrics; registering them twice would panic.
			client, closeConns, err := buildSearchClient(newCfg(sections), tracer, prometheus.NewPedanticRegistry())
			require.NoError(t, err)
			require.NotNil(t, client)
			closeConns()
		})
	}

	t.Run("requires an address", func(t *testing.T) {
		_, _, err := buildSearchClient(newCfg(nil), tracer, prometheus.NewPedanticRegistry())
		require.ErrorContains(t, err, "[grafana-apiserver]")
	})
}
