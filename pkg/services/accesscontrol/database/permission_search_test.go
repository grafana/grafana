package database

import (
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/util/xorm/core"
)

func TestSearchUsersPermissionsJoinHint(t *testing.T) {
	const hinted = "SELECT /*+ JOIN_PREFIX(p) */ user_id,"
	const unhinted = "SELECT user_id,"

	for _, tc := range []struct {
		name   string
		dbType core.DbType
		search accesscontrol.SearchOptions
		want   string
	}{
		{"org prefix", core.MYSQL, accesscontrol.SearchOptions{ActionPrefix: "grafana-irm-app"}, hinted},
		{"org exact action", core.MYSQL, accesscontrol.SearchOptions{Action: "dashboards:read"}, hinted},
		{"org scope only", core.MYSQL, accesscontrol.SearchOptions{Scope: "folders:uid:abc"}, unhinted},
		{"user only", core.MYSQL, accesscontrol.SearchOptions{UserID: 1}, unhinted},
		{"user prefix", core.MYSQL, accesscontrol.SearchOptions{UserID: 1, ActionPrefix: "grafana-assistant-app"}, unhinted},
		{"user exact action", core.MYSQL, accesscontrol.SearchOptions{UserID: 1, Action: "plugins.app:access"}, unhinted},
		{"user scoped action", core.MYSQL, accesscontrol.SearchOptions{UserID: 1, Action: "folders:write", Scope: "folders:uid:abc"}, unhinted},
		{"postgres org prefix", core.POSTGRES, accesscontrol.SearchOptions{ActionPrefix: "grafana-irm-app"}, unhinted},
		{"sqlite org prefix", core.SQLITE, accesscontrol.SearchOptions{ActionPrefix: "grafana-irm-app"}, unhinted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := newRoleStoreSQLMockDB(t, tc.dbType)
			mock.ExpectQuery("^" + regexp.QuoteMeta(tc.want)).
				WillReturnRows(sqlmock.NewRows([]string{"user_id", "action", "scope"}))
			_, err := ProvideService(db).SearchUsersPermissions(t.Context(), 1, tc.search)
			require.NoError(t, err)
		})
	}
}
