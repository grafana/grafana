package acimpl

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/grafana/authlib/types"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"

	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/actest"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/setting"
)

// remoteRoutingProvider enables authz.legacyUserPermissionsRemote only for the
// "remote" targeting key, so a test can see whether the request context was used.
type remoteRoutingProvider struct {
	openfeature.NoopProvider
	legacy, shadow bool
}

func (p remoteRoutingProvider) BooleanEvaluation(_ context.Context, flag string, fallback bool, ctx openfeature.FlattenedContext) openfeature.BoolResolutionDetail {
	switch flag {
	case featuremgmt.FlagAuthzLegacyUserPermissions:
		return openfeature.BoolResolutionDetail{Value: p.legacy}
	case featuremgmt.FlagAuthzLegacyUserPermissionsShadow:
		return openfeature.BoolResolutionDetail{Value: p.shadow}
	case featuremgmt.FlagAuthzLegacyUserPermissionsRemote:
		return openfeature.BoolResolutionDetail{Value: ctx[openfeature.TargetingKey] == "remote"}
	}
	return openfeature.BoolResolutionDetail{Value: fallback}
}

// recordingLegacyClient returns one permission whose action names the client.
type recordingLegacyClient struct {
	name string
	err  error
	mu   sync.Mutex
	gets int
	// searches counts search calls.
	searches int
}

func (c *recordingLegacyClient) LegacyCheck(context.Context, legacyclient.LegacyCheckRequest) (bool, error) {
	return c.name == "embedded", c.err
}

func (c *recordingLegacyClient) LegacyGetUserPermissions(context.Context, types.AuthInfo, legacyclient.LegacyGetUserPermissionsRequest) (legacyclient.LegacyGetUserPermissionsResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gets++
	if c.err != nil {
		return legacyclient.LegacyGetUserPermissionsResponse{}, c.err
	}
	return legacyclient.LegacyGetUserPermissionsResponse{Permissions: []types.Permission{{Action: c.name}}}, nil
}

func (c *recordingLegacyClient) LegacySearchUsersPermissions(context.Context, types.AuthInfo, legacyclient.LegacySearchUsersPermissionsRequest) (legacyclient.LegacySearchUsersPermissionsResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.searches++
	return legacyclient.LegacySearchUsersPermissionsResponse{}, nil
}

func (c *recordingLegacyClient) calls() (int, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gets, c.searches
}

func newRemoteRoutingService(t *testing.T, embedded, remote *recordingLegacyClient) *Service {
	t.Helper()
	s := &Service{
		openFeatureClient: openfeature.NewDefaultClient(),
		cfg:               setting.NewCfg(), features: featuremgmt.WithFeatures(),
		store:          actest.FakeStore{},
		actionResolver: resourcepermissions.NewActionSetService(),
		legacyShadow:   newPermissionShadow(t, nil, 32),
		legacyClient:   embedded,
	}
	require.NoError(t, s.SetRemoteLegacyUserPermissionsClient(remote))
	return s
}

func TestLegacyUserPermissionsRemoteRouting(t *testing.T) {
	for _, tc := range []struct {
		name          string
		legacy        bool
		shadow        bool
		target        string
		inTransaction bool
		// want is the authoritative result. compared is the client the shadow calls.
		want     string
		compared string
	}{
		{name: "local only", target: "remote", want: "local"},
		{name: "embedded authoritative", legacy: true, target: "embedded", want: "embedded"},
		{name: "remote authoritative", legacy: true, target: "remote", want: "remote"},
		{name: "remote authoritative inside a transaction uses embedded", legacy: true, target: "remote", inTransaction: true, want: "embedded"},
		{name: "embedded shadow", legacy: true, shadow: true, target: "embedded", want: "local", compared: "embedded"},
		{name: "remote shadow", legacy: true, shadow: true, target: "remote", want: "local", compared: "remote"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, openfeature.SetProviderAndWait(remoteRoutingProvider{legacy: tc.legacy, shadow: tc.shadow}))
			t.Cleanup(func() { require.NoError(t, openfeature.SetProviderAndWait(openfeature.NoopProvider{})) })
			embedded, remote := &recordingLegacyClient{name: "embedded"}, &recordingLegacyClient{name: "remote"}
			s := newRemoteRoutingService(t, embedded, remote)

			ctx := openfeature.WithTransactionContext(t.Context(), openfeature.NewEvaluationContext(tc.target, nil))
			if tc.inTransaction {
				ctx = context.WithValue(ctx, sqlstore.ContextSessionKey{}, &sqlstore.DBSession{})
			}
			got, err := s.GetUserPermissions(ctx, shadowRequester(), ac.Options{})
			require.NoError(t, err)
			want := []ac.Permission{{Action: tc.want}}
			if tc.want == "local" {
				want = []ac.Permission{SharedWithMeFolderPermission}
			}
			require.Equal(t, want, got)

			if tc.compared != "" {
				// The shadow reports a mismatch, because local and the fake clients differ.
				waitForShadow(t, s.legacyShadow, "error")
				shadowLabel := "legacy"
				if tc.compared == "remote" {
					shadowLabel = "mt"
				}
				for _, implementation := range []string{"current", shadowLabel} {
					require.Equal(t, 1, testutil.CollectAndCount(s.legacyShadow.duration.WithLabelValues(implementation).(prometheus.Histogram)), implementation)
				}
				require.Equal(t, 2, testutil.CollectAndCount(s.legacyShadow.duration))
			}
			for _, client := range []*recordingLegacyClient{embedded, remote} {
				gets, _ := client.calls()
				expected := 0
				if client.name == tc.want || client.name == tc.compared {
					expected = 1
				}
				require.Equal(t, expected, gets, client.name)
			}
		})
	}
}

