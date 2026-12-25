package legacypermissions_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/authz/rbac/legacypermissions"
)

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
