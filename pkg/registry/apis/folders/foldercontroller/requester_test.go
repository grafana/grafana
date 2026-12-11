package foldercontroller

import (
	"context"
	"errors"
	"testing"

	authnlib "github.com/grafana/authlib/authn"
	claims "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/authn"
	"github.com/grafana/grafana/pkg/services/authn/authntest"
)

type resolver struct {
	authntest.FakeService
	orgID   int64
	typedID string
	ident   *authn.Identity
	err     error
}

func (r *resolver) ResolveIdentity(_ context.Context, orgID int64, typedID string) (*authn.Identity, error) {
	r.orgID, r.typedID = orgID, typedID
	return r.ident, r.err
}

func TestInProcessActAs(t *testing.T) {
	subject := &authnlib.TokenExchangeSubject{Sub: "user:42", Identifier: "u-42", Type: "user", Namespace: "org-3"}

	t.Run("deletes as the resolved requester, narrowed to the cascade's actions", func(t *testing.T) {
		r := &resolver{ident: &authn.Identity{ID: "42", UID: "u-42", Type: claims.TypeUser, OrgID: 3, Permissions: map[int64]map[string][]string{
			3: {
				"dashboards:delete": {"folders:uid:a"},
				"dashboards:write":  {"folders:uid:a"},
				"folders:delete":    {"folders:uid:a"},
				"folders:write":     {"folders:uid:a"},
			},
		}}}

		decorate, err := newInProcessActAs(r)(t.Context(), subject)
		require.NoError(t, err)
		require.Equal(t, int64(3), r.orgID)
		require.Equal(t, "user:42", r.typedID)

		got, err := identity.GetRequester(decorate(t.Context()))
		require.NoError(t, err)
		require.Equal(t, "u-42", got.GetIdentifier())
		require.Equal(t, map[string][]string{
			"dashboards:delete": {"folders:uid:a"},
			"folders:delete":    {"folders:uid:a"},
			"folders:write":     {"folders:uid:a"},
		}, got.GetPermissions(), "marking a subfolder terminating is a folder update")
	})

	t.Run("a requester that cannot be resolved fails the delete", func(t *testing.T) {
		boom := errors.New("user not found")
		_, err := newInProcessActAs(&resolver{err: boom})(t.Context(), subject)
		require.ErrorIs(t, err, boom)
	})

	t.Run("an ID that now names another account fails the delete", func(t *testing.T) {
		r := &resolver{ident: &authn.Identity{ID: "42", UID: "someone-else", Type: claims.TypeUser, OrgID: 3}}
		_, err := newInProcessActAs(r)(t.Context(), subject)
		require.Error(t, err)
	})

	t.Run("a requester resolved into another org fails the delete", func(t *testing.T) {
		// The user store reports OrgID -1 for a user with no role in the org asked for.
		r := &resolver{ident: &authn.Identity{ID: "42", UID: "u-42", Type: claims.TypeUser, OrgID: -1, Permissions: map[int64]map[string][]string{
			-1: {"dashboards:write": {"*"}},
		}}}
		_, err := newInProcessActAs(r)(t.Context(), subject)
		require.Error(t, err)
	})

	t.Run("a namespace without an org fails the delete", func(t *testing.T) {
		_, err := newInProcessActAs(&resolver{})(t.Context(), &authnlib.TokenExchangeSubject{Sub: "user:42", Namespace: "bogus"})
		require.Error(t, err)
	})
}
