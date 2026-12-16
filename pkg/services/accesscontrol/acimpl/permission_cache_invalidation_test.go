package acimpl

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationPermissionCacheInvalidation(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	s := setupTestEnv(t, false)
	requester := &user.SignedInUser{UserID: 7, OrgID: 12, OrgRole: org.RoleNone}
	var invalidated []identity.Requester
	s.SetUserPermissionCacheInvalidator(func(_ context.Context, got identity.Requester) error {
		invalidated = append(invalidated, got)
		return nil
	})
	for _, enumerate := range []struct {
		name string
		get  func(context.Context, identity.Requester, accesscontrol.Options) ([]accesscontrol.Permission, error)
	}{
		{"public", s.GetUserPermissions},
		{"local", s.GetLocalUserPermissions},
	} {
		t.Run(enumerate.name, func(t *testing.T) {
			invalidated = nil
			_, err := enumerate.get(t.Context(), requester, accesscontrol.Options{})
			require.NoError(t, err)
			require.Empty(t, invalidated, "ordinary enumeration must retain AuthZ grants")
			_, err = enumerate.get(t.Context(), requester, accesscontrol.Options{ReloadCache: true})
			require.NoError(t, err)
			require.NotEmpty(t, invalidated)
			for _, got := range invalidated {
				require.Same(t, requester, got)
			}
		})
	}
	invalidated = nil
	s.ClearUserPermissionCache(requester)
	require.Equal(t, []identity.Requester{requester}, invalidated)
}

func TestPermissionCacheInvalidationFailureStopsRefresh(t *testing.T) {
	cacheErr := errors.New("cache unavailable")
	s := &Service{}
	s.SetUserPermissionCacheInvalidator(func(context.Context, identity.Requester) error { return cacheErr })
	requester := &user.SignedInUser{UserID: 7, OrgID: 12}
	_, err := s.GetUserPermissions(t.Context(), requester, accesscontrol.Options{ReloadCache: true})
	require.ErrorIs(t, err, cacheErr)
	_, err = s.GetLocalUserPermissions(t.Context(), requester, accesscontrol.Options{ReloadCache: true})
	require.ErrorIs(t, err, cacheErr)
}
