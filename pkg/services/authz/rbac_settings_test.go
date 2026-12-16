package authz

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/ini.v1"

	"github.com/grafana/grafana/pkg/setting"
)

func TestReadEmbeddedRBACServerSettingsForcePermissionRoleActionIndex(t *testing.T) {
	tests := []struct {
		name      string
		ini       string
		env       string
		wantForce bool
	}{
		{name: "default disabled", ini: "[authorization]\n"},
		{name: "enabled in ini", ini: "[authorization]\nforce_permission_role_action_index = true\n", wantForce: true},
		{name: "disabled in ini", ini: "[authorization]\nforce_permission_role_action_index = false\n"},
		{name: "environment overrides ini", ini: "[authorization]\nforce_permission_role_action_index = false\n", env: "true", wantForce: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.env != "" {
				t.Setenv("GF_AUTHORIZATION_FORCE_PERMISSION_ROLE_ACTION_INDEX", test.env)
			}

			cfg := setting.NewCfg()
			parsed, err := ini.Load([]byte(test.ini))
			require.NoError(t, err)
			cfg.Raw = parsed

			got := readEmbeddedRBACServerSettings(cfg)
			require.Equal(t, test.wantForce, got.ForcePermissionRoleActionIndex)
		})
	}
}

func TestReadAuthzClientSettingsGRPCClientOptions(t *testing.T) {
	const cloudBase = "[authorization]\nmode = cloud\nremote_address = authz:10000\n[grpc_client_authentication]\ntoken = t\ntoken_exchange_url = http://exchange\n"

	tests := []struct {
		name              string
		ini               string
		wantKeepalive     time.Duration
		wantKATimeout     time.Duration
		wantClientTimeout time.Duration
	}{
		{name: "defaults", ini: cloudBase, wantKATimeout: 10 * time.Second},
		{
			name:              "configured",
			ini:               cloudBase + "[authorization]\ngrpc_client_keepalive_time = 30s\ngrpc_client_keepalive_timeout = 5s\ngrpc_client_timeout = 2s\n",
			wantKeepalive:     30 * time.Second,
			wantKATimeout:     5 * time.Second,
			wantClientTimeout: 2 * time.Second,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := setting.NewCfg()
			parsed, err := ini.Load([]byte(test.ini))
			require.NoError(t, err)
			cfg.Raw = parsed

			got, err := readAuthzClientSettings(cfg)
			require.NoError(t, err)
			require.Equal(t, test.wantKeepalive, got.grpcClientKeepaliveTime)
			require.Equal(t, test.wantKATimeout, got.grpcClientKeepaliveTimeout)
			require.Equal(t, test.wantClientTimeout, got.grpcClientTimeout)
		})
	}
}

func TestReadLegacyUserPermissionsClientSettings(t *testing.T) {
	const auth = "[grpc_client_authentication]\ntoken = t\ntoken_exchange_url = http://exchange\n"
	for _, tc := range []struct {
		name string
		ini  string
		want *authzClientSettings
		err  string
	}{
		{name: "not configured", ini: auth, want: &authzClientSettings{}},
		{
			name: "defaults",
			ini:  auth + "[authorization]\nlegacy_user_permissions_remote_address = authz:10000\n",
			want: &authzClientSettings{mode: clientModeCloud, remoteAddress: "authz:10000", grpcClientKeepaliveTimeout: 10 * time.Second, grpcClientTimeout: defaultLegacyUserPermissionsTimeout, token: "t", tokenExchangeURL: "http://exchange", tokenNamespace: "stacks-12"},
		},
		{
			name: "all keys",
			ini: auth + "token_namespace = stacks-7\n[authorization]\nmode = inproc\nremote_address = ignored:1\ngrpc_client_timeout = 1s\n" +
				"legacy_user_permissions_remote_address = authz:10000\nlegacy_user_permissions_cert_file = /ca.crt\nlegacy_user_permissions_load_balancing_enabled = true\n" +
				"legacy_user_permissions_timeout = 3s\ngrpc_client_keepalive_time = 30s\ngrpc_client_keepalive_timeout = 5s\n",
			want: &authzClientSettings{mode: clientModeCloud, remoteAddress: "authz:10000", certFile: "/ca.crt", loadBalancingEnabled: true, grpcClientKeepaliveTime: 30 * time.Second, grpcClientKeepaliveTimeout: 5 * time.Second, grpcClientTimeout: 3 * time.Second, token: "t", tokenExchangeURL: "http://exchange", tokenNamespace: "stacks-7"},
		},
		{
			name: "timeout disabled",
			ini:  auth + "[authorization]\nlegacy_user_permissions_remote_address = authz:10000\nlegacy_user_permissions_timeout = 0s\n",
			want: &authzClientSettings{mode: clientModeCloud, remoteAddress: "authz:10000", grpcClientKeepaliveTimeout: 10 * time.Second, token: "t", tokenExchangeURL: "http://exchange", tokenNamespace: "stacks-12"},
		},
		{
			name: "missing token",
			ini:  "[authorization]\nlegacy_user_permissions_remote_address = authz:10000\n",
			err:  `authorization: legacy_user_permissions_remote_address "authz:10000" requires [grpc_client_authentication] token (set: false) and token_exchange_url ""`,
		},
		{
			name: "missing token exchange URL",
			ini:  "[grpc_client_authentication]\ntoken = test-token\n[authorization]\nlegacy_user_permissions_remote_address = authz:10000\n",
			err:  `authorization: legacy_user_permissions_remote_address "authz:10000" requires [grpc_client_authentication] token (set: true) and token_exchange_url ""`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := setting.NewCfg()
			cfg.StackID = "12"
			parsed, err := ini.Load([]byte(tc.ini))
			require.NoError(t, err)
			cfg.Raw = parsed

			got, err := readLegacyUserPermissionsClientSettings(cfg)
			if tc.err != "" {
				require.EqualError(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}
