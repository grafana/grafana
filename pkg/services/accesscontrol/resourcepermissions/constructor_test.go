package resourcepermissions

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/api/routing"
	"github.com/grafana/grafana/pkg/registry/apis/iam"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/actest"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/services/user/usertest"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/util/testutil"
	"github.com/grafana/grafana/pkg/web"
)

func TestIntegrationInternalPermissionWriterResolvesTenantTables(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	sql := sqlstore.NewTestStore(t)
	helper := &legacysql.LegacyDatabaseHelper{DB: sql, Table: func(name string) string { return "tenant_" + name }}
	// Leave no default tables on this connection so every missed resolver fails.
	for _, table := range []string{"user", "role", "user_role", "permission", "team", "team_role", "builtin_role"} {
		_, err := sql.GetEngine().Exec("ALTER TABLE " + sql.Quote(table) + " RENAME TO " + sql.Quote(helper.Table(table)))
		require.NoError(t, err)
	}
	setOpenFeatureFlags(t, map[string]bool{
		featuremgmt.FlagResourcePermissionsBulkUserValidation: true,
		featuremgmt.FlagResourcePermissionsBulkUserWrites:     true,
	})
	users := &usertest.FakeUserService{
		ExpectedSignedInUser:       &user.SignedInUser{UserID: 7},
		ExpectedListUsersByIdOrUid: []*user.User{{ID: 7}, {ID: 8}},
	}
	options := Options{
		Resource: "items", ResourceAttribute: "id",
		Assignments:          Assignments{Users: true},
		PermissionsToActions: map[string][]string{"Read": {"items:read"}},
	}
	service, err := NewInternal(setting.NewCfg(), options, featuremgmt.WithFeatures(), nil, helper, nil, users, NewActionSetService())
	require.NoError(t, err)
	ctx := t.Context()
	assigned, err := service.SetPermissions(ctx, 1, "42",
		accesscontrol.SetResourcePermissionCommand{UserID: 7, Permission: "Read"},
		accesscontrol.SetResourcePermissionCommand{UserID: 8, Permission: "Read"})
	require.NoError(t, err)
	require.Len(t, assigned, 2)
	for _, p := range assigned {
		require.Equal(t, []string{"items:read"}, p.Actions)
	}
	_, err = service.SetUserPermission(ctx, 1, accesscontrol.User{ID: 7}, "42", "")
	require.NoError(t, err)
	_, err = service.SetPermissions(ctx, 1, "42",
		accesscontrol.SetResourcePermissionCommand{UserID: 7},
		accesscontrol.SetResourcePermissionCommand{UserID: 8})
	require.NoError(t, err)
	count, err := sql.GetEngine().Table(helper.Table("permission")).Where("scope = ?", "items:id:42").Count()
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestNewRequiresStartupDependencies(t *testing.T) {
	for _, missing := range []string{"router", "access control service"} {
		t.Run(missing, func(t *testing.T) {
			var router routing.RouteRegister = routing.NewRouteRegister()
			var service accesscontrol.Service = &actest.FakeService{}
			if missing == "router" {
				router = nil
			} else {
				service = nil
			}
			_, err := New(setting.NewCfg(), Options{}, featuremgmt.WithFeatures(), router, nil,
				actest.FakeAccessControl{}, service, nil, nil, nil, nil, NewActionSetService(), iam.Features{})
			require.ErrorContains(t, err, "use NewInternal")
		})
	}
}

func TestNewRegistersRoutesAndFixedRoles(t *testing.T) {
	for _, failRegistration := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "role registration failure"}[failRegistration], func(t *testing.T) {
			router := routing.NewRouteRegister()
			roles := &roleRegistrationRecorder{}
			if failRegistration {
				roles.err = errors.New("role registration failed")
			}
			options := Options{Resource: "teams", Assignments: Assignments{Users: true}}
			_, err := New(setting.NewCfg(), options, featuremgmt.WithFeatures(), router, nil,
				actest.FakeAccessControl{}, roles, sqlstore.NewTestStore(t, sqlstore.WithoutMigrator()),
				nil, nil, nil, NewActionSetService(), iam.Features{})
			require.ErrorIs(t, err, roles.err)
			require.Equal(t, FixedRoleRegistrations(options), roles.roles)
			routes := &routeRecorder{}
			router.Register(routes)
			if failRegistration {
				require.Empty(t, routes.paths)
			} else {
				require.Contains(t, routes.paths, "POST /api/access-control/teams/:resourceID/users/:userID")
				require.Contains(t, routes.paths, "GET /api/access-control/teams/:resourceID")
			}
		})
	}
}

type roleRegistrationRecorder struct {
	actest.FakeService
	roles []accesscontrol.RoleRegistration
	err   error
}

func (r *roleRegistrationRecorder) DeclareFixedRoles(roles ...accesscontrol.RoleRegistration) error {
	r.roles = append(r.roles, roles...)
	return r.err
}

type routeRecorder struct {
	paths []string
}

func (r *routeRecorder) Handle(method, path string, _ []web.Handler) {
	r.paths = append(r.paths, method+" "+path)
}

func (r *routeRecorder) Get(path string, handlers ...web.Handler) {
	r.Handle("GET", path, handlers)
}
