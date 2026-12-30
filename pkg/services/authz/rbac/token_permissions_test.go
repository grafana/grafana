package rbac

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/permreg"
)

func TestTokenPermissionExpanderExpand(t *testing.T) {
	rolePermission := accesscontrol.Permission{Action: "folders:read", Scope: "folders:uid:team-folder"}
	for _, tc := range []struct {
		name     string
		roles    []string
		actions  []string
		k8s      []string
		expected []accesscontrol.Permission
	}{
		{name: "no grants"},
		{
			name: "role preserves exact scope", roles: []string{"fixed:folders:reader"},
			expected: []accesscontrol.Permission{rolePermission},
		},
		{
			name: "missing role does not discard other grants", roles: []string{"fixed:missing", "fixed:folders:reader"},
			expected: []accesscontrol.Permission{rolePermission},
		},
		{
			name: "action expands all registered scope prefixes", actions: []string{"dashboards:read"},
			expected: []accesscontrol.Permission{
				{Action: "dashboards:read", Scope: "dashboards:uid:*"},
				{Action: "dashboards:read", Scope: "folders:uid:*"},
			},
		},
		{
			name: "unscoped action", actions: []string{"test-app:read"},
			expected: []accesscontrol.Permission{{Action: "test-app:read"}},
		},
		{name: "unknown action grants nothing", actions: []string{"unknown:read"}},
		{
			name:  "combines role action and Kubernetes grants",
			roles: []string{"fixed:folders:reader"}, actions: []string{"test-app:read"},
			k8s: []string{"query.grafana.app/query:create"},
			expected: []accesscontrol.Permission{
				rolePermission,
				{Action: "test-app:read"},
				{Action: "datasources:query", Scope: "datasources:uid:*"},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			roles := NewMockTokenRoleReader(gomock.NewController(t))
			for _, name := range tc.roles {
				call := roles.EXPECT().GetRoleByName(t.Context(), int64(42), name)
				if name == "fixed:folders:reader" {
					call.Return(&accesscontrol.RoleDTO{Permissions: []accesscontrol.Permission{rolePermission}}, nil)
				} else {
					call.Return(nil, accesscontrol.ErrRoleNotFound)
				}
			}

			expander := newTestTokenPermissionExpander(t, roles)
			actual, err := expander.Expand(t.Context(), 42, tc.roles, tc.actions, tc.k8s)
			require.NoError(t, err)
			require.ElementsMatch(t, tc.expected, actual)
		})
	}
}

func TestTokenPermissionExpanderRoleLookupError(t *testing.T) {
	lookupErr := errors.New("role store unavailable")
	roles := NewMockTokenRoleReader(gomock.NewController(t))
	gomock.InOrder(
		roles.EXPECT().GetRoleByName(t.Context(), int64(42), "fixed:available").
			Return(&accesscontrol.RoleDTO{Permissions: []accesscontrol.Permission{{Action: "test-app:read"}}}, nil),
		roles.EXPECT().GetRoleByName(t.Context(), int64(42), "fixed:unavailable").
			Return(nil, lookupErr),
	)

	expander := newTestTokenPermissionExpander(t, roles)
	actual, err := expander.Expand(t.Context(), 42, []string{"fixed:available", "fixed:unavailable"}, []string{"test-app:read"}, nil)
	require.ErrorIs(t, err, lookupErr)
	require.Nil(t, actual)
}

func TestTokenPermissionExpanderTranslateK8sPermissions(t *testing.T) {
	for _, tc := range []struct {
		grant   string
		actions []string
	}{
		{
			grant:   "loki.datasource.grafana.app:get",
			actions: []string{"datasources:read", "datasources.caching:read"},
		},
		{
			grant:   "loki.datasource.grafana.app/datasources:get",
			actions: []string{"datasources:read"},
		},
		{
			grant:   "query.grafana.app:*",
			actions: []string{"datasources:query"},
		},
		{
			grant:   "query.grafana.app/query:*",
			actions: []string{"datasources:query"},
		},
		{
			grant: "query.grafana.app:get",
		},
		{
			grant: "query.grafana.app/query:get",
		},
		{
			grant: "unknown.grafana.app:get",
		},
		{
			grant: "query.grafana.app/unknown:create",
		},
		{
			grant: "query.grafana.app",
		},
		{
			grant: "query.grafana.app/query/extra:create",
		},
		{
			grant: "query.grafana.app/query:create:extra",
		},
		{
			grant: "datasource.grafana.app/datasources/query:get",
		},
		{
			grant: "datasource.grafana.app/datasources/unknown:create",
		},
		{
			grant: "datasource.grafana.app/datasources//query:create",
		},
		{
			grant: "datasource.grafana.app/datasources/:create",
		},
		{
			grant: "datasource.grafana.app/*:create",
		},
		{
			grant: "*.datasource.grafana.app/datasources/query:create",
		},
	} {
		t.Run(tc.grant, func(t *testing.T) {
			expander := newTestTokenPermissionExpander(t, nil)
			actual := expander.TranslateK8sPermissions(t.Context(), []string{tc.grant})
			expected := make([]accesscontrol.Permission, 0, len(tc.actions))
			for _, action := range tc.actions {
				expected = append(expected, accesscontrol.Permission{Action: action, Scope: "datasources:uid:*"})
			}
			require.ElementsMatch(t, expected, actual)
		})
	}
}

