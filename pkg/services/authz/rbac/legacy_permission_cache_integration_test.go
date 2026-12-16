package rbac

import (
	"context"
	"errors"
	"testing"

	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/authz/rbac/store"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationLegacyPermissionCacheSharedGrantRevocation(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	for _, mutation := range []string{"team", "built-in role", "bulk team", "bulk built-in role", "delete resource"} {
		for _, outcome := range []string{"commit", "rollback", "write failure"} {
			if mutation == "delete resource" && outcome == "write failure" {
				continue
			}
			t.Run(mutation+"/"+outcome, func(t *testing.T) {
				database := sqlstore.NewTestStore(t)
				service := setupService()
				service.permissionStore = store.NewSQLPermissionStore(legacysql.NewDatabaseProvider(database), service.tracer, false)
				permissions := resourcepermissions.NewStore(setting.NewCfg(), database, featuremgmt.WithFeatures())
				ctx := scopeCacheContext(t)
				ns := types.NamespaceInfo{Value: "org-12", OrgID: 12}
				query := store.PermissionsQuery{OrgID: 12, UserID: 1, TeamIDs: []int64{42}, Role: "Viewer", Action: "dashboards:read"}
				command := resourcepermissions.SetResourcePermissionCommand{
					Resource: "dashboards", ResourceAttribute: "uid", ResourceID: "shared", Actions: []string{query.Action},
				}
				teamGrant := mutation == "team" || mutation == "bulk team"
				if teamGrant {
					_, err := permissions.SetTeamResourcePermission(ctx, ns.OrgID, 42, command, nil)
					require.NoError(t, err)
				} else {
					_, err := permissions.SetBuiltInResourcePermission(ctx, ns.OrgID, "Viewer", command, nil)
					require.NoError(t, err)
				}
				events := 0
				database.Bus().AddEventListener(func(ctx context.Context, event *accesscontrol.OrgPermissionsChanged) error {
					require.False(t, sqlstore.IsInTransaction(ctx))
					events++
					return service.InvalidateLegacyOrgPermissions(ctx, ns.Value, event.OrgID)
				})
				scopes, hit, err := service.getLegacyPermissionScopes(ctx, ns, query, false)
				require.NoError(t, err)
				require.False(t, hit)
				require.Equal(t, []string{"dashboards:uid:shared"}, scopes)
				_, hit, err = service.getLegacyPermissionScopes(ctx, ns, query, false)
				require.NoError(t, err)
				require.True(t, hit)

				failure := errors.New("permission write rolled back")
				var hookErr error
				if outcome == "write failure" {
					hookErr = failure
				}
				hooks := resourcepermissions.ResourceHooks{
					Team:        func(*sqlstore.DBSession, int64, int64, string, string) error { return hookErr },
					BuiltInRole: func(*sqlstore.DBSession, int64, string, string, string) error { return hookErr },
				}
				command.Actions = nil
				err = database.InTransaction(ctx, func(txCtx context.Context) error {
					var err error
					switch mutation {
					case "team":
						_, err = permissions.SetTeamResourcePermission(txCtx, ns.OrgID, 42, command, hooks.Team)
					case "built-in role":
						_, err = permissions.SetBuiltInResourcePermission(txCtx, ns.OrgID, "Viewer", command, hooks.BuiltInRole)
					case "bulk team", "bulk built-in role":
						assignment := resourcepermissions.SetResourcePermissionsCommand{SetResourcePermissionCommand: command}
						if teamGrant {
							assignment.TeamID = 42
						} else {
							assignment.BuiltinRole = "Viewer"
						}
						_, err = permissions.SetResourcePermissions(txCtx, ns.OrgID, []resourcepermissions.SetResourcePermissionsCommand{assignment}, hooks)
					case "delete resource":
						err = permissions.DeleteResourcePermissions(txCtx, ns.OrgID, &resourcepermissions.DeleteResourcePermissionsCmd{
							Resource: command.Resource, ResourceAttribute: command.ResourceAttribute, ResourceID: command.ResourceID,
						})
					}
					require.Zero(t, events, "shared grants must not be invalidated before commit")
					if err != nil {
						return err
					}
					if outcome == "rollback" {
						return failure
					}
					return nil
				})
				if outcome == "commit" {
					require.NoError(t, err)
					require.Equal(t, 1, events)
				} else {
					require.ErrorIs(t, err, failure)
					require.Zero(t, events)
				}
				scopes, hit, err = service.getLegacyPermissionScopes(ctx, ns, query, false)
				require.NoError(t, err)
				if outcome == "commit" {
					require.False(t, hit)
					require.Empty(t, scopes, "revoked shared grants must disappear before cache expiry")
				} else {
					require.True(t, hit)
					require.Equal(t, []string{"dashboards:uid:shared"}, scopes)
				}
			})
		}
	}
}