func TestLegacyUserPermissionsRemoteErrorHasNoFallback(t *testing.T) {
	require.NoError(t, openfeature.SetProviderAndWait(remoteRoutingProvider{legacy: true}))
	t.Cleanup(func() { require.NoError(t, openfeature.SetProviderAndWait(openfeature.NoopProvider{})) })
	remoteErr := errors.New("remote unavailable")
	embedded, remote := &recordingLegacyClient{name: "embedded"}, &recordingLegacyClient{name: "remote", err: remoteErr}
	s := newRemoteRoutingService(t, embedded, remote)

	ctx := openfeature.WithTransactionContext(t.Context(), openfeature.NewEvaluationContext("remote", nil))
	got, err := s.GetUserPermissions(ctx, shadowRequester(), ac.Options{})
	require.ErrorIs(t, err, remoteErr)
	require.Empty(t, got)
	gets, _ := embedded.calls()
	require.Zero(t, gets)
}

func TestLegacyUserPermissionsRouterSearchStaysEmbedded(t *testing.T) {
	require.NoError(t, openfeature.SetProviderAndWait(remoteRoutingProvider{legacy: true}))
	t.Cleanup(func() { require.NoError(t, openfeature.SetProviderAndWait(openfeature.NoopProvider{})) })
	embedded, remote := &recordingLegacyClient{name: "embedded"}, &recordingLegacyClient{name: "remote"}
	router, err := NewLegacyUserPermissionsRouter(embedded, remote)
	require.NoError(t, err)

	ctx := openfeature.WithTransactionContext(t.Context(), openfeature.NewEvaluationContext("remote", nil))
	_, err = router.LegacySearchUsersPermissions(ctx, nil, legacyclient.LegacySearchUsersPermissionsRequest{})
	require.NoError(t, err)
	_, embeddedSearches := embedded.calls()
	_, remoteSearches := remote.calls()
	require.Equal(t, 1, embeddedSearches)
	require.Zero(t, remoteSearches)
}

func TestLegacyUserPermissionsRouterCheckStaysEmbedded(t *testing.T) {
	embedded, remote := &recordingLegacyClient{name: "embedded"}, &recordingLegacyClient{name: "remote", err: errors.New("remote check unavailable")}
	router, err := NewLegacyUserPermissionsRouter(embedded, remote)
	require.NoError(t, err)

	allowed, err := router.LegacyCheck(t.Context(), legacyclient.LegacyCheckRequest{})
	require.NoError(t, err)
	require.True(t, allowed)
}

func TestNewLegacyUserPermissionsRouterRequiresClients(t *testing.T) {
	client := &recordingLegacyClient{}
	for _, tc := range []struct {
		embedded, remote legacyclient.LegacyUserPermissionsClient
		err              string
	}{
		{embedded: nil, remote: client, err: "embedded legacy AuthZ client is not configured"},
		{embedded: client, remote: nil, err: "remote legacy AuthZ client is not configured"},
	} {
		t.Run(fmt.Sprint(tc.err), func(t *testing.T) {
			_, err := NewLegacyUserPermissionsRouter(tc.embedded, tc.remote)
			require.EqualError(t, err, tc.err)
			s := &Service{legacyClient: tc.embedded}
			require.EqualError(t, s.SetRemoteLegacyUserPermissionsClient(tc.remote), tc.err)
		})
	}
}
