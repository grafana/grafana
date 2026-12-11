package accesscontrol_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/datasources"
	dsService "github.com/grafana/grafana/pkg/services/datasources/service"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/tests/testsuite"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestManagedPermissionsActionSetsFilter(t *testing.T) {
	filter := accesscontrol.ManagedPermissionsActionSetsFilter()

	// The filter should exclude individual dashboard/folder actions from managed roles
	assert.Contains(t, filter, "role.name LIKE 'managed:%'")
	assert.Contains(t, filter, "permission.kind IN ('dashboards', 'folders')")
	assert.Contains(t, filter, "AND NOT")

	// The filter should preserve action set permissions
	assert.Contains(t, filter, "'dashboards:view'")
	assert.Contains(t, filter, "'dashboards:edit'")
	assert.Contains(t, filter, "'dashboards:admin'")
	assert.Contains(t, filter, "'folders:view'")
	assert.Contains(t, filter, "'folders:edit'")
	assert.Contains(t, filter, "'folders:admin'")
}

func TestSQLFilterAllowsAllRecords(t *testing.T) {
	tests := []struct {
		name        string
		permissions []string
		accessAll   bool
		args        []any
	}{
		{
			name:        "allows all records",
			permissions: []string{"global.users:*"},
			accessAll:   true,
		},
		{
			name:        "returns filtered record arguments",
			permissions: []string{"global.users:id:1"},
			args:        []any{int64(1)},
		},
		{
			name: "denies all records",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filter, err := accesscontrol.Filter(&user.SignedInUser{
				OrgID: 1,
				Permissions: map[int64]map[string][]string{
					1: {accesscontrol.ActionUsersRead: tt.permissions},
				},
			}, "u.id", "global.users:id:", accesscontrol.ActionUsersRead)
			require.NoError(t, err)
			assert.Equal(t, tt.accessAll, filter.AllowsAllRecords())
			assert.Equal(t, tt.args, filter.Args)
		})
	}
}

func TestSQLFilterUsesGlobalPermissionsWithoutOrg(t *testing.T) {
	filter, err := accesscontrol.Filter(&user.SignedInUser{
		OrgID: accesscontrol.NoOrgID,
		Permissions: map[int64]map[string][]string{
			accesscontrol.GlobalOrgID: {accesscontrol.ActionUsersRead: {accesscontrol.ScopeGlobalUsersAll}},
		},
	}, "u.id", "global.users:id:", accesscontrol.ActionUsersRead)
	require.NoError(t, err)
	assert.True(t, filter.AllowsAllRecords())
}

func TestIdentityScopeAliasesKeepNumericIDsSeparate(t *testing.T) {
	for _, tc := range []struct{ kind, action string }{
		{"users", accesscontrol.ActionOrgUsersRead},
		{"global.users", accesscontrol.ActionUsersRead},
		{"teams", accesscontrol.ActionTeamsRead},
		{"serviceaccounts", "serviceaccounts:read"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			requester := &user.SignedInUser{OrgID: 1, Permissions: map[int64]map[string][]string{
				1: {tc.action: {tc.kind + ":id:8", tc.kind + ":uid:42"}},
			}}
			filter, err := accesscontrol.Filter(requester, "id", tc.kind+":id:", tc.action)
			require.NoError(t, err)
			require.Equal(t, []any{int64(8)}, filter.Args)
			permissions := requester.GetPermissions()
			require.False(t, accesscontrol.EvalPermission(tc.action, tc.kind+":id:42").Evaluate(permissions))
			require.False(t, accesscontrol.Checker(requester, tc.action)(tc.kind+":id:42"))
			metadata := accesscontrol.GetResourcesMetadata(t.Context(), permissions, tc.kind+":id:", map[string]bool{"8": true, "42": true})
			require.Len(t, metadata, 1)
			require.True(t, metadata["8"][tc.action])
		})
	}
}

type filterDatasourcesTestCase struct {
	desc        string
	sqlID       string
	prefix      string
	actions     []string
	permissions map[string][]string

	expectedDataSources []string
	expectErr           bool
}

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

