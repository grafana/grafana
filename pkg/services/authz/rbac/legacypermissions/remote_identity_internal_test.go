package legacypermissions

import (
	"strconv"
	"testing"
	"time"

	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/tracing"
	authzv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/team"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationLoadRemoteIdentity(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	sql := db.NewTestStore(t)
	now := time.Now()
	require.NoError(t, sql.WithDbSession(t.Context(), func(sess *db.Session) error {
		_, err := sess.Insert(&user.User{ID: 7, UID: "stored-user", Login: "stored-user", Created: now, Updated: now}, &org.OrgUser{OrgID: 1, UserID: 7, Role: org.RoleViewer, Created: now, Updated: now})
		if err != nil {
			return err
		}
		for i := int64(1); i <= 51; i++ {
			if _, err = sess.Insert(&team.Team{ID: i, UID: "team-" + strconv.FormatInt(i, 10), OrgID: 1, Name: "team-" + strconv.FormatInt(i, 10), Created: now, Updated: now}, &team.TeamMember{UID: "member-" + strconv.FormatInt(i, 10), OrgID: 1, UserID: 7, TeamID: i, Created: now, Updated: now}); err != nil {
				return err
			}
		}
		return nil
	}))
	cfg := setting.NewCfg()
	// The server ignores the process anonymous role.
	cfg.Anonymous.OrgRole = "Editor"
	server := NewRemoteServer(&Loader{store: permissionStore{database: legacysql.NewDatabaseProvider(sql)}, cfg: cfg}, nil, tracing.InitializeTracerForTest())
	ns, err := types.ParseNamespace("stacks-1")
	require.NoError(t, err)
	ctx := request.WithNamespace(t.Context(), ns.Value)
	forgedID := int64(999)
	supplied := &authzv1.LegacyPermissionIdentity{Type: "user", Uid: "stored-user", InternalId: &forgedID, OrgRole: "Admin", IsGrafanaAdmin: true, TeamIds: []int64{999}, Groups: []string{"external-group"}}
	got, err := server.loadIdentity(ctx, ns, supplied, 1)
	require.NoError(t, err)
	require.Equal(t, int64(7), got.GetInternalId())
	require.Equal(t, "stored-user", got.Uid)
	require.Equal(t, "Viewer", got.OrgRole)
	require.False(t, got.IsGrafanaAdmin)
	require.True(t, got.HasUniqueId)
	require.Len(t, got.TeamIds, 51)
	require.Equal(t, supplied.Groups, got.Groups)
	require.Equal(t, int64(999), supplied.GetInternalId())
	for _, orgID := range []int64{0, -1} {
		global, err := server.loadIdentity(ctx, ns, supplied, orgID)
		require.NoError(t, err)
		require.Equal(t, "None", global.OrgRole)
		require.Empty(t, global.TeamIds)
		require.False(t, global.IsGrafanaAdmin)
	}
	supplied.Uid = "missing"
	_, err = server.loadIdentity(ctx, ns, supplied, 1)
	require.Error(t, err)
	supplied.Type = "anonymous"
	got, err = server.loadIdentity(ctx, ns, supplied, 1)
	require.NoError(t, err)
	require.Equal(t, "0", got.Uid)
	require.Empty(t, got.Groups)
	require.Equal(t, "Viewer", got.OrgRole)
	require.Nil(t, got.InternalId)
	require.False(t, got.IsGrafanaAdmin)
	require.Empty(t, got.TeamIds)
	require.False(t, got.HasUniqueId)
	got, err = server.loadIdentity(ctx, ns, supplied, 0)
	require.NoError(t, err)
	require.Empty(t, got.Uid)
	require.Empty(t, got.Groups)
	require.Equal(t, "None", got.OrgRole)
	require.NoError(t, sql.WithDbSession(t.Context(), func(sess *db.Session) error {
		_, err := sess.Where("id = ?", 7).Cols("is_admin").Update(&user.User{IsAdmin: true})
		return err
	}))
	supplied.Type = "user"
	supplied.Uid = "stored-user"
	got, err = server.loadIdentity(ctx, ns, supplied, 0)
	require.NoError(t, err)
	require.True(t, got.IsGrafanaAdmin)
	require.Equal(t, "None", got.OrgRole)
}

// TestIntegrationLoadRemoteIdentityNumericUID checks that a numeric UID is an
// internal ID only when the request's internal ID has the same value.
func TestIntegrationLoadRemoteIdentityNumericUID(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	sql := db.NewTestStore(t)
	now := time.Now()
	require.NoError(t, sql.WithDbSession(t.Context(), func(sess *db.Session) error {
		// User 8 has the numeric UID "7", which is also the internal ID of user 7.
		_, err := sess.Insert(
			&user.User{ID: 7, UID: "stored-user", Login: "stored-user", Created: now, Updated: now},
			&user.User{ID: 8, UID: "7", Login: "numeric-uid", Email: "numeric-uid@example.com", Created: now, Updated: now},
			&org.OrgUser{OrgID: 1, UserID: 7, Role: org.RoleViewer, Created: now, Updated: now},
			&org.OrgUser{OrgID: 1, UserID: 8, Role: org.RoleEditor, Created: now, Updated: now})
		return err
	}))
	server := NewRemoteServer(&Loader{store: permissionStore{database: legacysql.NewDatabaseProvider(sql)}, cfg: setting.NewCfg()}, nil, tracing.InitializeTracerForTest())
	ns, err := types.ParseNamespace("stacks-1")
	require.NoError(t, err)
	ctx := request.WithNamespace(t.Context(), ns.Value)
	id := func(v int64) *int64 { return &v }
	for _, tc := range []struct {
		name       string
		uid        string
		internalID *int64
		// wantID is the internal ID of the loaded user. Zero means the lookup fails.
		wantID  int64
		wantUID string
	}{
		{name: "UID", uid: "stored-user", internalID: id(7), wantID: 7, wantUID: "stored-user"},
		{name: "numeric UID without internal ID", uid: "7", wantID: 8, wantUID: "7"},
		{name: "numeric UID with a different internal ID", uid: "7", internalID: id(999), wantID: 8, wantUID: "7"},
		{name: "internal ID fallback", uid: "7", internalID: id(7), wantID: 7, wantUID: "stored-user"},
		{name: "internal ID fallback for the numeric UID user", uid: "8", internalID: id(8), wantID: 8, wantUID: "7"},
		{name: "numeric value is not an internal ID", uid: "8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := server.loadIdentity(ctx, ns, &authzv1.LegacyPermissionIdentity{Type: "user", Uid: tc.uid, InternalId: tc.internalID}, 1)
			if tc.wantID == 0 {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantID, got.GetInternalId())
			require.Equal(t, tc.wantUID, got.Uid)
		})
	}
}
