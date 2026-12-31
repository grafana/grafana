package common

import (
	"strconv"
	"testing"

	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/dynamic"

	"github.com/grafana/grafana/apps/alerting/notifications/pkg/apis/alertingnotifications/v1beta1"
	"github.com/grafana/grafana/pkg/infra/db"
	alertingnotifications "github.com/grafana/grafana/pkg/registry/apps/alerting/notifications"
	"github.com/grafana/grafana/pkg/registry/apps/alerting/notifications/routingtree"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/ossaccesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	v1 "github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1/store"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/team"
	"github.com/grafana/grafana/pkg/services/team/teamimpl"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	legacyalerting "github.com/grafana/grafana/pkg/tests/api/alerting"
	"github.com/grafana/grafana/pkg/tests/apiserver"
)

type Environment struct {
	*apiserver.Environment
	Org1 apiserver.OrgUsers
}

func NewTestEnvironment(t *testing.T, opts apiserver.Options) *Environment {
	t.Helper()
	env := NewEnvironment(t, opts)
	users := env.CreateOrgUsers(t, apiserver.OrgUsersArgs{GrafanaAdmin: true})
	require.NoError(t, env.HTTPServer.AlertNG.MultiOrgAlertmanager.LoadAndSyncAlertmanagersForOrgs(env.Context(t.Context())))
	return &Environment{Environment: env, Org1: users}
}

func (e *Environment) LegacyClient(t *testing.T, caller apiserver.User) legacyalerting.LegacyApiClient {
	t.Helper()
	client, baseURL := e.HTTPClient(t, caller)
	return legacyalerting.NewAlertingLegacyAPIClientWithHTTPClient(baseURL, client)
}

func (e *Environment) CreateUser(t *testing.T, name string, orgID int64, role org.RoleType, grants []resourcepermissions.SetResourcePermissionCommand) apiserver.User {
	t.Helper()
	caller := e.Environment.CreateUser(t, &user.CreateUserCommand{
		Login: name, Name: name, Email: name + "@example.com", Password: user.Password(name),
		OrgID: orgID, DefaultOrgRole: string(role),
	})
	e.SetPermissions(t, caller, grants)
	return caller
}

func (e *Environment) CreateOrg(t *testing.T) int64 {
	t.Helper()
	organization, err := e.Organizations.CreateWithMember(e.Context(t.Context()), &org.CreateOrgCommand{
		Name: "OrgB", UserID: e.Org1.Admin.Identity.UserID,
	})
	require.NoError(t, err)
	return organization.ID
}

func (e *Environment) CreateStaffTeam(t *testing.T) team.Team {
	t.Helper()
	ctx := e.Context(t.Context())
	staff, err := e.Teams.CreateTeam(ctx, &team.CreateTeamCommand{OrgID: e.Org1.OrgID, Name: "Staff"})
	require.NoError(t, err)
	// Seed legacy memberships without warming the signed-in-user cache before
	// the memberships exist, as the permission service's validation would do.
	database, err := legacysql.NewDatabaseProvider(e.DB)(ctx)
	require.NoError(t, err)
	store := resourcepermissions.NewStore(e.Cfg, e.DB, e.Features)
	for _, member := range []struct {
		caller     apiserver.User
		permission team.PermissionType
		actions    []string
	}{
		{e.Org1.Admin, team.PermissionTypeAdmin, ossaccesscontrol.TeamAdminActions},
		{e.Org1.Editor, team.PermissionTypeMember, ossaccesscontrol.TeamMemberActions},
	} {
		_, err := store.SetUserResourcePermission(ctx, e.Org1.OrgID,
			accesscontrol.User{ID: member.caller.Identity.UserID},
			resourcepermissions.SetResourcePermissionCommand{
				Actions:           member.actions,
				Permission:        member.permission.String(),
				Resource:          "teams",
				ResourceAttribute: "id",
				ResourceID:        strconv.FormatInt(staff.ID, 10),
			}, func(session *db.Session, orgID int64, u accesscontrol.User, _, _ string) error {
				return teamimpl.AddOrUpdateTeamMemberHook(database, session, u.ID, orgID, staff.ID, false, member.permission)
			})
		require.NoError(t, err)
	}
	return staff
}

