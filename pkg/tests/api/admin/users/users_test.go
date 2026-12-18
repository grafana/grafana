package users

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/configprovider"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/org/orgimpl"
	"github.com/grafana/grafana/pkg/services/quota/quotaimpl"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/tests"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/tests/testsuite"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

func TestIntegrationOrglessServerAdminCanManageUsers(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	testinfra.SQLiteIntegrationTest(t)

	dir, cfgPath := testinfra.CreateGrafDir(t, testinfra.GrafanaOpts{DisableAnonymous: true})
	addr, env := testinfra.StartGrafanaEnv(t, dir, cfgPath)

	tests.CreateUser(t, env.SQLStore, env.Cfg, user.CreateUserCommand{
		Login:          "org-admin",
		Password:       "password",
		OrgID:          1,
		DefaultOrgRole: string(org.RoleAdmin),
	})
	serverAdmin := tests.CreateUser(t, env.SQLStore, env.Cfg, user.CreateUserCommand{
		Login:    "server-admin",
		Password: "password",
		OrgID:    1,
		IsAdmin:  true,
	})

	status, _ := getAsServerAdmin(t, addr, "/api/users")
	require.Equal(t, http.StatusOK, status)

	orgService := provideOrgService(t, env.SQLStore, env.Cfg)
	require.NoError(t, orgService.RemoveOrgUser(t.Context(), &org.RemoveOrgUserCommand{
		OrgID:  1,
		UserID: serverAdmin,
	}))

	status, body := getAsServerAdmin(t, addr, "/api/access-control/user/permissions")
	require.Equal(t, http.StatusOK, status)
	permissions := map[string][]string{}
	require.NoError(t, json.Unmarshal(body, &permissions))
	require.Contains(t, permissions, accesscontrol.ActionUsersRead)

	status, body = getAsServerAdmin(t, addr, "/api/users")
	require.Equal(t, http.StatusOK, status, "/api/users: %s", body)
	users := []*user.UserSearchHitDTO{}
	require.NoError(t, json.Unmarshal(body, &users))
	logins := make([]string, 0, len(users))
	for _, u := range users {
		logins = append(logins, u.Login)
	}
	require.Contains(t, logins, "server-admin")

	status, body = getAsServerAdmin(t, addr, "/api/users/search")
	require.Equal(t, http.StatusOK, status, "/api/users/search: %s", body)
	pagedUsers := user.SearchUserQueryResult{}
	require.NoError(t, json.Unmarshal(body, &pagedUsers))
	require.Positive(t, pagedUsers.TotalCount)
}

func getAsServerAdmin(t *testing.T, addr, path string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("http://%s%s", addr, path), nil)
	require.NoError(t, err)
	req.SetBasicAuth("server-admin", "password")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, body
}

func provideOrgService(t *testing.T, store db.DB, cfg *setting.Cfg) org.Service {
	t.Helper()
	cfgProvider, err := configprovider.ProvideService(cfg)
	require.NoError(t, err)
	quotaService := quotaimpl.ProvideService(t.Context(), legacysql.NewDatabaseProvider(store), cfgProvider)
	orgService, err := orgimpl.ProvideService(legacysql.NewDatabaseProvider(store), cfg, quotaService)
	require.NoError(t, err)
	return orgService
}