func TestTokenPermissionExpanderSubresourceGrants(t *testing.T) {
	for _, tc := range []struct {
		grant    string
		expected accesscontrol.Permission
	}{
		{
			grant:    "datasource.grafana.app/datasources/query:create",
			expected: accesscontrol.Permission{Action: "datasources:query", Scope: "datasources:uid:*"},
		},
		{
			grant:    "loki.datasource.grafana.app/datasources/query:create",
			expected: accesscontrol.Permission{Action: "datasources:query", Scope: "datasources:uid:*"},
		},
		{
			grant:    "datasource.grafana.app/datasources/query:*",
			expected: accesscontrol.Permission{Action: "datasources:query", Scope: "datasources:uid:*"},
		},
		{
			grant:    "datasource.grafana.app/datasources/caching:get",
			expected: accesscontrol.Permission{Action: "datasources.caching:read", Scope: "datasources:uid:*"},
		},
		{
			grant:    "dashboard.grafana.app/dashboards/annotations:get",
			expected: accesscontrol.Permission{Action: "annotations:read", Scope: "dashboards:uid:*"},
		},
		{
			grant:    "notifications.alerting.grafana.app/configs/status:update",
			expected: accesscontrol.Permission{Action: accesscontrol.ActionAlertingConfigStatusUpdate, Scope: "configs:uid:*"},
		},
		{
			grant:    "rules.alerting.grafana.app/configs/status:update",
			expected: accesscontrol.Permission{Action: accesscontrol.ActionAlertingRulesConfigStatusUpdate, Scope: "rules-configs:uid:*"},
		},
	} {
		t.Run(tc.grant, func(t *testing.T) {
			expander := newTestTokenPermissionExpander(t, nil)
			actual := expander.TranslateK8sPermissions(t.Context(), []string{tc.grant})
			require.Equal(t, []accesscontrol.Permission{tc.expected}, actual)
		})
	}
}

func TestTokenPermissionExpanderCombinedGrants(t *testing.T) {
	expander := newTestTokenPermissionExpander(t, nil)
	actual := expander.TranslateK8sPermissions(t.Context(), []string{
		"datasource.grafana.app/datasources:get",
		"datasource.grafana.app/datasources/query:create",
	})
	require.ElementsMatch(t, []accesscontrol.Permission{
		{Action: "datasources:read", Scope: "datasources:uid:*"},
		{Action: "datasources:query", Scope: "datasources:uid:*"},
	}, actual)
}

func newTestTokenPermissionExpander(t *testing.T, roles tokenRoleReader) *TokenPermissionExpander {
	t.Helper()

	registry := permreg.ProvidePermissionRegistry()
	for action, prefixes := range map[string][]string{
		"dashboards:read":                                   {"dashboards:uid:", "folders:uid:"},
		"test-app:read":                                     {""},
		"datasources:read":                                  {"datasources:uid:"},
		"datasources:write":                                 {"datasources:uid:"},
		"datasources:query":                                 {"datasources:uid:"},
		"datasources.caching:read":                          {"datasources:uid:"},
		"annotations:read":                                  {"dashboards:uid:"},
		accesscontrol.ActionAlertingConfigStatusUpdate:      {"configs:uid:"},
		accesscontrol.ActionAlertingRulesConfigStatusUpdate: {"rules-configs:uid:"},
	} {
		for _, prefix := range prefixes {
			require.NoError(t, registry.RegisterPermission(action, prefix))
		}
	}

	return NewTokenPermissionExpander(roles, registry, NewMapperRegistry(), log.NewNopLogger())
}