func TestIntegrationFilter_Datasources(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	tests := []filterDatasourcesTestCase{
		{
			desc:    "expect all data sources to be returned",
			sqlID:   "data_source.id",
			prefix:  "datasources:id:",
			actions: []string{"datasources:read"},
			permissions: map[string][]string{
				"datasources:read": {"datasources:*"},
			},
			expectedDataSources: []string{"ds:1", "ds:2", "ds:3", "ds:4", "ds:5", "ds:6", "ds:7", "ds:8", "ds:9", "ds:10"},
		},
		{
			desc:    "expect all data sources for wildcard id scope to be returned",
			sqlID:   "data_source.id",
			prefix:  "datasources:id:",
			actions: []string{"datasources:read"},
			permissions: map[string][]string{
				"datasources:read": {"datasources:id:*"},
			},
			expectedDataSources: []string{"ds:1", "ds:2", "ds:3", "ds:4", "ds:5", "ds:6", "ds:7", "ds:8", "ds:9", "ds:10"},
		},
		{
			desc:    "expect all data sources for wildcard scope to be returned",
			sqlID:   "data_source.id",
			prefix:  "datasources:id:",
			actions: []string{"datasources:read"},
			permissions: map[string][]string{
				"datasources:read": {"*"},
			},
			expectedDataSources: []string{"ds:1", "ds:2", "ds:3", "ds:4", "ds:5", "ds:6", "ds:7", "ds:8", "ds:9", "ds:10"},
		},
		{
			desc:                "expect no data sources to be returned",
			sqlID:               "data_source.id",
			prefix:              "datasources:id:",
			actions:             []string{"datasources:read"},
			permissions:         map[string][]string{},
			expectedDataSources: []string{},
		},
		{
			desc:    "expect data sources with id 3, 7 and 8 to be returned",
			sqlID:   "data_source.id",
			prefix:  "datasources:id:",
			actions: []string{"datasources:read"},
			permissions: map[string][]string{
				"datasources:read": {"datasources:id:3", "datasources:id:7", "datasources:id:8"},
			},
			expectedDataSources: []string{"ds:3", "ds:7", "ds:8"},
		},
		{
			desc:    "expect no data sources to be returned for malformed scope",
			sqlID:   "data_source.id",
			prefix:  "datasources:id:",
			actions: []string{"datasources:read"},
			permissions: map[string][]string{
				"datasources:read": {"datasources:id:1*"},
			},
		},
		{
			desc:    "expect error if sqlID is not in the accept list",
			sqlID:   "other.id",
			prefix:  "datasources:id:",
			actions: []string{"datasources:read"},
			permissions: map[string][]string{
				"datasources:read": {"datasources:id:3", "datasources:id:7", "datasources:id:8"},
			},
			expectErr: true,
		},
		{
			desc:    "expect data sources that users has several actions for",
			sqlID:   "data_source.id",
			prefix:  "datasources:id:",
			actions: []string{"datasources:read", "datasources:write"},
			permissions: map[string][]string{
				"datasources:read":  {"datasources:id:3", "datasources:id:7", "datasources:id:8"},
				"datasources:write": {"datasources:id:3", "datasources:id:8"},
			},
			expectedDataSources: []string{"ds:3", "ds:8"},
			expectErr:           false,
		},
		{
			desc:    "expect data sources that users has several actions for",
			sqlID:   "data_source.id",
			prefix:  "datasources:id:",
			actions: []string{"datasources:read", "datasources:write"},
			permissions: map[string][]string{
				"datasources:read":  {"datasources:id:3", "datasources:id:7", "datasources:id:8"},
				"datasources:write": {"datasources:*", "datasources:id:8"},
			},
			expectedDataSources: []string{"ds:3", "ds:7", "ds:8"},
			expectErr:           false,
		},
		{
			desc:    "expect no data sources when scopes does not match",
			sqlID:   "data_source.id",
			prefix:  "datasources:id:",
			actions: []string{"datasources:read", "datasources:write"},
			permissions: map[string][]string{
				"datasources:read":  {"datasources:id:3", "datasources:id:7", "datasources:id:8"},
				"datasources:write": {"datasources:id:10"},
			},
			expectedDataSources: []string{},
			expectErr:           false,
		},
		{
			desc:    "expect to not crash if duplicates in the scope",
			sqlID:   "data_source.id",
			prefix:  "datasources:id:",
			actions: []string{"datasources:read", "datasources:write"},
			permissions: map[string][]string{
				"datasources:read":  {"datasources:id:3", "datasources:id:7", "datasources:id:8", "datasources:id:3", "datasources:id:8"},
				"datasources:write": {"datasources:id:3", "datasources:id:7"},
			},
			expectedDataSources: []string{"ds:3", "ds:7"},
			expectErr:           false,
		},
		{
			desc:    "expect to be filtered by uids",
			sqlID:   "data_source.uid",
			prefix:  "datasources:uid:",
			actions: []string{"datasources:read"},
			permissions: map[string][]string{
				"datasources:read": {"datasources:uid:uid3", "datasources:uid:uid7"},
			},
			expectedDataSources: []string{"ds:3", "ds:7"},
			expectErr:           false,
		},
	}

	// set sqlIDAcceptList before running tests
	restore := accesscontrol.SetAcceptListForTest(map[string]struct{}{
		"data_source.id":  {},
		"data_source.uid": {},
	})
	defer restore()

	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			store := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore

			err := store.WithDbSession(t.Context(), func(sess *db.Session) error {
				// seed 10 data sources
				for i := 1; i <= 10; i++ {
					dsStore := dsService.CreateStore(store, log.New("accesscontrol.test"))
					_, err := dsStore.AddDataSource(t.Context(), &datasources.AddDataSourceCommand{Name: fmt.Sprintf("ds:%d", i), UID: fmt.Sprintf("uid%d", i)})
					require.NoError(t, err)
				}

				baseSql := `SELECT data_source.* FROM data_source WHERE`
				acFilter, err := accesscontrol.Filter(
					&user.SignedInUser{
						OrgID:       1,
						Permissions: map[int64]map[string][]string{1: tt.permissions},
					},
					tt.sqlID,
					tt.prefix,
					tt.actions...,
				)

				if !tt.expectErr {
					require.NoError(t, err)
					var datasources []datasources.DataSource
					err = sess.SQL(baseSql+acFilter.Where, acFilter.Args...).Find(&datasources)
					require.NoError(t, err)

					assert.Len(t, datasources, len(tt.expectedDataSources))
					for i, ds := range datasources {
						assert.Equal(t, tt.expectedDataSources[i], ds.Name)
					}
				} else {
					require.Error(t, err)
				}
				return nil
			})
			require.NoError(t, err)
		})
	}
}