// NewEnvironment starts the notification APIs with the production alerting services.
func NewEnvironment(t *testing.T, opts apiserver.Options) *apiserver.Environment {
	t.Helper()
	opts.FeatureFlags = append(opts.FeatureFlags, featuremgmt.FlagAppPlatformGrpcClientAuth)
	configure := opts.Configure
	opts.Configure = func(cfg *setting.Cfg) {
		cfg.UnifiedAlerting.Enabled = new(true)
		cfg.UnifiedAlerting.ExecuteAlerts = false
		if configure != nil {
			configure(cfg)
		}
	}
	register := opts.Register
	opts.Register = func(env *apiserver.Environment) {
		app, err := alertingnotifications.RegisterAppInstaller(env.Cfg, env.HTTPServer.AlertNG)
		require.NoError(t, err)
		env.Registrar.RegisterAppInstaller(app)
		if register != nil {
			register(env)
		}
	}
	return apiserver.New(t, opts)
}

func (e *Environment) ReceiverClient(t *testing.T, user apiserver.User) *apiserver.TypedClient[v1beta1.Receiver, v1beta1.ReceiverList] {
	t.Helper()

	client, err := dynamic.NewForConfig(e.ClientConfig(user))
	require.NoError(t, err)

	return &apiserver.TypedClient[v1beta1.Receiver, v1beta1.ReceiverList]{
		Client: client.Resource(
			v1beta1.ReceiverKind().GroupVersionResource()).
			Namespace("default"),
	}
}

func (e *Environment) RoutingTreeClient(t *testing.T, user apiserver.User) *apiserver.TypedClient[v1beta1.RoutingTree, v1beta1.RoutingTreeList] {
	t.Helper()

	client, err := dynamic.NewForConfig(e.ClientConfig(user))
	require.NoError(t, err)

	return &apiserver.TypedClient[v1beta1.RoutingTree, v1beta1.RoutingTreeList]{
		Client: client.Resource(
			v1beta1.RoutingTreeKind().GroupVersionResource()).Namespace("default"),
	}
}

func (e *Environment) TemplateGroupClient(t *testing.T, user apiserver.User) *apiserver.TypedClient[v1beta1.TemplateGroup, v1beta1.TemplateGroupList] {
	t.Helper()

	client, err := dynamic.NewForConfig(e.ClientConfig(user))
	require.NoError(t, err)

	return &apiserver.TypedClient[v1beta1.TemplateGroup, v1beta1.TemplateGroupList]{
		Client: client.Resource(
			v1beta1.TemplateGroupKind().GroupVersionResource()).Namespace("default"),
	}
}

func (e *Environment) TimeIntervalClient(t *testing.T, user apiserver.User) *apiserver.TypedClient[v1beta1.TimeInterval, v1beta1.TimeIntervalList] {
	t.Helper()

	client, err := dynamic.NewForConfig(e.ClientConfig(user))
	require.NoError(t, err)

	return &apiserver.TypedClient[v1beta1.TimeInterval, v1beta1.TimeIntervalList]{
		Client: client.Resource(
			v1beta1.TimeIntervalKind().GroupVersionResource()).Namespace("default"),
	}
}

// UpdateDefaultRoute helper method to update the default route based on the persisted definition.
func (e *Environment) UpdateDefaultRoute(t *testing.T, user apiserver.User, r *store.RouteDB) {
	t.Helper()
	routeClient, err := v1beta1.NewRoutingTreeClientFromGenerator(e.ClientRegistry(user))
	require.NoError(t, err)
	route := v1.NewManagedRoute(models.DefaultRoutingTreeName, v1.RouteToModel(r))
	route.Version = "" // Avoid version conflict.
	v1route, err := routingtree.ConvertToK8sResource(user.Identity.GetOrgID(), route, route.GetUID(), func(int64) string { return user.Identity.Namespace }, nil)
	require.NoError(t, err)
	_, err = routeClient.Update(t.Context(), v1route, resource.UpdateOptions{})
	require.NoError(t, err)
}
