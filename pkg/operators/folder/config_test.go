package folder

import (
	"context"
	"errors"
	"testing"
	"time"

	authnlib "github.com/grafana/authlib/authn"
	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/grafana/grafana/pkg/clientauth"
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

func TestPendingRecoveryEnabled(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		want        bool
	}{
		{name: "default", want: true},
		{name: "explicitly on", value: "true", want: true},
		{name: "explicitly off", value: "false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := setting.NewCfg()
			if tc.value != "" {
				cfg.SectionWithEnvOverrides("operator").Key("pending_deletion_recovery").SetValue(tc.value)
			}
			require.Equal(t, tc.want, pendingRecoveryEnabled(cfg))
		})
	}
}

type exchangerFunc func(authnlib.TokenExchangeRequest) (*authnlib.TokenExchangeResponse, error)

func (f exchangerFunc) Exchange(_ context.Context, req authnlib.TokenExchangeRequest) (*authnlib.TokenExchangeResponse, error) {
	return f(req)
}

func TestRequesterActAs(t *testing.T) {
	enabled := func() *setting.Cfg {
		cfg := setting.NewCfg()
		cfg.SectionWithEnvOverrides("operator").Key("delete_as_requester").SetValue("true")
		return cfg
	}
	subject := &authnlib.TokenExchangeSubject{Sub: "user:42", Namespace: "stacks-1"}
	var exchanged []authnlib.TokenExchangeRequest
	signer := exchangerFunc(func(req authnlib.TokenExchangeRequest) (*authnlib.TokenExchangeResponse, error) {
		exchanged = append(exchanged, req)
		return &authnlib.TokenExchangeResponse{Token: "tok"}, nil
	})

	t.Run("off by default", func(t *testing.T) {
		require.Nil(t, requesterActAs(setting.NewCfg(), nil, signer))
	})

	t.Run("the standalone operator deletes on behalf of the requester", func(t *testing.T) {
		exchanged = nil
		actAs := requesterActAs(enabled(), nil, signer)
		require.NotNil(t, actAs)
		decorate, err := actAs(t.Context(), subject)
		require.NoError(t, err)
		require.Same(t, subject, clientauth.OnBehalfOfFrom(decorate(t.Context())))
		require.Len(t, exchanged, 1, "acting as the requester is checked with the signer up front")
		require.Same(t, subject, exchanged[0].Subject)
		require.Equal(t, "stacks-1", exchanged[0].Namespace)
	})

	t.Run("a signer that refuses the requester fails the pass", func(t *testing.T) {
		// Alert rules are deleted in the database, not through the transport that exchanges the token,
		// so the refusal must surface before any child is deleted.
		boom := errors.New("missing grafana-id-token:sign")
		refusing := exchangerFunc(func(authnlib.TokenExchangeRequest) (*authnlib.TokenExchangeResponse, error) { return nil, boom })
		_, err := requesterActAs(enabled(), nil, refusing)(t.Context(), subject)
		require.ErrorIs(t, err, boom)
	})

	t.Run("in-process deletes as the requester with the server's own hook", func(t *testing.T) {
		called := false
		in := &InProcessDeps{ActAs: func(context.Context, *authnlib.TokenExchangeSubject) (func(context.Context) context.Context, error) {
			called = true
			return nil, nil
		}}
		actAs := requesterActAs(enabled(), in, nil)
		require.NotNil(t, actAs)
		_, _ = actAs(t.Context(), subject)
		require.True(t, called)
		require.Nil(t, requesterActAs(setting.NewCfg(), in, nil), "the setting still applies")
	})

	t.Run("in-process without a hook stays the service's", func(t *testing.T) {
		require.Nil(t, requesterActAs(enabled(), &InProcessDeps{}, nil))
	})
}
