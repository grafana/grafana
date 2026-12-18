package legacypermissions_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/localcache"
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/authz/rbac/legacypermissions"
	"github.com/grafana/grafana/pkg/services/licensing"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationLoaderConcurrentSnapshots(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	sql := db.NewTestStore(t)
	permission := ac.Permission{Action: "users:read", Scope: "users:*"}
	seedGrant(t, sql, "managed:one", 1, 7, permission)
	loader := legacypermissions.NewLoader(sql, legacypermissions.NewRoleCatalog(),
		resourcepermissions.NewActionSetService(), localcache.New(0, 0),
		loaderConfig(true), &licensing.OSSLicensingService{},
	)
	requester := &user.SignedInUser{UserID: 7, OrgID: 1, OrgRole: org.RoleViewer}
	type result struct {
		permissions []ac.Permission
		err         error
	}
	start := make(chan struct{})
	results := make(chan result, 32)
	for range cap(results) {
		go func() {
			<-start
			permissions, err := loader.GetUserPermissions(t.Context(), requester, ac.Options{})
			results <- result{permissions, err}
		}()
	}
	close(start)
	for range cap(results) {
		got := <-results
		require.NoError(t, got.err)
		require.ElementsMatch(t, []ac.Permission{permission, {Action: "folders:read", Scope: "folders:uid:sharedwithme"}}, got.permissions)
	}
}

func TestRoleCatalogSnapshots(t *testing.T) {
	catalog := legacypermissions.NewRoleCatalog()
	roles := map[string][]ac.Permission{"Viewer": {{Action: "users:read"}, {Action: "users:read"}}}
	catalog.Replace(roles)
	roles["Viewer"][0].Action = "users:create"
	got := catalog.Permissions("Viewer")
	require.Equal(t, []ac.Permission{{Action: "users:read"}, {Action: "users:read"}}, got)
	got[0].Action = "users:delete"
	require.Equal(t, "users:read", catalog.Permissions("Viewer")[0].Action)
	catalog.Replace(nil)
	require.Empty(t, catalog.Permissions("Viewer"))
}
