package resourcepermissions

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/dashboards"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/org/orgimpl"
	"github.com/grafana/grafana/pkg/services/quota/quotatest"
	"github.com/grafana/grafana/pkg/services/serviceaccounts"
	"github.com/grafana/grafana/pkg/services/sqlstore/migrator"
	"github.com/grafana/grafana/pkg/services/supportbundles/supportbundlestest"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/services/user/userimpl"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/tests/testsuite"
	"github.com/grafana/grafana/pkg/util/testutil"
)

type setUserResourcePermissionTest struct {
	desc              string
	orgID             int64
	userID            int64
	actions           []string
	resource          string
	resourceID        string
	resourceAttribute string
	seeds             []SetResourcePermissionCommand
}

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

func TestIntegrationStore_SetUserResourcePermission(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	tests := []setUserResourcePermissionTest{
		{
			desc:              "should set resource permission for user",
			userID:            1,
			actions:           []string{"datasources:query"},
			resource:          "datasources",
			resourceID:        "1",
			resourceAttribute: "uid",
		},
		{
			desc:              "should remove resource permission for user",
			orgID:             1,
			userID:            1,
			actions:           []string{},
			resource:          "datasources",
			resourceID:        "1",
			resourceAttribute: "uid",
			seeds: []SetResourcePermissionCommand{
				{
					Actions:    []string{"datasources:query"},
					Resource:   "datasources",
					ResourceID: "1",
				},
			},
		},
		{
			desc:              "should add new resource permission for user",
			orgID:             1,
			userID:            1,
			actions:           []string{"datasources:query", "datasources:write"},
			resource:          "datasources",
			resourceID:        "1",
			resourceAttribute: "uid",
			seeds: []SetResourcePermissionCommand{
				{
					Actions:    []string{"datasources:write"},
					Resource:   "datasources",
					ResourceID: "1",
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.desc, func(t *testing.T) {
			store, _, _ := setupTestEnv(t)

			for _, s := range test.seeds {
				_, err := store.SetUserResourcePermission(t.Context(), test.orgID, accesscontrol.User{ID: test.userID}, s, nil)
				require.NoError(t, err)
			}

			added, err := store.SetUserResourcePermission(t.Context(), test.userID, accesscontrol.User{ID: test.userID}, SetResourcePermissionCommand{
				Actions:           test.actions,
				Resource:          test.resource,
				ResourceID:        test.resourceID,
				ResourceAttribute: test.resourceAttribute,
			}, nil)

			require.NoError(t, err)
			if len(test.actions) == 0 {
				assert.Equal(t, accesscontrol.ResourcePermission{}, *added)
			} else {
				assert.Len(t, added.Actions, len(test.actions))
				assert.Equal(t, accesscontrol.Scope(test.resource, test.resourceAttribute, test.resourceID), added.Scope)
			}
		})
	}
}

type setTeamResourcePermissionTest struct {
	desc              string
	orgID             int64
	teamID            int64
	actions           []string
	resource          string
	resourceID        string
	resourceAttribute string
	seeds             []SetResourcePermissionCommand
}

func TestIntegrationStore_SetTeamResourcePermission(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	tests := []setTeamResourcePermissionTest{
		{
			desc:              "should add new resource permission for team",
			orgID:             1,
			teamID:            1,
			actions:           []string{"datasources:query"},
			resource:          "datasources",
			resourceID:        "1",
			resourceAttribute: "uid",
		},
		{
			desc:              "should add new resource permission when others exist",
			orgID:             1,
			teamID:            1,
			actions:           []string{"datasources:query", "datasources:write"},
			resource:          "datasources",
			resourceID:        "1",
			resourceAttribute: "uid",
			seeds: []SetResourcePermissionCommand{
				{
					Actions:           []string{"datasources:query"},
					Resource:          "datasources",
					ResourceID:        "1",
					ResourceAttribute: "uid",
				},
			},
		},
		{
			desc:              "should remove permissions for team",
			orgID:             1,
			teamID:            1,
			actions:           []string{},
			resource:          "datasources",
			resourceID:        "1",
			resourceAttribute: "uid",
			seeds: []SetResourcePermissionCommand{
				{
					Actions:           []string{"datasources:query"},
					Resource:          "datasources",
					ResourceID:        "1",
					ResourceAttribute: "uid",
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.desc, func(t *testing.T) {
			store, _, _ := setupTestEnv(t)

			for _, s := range test.seeds {
				_, err := store.SetTeamResourcePermission(t.Context(), test.orgID, test.teamID, s, nil)
				require.NoError(t, err)
			}

			added, err := store.SetTeamResourcePermission(t.Context(), test.orgID, test.teamID, SetResourcePermissionCommand{
				Actions:           test.actions,
				Resource:          test.resource,
				ResourceID:        test.resourceID,
				ResourceAttribute: test.resourceAttribute,
			}, nil)

			require.NoError(t, err)
			if len(test.actions) == 0 {
				assert.Equal(t, accesscontrol.ResourcePermission{}, *added)
			} else {
				assert.Len(t, added.Actions, len(test.actions))
				assert.Equal(t, accesscontrol.Scope(test.resource, test.resourceAttribute, test.resourceID), added.Scope)
			}
		})
	}
}

type setBuiltInResourcePermissionTest struct {
	desc              string
	orgID             int64
	builtInRole       string
	actions           []string
	resource          string
	resourceID        string
	resourceAttribute string
	seeds             []SetResourcePermissionCommand
}

func TestIntegrationStore_SetBuiltInResourcePermission(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	tests := []setBuiltInResourcePermissionTest{
		{
			desc:              "should add new resource permission for builtin role",
			orgID:             1,
			builtInRole:       "Viewer",
			actions:           []string{"datasources:query"},
			resource:          "datasources",
			resourceID:        "1",
			resourceAttribute: "uid",
		},
		{
			desc:              "should add new resource permission when others exist",
			orgID:             1,
			builtInRole:       "Viewer",
			actions:           []string{"datasources:query", "datasources:write"},
			resource:          "datasources",
			resourceID:        "1",
			resourceAttribute: "uid",
			seeds: []SetResourcePermissionCommand{
				{
					Actions:           []string{"datasources:query"},
					Resource:          "datasources",
					ResourceID:        "1",
					ResourceAttribute: "uid",
				},
			},
		},
		{
			desc:              "should remove permissions for builtin role",
			orgID:             1,
			builtInRole:       "Viewer",
			actions:           []string{},
			resource:          "datasources",
			resourceID:        "1",
			resourceAttribute: "uid",
			seeds: []SetResourcePermissionCommand{
				{
					Actions:           []string{"datasources:query"},
					Resource:          "datasources",
					ResourceID:        "1",
					ResourceAttribute: "uid",
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.desc, func(t *testing.T) {
			store, _, _ := setupTestEnv(t)

			for _, s := range test.seeds {
				_, err := store.SetBuiltInResourcePermission(t.Context(), test.orgID, test.builtInRole, s, nil)
				require.NoError(t, err)
			}

			added, err := store.SetBuiltInResourcePermission(t.Context(), test.orgID, test.builtInRole, SetResourcePermissionCommand{
				Actions:           test.actions,
				Resource:          test.resource,
				ResourceID:        test.resourceID,
				ResourceAttribute: test.resourceAttribute,
			}, nil)

			require.NoError(t, err)
			if len(test.actions) == 0 {
				assert.Equal(t, accesscontrol.ResourcePermission{}, *added)
			} else {
				assert.Len(t, added.Actions, len(test.actions))
				assert.Equal(t, accesscontrol.Scope(test.resource, test.resourceAttribute, test.resourceID), added.Scope)
			}
		})
	}
}

type setResourcePermissionsTest struct {
	desc              string
	orgID             int64
	resourceAttribute string
	commands          []SetResourcePermissionsCommand
}

func TestIntegrationStore_SetResourcePermissions(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	tests := []setResourcePermissionsTest{
		{
			desc:              "should set all permissions provided",
			orgID:             1,
			resourceAttribute: "uid",
			commands: []SetResourcePermissionsCommand{
				{
					User: accesscontrol.User{ID: 1},
					SetResourcePermissionCommand: SetResourcePermissionCommand{
						Actions:           []string{"datasources:query"},
						Resource:          "datasources",
						ResourceID:        "1",
						ResourceAttribute: "uid",
					},
				},
				{
					TeamID: 3,
					SetResourcePermissionCommand: SetResourcePermissionCommand{
						Actions:           []string{"datasources:query"},
						Resource:          "datasources",
						ResourceID:        "1",
						ResourceAttribute: "uid",
					},
				},
				{
					BuiltinRole: "Admin",
					SetResourcePermissionCommand: SetResourcePermissionCommand{
						Actions:           []string{"datasources:query"},
						Resource:          "datasources",
						ResourceID:        "1",
						ResourceAttribute: "uid",
					},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			store, _, _ := setupTestEnv(t)

			permissions, err := store.SetResourcePermissions(t.Context(), tt.orgID, tt.commands, ResourceHooks{})
			require.NoError(t, err)

			require.Len(t, permissions, len(tt.commands))
			for i, c := range tt.commands {
				if len(c.Actions) == 0 {
					assert.Equal(t, accesscontrol.ResourcePermission{}, permissions[i])
				} else {
					assert.Len(t, permissions[i].Actions, len(c.Actions))
					assert.Equal(t, c.TeamID, permissions[i].TeamID)
					assert.Equal(t, c.User.ID, permissions[i].UserID)
					assert.Equal(t, c.BuiltinRole, permissions[i].BuiltInRole)
					assert.Equal(t, accesscontrol.Scope(c.Resource, tt.resourceAttribute, c.ResourceID), permissions[i].Scope)
				}
			}
		})
	}
}

type getResourcePermissionsTest struct {
	desc               string
	user               *user.SignedInUser
	numUsers           int
	numServiceAccounts int
	query              GetResourcePermissionsQuery
	expectedLen        int
}

func TestIntegrationStore_GetResourcePermissions(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	tests := []getResourcePermissionsTest{
		{
			desc: "should return permissions for resource id",
			user: &user.SignedInUser{
				OrgID: 1,
				Permissions: map[int64]map[string][]string{
					1: {accesscontrol.ActionOrgUsersRead: {accesscontrol.ScopeUsersAll}},
				}},
			numUsers: 3,
			query: GetResourcePermissionsQuery{
				Actions:              []string{"datasources:query"},
				Resource:             "datasources",
				ResourceID:           "1",
				ResourceAttribute:    "uid",
				EnforceAccessControl: true,
			},
			expectedLen: 4,
		},
		{
			desc: "should return manage permissions for all resource ids",
			user: &user.SignedInUser{
				OrgID: 1,
				Permissions: map[int64]map[string][]string{
					1: {accesscontrol.ActionOrgUsersRead: {accesscontrol.ScopeUsersAll}},
				}},
			numUsers: 3,
			query: GetResourcePermissionsQuery{
				Actions:              []string{"datasources:query"},
				Resource:             "datasources",
				ResourceID:           "1",
				ResourceAttribute:    "uid",
				OnlyManaged:          true,
				EnforceAccessControl: true,
			},
			expectedLen: 3,
		},
		{
			desc: "should return users caller can read",
			user: &user.SignedInUser{
				OrgID: 1,
				Permissions: map[int64]map[string][]string{
					1: {accesscontrol.ActionOrgUsersRead: {"users:id:1", "users:id:3"}},
				}},
			numUsers: 3,
			query: GetResourcePermissionsQuery{
				Actions:              []string{"datasources:query"},
				Resource:             "datasources",
				ResourceID:           "1",
				ResourceAttribute:    "uid",
				OnlyManaged:          true,
				EnforceAccessControl: true,
			},
			expectedLen: 2,
		},
		{
			desc: "should return users and service accounts caller can read",
			user: &user.SignedInUser{
				OrgID: 1,
				Permissions: map[int64]map[string][]string{
					1: {
						accesscontrol.ActionOrgUsersRead: {"users:id:1", "users:id:2", "users:id:3"},
						serviceaccounts.ActionRead:       {"serviceaccounts:id:5"},
					},
				}},
			numUsers:           3,
			numServiceAccounts: 3,
			query: GetResourcePermissionsQuery{
				Actions:              []string{"datasources:query"},
				Resource:             "datasources",
				ResourceID:           "1",
				ResourceAttribute:    "uid",
				OnlyManaged:          true,
				EnforceAccessControl: true,
			},
			expectedLen: 4,
		},
		{
			desc: "should return permissions for all users when access control is not enforces",
			user: &user.SignedInUser{
				OrgID:       1,
				Permissions: map[int64]map[string][]string{1: {}}},
			numUsers: 3,
			query: GetResourcePermissionsQuery{
				Actions:              []string{"datasources:query"},
				Resource:             "datasources",
				ResourceID:           "1",
				ResourceAttribute:    "uid",
				OnlyManaged:          true,
				EnforceAccessControl: false,
			},
			expectedLen: 3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			store, sql, cfg := setupTestEnv(t)
			orgService, err := orgimpl.ProvideService(legacysql.NewDatabaseProvider(sql), cfg, quotatest.New(false, nil))
			require.NoError(t, err)

			err = sql.WithDbSession(t.Context(), func(sess *db.Session) error {
				role := &accesscontrol.Role{
					OrgID:   tt.user.OrgID,
					UID:     "seeded",
					Name:    "seeded",
					Updated: time.Now(),
					Created: time.Now(),
				}
				_, err := sess.Insert(role)
				require.NoError(t, err)

				permission := &accesscontrol.Permission{
					RoleID:  role.ID,
					Action:  "datasources:query",
					Scope:   "datasources:*",
					Updated: time.Now(),
					Created: time.Now(),
				}
				_, err = sess.Insert(permission)
				require.NoError(t, err)

				builtInRole := &accesscontrol.BuiltinRole{
					RoleID:  role.ID,
					OrgID:   1,
					Role:    "Viewer",
					Updated: time.Now(),
					Created: time.Now(),
				}
				_, err = sess.Insert(builtInRole)
				require.NoError(t, err)

				return nil
			})
			require.NoError(t, err)

			seedResourcePermissions(t, store, sql, cfg, orgService, tt.query.Actions, tt.query.Resource, tt.query.ResourceID, tt.query.ResourceAttribute, tt.numUsers, tt.numServiceAccounts)

			tt.query.User = tt.user
			permissions, err := store.GetResourcePermissions(t.Context(), tt.user.OrgID, tt.query)
			require.NoError(t, err)
			assert.Len(t, permissions, tt.expectedLen)
		})
	}
}

func seedResourcePermissions(
	t *testing.T, store *store, sql db.DB, cfg *setting.Cfg, orgService org.Service,
	actions []string, resource, resourceID, resourceAttribute string, numUsers, numServiceAccounts int,
) {
	t.Helper()

	orgID, err := orgService.GetOrCreate(t.Context(), "test")
	require.NoError(t, err)

	usrSvc, err := userimpl.ProvideService(
		legacysql.NewDatabaseProvider(sql), orgService, cfg, nil, nil, tracing.InitializeTracerForTest(),
		quotatest.New(false, nil), supportbundlestest.NewFakeBundleService(), nil,
	)
	require.NoError(t, err)

	create := func(login string, isServiceAccount bool) {
		u, err := usrSvc.Create(t.Context(), &user.CreateUserCommand{
			Login:            login,
			IsServiceAccount: isServiceAccount,
			OrgID:            orgID,
		})

		require.NoError(t, err)

		_, err = store.SetUserResourcePermission(t.Context(), orgID, accesscontrol.User{ID: u.ID}, SetResourcePermissionCommand{
			Actions:           actions,
			Resource:          resource,
			ResourceID:        resourceID,
			ResourceAttribute: resourceAttribute,
		}, nil)
		require.NoError(t, err)
	}

	for i := range numUsers {
		create(fmt.Sprintf("user:%s:%d", resourceID, i), false)
	}

	for i := range numServiceAccounts {
		create(fmt.Sprintf("sa:%s:%d", resourceID, i), true)
	}
}

func TestIntegrationStore_GetPermissionIDsByRoleNames(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	const orgID int64 = 1
	ctx := t.Context()
	store, sql, _ := setupTestEnv(t)
	scope := accesscontrol.Scope("folders", "uid", "folder-1")

	cmd := func(resourceID string) SetResourcePermissionCommand {
		return SetResourcePermissionCommand{
			Actions:           []string{"folders:read", "folders:write"},
			Resource:          "folders",
			ResourceID:        resourceID,
			ResourceAttribute: "uid",
		}
	}

	_, err := store.SetUserResourcePermission(ctx, orgID, accesscontrol.User{ID: 1}, cmd("folder-1"), nil)
	require.NoError(t, err)
	_, err = store.SetUserResourcePermission(ctx, orgID, accesscontrol.User{ID: 1}, cmd("folder-2"), nil)
	require.NoError(t, err)
	_, err = store.SetTeamResourcePermission(ctx, orgID, 3, cmd("folder-1"), nil)
	require.NoError(t, err)
	_, err = store.SetBuiltInResourcePermission(ctx, orgID, string(org.RoleEditor), cmd("folder-1"), nil)
	require.NoError(t, err)

	seeded := []string{
		userManagedRoleName(1),
		teamManagedRoleName(3),
		basicRoleManagedRoleName(string(org.RoleEditor)),
	}
	const unknownRole = "managed:users:999:permissions"

	t.Run("resolves every seeded role and skips unknown and duplicate names", func(t *testing.T) {
		query := append(append([]string{}, seeded...), unknownRole, seeded[0])

		ids, err := store.GetPermissionIDsByRoleNames(ctx, orgID, scope, query)
		require.NoError(t, err)
		require.Len(t, ids, len(seeded))

		for _, name := range seeded {
			var permission accesscontrol.Permission
			var lowestPermissionID int64
			var found bool
			err := sql.WithDbSession(ctx, func(sess *db.Session) error {
				var err error
				found, err = sess.ID(ids[name]).Get(&permission)
				if err != nil {
					return err
				}
				_, err = sess.SQL(`
					SELECT MIN(p.id)
					FROM permission p
					INNER JOIN role r ON r.id = p.role_id
					WHERE r.org_id = ? AND r.name = ? AND p.scope = ?
				`, orgID, name, scope).Get(&lowestPermissionID)
				return err
			})
			require.NoError(t, err)
			require.True(t, found)
			assert.Equal(t, scope, permission.Scope, "permission ID must belong to the requested scope for %s", name)
			assert.Equal(t, lowestPermissionID, ids[name], "lowest permission ID must be selected for %s", name)
		}
		assert.NotContains(t, ids, unknownRole)
	})

	t.Run("returns an empty result for no names", func(t *testing.T) {
		ids, err := store.GetPermissionIDsByRoleNames(ctx, orgID, scope, nil)
		require.NoError(t, err)
		assert.Empty(t, ids)
	})

	t.Run("does not leak roles across orgs", func(t *testing.T) {
		ids, err := store.GetPermissionIDsByRoleNames(ctx, orgID+1, scope, seeded)
		require.NoError(t, err)
		assert.Empty(t, ids)
	})
}

func setupTestEnv(t testing.TB) (*store, db.DB, *setting.Cfg) {
	sql, cfg := db.InitTestDBWithCfg(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	return NewStore(cfg, sql, featuremgmt.WithFeatures()), sql, cfg
}

func TestStore_IsInherited(t *testing.T) {
	type testCase struct {
		description   string
		permission    *flatResourcePermission
		requiredScope string
		expected      bool
	}

	testCases := []testCase{
		{
			description: "same scope is not inherited",
			permission: &flatResourcePermission{
				Scope:    dashboards.ScopeDashboardsProvider.GetResourceScopeUID("some_uid"),
				RoleName: fmt.Sprintf("%stest_role", accesscontrol.ManagedRolePrefix),
			},
			requiredScope: dashboards.ScopeDashboardsProvider.GetResourceScopeUID("some_uid"),
			expected:      false,
		},
		{
			description: "specific folder scope for dashboards is inherited",
			permission: &flatResourcePermission{
				Scope:    folder.ScopeFoldersProvider.GetResourceScopeUID("parent"),
				RoleName: fmt.Sprintf("%stest_role", accesscontrol.ManagedRolePrefix),
			},
			requiredScope: dashboards.ScopeDashboardsProvider.GetResourceScopeUID("some_uid"),
			expected:      true,
		},
		{
			description: "wildcard scope from a fixed role is not inherited",
			permission: &flatResourcePermission{
				Scope:    dashboards.ScopeDashboardsAll,
				RoleName: fmt.Sprintf("%sfixed_role", accesscontrol.FixedRolePrefix),
			},
			requiredScope: dashboards.ScopeDashboardsProvider.GetResourceScopeUID("some_uid"),
			expected:      false,
		},
		{
			description: "parent folder scope for nested folders is inherited",
			permission: &flatResourcePermission{
				Scope:    folder.ScopeFoldersProvider.GetResourceScopeUID("parent"),
				RoleName: fmt.Sprintf("%stest_role", accesscontrol.ManagedRolePrefix),
			},
			requiredScope: folder.ScopeFoldersProvider.GetResourceScopeUID("some_folder"),
			expected:      true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			isInherited := tc.permission.IsInherited(tc.requiredScope)
			assert.Equal(t, tc.expected, isInherited)
		})
	}
}

type orgPermission struct {
	OrgID  int64  `xorm:"org_id"`
	Action string `json:"action"`
	Scope  string `json:"scope"`
}

func TestIntegrationStore_DeleteResourcePermissions(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	type deleteResourcePermissionsTest struct {
		desc              string
		orgID             int64
		resourceAttribute string
		command           DeleteResourcePermissionsCmd
		shouldExist       []orgPermission
		shouldNotExist    []orgPermission
	}

	tests := []deleteResourcePermissionsTest{
		{
			desc:              "should delete all permissions for resource id in org 1",
			orgID:             1,
			resourceAttribute: "uid",
			command: DeleteResourcePermissionsCmd{
				Resource:          "datasources",
				ResourceID:        "1",
				ResourceAttribute: "uid",
			},
			shouldExist: []orgPermission{
				{
					OrgID:  2,
					Action: "datasources:query",
					Scope:  "datasources:uid:1",
				}, {
					OrgID:  2,
					Action: "datasources:write",
					Scope:  "datasources:uid:1",
				},
				{
					OrgID:  1,
					Action: "datasources:query",
					Scope:  "datasources:uid:2",
				}, {
					OrgID:  1,
					Action: "datasources:write",
					Scope:  "datasources:uid:2",
				}},
			shouldNotExist: []orgPermission{
				{
					OrgID:  1,
					Action: "datasources:query",
					Scope:  "datasources:uid:1",
				}, {
					OrgID:  1,
					Action: "datasources:write",
					Scope:  "datasources:uid:1",
				}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			store, _, _ := setupTestEnv(t)

			_, err := store.SetResourcePermissions(t.Context(), 1, []SetResourcePermissionsCommand{
				{
					User: accesscontrol.User{ID: 1},
					SetResourcePermissionCommand: SetResourcePermissionCommand{
						Actions:           []string{"datasources:query", "datasources:write"},
						Resource:          "datasources",
						ResourceID:        "1",
						ResourceAttribute: "uid",
					},
				},
			}, ResourceHooks{})
			require.NoError(t, err)

			_, err = store.SetResourcePermissions(t.Context(), 1, []SetResourcePermissionsCommand{
				{
					User: accesscontrol.User{ID: 1},
					SetResourcePermissionCommand: SetResourcePermissionCommand{
						Actions:           []string{"datasources:query", "datasources:write"},
						Resource:          "datasources",
						ResourceID:        "2",
						ResourceAttribute: "uid",
					},
				},
			}, ResourceHooks{})
			require.NoError(t, err)

			_, err = store.SetResourcePermissions(t.Context(), 2, []SetResourcePermissionsCommand{
				{
					User: accesscontrol.User{ID: 1},
					SetResourcePermissionCommand: SetResourcePermissionCommand{
						Actions:           []string{"datasources:query", "datasources:write"},
						Resource:          "datasources",
						ResourceID:        "1",
						ResourceAttribute: "uid",
					},
				},
			}, ResourceHooks{})
			require.NoError(t, err)

			err = store.DeleteResourcePermissions(t.Context(), tt.orgID, &tt.command)
			require.NoError(t, err)

			permissions := retrievePermissionsHelper(store, t)

			for _, p := range tt.shouldExist {
				assert.Contains(t, permissions, p)
			}

			for _, p := range tt.shouldNotExist {
				assert.NotContains(t, permissions, p)
			}
		})
	}
}

func TestIntegrationStore_setResourcePermission(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	type setResourcePermissionTest struct {
		desc                string
		orgID               int64
		userID              int64
		actions             []string
		permission          string
		resource            string
		resourceID          string
		resourceAttribute   string
		existingPermissions []accesscontrol.Permission
		expectedPermissions []orgPermission
	}

	tests := []setResourcePermissionTest{
		{
			desc:              "should set only action set permissions for folder when user doesn't have any resource permissions yet",
			userID:            1,
			orgID:             1,
			actions:           []string{"folders:edit"},
			resource:          "folders",
			resourceID:        "1",
			resourceAttribute: "uid",
			expectedPermissions: []orgPermission{
				{
					OrgID:  1,
					Action: "folders:edit",
					Scope:  "folders:uid:1",
				},
			},
		},
		{
			desc:              "should remove the existing action set and underlying resource permissions when action set is empty",
			orgID:             1,
			userID:            1,
			actions:           []string{},
			resource:          "folders",
			resourceID:        "1",
			resourceAttribute: "uid",
			existingPermissions: []accesscontrol.Permission{
				{
					Action: "folders:read",
					Scope:  "folders:uid:1",
				},
				{
					Action: "folders:view",
					Scope:  "folders:uid:1",
				},
			},
			expectedPermissions: []orgPermission{},
		},
		{
			desc:              "when increasing access level, should replace the existing permissions with the higher action set",
			orgID:             1,
			userID:            1,
			actions:           []string{"folders:edit"},
			resource:          "folders",
			resourceID:        "1",
			resourceAttribute: "uid",
			existingPermissions: []accesscontrol.Permission{
				{
					Action: "folders:read",
					Scope:  "folders:uid:1",
				},
				{
					Action: "folders:view",
					Scope:  "folders:uid:1",
				},
			},
			expectedPermissions: []orgPermission{
				{
					OrgID:  1,
					Action: "folders:edit",
					Scope:  "folders:uid:1",
				},
			},
		},
		{
			desc:              "when decreasing access level, should replace the existing permissions with the lower action set",
			orgID:             1,
			userID:            1,
			actions:           []string{"folders:view"},
			resource:          "folders",
			resourceID:        "1",
			resourceAttribute: "uid",
			existingPermissions: []accesscontrol.Permission{
				{
					Action: "folders:admin",
					Scope:  "folders:uid:1",
				},
				{
					Action: "folders:delete",
					Scope:  "folders:uid:1",
				},
			},
			expectedPermissions: []orgPermission{
				{
					OrgID:  1,
					Action: "folders:view",
					Scope:  "folders:uid:1",
				},
			},
		},
		{
			desc:              "when updating access level, should not touch resource permissions on other resources",
			orgID:             1,
			userID:            1,
			actions:           []string{"folders:view"},
			resource:          "folders",
			resourceID:        "1",
			resourceAttribute: "uid",
			existingPermissions: []accesscontrol.Permission{
				{
					Action: "folders:admin",
					Scope:  "folders:uid:2",
				},
				{
					Action: "folders:delete",
					Scope:  "folders:uid:2",
				},
				{
					Action: "folders:edit",
					Scope:  "folders:uid:1",
				},
			},
			expectedPermissions: []orgPermission{
				{
					OrgID:  1,
					Action: "folders:admin",
					Scope:  "folders:uid:2",
				},
				{
					OrgID:  1,
					Action: "folders:delete",
					Scope:  "folders:uid:2",
				},
				{
					OrgID:  1,
					Action: "folders:view",
					Scope:  "folders:uid:1",
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.desc, func(t *testing.T) {
			store, _, _ := setupTestEnv(t)

			// Populate store with existing permissions
			setPermissionsHelper(store, test.orgID, test.userID, test.existingPermissions, t)

			// Set new permission
			_, err := store.SetResourcePermissions(t.Context(), test.orgID, []SetResourcePermissionsCommand{
				{
					User: accesscontrol.User{ID: test.userID},
					SetResourcePermissionCommand: SetResourcePermissionCommand{
						Actions:           test.actions,
						Resource:          test.resource,
						ResourceID:        test.resourceID,
						ResourceAttribute: test.resourceAttribute,
						Permission:        test.permission,
					},
				},
			}, ResourceHooks{})
			require.NoError(t, err)

			// Get permissions directly from DB to verify
			permissions := retrievePermissionsHelper(store, t)

			require.ElementsMatch(t, test.expectedPermissions, permissions)
		})
	}
}

func retrievePermissionsHelper(store *store, t *testing.T) []orgPermission {
	permissions := []orgPermission{}
	err := store.sql.WithDbSession(context.Background(), func(sess *db.Session) error {
		err := sess.SQL(`
    SELECT permission.*, role.org_id
    FROM permission
    INNER JOIN role ON permission.role_id = role.id
`).Find(&permissions)
		require.NoError(t, err)
		return nil
	})

	require.NoError(t, err)
	return permissions
}

func setPermissionsHelper(store *store, orgID, userID int64, permissions []accesscontrol.Permission, t *testing.T) {
	if len(permissions) == 0 {
		return
	}
	err := store.sql.WithTransactionalDbSession(context.Background(), func(sess *db.Session) error {
		role, _, err := store.getOrCreateManagedRole(sess, orgID, accesscontrol.ManagedUserRoleName(userID), store.userAdder(sess, orgID, userID))
		if err != nil {
			return err
		}
		sql := "INSERT INTO permission(role_id, action, scope, created, updated, kind, attribute, identifier) VALUES(?, ?, ?, ?, ?, ?, ?, ?)"
		for _, p := range permissions {
			kind, attribute, identifier := p.SplitScope()
			_, err := sess.Exec(sql, role.ID, p.Action, p.Scope, time.Now(), time.Now(), kind, attribute, identifier)
			if err != nil {
				return err
			}
		}
		return nil
	})
	require.NoError(t, err)
}

func TestStore_StoreActionSet(t *testing.T) {
	type actionSetTest struct {
		desc     string
		resource string
		action   string
		actions  []string
	}

	tests := []actionSetTest{
		{
			desc:     "should be able to store action set",
			resource: "folders",
			action:   "edit",
			actions:  []string{"folders:read", "folders:write"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			opts := Options{
				Resource:        tt.resource,
				K8sActionFormat: false,
			}
			asService := NewInMemoryActionSetStore()
			asService.StoreActionSet(opts.GetActionSetName(tt.action), tt.actions)

			actionSetName := opts.GetActionSetName(tt.action)
			actionSet := asService.ResolveActionSet(actionSetName)
			require.Equal(t, tt.actions, actionSet)
		})
	}
}

func TestStore_ResolveActionSet(t *testing.T) {
	actionSetService := NewActionSetService()
	actionSetService.StoreActionSet("folders:edit", []string{"folders:read", "folders:write", "dashboards:read", "dashboards:write"})
	actionSetService.StoreActionSet("folders:view", []string{"folders:read", "dashboards:read"})
	actionSetService.StoreActionSet("dashboards:view", []string{"dashboards:read"})
	actionSetService.StoreActionSet(accesscontrol.AlertingRoutesKind+":view", []string{accesscontrol.ActionAlertingManagedRoutesRead})
	actionSetService.StoreActionSet(accesscontrol.AlertingRoutesKind+":edit", []string{accesscontrol.ActionAlertingManagedRoutesRead, accesscontrol.ActionAlertingManagedRoutesWrite})

	type actionSetTest struct {
		desc               string
		action             string
		expectedActionSets []string
	}

	tests := []actionSetTest{
		{
			desc:               "should return empty list for an action that is not a part of any action sets",
			action:             "datasources:query",
			expectedActionSets: []string{},
		},
		{
			desc:               "should be able to resolve one action set for the resource of the same type",
			action:             "folders:write",
			expectedActionSets: []string{"folders:edit"},
		},
		{
			desc:               "should be able to resolve multiple action sets for the resource of the same type",
			action:             "folders:read",
			expectedActionSets: []string{"folders:view", "folders:edit"},
		},
		{
			desc:               "should be able to resolve multiple action sets for the resource of a different type",
			action:             "dashboards:read",
			expectedActionSets: []string{"folders:view", "folders:edit", "dashboards:view"},
		},
		{
			desc:   "should support routes",
			action: accesscontrol.ActionAlertingManagedRoutesRead,
			expectedActionSets: []string{
				accesscontrol.AlertingRoutesKind + ":view",
				accesscontrol.AlertingRoutesKind + ":edit",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			actionSets := actionSetService.ResolveAction(tt.action)
			require.ElementsMatch(t, tt.expectedActionSets, actionSets)
		})
	}
}

func TestStore_ExpandActions(t *testing.T) {
	actionSetService := NewActionSetService()
	actionSetService.StoreActionSet("folders:edit", []string{"folders:read", "folders:write", "dashboards:read", "dashboards:write"})
	actionSetService.StoreActionSet("folders:view", []string{"folders:read", "dashboards:read"})
	actionSetService.StoreActionSet("dashboards:view", []string{"dashboards:read"})

	type actionSetTest struct {
		desc                string
		permissions         []accesscontrol.Permission
		expectedPermissions []accesscontrol.Permission
	}

	tests := []actionSetTest{
		{
			desc:                "should return empty list if no permissions are passed in",
			permissions:         []accesscontrol.Permission{},
			expectedPermissions: []accesscontrol.Permission{},
		},
		{
			desc: "should return unchanged permissions if none of actions are part of any action sets",
			permissions: []accesscontrol.Permission{
				{
					Action: "datasources:create",
				},
				{
					Action: "users:read",
					Scope:  "users:*",
				},
			},
			expectedPermissions: []accesscontrol.Permission{
				{
					Action: "datasources:create",
				},
				{
					Action: "users:read",
					Scope:  "users:*",
				},
			},
		},
		{
			desc: "should return unchanged permissions if none of actions are part of any action sets",
			permissions: []accesscontrol.Permission{
				{
					Action: "datasources:create",
				},
				{
					Action: "users:read",
					Scope:  "users:*",
				},
			},
			expectedPermissions: []accesscontrol.Permission{
				{
					Action: "datasources:create",
				},
				{
					Action: "users:read",
					Scope:  "users:*",
				},
			},
		},
		{
			desc: "should be able to expand one permission and leave others unchanged",
			permissions: []accesscontrol.Permission{
				{
					Action: "folders:view",
					Scope:  "folders:uid:1",
				},
				{
					Action: "users:read",
					Scope:  "users:*",
				},
			},
			expectedPermissions: []accesscontrol.Permission{
				{
					Action: "folders:read",
					Scope:  "folders:uid:1",
				},
				{
					Action: "dashboards:read",
					Scope:  "folders:uid:1",
				},
				{
					Action: "users:read",
					Scope:  "users:*",
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			permissions := actionSetService.ExpandActionSets(tt.permissions)
			require.ElementsMatch(t, tt.expectedPermissions, permissions)
		})
	}
}

func TestIntegrationGetOrCreateManagedRoleReusesExistingRole(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	store, sql, _ := setupTestEnv(t)
	const orgID int64 = 1
	const userID int64 = 42
	roleName := accesscontrol.ManagedUserRoleName(userID)

	var firstID int64
	err := sql.WithTransactionalDbSession(t.Context(), func(sess *db.Session) error {
		role, created, err := store.getOrCreateManagedRole(sess, orgID, roleName, store.userAdder(sess, orgID, userID))
		require.NoError(t, err)
		require.True(t, created)
		require.Equal(t, roleName, role.Name)
		firstID = role.ID
		return nil
	})
	require.NoError(t, err)

	err = sql.WithTransactionalDbSession(t.Context(), func(sess *db.Session) error {
		role, created, err := store.getOrCreateManagedRole(sess, orgID, roleName, store.userAdder(sess, orgID, userID))
		require.NoError(t, err)
		require.False(t, created)
		require.Equal(t, firstID, role.ID)
		return nil
	})
	require.NoError(t, err)
}

// Forces the managed role insert race: A creates the role and holds its
// transaction open, B passes the existence check and blocks on the insert, then
// A commits. B's insert must skip the conflicting row and reuse A's role.
func TestIntegrationSetUserResourcePermissionManagedRoleInsertRace(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	store, sql, _ := setupTestEnv(t)
	driver := sql.GetDialect().DriverName()
	if driver == migrator.SQLite {
		t.Skip("SQLite serializes writers, so the insert race cannot happen")
	}

	const orgID int64 = 1
	const userID int64 = 77
	roleName := accesscontrol.ManagedUserRoleName(userID)

	var aRole *accesscontrol.Role
	aCreated := make(chan struct{})
	aCommit := make(chan struct{})
	// A failed assertion must not leave A's transaction open, because it would
	// block the table truncation that runs before the next test.
	release := sync.OnceFunc(func() { close(aCommit) })
	t.Cleanup(release)
	aDone := make(chan error, 1)
	go func() {
		aDone <- sql.WithTransactionalDbSession(t.Context(), func(sess *db.Session) error {
			var err error
			if aRole, _, err = store.getOrCreateManagedRole(sess, orgID, roleName, store.userAdder(sess, orgID, userID)); err != nil {
				return err
			}
			close(aCreated)
			<-aCommit
			return nil
		})
	}()
	select {
	case <-aCreated:
	case err := <-aDone:
		t.Fatalf("A failed to create the managed role: %v", err)
	}

	bDone := make(chan error, 1)
	go func() {
		// Mirrors service account creation, which sets the permission inside an
		// outer transaction.
		bDone <- sql.InTransaction(t.Context(), func(ctx context.Context) error {
			_, err := store.SetUserResourcePermission(ctx, orgID, accesscontrol.User{ID: userID}, SetResourcePermissionCommand{
				Actions:           []string{"serviceaccounts:read"},
				Resource:          "serviceaccounts",
				ResourceID:        "1",
				ResourceAttribute: "id",
				Permission:        "View",
			}, nil)
			return err
		})
	}()

	require.Eventually(t, func() bool { return lockWaiters(t, sql, driver) > 0 }, 10*time.Second, 10*time.Millisecond,
		"B should block on the role insert until A commits")
	release()
	require.NoError(t, <-aDone)
	require.NoError(t, <-bDone)

	var roles []accesscontrol.Role
	var permissions, assignments int64
	err := sql.WithDbSession(t.Context(), func(sess *db.Session) error {
		var err error
		if err = sess.Where("org_id = ? AND name = ?", orgID, roleName).Find(&roles); err != nil {
			return err
		}
		permissions, err = sess.Where("role_id = ? AND scope = ?", aRole.ID, "serviceaccounts:id:1").Count(&accesscontrol.Permission{})
		if err != nil {
			return err
		}
		assignments, err = sess.Where("org_id = ? AND user_id = ?", orgID, userID).Count(&accesscontrol.UserRole{})
		return err
	})
	require.NoError(t, err)
	require.Len(t, roles, 1)
	require.Equal(t, aRole.UID, roles[0].UID, "B should reuse A's role")
	require.Equal(t, int64(1), permissions, "B's permission should be granted on A's role")
	require.Equal(t, int64(1), assignments, "only A should assign the role")
}

// lockWaiters counts this database's sessions waiting on a lock, using views
// that need no extra privileges for the test user's own sessions.
func lockWaiters(t *testing.T, sql db.DB, driver string) int64 {
	query := `SELECT COUNT(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`
	if driver == migrator.MySQL {
		query = `SELECT COUNT(*) FROM information_schema.processlist WHERE db = DATABASE() AND command IN ('Query', 'Execute') AND state = 'update'`
	}
	var counts []int64
	err := sql.WithDbSession(t.Context(), func(sess *db.Session) error {
		return sess.SQL(query).Find(&counts)
	})
	require.NoError(t, err)
	if len(counts) == 0 {
		return 0
	}
	return counts[0]
}
