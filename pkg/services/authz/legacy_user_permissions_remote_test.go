package authz

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/grafana/authlib/types"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/localcache"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/acimpl"
	"github.com/grafana/grafana/pkg/services/accesscontrol/permreg"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/apiserver"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	"github.com/grafana/grafana/pkg/services/authz/rbac/legacypermissions"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/licensing"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/util/testutil"
)

// deadlineLegacyClient records the deadline of the last enumeration call.
type deadlineLegacyClient struct {
	legacyclient.LegacyUserPermissionsClient
	deadline    time.Time
	hasDeadline bool
}

func (c *deadlineLegacyClient) LegacyGetUserPermissions(ctx context.Context, _ types.AuthInfo, _ legacyclient.LegacyGetUserPermissionsRequest) (legacyclient.LegacyGetUserPermissionsResponse, error) {
	c.deadline, c.hasDeadline = ctx.Deadline()
	return legacyclient.LegacyGetUserPermissionsResponse{}, nil
}

func TestTimeoutLegacyUserPermissionsClient(t *testing.T) {
	for _, tc := range []struct {
		name          string
		timeout       time.Duration
		callerTimeout time.Duration
		// wantMax is the latest expected deadline after the call. Zero means no deadline.
		wantMax time.Duration
	}{
		{name: "no client timeout and no caller deadline"},
		{name: "client timeout without caller deadline", timeout: time.Second, wantMax: time.Second},
		{name: "earlier caller deadline is kept", timeout: time.Minute, callerTimeout: time.Second, wantMax: time.Second},
		{name: "later caller deadline is shortened", timeout: time.Second, callerTimeout: time.Minute, wantMax: time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := &deadlineLegacyClient{}
			client := timeoutLegacyUserPermissionsClient{LegacyUserPermissionsClient: next, timeout: tc.timeout}
			ctx := t.Context()
			if tc.callerTimeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, tc.callerTimeout)
				t.Cleanup(cancel)
			}
			started := time.Now()
			_, err := client.LegacyGetUserPermissions(ctx, nil, legacyclient.LegacyGetUserPermissionsRequest{})
			require.NoError(t, err)
			require.Equal(t, tc.wantMax > 0, next.hasDeadline)
			if tc.wantMax > 0 {
				require.WithinDuration(t, started.Add(tc.wantMax), next.deadline, 100*time.Millisecond)
			}
		})
	}
}

func TestNewRemoteLegacyUserPermissionsClient(t *testing.T) {
	client := legacyclient.NewLegacyClient(nil)
	require.Same(t, client, newRemoteLegacyUserPermissionsClient(client, 0))
	require.Equal(t, timeoutLegacyUserPermissionsClient{LegacyUserPermissionsClient: client, timeout: time.Second}, newRemoteLegacyUserPermissionsClient(client, time.Second))
}

type remoteLegacySetterService struct {
	accesscontrol.Service
	remote legacyclient.LegacyUserPermissionsClient
	err    error
}

type remoteLegacyBinderService struct {
	remoteLegacySetterService
	embedded legacyclient.LegacyUserPermissionsClient
}

func (s *remoteLegacyBinderService) BindEmbeddedLegacyCheck(handler legacypermissions.EmbeddedLegacyCheckHandler) (legacyclient.LegacyUserPermissionsClient, error) {
	return legacypermissions.BindEmbeddedLegacyCheck(s.embedded, handler)
}

func (s *remoteLegacySetterService) SetRemoteLegacyUserPermissionsClient(remote legacyclient.LegacyUserPermissionsClient) error {
	s.remote = remote
	return s.err
}

func TestConfigureRemoteLegacyUserPermissionsClient(t *testing.T) {
	remote := legacyclient.NewLegacyClient(nil)

	service := &remoteLegacySetterService{}
	require.NoError(t, configureRemoteLegacyUserPermissionsClient(service, remote))
	require.Same(t, remote, service.remote)

	setErr := errors.New("set failed")
	require.ErrorIs(t, configureRemoteLegacyUserPermissionsClient(&remoteLegacySetterService{err: setErr}, remote), setErr)

	// A service without the setter keeps its embedded client.
	require.NoError(t, configureRemoteLegacyUserPermissionsClient(&recordingAccessControlService{}, remote))
}

