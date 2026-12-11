package ossaccesscontrol

import (
	"context"
	"fmt"
	"strconv"

	"github.com/grafana/grafana/pkg/api/routing"
	"github.com/grafana/grafana/pkg/infra/db"
	iamapi "github.com/grafana/grafana/pkg/registry/apis/iam"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/apiserver"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/licensing"
	"github.com/grafana/grafana/pkg/services/serviceaccounts"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/services/team"
	"github.com/grafana/grafana/pkg/services/team/teamimpl"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/storage/legacysql/legacywatch"
)

type TeamPermissionsService struct {
	*resourcepermissions.Service
}

var (
	TeamMemberActions = []string{
		accesscontrol.ActionTeamsRead,
	}

	TeamAdminActions = []string{
		accesscontrol.ActionTeamsRead,
		accesscontrol.ActionTeamsDelete,
		accesscontrol.ActionTeamsWrite,
		accesscontrol.ActionTeamsPermissionsRead,
		accesscontrol.ActionTeamsPermissionsWrite,
	}
)

// TeamPermissionsRoleRegistrations returns the templated reader/writer fixed
// roles for team resource permissions (fixed:teams.permissions:reader and
// :writer). These mirror the roles declared by ProvideTeamPermissions through
// resourcepermissions.New; the identity fields below must match the Options
// passed there.
func TeamPermissionsRoleRegistrations() []accesscontrol.RoleRegistration {
	return resourcepermissions.FixedRoleRegistrations(resourcepermissions.Options{
		Resource:       teamPermissionsResource,
		ReaderRoleName: permissionReaderRoleName,
		WriterRoleName: permissionWriterRoleName,
		RoleGroup:      teamPermissionsRoleGroup,
	})
}

func ProvideTeamPermissions(
	cfg *setting.Cfg, features featuremgmt.FeatureToggles, router routing.RouteRegister, sql *sqlstore.SQLStore,
	iamFeatures iamapi.Features,
	ac accesscontrol.AccessControl, license licensing.Licensing, service accesscontrol.Service,
	teamService team.Service, userService user.Service, serviceAccountRetriever serviceaccounts.ServiceAccountRetriever,
	actionSetService resourcepermissions.ActionSetService,
	directRestConfigProvider apiserver.DirectRestConfigProvider,
	legacyWatch *legacywatch.Publisher,
) (*TeamPermissionsService, error) {
	helper, err := legacysql.NewDatabaseProvider(sql)(context.Background())
	if err != nil {
		return nil, err
	}
	options := teamPermissionsOptions(helper, teamService, directRestConfigProvider, legacyWatch)
	srv, err := resourcepermissions.New(cfg, options, features, router, license, ac, service, sql, teamService, userService, serviceAccountRetriever, actionSetService, iamFeatures)
	if err != nil {
		return nil, err
	}
	return &TeamPermissionsService{srv}, nil
}

// NewInternalTeamPermissions uses the same database and table resolver for the
// permission write, membership hook, and post-commit watch notification.
func NewInternalTeamPermissions(
	cfg *setting.Cfg, features featuremgmt.FeatureToggles, helper *legacysql.LegacyDatabaseHelper, license licensing.Licensing,
	teamService team.Service, userService user.Service, actionSetService resourcepermissions.ActionSetService,
	directRestConfigProvider apiserver.DirectRestConfigProvider, legacyWatch *legacywatch.Publisher,
) (*TeamPermissionsService, error) {
	options := teamPermissionsOptions(helper, teamService, directRestConfigProvider, legacyWatch)
	srv, err := resourcepermissions.NewInternal(cfg, options, features, license, helper, teamService, userService, actionSetService)
	if err != nil {
		return nil, err
	}
	return &TeamPermissionsService{srv}, nil
}

func teamPermissionsOptions(dbHelper *legacysql.LegacyDatabaseHelper, teamService team.Service,
	directRestConfigProvider apiserver.DirectRestConfigProvider, legacyWatch *legacywatch.Publisher,
) resourcepermissions.Options {
	return resourcepermissions.Options{
		Resource:           teamPermissionsResource,
		ResourceAttribute:  "id",
		OnlyManaged:        true,
		ResourceTranslator: team.UIDToIDHandler(teamService),
		ResourceValidator: func(ctx context.Context, orgID int64, resourceID string) error {
			ctx, span := tracer.Start(ctx, "accesscontrol.ossaccesscontrol.ProvideTeamerPermissions.ResourceValidator")
			defer span.End()

			id, err := strconv.ParseInt(resourceID, 10, 64)
			if err != nil {
				return err
			}

			_, err = teamService.GetTeamByID(ctx, &team.GetTeamByIDQuery{
				OrgID: orgID,
				ID:    id,
			})
			if err != nil {
				return err
			}

			return nil
		},
		Assignments: resourcepermissions.Assignments{
			Users:        true,
			Teams:        false,
			BuiltInRoles: false,
		},
		PermissionsToActions: map[string][]string{
			"Member": TeamMemberActions,
			"Admin":  TeamAdminActions,
		},
		ReaderRoleName: permissionReaderRoleName,
		WriterRoleName: permissionWriterRoleName,
		RoleGroup:      teamPermissionsRoleGroup,
		OnSetUser: func(session *db.Session, orgID int64, user accesscontrol.User, resourceID, permission string) error {
			teamId, err := strconv.ParseInt(resourceID, 10, 64)
			if err != nil {
				return err
			}
			switch permission {
			case "Member":
				err = teamimpl.AddOrUpdateTeamMemberHook(dbHelper, session, user.ID, orgID, teamId, user.IsExternal, team.PermissionTypeMember)
			case "Admin":
				err = teamimpl.AddOrUpdateTeamMemberHook(dbHelper, session, user.ID, orgID, teamId, user.IsExternal, team.PermissionTypeAdmin)
			case "":
				err = teamimpl.RemoveTeamMemberHook(dbHelper, session, &team.RemoveTeamMemberCommand{
					OrgID:  orgID,
					UserID: user.ID,
					TeamID: teamId,
				})
			default:
				return fmt.Errorf("invalid team permission type %s", permission)
			}
			if err != nil || !legacyWatch.Enabled() {
				return err
			}
			// Announcing is best effort: a failed lookup skips it rather than
			// failing the permission write.
			_ = teamimpl.QueueTeamMembershipChanged(dbHelper, session, orgID, teamId)
			return nil
		},
		OnSetUsers: func(session *db.Session, orgID int64, users []accesscontrol.User, resourceID, permission string) error {
			teamId, err := strconv.ParseInt(resourceID, 10, 64)
			if err != nil {
				return err
			}
			switch permission {
			case "Member":
				err = teamimpl.AddOrUpdateTeamMembersHook(dbHelper, session, orgID, teamId, users, team.PermissionTypeMember)
			case "Admin":
				err = teamimpl.AddOrUpdateTeamMembersHook(dbHelper, session, orgID, teamId, users, team.PermissionTypeAdmin)
			case "":
				userIDs := make([]int64, 0, len(users))
				for _, u := range users {
					userIDs = append(userIDs, u.ID)
				}
				err = teamimpl.RemoveTeamMembersHook(dbHelper, session, orgID, teamId, userIDs)
			default:
				return fmt.Errorf("invalid team permission type %s", permission)
			}
			if err != nil || !legacyWatch.Enabled() {
				return err
			}
			// One announcement covers the whole batch: consumers re-fetch the team.
			_ = teamimpl.QueueTeamMembershipChanged(dbHelper, session, orgID, teamId)
			return nil
		},
		RestConfigProvider: directRestConfigProvider,
	}
}
