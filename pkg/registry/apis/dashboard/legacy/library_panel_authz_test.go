package legacy

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/libraryelements/model"
	"github.com/grafana/grafana/pkg/storage/legacysql"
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