func TestProvideAuthZClientsCloudModeSetsRemoteLegacyClient(t *testing.T) {
	cfg, err := setting.NewCfgFromBytes([]byte("[authorization]\nmode = cloud\nremote_address = authz:10000\ngrpc_client_timeout = 2s\n[grpc_client_authentication]\ntoken = t\ntoken_exchange_url = http://exchange\n"))
	require.NoError(t, err)
	service := &remoteLegacySetterService{Service: &recordingAccessControlService{}}
	_, err = ProvideAuthZClients(
		cfg, featuremgmt.WithFeatures(featuremgmt.FlagAuthZGRPCServer), nil, tracing.InitializeTracerForTest(), prometheus.NewRegistry(),
		nil, service, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	require.NoError(t, err)
	remote, ok := service.remote.(timeoutLegacyUserPermissionsClient)
	require.True(t, ok, "%T", service.remote)
	require.Equal(t, 2*time.Second, remote.timeout)
	require.IsType(t, &legacyclient.LegacyClient{}, remote.LegacyUserPermissionsClient)

	setErr := errors.New("set failed")
	_, err = ProvideAuthZClients(
		cfg, featuremgmt.WithFeatures(featuremgmt.FlagAuthZGRPCServer), nil, tracing.InitializeTracerForTest(), prometheus.NewRegistry(),
		nil, &remoteLegacySetterService{Service: &recordingAccessControlService{}, err: setErr}, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	require.ErrorIs(t, err, setErr)
}

func TestProvideAuthZClientsCloudModeBindsEmbeddedLegacyCheck(t *testing.T) {
	cfg, err := setting.NewCfgFromBytes([]byte("[authorization]\nmode = cloud\nremote_address = authz:10000\n[grpc_client_authentication]\ntoken = t\ntoken_exchange_url = http://exchange\n"))
	require.NoError(t, err)
	service := &remoteLegacyBinderService{
		remoteLegacySetterService: remoteLegacySetterService{Service: &recordingAccessControlService{}},
		embedded:                  legacypermissions.NewEmbeddedClient(nil, cfg),
	}
	clients, err := ProvideAuthZClients(
		cfg, featuremgmt.WithFeatures(featuremgmt.FlagAuthZGRPCServer), nil, tracing.InitializeTracerForTest(), prometheus.NewRegistry(),
		nil, service, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	require.NoError(t, err)
	require.Same(t, service.embedded, ProvideAuthZLegacyAccessClient(clients))
	require.NotNil(t, service.remote)
}

func TestIntegrationProvideAuthZClientsInprocLegacyUserPermissionsConnection(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	const auth = "[grpc_client_authentication]\ntoken = t\ntoken_exchange_url = http://exchange\n"
	for _, tc := range []struct {
		name    string
		ini     string
		timeout time.Duration
		remote  bool
	}{
		{name: "not configured", ini: auth},
		{name: "configured", ini: auth + "[authorization]\nlegacy_user_permissions_remote_address = authz:10000\n", timeout: defaultLegacyUserPermissionsTimeout, remote: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := setting.NewCfgFromBytes([]byte(tc.ini))
			require.NoError(t, err)
			sql := db.NewTestStore(t)
			loader := legacypermissions.NewLoader(sql, legacypermissions.NewRoleCatalog(), resourcepermissions.NewActionSetService(), localcache.New(0, 0),
				cfg, &licensing.OSSLicensingService{}, nil)
			service := &remoteLegacySetterService{Service: &recordingAccessControlService{}}
			clients, err := ProvideAuthZClients(
				cfg, featuremgmt.WithFeatures(), nil, tracing.InitializeTracerForTest(), prometheus.NewRegistry(),
				sql, service, resourcepermissions.NewActionSetService(), nil,
				apiserver.ProvideEventualRestConfigProvider(), nil, loader, accesscontrol.NewScopeResolverRegistry(),
				acimpl.ProvideAccessControlTest(), permreg.ProvidePermissionRegistry(),
			)
			require.NoError(t, err)
			// LegacyCheck stays on the in-process channel in both cases.
			legacyCheck, ok := ProvideAuthZLegacyAccessClient(clients).(*legacyclient.LegacyClient)
			require.True(t, ok)
			if !tc.remote {
				require.Nil(t, service.remote)
				return
			}
			remote, ok := service.remote.(timeoutLegacyUserPermissionsClient)
			require.True(t, ok, "%T", service.remote)
			require.Equal(t, tc.timeout, remote.timeout)
			require.IsType(t, &legacyclient.LegacyClient{}, remote.LegacyUserPermissionsClient)
			require.NotSame(t, legacyCheck, remote.LegacyUserPermissionsClient)
		})
	}
}

func TestProvideAuthZClientsCloudModePrefersLegacyUserPermissionsConnection(t *testing.T) {
	cfg, err := setting.NewCfgFromBytes([]byte("[authorization]\nmode = cloud\nremote_address = authz:10000\ngrpc_client_timeout = 2s\n" +
		"legacy_user_permissions_remote_address = legacy-authz:10000\nlegacy_user_permissions_timeout = 3s\n" +
		"[grpc_client_authentication]\ntoken = t\ntoken_exchange_url = http://exchange\n"))
	require.NoError(t, err)
	service := &remoteLegacySetterService{Service: &recordingAccessControlService{}}
	// One registry for both connections: their client metrics must not collide.
	clients, err := ProvideAuthZClients(
		cfg, featuremgmt.WithFeatures(featuremgmt.FlagAuthZGRPCServer), nil, tracing.InitializeTracerForTest(), prometheus.NewRegistry(),
		nil, service, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	require.NoError(t, err)
	remote, ok := service.remote.(timeoutLegacyUserPermissionsClient)
	require.True(t, ok, "%T", service.remote)
	require.Equal(t, 3*time.Second, remote.timeout)
	require.NotSame(t, ProvideAuthZLegacyAccessClient(clients), remote.LegacyUserPermissionsClient)
}
