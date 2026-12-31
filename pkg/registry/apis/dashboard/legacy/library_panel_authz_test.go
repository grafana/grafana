package legacy

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	authzlib "github.com/grafana/authlib/authz"
	"github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/libraryelements/model"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/storage/unified/migrations"
	"github.com/grafana/grafana/pkg/util/testutil"
	"github.com/stretchr/testify/require"
)

type libraryPanelTestClient struct {
	types.AccessClient
	check func(context.Context, types.AuthInfo, types.CheckRequest, string) (types.CheckResponse, error)
}

func (c libraryPanelTestClient) Check(ctx context.Context, user types.AuthInfo, req types.CheckRequest, parent string) (types.CheckResponse, error) {
	return c.check(ctx, user, req, parent)
}

func TestIntegrationLibraryPanelSQLAdapterUsesAuthZ(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	database := db.NewTestStore(t)
	require.NoError(t, database.WithDbSession(t.Context(), func(session *db.Session) error {
		_, err := session.Insert(&model.LibraryElement{OrgID: 7, UID: "panel", Name: "Panel", FolderUID: "parent", Kind: int64(model.PanelElement), Type: "text", Model: json.RawMessage(`{"type":"text"}`), Created: time.Now(), Updated: time.Now()},
			&model.LibraryElement{OrgID: 7, UID: "root", Name: "Root", Kind: int64(model.PanelElement), Type: "text", Model: json.RawMessage(`{"type":"text"}`), Created: time.Now(), Updated: time.Now()})
		return err
	}))
	requester := &identity.StaticRequester{Type: types.TypeUser, UserUID: "reader", OrgID: 7}
	ctx := identity.WithRequester(t.Context(), requester)
	for _, tc := range []struct {
		name, uid, parent string
		orgID             int64
		allowed, checkErr bool
		want, checks      int
	}{
		{name: "allowed parent", uid: "panel", parent: "parent", orgID: 7, allowed: true, want: 1, checks: 1},
		{name: "root normalization", uid: "root", parent: accesscontrol.GeneralFolderUID, orgID: 7, allowed: true, want: 1, checks: 1},
		{name: "denied", uid: "panel", parent: "parent", orgID: 7, checks: 1},
		{name: "error fails closed", uid: "panel", parent: "parent", orgID: 7, checkErr: true, checks: 1},
		{name: "different org does not select panel", uid: "panel", orgID: 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := libraryPanelTestClient{check: func(_ context.Context, user types.AuthInfo, req types.CheckRequest, parent string) (types.CheckResponse, error) {
				calls++
				require.Same(t, requester, user)
				require.Equal(t, types.CheckRequest{Namespace: "stacks-42", Group: "dashboard.grafana.app", Resource: "librarypanels", Verb: "get", Name: tc.uid}, req)
				require.Equal(t, tc.parent, parent)
				if tc.checkErr {
					return types.CheckResponse{Allowed: true}, errors.New("unavailable")
				}
				return types.CheckResponse{Allowed: tc.allowed}, nil
			}}
			adapter := NewDashboardSQLAccess(legacysql.NewDatabaseProvider(database), func(orgID int64) string { require.Equal(t, tc.orgID, orgID); return "stacks-42" }, nil, client)
			res, err := adapter.GetLibraryPanels(ctx, LibraryPanelQuery{OrgID: tc.orgID, UID: tc.uid})
			require.NoError(t, err)
			require.Len(t, res.Items, tc.want)
			require.Equal(t, tc.checks, calls)
		})
	}
}

func TestIntegrationLibraryPanelMigrationChecksPermissions(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	database := db.NewTestStore(t)
	require.NoError(t, database.WithDbSession(t.Context(), func(session *db.Session) error {
		for _, panel := range []model.LibraryElement{
			{OrgID: 7, UID: "root", Name: "Root"},
			{OrgID: 7, UID: "nested", Name: "Nested", FolderUID: "parent"},
			{OrgID: 8, UID: "other-org", Name: "Other org"},
		} {
			panel.Kind = int64(model.PanelElement)
			panel.Type = "text"
			panel.Model = json.RawMessage(`{"type":"text"}`)
			panel.Created, panel.Updated = time.Now(), time.Now()
			if _, err := session.Insert(&panel); err != nil {
				return err
			}
		}
		return nil
	}))
	// Service-only checks validate token grants locally and must not need an RPC connection.
	migrator := NewMigratorAccess(legacysql.NewDatabaseProvider(database), nil, authzlib.NewClient(nil))
	for _, tc := range []struct {
		name    string
		ctx     context.Context
		want    []string
		wantErr bool
	}{
		{name: "migration service identity", ctx: identity.WithServiceIdentityForSingleNamespaceContext(t.Context(), "org-7"), want: []string{"root", "nested"}},
		{name: "without requester", ctx: t.Context(), wantErr: true},
		{name: "different namespace", ctx: identity.WithServiceIdentityForSingleNamespaceContext(t.Context(), "org-8")},
		{name: "without dashboard grant", ctx: identity.WithServiceIdentityForSingleNamespaceContext(t.Context(), "org-7", func(r *identity.StaticRequester) {
			r.AccessTokenClaims.Rest.Permissions = []string{"folder.grafana.app:*"}
		})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stream := &recordingLibraryPanelStream{}
			err := migrator.MigrateLibraryPanels(tc.ctx, 7, migrations.MigrateOptions{
				Namespace: "org-7", Progress: func(int, string) {},
			}, stream)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			names := make([]string, 0, len(stream.requests))
			for _, req := range stream.requests {
				require.Equal(t, "org-7", req.Key.Namespace)
				names = append(names, req.Key.Name)
			}
			require.ElementsMatch(t, tc.want, names)
		})
	}
}

func TestLibraryPanelSQLAdapterRequiresAuthZClient(t *testing.T) {
	adapter := NewDashboardSQLAccess(nil, types.OrgNamespaceFormatter, nil, nil)
	ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Type: types.TypeUser, UserUID: "reader", OrgID: 7})
	res, err := adapter.GetLibraryPanels(ctx, LibraryPanelQuery{OrgID: 7})
	require.EqualError(t, err, "library panel authorization is not configured")
	require.Nil(t, res)
}
