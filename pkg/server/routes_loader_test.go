package server

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/grafana/grafana/pkg/services/apiserver/options"
	"github.com/grafana/grafana/pkg/setting"
)

func TestRouterNeedsWritableStorageBackend(t *testing.T) {
	for _, tc := range []struct {
		name           string
		target         []string
		storageType    options.StorageType
		setStorageType bool
		routerEnabled  bool
		want           bool
	}{
		{
			name:          "router with default local storage",
			target:        []string{"router"},
			routerEnabled: true,
			want:          true,
		},
		{
			name:           "router with local storage",
			target:         []string{"router"},
			storageType:    options.StorageTypeUnified,
			setStorageType: true,
			routerEnabled:  true,
			want:           true,
		},
		{
			name:           "router with remote storage",
			target:         []string{"router"},
			storageType:    options.StorageTypeUnifiedGrpc,
			setStorageType: true,
			routerEnabled:  true,
			want:           false,
		},
		{
			name:           "local storage without router",
			target:         []string{"search-server"},
			storageType:    options.StorageTypeUnified,
			setStorageType: true,
			want:           false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := setting.NewCfg()
			cfg.Target = tc.target
			if tc.setStorageType {
				cfg.SectionWithEnvOverrides("grafana-apiserver").Key("storage_type").SetValue(string(tc.storageType))
			}

			assert.Equal(t, tc.want, routerNeedsWritableStorageBackend(cfg, tc.routerEnabled))
		})
	}
}

func TestRouterSecureValues(t *testing.T) {
	tracer := noop.NewTracerProvider().Tracer("test")

	t.Run("nil when the secrets manager gRPC client is disabled", func(t *testing.T) {
		cfg := setting.NewCfg()

		got, err := routerSecureValues(cfg, tracer, nil)
		require.NoError(t, err)
		assert.Nil(t, got)
	})

	t.Run("gRPC client when enabled", func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.SecretsManagement.GrpcClientEnable = true
		cfg.SecretsManagement.GrpcServerAddress = "secrets.example:10000"
		auth := cfg.SectionWithEnvOverrides("grpc_client_authentication")
		auth.Key("token").SetValue("token")
		auth.Key("token_exchange_url").SetValue("http://auth.example/v1/sign-access-token")

		got, err := routerSecureValues(cfg, tracer, nil)
		require.NoError(t, err)
		assert.NotNil(t, got)
	})

	t.Run("error when enabled without an address", func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.SecretsManagement.GrpcClientEnable = true

		_, err := routerSecureValues(cfg, tracer, nil)
		require.Error(t, err)
	})
}
