package authz

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/services/authz/legacyclient"
)

type testUserPermissionsClient struct{}

func (*testUserPermissionsClient) GetUserPermissions(context.Context, authlib.AuthInfo, authlib.GetUserPermissionsRequest) (authlib.GetUserPermissionsResponse, error) {
	return authlib.GetUserPermissionsResponse{}, nil
}

func (*testUserPermissionsClient) InvalidateUserPermissions(context.Context, authlib.AuthInfo, authlib.GetUserPermissionsRequest) error {
	return nil
}

func TestAuthZClientsExposeCapabilitiesSeparately(t *testing.T) {
	accessClient := authlib.FixedAccessClient(true)
	legacyAccessClient := &legacyclient.LegacyClient{}
	permissionsClient := &testUserPermissionsClient{}
	clients := newAuthZClients(accessClient, legacyAccessClient, permissionsClient)

	require.Same(t, accessClient, ProvideAuthZAccessClient(clients))
	require.Same(t, legacyAccessClient, ProvideAuthZLegacyAccessClient(clients))
	require.Same(t, permissionsClient, ProvideAuthZUserPermissionsClient(clients))
}
