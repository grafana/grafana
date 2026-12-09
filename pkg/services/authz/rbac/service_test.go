package rbac

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/authlib/authn"
	authzv1 "github.com/grafana/authlib/authz/proto/v1"
	"github.com/grafana/authlib/types"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/authz/rbac/store"
	"github.com/grafana/grafana/pkg/services/team"
)

func TestService_checkPermission(t *testing.T) {
	type testCase struct {
		name        string
		permissions []accesscontrol.Permission
		check       checkRequest
		folders     []store.Folder
		expected    bool
	}

	testCases := []testCase{
		{
			name: "should return true if user has permission",
			permissions: []accesscontrol.Permission{
				{
					Action:     "dashboards:read",
					Scope:      "dashboards:uid:some_dashboard",
					Kind:       "dashboards",
					Attribute:  "uid",
					Identifier: "some_dashboard",
				},
			},
			check: checkRequest{
				Action:   "dashboards:read",
				Group:    "dashboard.grafana.app",
				Resource: "dashboards",
				Name:     "some_dashboard",
			},
			expected: true,
		},
		{
			name: "should return false if user has permission on a different resource",
			permissions: []accesscontrol.Permission{
				{
					Action:     "dashboards:read",
					Scope:      "dashboards:uid:another_dashboard",
					Kind:       "dashboards",
					Attribute:  "uid",
					Identifier: "another_dashboard",
				},
			},
			check: checkRequest{
				Action:   "dashboards:read",
				Group:    "dashboard.grafana.app",
				Resource: "dashboards",
				Name:     "some_dashboard",
			},
			expected: false,
		},
		{
			name: "should return true if user has wildcard permission on identifier",
			permissions: []accesscontrol.Permission{
				{
					Action:     "dashboards:read",
					Scope:      "dashboards:uid:*",
					Kind:       "dashboards",
					Attribute:  "uid",
					Identifier: "*",
				},
			},
			check: checkRequest{
				Action:   "dashboards:read",
				Group:    "dashboard.grafana.app",
				Resource: "dashboards",
				Name:     "some_dashboard",
			},
			expected: true,
		},
		{
			name: "should return true if user has wildcard permission on attribute",
			permissions: []accesscontrol.Permission{
				{
					Action:    "dashboards:read",
					Scope:     "dashboards:*",
					Kind:      "dashboards",
					Attribute: "*",
				},
			},
			check: checkRequest{
				Action:   "dashboards:read",
				Group:    "dashboard.grafana.app",
				Resource: "dashboards",
				Name:     "some_dashboard",
			},
			expected: true,
		},
		{
			name: "should return true if user has wildcard permission on kind",
			permissions: []accesscontrol.Permission{
				{
					Action: "dashboards:read",
					Scope:  "*",
					Kind:   "*",
				},
			},
			check: checkRequest{
				Action:   "dashboards:read",
				Group:    "dashboard.grafana.app",
				Resource: "dashboards",
				Name:     "some_dashboard",
			},
			expected: true,
		},
		{
			name: "should check general folder scope for root level resource creation",
			permissions: []accesscontrol.Permission{
				{
					Action:     "dashboards:create",
					Scope:      "folders:uid:general",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "general",
				},
			},
			check: checkRequest{
				Action:   "dashboards:create",
				Group:    "dashboard.grafana.app",
				Resource: "dashboards",
				Verb:     utils.VerbCreate,
			},
			expected: true,
		},
		{
			name: "should fail if user doesn't have general folder scope for root level resource creation",
			permissions: []accesscontrol.Permission{
				{
					Action: "dashboards:create",
				},
			},
			check: checkRequest{
				Action:   "dashboards:create",
				Group:    "dashboard.grafana.app",
				Resource: "dashboards",
				Verb:     utils.VerbCreate,
			},
			expected: false,
		},
		{
			name: "should not treat general as parent of root dashboards on get",
			permissions: []accesscontrol.Permission{
				{
					Action:     "dashboards:read",
					Scope:      "folders:uid:general",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "general",
				},
			},
			check: checkRequest{
				Action:       "dashboards:read",
				Group:        "dashboard.grafana.app",
				Resource:     "dashboards",
				Name:         "some_dashboard",
				ParentFolder: "",
				Verb:         utils.VerbGet,
			},
			expected: false,
		},
		{
			name: "should not treat general as parent of root folders on get",
			permissions: []accesscontrol.Permission{
				{
					Action:     "folders:read",
					Scope:      "folders:uid:general",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "general",
				},
			},
			check: checkRequest{
				Action:       "folders:read",
				Group:        "folder.grafana.app",
				Resource:     "folders",
				Name:         "admin-only",
				ParentFolder: "",
				Verb:         utils.VerbGet,
			},
			expected: false,
		},
		{
			// Regression for folder-move escalation masking: a general grant must
			// not gate write on an empty-parent root folder, else the move-escalation
			// probe reads an inflated old tier and masks a privilege increase.
			name: "should not treat general as parent of root folders on update",
			permissions: []accesscontrol.Permission{
				{
					Action:     "folders:write",
					Scope:      "folders:uid:general",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "general",
				},
			},
			check: checkRequest{
				Action:       "folders:write",
				Group:        "folder.grafana.app",
				Resource:     "folders",
				Name:         "admin-only",
				ParentFolder: "",
				Verb:         utils.VerbUpdate,
			},
			expected: false,
		},
		{
			// Same as above for the Admin-tier setpermissions verb.
			name: "should not treat general as parent of root folders on setpermissions",
			permissions: []accesscontrol.Permission{
				{
					Action:     "folders.permissions:write",
					Scope:      "folders:uid:general",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "general",
				},
			},
			check: checkRequest{
				Action:       "folders.permissions:write",
				Group:        "folder.grafana.app",
				Resource:     "folders",
				Name:         "admin-only",
				ParentFolder: "",
				Verb:         utils.VerbSetPermissions,
			},
			expected: false,
		},
		{
			name: "should check general folder scope for root variable get with empty parent",
			permissions: []accesscontrol.Permission{
				{
					Action:     "variables:read",
					Scope:      "folders:uid:general",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "general",
				},
			},
			check: checkRequest{
				Action:       "variables:read",
				Group:        "dashboard.grafana.app",
				Resource:     "variables",
				Name:         "region",
				ParentFolder: "",
				Verb:         utils.VerbGet,
			},
			expected: true,
		},
		{
			name: "should check general folder scope for root variable update with empty parent",
			permissions: []accesscontrol.Permission{
				{
					Action:     "variables:write",
					Scope:      "folders:uid:general",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "general",
				},
			},
			check: checkRequest{
				Action:       "variables:write",
				Group:        "dashboard.grafana.app",
				Resource:     "variables",
				Name:         "region",
				ParentFolder: "",
				Verb:         utils.VerbUpdate,
			},
			expected: true,
		},
		{
			name: "should check general folder scope for root variable delete with empty parent",
			permissions: []accesscontrol.Permission{
				{
					Action:     "variables:delete",
					Scope:      "folders:uid:general",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "general",
				},
			},
			check: checkRequest{
				Action:       "variables:delete",
				Group:        "dashboard.grafana.app",
				Resource:     "variables",
				Name:         "region",
				ParentFolder: "",
				Verb:         utils.VerbDelete,
			},
			expected: true,
		},
		{
			name: "should deny root variable get when grant is on a different folder",
			permissions: []accesscontrol.Permission{
				{
					Action:     "variables:read",
					Scope:      "folders:uid:folder-a",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "folder-a",
				},
			},
			folders: []store.Folder{{UID: "folder-a"}},
			check: checkRequest{
				Action:       "variables:read",
				Group:        "dashboard.grafana.app",
				Resource:     "variables",
				Name:         "region",
				ParentFolder: "",
				Verb:         utils.VerbGet,
			},
			expected: false,
		},
		{
			name: "should check general folder scope for root variable get stored as general",
			permissions: []accesscontrol.Permission{
				{
					Action:     "variables:read",
					Scope:      "folders:uid:general",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "general",
				},
			},
			check: checkRequest{
				Action:       "variables:read",
				Group:        "dashboard.grafana.app",
				Resource:     "variables",
				Name:         "region",
				ParentFolder: accesscontrol.GeneralFolderUID,
				Verb:         utils.VerbGet,
			},
			expected: true,
		},
		{
			name:        "should return false if user has no permissions on resource",
			permissions: []accesscontrol.Permission{},
			check: checkRequest{
				Action:   "dashboards:read",
				Group:    "dashboard.grafana.app",
				Resource: "dashboards",
				Name:     "some_dashboard",
			},
			expected: false,
		},
		{
			name: "should return true if user has permissions on folder",
			permissions: []accesscontrol.Permission{
				{
					Scope:      "folders:uid:parent",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "parent",
				},
			},
			folders: []store.Folder{
				{UID: "parent"},
				{UID: "child", ParentUID: new("parent")},
			},
			check: checkRequest{
				Action:       "dashboards:read",
				Group:        "dashboard.grafana.app",
				Resource:     "dashboards",
				Name:         "some_dashboard",
				ParentFolder: "child",
			},
			expected: true,
		},
		{
			name: "should allow creating a nested resource",
			permissions: []accesscontrol.Permission{
				{
					Action:     "dashboards:create",
					Scope:      "folders:uid:parent",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "parent",
				},
			},
			folders: []store.Folder{{UID: "parent"}},
			check: checkRequest{
				Action:       "dashboards:create",
				Group:        "dashboard.grafana.app",
				Resource:     "dashboards",
				Name:         "",
				ParentFolder: "parent",
				Verb:         utils.VerbCreate,
			},
			expected: true,
		},
		{
			name: "should deny creating a nested resource",
			permissions: []accesscontrol.Permission{
				{
					Action:     "dashboards:create",
					Scope:      "folders:uid:parent",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "parent",
				},
			},
			folders: []store.Folder{{UID: "parent"}, {UID: "other_parent"}},
			check: checkRequest{
				Action:       "dashboards:create",
				Group:        "dashboard.grafana.app",
				Resource:     "dashboards",
				Name:         "",
				ParentFolder: "other_parent",
				Verb:         utils.VerbCreate,
			},
			expected: false,
		},
		{
			name: "should allow reading a notebook via a folder permission",
			permissions: []accesscontrol.Permission{
				{
					Scope:      "folders:uid:parent",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "parent",
				},
			},
			folders: []store.Folder{
				{UID: "parent"},
				{UID: "child", ParentUID: new("parent")},
			},
			check: checkRequest{
				Action:       "notebooks:read",
				Group:        "dashboard.grafana.app",
				Resource:     "notebooks",
				Name:         "some_notebook",
				ParentFolder: "child",
			},
			expected: true,
		},
		{
			name: "should deny reading a notebook when the folder permission is on an unrelated folder",
			permissions: []accesscontrol.Permission{
				{
					Scope:      "folders:uid:other",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "other",
				},
			},
			folders: []store.Folder{
				{UID: "parent"},
				{UID: "child", ParentUID: new("parent")},
				{UID: "other"},
			},
			check: checkRequest{
				Action:       "notebooks:read",
				Group:        "dashboard.grafana.app",
				Resource:     "notebooks",
				Name:         "some_notebook",
				ParentFolder: "child",
			},
			expected: false,
		},
		{
			name: "should allow reading a notebook's comments with the comment read action on it",
			permissions: []accesscontrol.Permission{
				{Action: "notebooks.comments:read", Scope: "notebooks:uid:nb1", Kind: "notebooks", Attribute: "uid", Identifier: "nb1"},
			},
			check: checkRequest{
				Action:      "notebooks.comments:read",
				Group:       "dashboard.grafana.app",
				Resource:    "notebooks",
				Subresource: "comments",
				Name:        "nb1",
				Verb:        utils.VerbGet,
			},
			expected: true,
		},
		{
			name: "should deny reading a notebook's comments when the comment read action is on another notebook",
			permissions: []accesscontrol.Permission{
				{Action: "notebooks.comments:read", Scope: "notebooks:uid:nb2", Kind: "notebooks", Attribute: "uid", Identifier: "nb2"},
			},
			check: checkRequest{
				Action:      "notebooks.comments:read",
				Group:       "dashboard.grafana.app",
				Resource:    "notebooks",
				Subresource: "comments",
				Name:        "nb1",
				Verb:        utils.VerbGet,
			},
			expected: false,
		},
		{
			name: "should allow commenting on a notebook through a parent folder's grant",
			permissions: []accesscontrol.Permission{
				{Action: "notebooks.comments:write", Scope: "folders:uid:parent", Kind: "folders", Attribute: "uid", Identifier: "parent"},
			},
			folders: []store.Folder{
				{UID: "parent"},
				{UID: "child", ParentUID: new("parent")},
			},
			check: checkRequest{
				Action:       "notebooks.comments:write",
				Group:        "dashboard.grafana.app",
				Resource:     "notebooks",
				Subresource:  "comments",
				Name:         "nb1",
				ParentFolder: "child",
				Verb:         utils.VerbCreate,
			},
			expected: true,
		},
		{
			name: "should allow creating a notebook in a folder the user can edit",
			permissions: []accesscontrol.Permission{
				{
					Action:     "notebooks:create",
					Scope:      "folders:uid:parent",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "parent",
				},
			},
			folders: []store.Folder{{UID: "parent"}},
			check: checkRequest{
				Action:       "notebooks:create",
				Group:        "dashboard.grafana.app",
				Resource:     "notebooks",
				Name:         "",
				ParentFolder: "parent",
				Verb:         utils.VerbCreate,
			},
			expected: true,
		},
		{
			name: "should deny creating a notebook in a folder the user cannot edit",
			permissions: []accesscontrol.Permission{
				{
					Action:     "notebooks:create",
					Scope:      "folders:uid:parent",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "parent",
				},
			},
			folders: []store.Folder{{UID: "parent"}, {UID: "other_parent"}},
			check: checkRequest{
				Action:       "notebooks:create",
				Group:        "dashboard.grafana.app",
				Resource:     "notebooks",
				Name:         "",
				ParentFolder: "other_parent",
				Verb:         utils.VerbCreate,
			},
			expected: false,
		},
		{
			name: "should allow if it's an any check",
			permissions: []accesscontrol.Permission{
				{
					Action:     "dashboards:read",
					Scope:      "folders:uid:parent",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "parent",
				},
			},
			folders: []store.Folder{{UID: "parent"}},
			check: checkRequest{
				Action:       "dashboards:read",
				Group:        "dashboard.grafana.app",
				Resource:     "dashboards",
				Name:         "",
				ParentFolder: "",
				Verb:         utils.VerbList,
			},
			expected: true,
		},
		{
			name: "should allow a folder-scoped any check if user has permission on an ancestor folder",
			permissions: []accesscontrol.Permission{
				{
					Action:     "dashboards:read",
					Scope:      "folders:uid:parent",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "parent",
				},
			},
			folders: []store.Folder{
				{UID: "parent"},
				{UID: "child", ParentUID: new("parent")},
			},
			check: checkRequest{
				Action:       "dashboards:read",
				Group:        "dashboard.grafana.app",
				Resource:     "dashboards",
				Name:         "",
				ParentFolder: "child",
				Verb:         utils.VerbList,
			},
			expected: true,
		},
		{
			name: "should deny a folder-scoped any check if user only has permission on an unrelated folder",
			permissions: []accesscontrol.Permission{
				{
					Action:     "dashboards:read",
					Scope:      "folders:uid:other",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "other",
				},
			},
			folders: []store.Folder{
				{UID: "parent"},
				{UID: "child", ParentUID: new("parent")},
				{UID: "other"},
			},
			check: checkRequest{
				Action:       "dashboards:read",
				Group:        "dashboard.grafana.app",
				Resource:     "dashboards",
				Name:         "",
				ParentFolder: "child",
				Verb:         utils.VerbList,
			},
			expected: false,
		},
		{
			name: "should allow a folder-scoped any check if user has a wildcard folder permission",
			permissions: []accesscontrol.Permission{
				{
					Action:    "dashboards:read",
					Scope:     "folders:*",
					Kind:      "folders",
					Attribute: "*",
				},
			},
			folders: []store.Folder{{UID: "parent"}},
			check: checkRequest{
				Action:       "dashboards:read",
				Group:        "dashboard.grafana.app",
				Resource:     "dashboards",
				Name:         "",
				ParentFolder: "parent",
				Verb:         utils.VerbList,
			},
			expected: true,
		},
		{
			name: "should allow a folder-scoped set_permissions any check only via the folder",
			permissions: []accesscontrol.Permission{
				{
					Action:     "dashboards.permissions:write",
					Scope:      "folders:uid:parent",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "parent",
				},
			},
			folders: []store.Folder{{UID: "parent"}},
			check: checkRequest{
				Action:       "dashboards.permissions:write",
				Group:        "dashboard.grafana.app",
				Resource:     "dashboards",
				Name:         "",
				ParentFolder: "parent",
				Verb:         utils.VerbSetPermissions,
			},
			expected: true,
		},
		{
			name: "should deny a folder-scoped set_permissions any check if the grant is on another folder",
			permissions: []accesscontrol.Permission{
				{
					Action:     "dashboards.permissions:write",
					Scope:      "folders:uid:other",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "other",
				},
			},
			folders: []store.Folder{{UID: "parent"}, {UID: "other"}},
			check: checkRequest{
				Action:       "dashboards.permissions:write",
				Group:        "dashboard.grafana.app",
				Resource:     "dashboards",
				Name:         "",
				ParentFolder: "parent",
				Verb:         utils.VerbSetPermissions,
			},
			expected: false,
		},
		{
			name: "should keep capabilities semantics for any check with a folder on a non folder-supporting resource",
			permissions: []accesscontrol.Permission{
				{
					Action:     "teams:read",
					Scope:      "teams:uid:some_team",
					Kind:       "teams",
					Attribute:  "uid",
					Identifier: "some_team",
				},
			},
			check: checkRequest{
				Action:       "teams:read",
				Group:        "iam.grafana.app",
				Resource:     "teams",
				Name:         "",
				ParentFolder: "some_folder",
				Verb:         utils.VerbList,
			},
			expected: true,
		},
		{
			name: "should return true if user has annotation create permission on dashboard (subresource)",
			permissions: []accesscontrol.Permission{
				{
					Action:     "annotations:create",
					Scope:      "dashboards:uid:some_dashboard",
					Kind:       "dashboards",
					Attribute:  "uid",
					Identifier: "some_dashboard",
				},
			},
			check: checkRequest{
				Action:   "annotations:create",
				Group:    "dashboard.grafana.app",
				Resource: "dashboards",
				Name:     "some_dashboard",
			},
			expected: true,
		},
		{
			name: "should allow querying a datasource",
			permissions: []accesscontrol.Permission{
				{
					Action:     "datasources:query",
					Scope:      "datasources:uid:ds1",
					Kind:       "datasources",
					Attribute:  "uid",
					Identifier: "ds1",
				},
			},
			check: checkRequest{
				Action:   "datasources:query",
				Group:    "query.grafana.app",
				Resource: "query",
				Name:     "ds1",
				Verb:     utils.VerbCreate,
			},
			expected: true,
		},
		{
			name: "should deny querying a datasource without correct permission",
			permissions: []accesscontrol.Permission{
				{
					Action:     "datasources:query",
					Scope:      "datasources:uid:ds2",
					Kind:       "datasources",
					Attribute:  "uid",
					Identifier: "ds2",
				},
			},
			check: checkRequest{
				Action:   "datasources:query",
				Group:    "query.grafana.app",
				Resource: "query",
				Name:     "ds1",
				Verb:     utils.VerbCreate,
			},
			expected: false,
		},
		{
			name: "should allow creating a team (no scope needed)",
			permissions: []accesscontrol.Permission{
				{Action: "teams:create"},
			},
			check: checkRequest{
				Action:   "teams:create",
				Group:    "iam.grafana.app",
				Resource: "teams",
				Verb:     utils.VerbCreate,
			},
			expected: true,
		},
		{
			name: "wildcard grant passes normal roles check",
			permissions: []accesscontrol.Permission{
				{
					Action: "roles:write",
					Scope:  "*",
					Kind:   "*",
				},
			},
			check: checkRequest{
				Action:   "roles:write",
				Group:    "iam.grafana.app",
				Resource: "roles",
				Verb:     utils.VerbPatch,
				Name:     "some-role-uid",
			},
			expected: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			s := setupService()

			s.folderCache.Set(t.Context(), folderCacheKey("default"), newFolderTree(tc.folders))
			tc.check.Namespace = types.NamespaceInfo{Value: "default", OrgID: 1}
			ns := types.NamespaceInfo{Value: "default", OrgID: 1}
			got, err := s.checkPermission(t.Context(), s.getScopeMap(tc.permissions), nil, &tc.check, s.newFolderTreeGetter(t.Context(), ns, false))
			require.NoError(t, err)
			assert.Equal(t, tc.expected, got)
		})
	}
}

func TestService_mapping(t *testing.T) {
	type testCase struct {
		name   string
		input  *authzv1.CheckRequest
		output *checkRequest
		err    string
	}

	ns := "default"
	testUserA := &identity.StaticRequester{
		Type:           types.TypeUser,
		Login:          "test",
		UserID:         123,
		UserUID:        "u123",
		OrgRole:        types.RoleAdmin,
		IsGrafanaAdmin: true, // can do anything
		Namespace:      ns,
		OrgID:          1,
	}
	ctx := types.WithAuthInfo(request.WithNamespace(t.Context(), ns), testUserA)

	testCases := []testCase{
		{
			name: "should return true if user has permission",
			input: &authzv1.CheckRequest{
				Group:    "folder.grafana.app",
				Resource: "folders",
				Name:     "aaa",
				Verb:     utils.VerbCreate,
				Folder:   "folder",
			},
			output: &checkRequest{
				Action:       "folders:create",
				ActionSets:   []string{"folders:edit", "folders:admin"},
				Group:        "folder.grafana.app",
				Resource:     "folders",
				Name:         "aaa",
				Verb:         "create",
				ParentFolder: "folder",
				Namespace: types.NamespaceInfo{
					Value: ns,
					OrgID: 1,
				},
			},
		},
		{
			name: "should map annotations subresource to annotation actions",
			input: &authzv1.CheckRequest{
				Group:       "dashboard.grafana.app",
				Resource:    "dashboards",
				Subresource: "annotations",
				Name:        "dash1",
				Verb:        utils.VerbCreate,
			},
			output: &checkRequest{
				Action:      "annotations:create",
				ActionSets:  []string{"folders:edit", "folders:admin", "dashboards:edit", "dashboards:admin"},
				Group:       "dashboard.grafana.app",
				Resource:    "dashboards",
				Subresource: "annotations",
				Name:        "dash1",
				Verb:        "create",
				Namespace: types.NamespaceInfo{
					Value: ns,
					OrgID: 1,
				},
			},
		},
		{
			name: "should map notebook comments subresource to comment actions without action sets",
			input: &authzv1.CheckRequest{
				Group:       "dashboard.grafana.app",
				Resource:    "notebooks",
				Subresource: "comments",
				Name:        "nb1",
				Verb:        utils.VerbGet,
			},
			output: &checkRequest{
				Action:      "notebooks.comments:read",
				Group:       "dashboard.grafana.app",
				Resource:    "notebooks",
				Subresource: "comments",
				Name:        "nb1",
				Verb:        "get",
				Namespace: types.NamespaceInfo{
					Value: ns,
					OrgID: 1,
				},
			},
		},
		{
			name: "should map variables create to folder edit action sets",
			input: &authzv1.CheckRequest{
				Group:    "dashboard.grafana.app",
				Resource: "variables",
				Name:     "region",
				Verb:     utils.VerbCreate,
				Folder:   "folder1",
			},
			output: &checkRequest{
				Action:       "variables:create",
				ActionSets:   []string{"folders:edit", "folders:admin"},
				Group:        "dashboard.grafana.app",
				Resource:     "variables",
				Name:         "region",
				Verb:         "create",
				ParentFolder: "folder1",
				Namespace: types.NamespaceInfo{
					Value: ns,
					OrgID: 1,
				},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			s := setupService()
			tc.input.Namespace = ns
			tc.input.Subject = testUserA.GetUID() // the subject string

			got, err := s.validateCheckRequest(ctx, tc.input)
			if tc.err != "" {
				require.Error(t, err)
				require.ErrorContains(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, got)

			tc.output.IdentityType = types.TypeUser
			tc.output.UserUID = testUserA.GetIdentifier()

			// Compare ActionSets
			assert.ElementsMatch(t, tc.output.ActionSets, got.ActionSets)
			// Compare the rest of the fields
			tc.output.ActionSets = nil
			got.ActionSets = nil
			require.Equal(t, tc.output, got)
		})
	}
}

func TestService_checkPermission_folderCacheMissRecovery(t *testing.T) {
	s := setupService()
	ctx := t.Context()

	// User has root folder access
	userPermissions := map[string]bool{
		"folders:uid:root": true,
	}

	// Populate store with folders
	folderStore := &fakeStore{
		folders:        []store.Folder{{UID: "root"}, {UID: "sub", ParentUID: new("root")}},
		disableNsCheck: true,
	}
	s.folderStore = folderStore

	// Sub folder is missing from the cache
	s.folderCache.Set(ctx, folderCacheKey("default"), newFolderTree([]store.Folder{{UID: "root"}}))

	// Perform check on sub folder
	check := checkRequest{
		Action:       "dashboards:read",
		Group:        "dashboard.grafana.app",
		Resource:     "dashboards",
		Name:         "dash1",
		ParentFolder: "sub",
		Namespace:    types.NamespaceInfo{Value: "default", OrgID: 1},
	}

	ns := types.NamespaceInfo{Value: "default", OrgID: 1}
	got, err := s.checkPermission(ctx, userPermissions, nil, &check, s.newFolderTreeGetter(ctx, ns, false))
	require.NoError(t, err)
	assert.True(t, got)

	// Check that folder store was queried despite the initial cache hit
	assert.Equal(t, 1, folderStore.calls)
}

func TestService_listPermission_skipCache(t *testing.T) {
	s := setupService()
	ctx := t.Context()

	// User has root folder access
	userPermissions := map[string]bool{
		"folders:uid:root": true,
	}

	// Populate store with folders
	folderStore := &fakeStore{
		folders:        []store.Folder{{UID: "root"}, {UID: "sub", ParentUID: new("root")}},
		disableNsCheck: true,
	}
	s.folderStore = folderStore

	// Sub folder is missing from the cache
	s.folderCache.Set(ctx, folderCacheKey("default"), newFolderTree([]store.Folder{{UID: "root"}}))

	// Perform list
	listReq := listRequest{
		Action:    "folders:read",
		Group:     "folder.grafana.app",
		Resource:  "folders",
		Namespace: types.NamespaceInfo{Value: "default", OrgID: 1},
		Options:   &ListRequestOptions{SkipCache: true},
	}

	res, err := s.listPermission(ctx, userPermissions, &listReq)
	require.NoError(t, err)
	// Check that all folders are in returned list
	assert.Len(t, res.GetItems(), 2)

	// Check that folder store was queried
	assert.Equal(t, 1, folderStore.calls)
}

func TestService_getUserTeams(t *testing.T) {
	type testCase struct {
		name          string
		teams         []int64
		cacheHit      bool
		expectedTeams []int64
		expectedError bool
	}

	testCases := []testCase{
		{
			name:          "should return teams from cache if available",
			teams:         []int64{1, 2},
			cacheHit:      true,
			expectedTeams: []int64{1, 2},
			expectedError: false,
		},
		{
			name:          "should return teams from identity store if not in cache",
			teams:         []int64{3, 4},
			cacheHit:      false,
			expectedTeams: []int64{3, 4},
			expectedError: false,
		},
		{
			name:          "should return error if identity store fails",
			teams:         []int64{},
			cacheHit:      false,
			expectedTeams: nil,
			expectedError: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s := setupService()
			ns := types.NamespaceInfo{Value: "stacks-12", OrgID: 1, StackID: 12}

			userIdentifiers := &store.UserIdentifiers{UID: "test-uid"}
			identityStore := &fakeIdentityStore{userTeams: tc.teams, err: tc.expectedError, disableNsCheck: true}
			s.identityStore = identityStore

			if tc.cacheHit {
				s.userTeamCache.Set(ctx, userTeamCacheKey(ns.Value, userIdentifiers.UID), tc.expectedTeams)
			}

			teams, err := s.getUserTeams(ctx, ns, userIdentifiers)
			if tc.expectedError {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)
			require.ElementsMatch(t, tc.expectedTeams, teams)
			if tc.cacheHit {
				require.Zero(t, identityStore.calls)
			} else {
				require.Equal(t, 1, identityStore.calls)
			}
		})
	}
}

func TestService_getUserBasicRole(t *testing.T) {
	type testCase struct {
		name          string
		basicRole     store.BasicRole
		cacheHit      bool
		expectedRole  store.BasicRole
		expectedError bool
	}

	testCases := []testCase{
		{
			name: "should return basic role from cache if available",
			basicRole: store.BasicRole{
				Role:    "viewer",
				IsAdmin: false,
			},
			cacheHit: true,
			expectedRole: store.BasicRole{
				Role:    "viewer",
				IsAdmin: false,
			},
			expectedError: false,
		},
		{
			name: "should return basic role from store if not in cache",
			basicRole: store.BasicRole{
				Role:    "editor",
				IsAdmin: false,
			},
			cacheHit: false,
			expectedRole: store.BasicRole{
				Role:    "editor",
				IsAdmin: false,
			},
			expectedError: false,
		},
		{
			name:          "should return error if store fails",
			basicRole:     store.BasicRole{},
			cacheHit:      false,
			expectedRole:  store.BasicRole{},
			expectedError: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s := setupService()
			ns := types.NamespaceInfo{Value: "stacks-12", OrgID: 1, StackID: 12}

			userIdentifiers := &store.UserIdentifiers{UID: "test-uid", ID: 1}
			store := &fakeStore{basicRole: &tc.basicRole, err: tc.expectedError, disableNsCheck: true}
			s.store = store
			s.permissionStore = store

			if tc.cacheHit {
				s.basicRoleCache.Set(ctx, userBasicRoleCacheKey(ns.Value, userIdentifiers.UID), tc.expectedRole)
			}

			role, err := s.getUserBasicRole(ctx, ns, userIdentifiers)
			if tc.expectedError {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)
			require.Equal(t, tc.expectedRole, role)
			if tc.cacheHit {
				require.Zero(t, store.calls)
			} else {
				require.Equal(t, 1, store.calls)
			}
		})
	}
}

func TestService_getUserPermissions(t *testing.T) {
	type testCase struct {
		name          string
		permissions   []accesscontrol.Permission
		action        string
		cacheHit      bool
		expectedPerms map[string]bool
	}

	testCases := []testCase{
		{
			name: "should return permissions from store if not in cache",
			permissions: []accesscontrol.Permission{
				{Action: "dashboards:read", Scope: "dashboards:uid:some_dashboard"},
			},
			action:        "dashboards:read",
			cacheHit:      false,
			expectedPerms: map[string]bool{"dashboards:uid:some_dashboard": true},
		},
		{
			name:          "should return error if store fails",
			permissions:   nil,
			action:        "dashboards:read",
			cacheHit:      false,
			expectedPerms: map[string]bool{},
		},
		{
			name: "should return uid based permissions",
			permissions: []accesscontrol.Permission{
				{Action: "teams:read", Scope: "teams:id:1"},
			},
			action:        "teams:read",
			cacheHit:      false,
			expectedPerms: map[string]bool{"teams:uid:t1": true},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s := setupService()
			ns := types.NamespaceInfo{Value: "stacks-12", OrgID: 1, StackID: 12}

			userID := &store.UserIdentifiers{UID: "test-uid", ID: 112}

			if tc.cacheHit {
				s.permCache.Set(ctx, userPermCacheKey(ns.Value, userID.UID, tc.action, nil), tc.expectedPerms)
			}

			store := &fakeStore{
				userID:          userID,
				basicRole:       &store.BasicRole{Role: "viewer", IsAdmin: false},
				userPermissions: tc.permissions,
				disableNsCheck:  true,
			}
			s.store = store
			s.permissionStore = store
			s.identityStore = &fakeIdentityStore{
				userTeams: []int64{1, 2},
				teams: []team.Team{
					{ID: 1, UID: "t1", OrgID: 1},
					{ID: 2, UID: "t2", OrgID: 1},
				},
				disableNsCheck: true,
			}

			perms, err := s.getIdentityPermissions(ctx, ns, types.TypeUser, userID.UID, tc.action, nil)
			require.NoError(t, err)
			require.Len(t, perms, len(tc.expectedPerms))
			for scope := range perms {
				_, ok := tc.expectedPerms[scope]
				require.True(t, ok)
			}
			if tc.cacheHit {
				require.Equal(t, 1, store.calls) // only get user id
			} else {
				require.Equal(t, 4, store.calls) // get user id, basic role, wildcard probe, and permissions
			}
		})
	}
}

// probeCountingStore counts the wildcard probe and the full permission fetch apart.
type probeCountingStore struct {
	*fakeStore
	getCalls  int
	hasCalls  int
	hasErr    error
	hasScopes []string
}

func (p *probeCountingStore) GetUserPermissions(ctx context.Context, ns types.NamespaceInfo, query store.PermissionsQuery) ([]accesscontrol.Permission, error) {
	p.getCalls++
	return p.fakeStore.GetUserPermissions(ctx, ns, query)
}

func (p *probeCountingStore) HasUserPermissions(ctx context.Context, ns types.NamespaceInfo, query store.PermissionsQuery) (bool, error) {
	p.hasCalls++
	p.hasScopes = query.Scopes
	if p.hasErr != nil {
		return false, p.hasErr
	}
	return p.fakeStore.HasUserPermissions(ctx, ns, query)
}

func TestService_getUserPermissions_wildcardProbe(t *testing.T) {
	perm := func(action, scope string) accesscontrol.Permission {
		kind, attribute, identifier := accesscontrol.SplitScope(scope)
		return accesscontrol.Permission{Action: action, Scope: scope, Kind: kind, Attribute: attribute, Identifier: identifier}
	}
	managedDashboardGrants := func(n int) []accesscontrol.Permission {
		perms := make([]accesscontrol.Permission, 0, n)
		for i := range n {
			perms = append(perms, perm("dashboards:admin", fmt.Sprintf("dashboards:uid:d%d", i)))
		}
		return perms
	}
	withGrants := func(perms ...accesscontrol.Permission) []accesscontrol.Permission {
		return append(managedDashboardGrants(50), perms...)
	}

	for _, tc := range []struct {
		name          string
		action        string
		actionSets    []string
		permissions   []accesscontrol.Permission
		wantFullFetch bool
	}{
		{
			name:        "basic role wildcard skips the full fetch",
			action:      "dashboards:write",
			actionSets:  []string{"dashboards:edit", "dashboards:admin"},
			permissions: withGrants(perm("dashboards:write", "dashboards:*")),
		},
		{
			name:        "folder wildcard skips the full fetch",
			action:      "dashboards:write",
			actionSets:  []string{"dashboards:edit", "dashboards:admin"},
			permissions: withGrants(perm("dashboards:write", "folders:uid:*")),
		},
		{
			name:        "action set wildcard skips the full fetch",
			action:      "dashboards:write",
			actionSets:  []string{"dashboards:edit", "dashboards:admin"},
			permissions: withGrants(perm("dashboards:admin", "*")),
		},
		{
			name:          "per-dashboard grants use the full fetch",
			action:        "dashboards:write",
			actionSets:    []string{"dashboards:edit", "dashboards:admin"},
			permissions:   withGrants(),
			wantFullFetch: true,
		},
		{
			name:          "wildcard for another action uses the full fetch",
			action:        "dashboards:write",
			actionSets:    []string{"dashboards:edit", "dashboards:admin"},
			permissions:   withGrants(perm("dashboards:read", "dashboards:*")),
			wantFullFetch: true,
		},
		{
			// The probe does not list this scope, so the full fetch collapses it.
			name:          "unlisted wildcard shape uses the full fetch",
			action:        "dashboards:write",
			actionSets:    []string{"dashboards:edit", "dashboards:admin"},
			permissions:   withGrants(perm("dashboards:write", "dashboards:*:x")),
			wantFullFetch: true,
		},
		{
			name:          "settings section wildcard uses the full fetch",
			action:        accesscontrol.ActionSettingsRead,
			permissions:   []accesscontrol.Permission{perm(accesscontrol.ActionSettingsRead, "settings:auth.saml:*")},
			wantFullFetch: true,
		},
		{
			name:        "settings global wildcard skips the full fetch",
			action:      accesscontrol.ActionSettingsRead,
			permissions: []accesscontrol.Permission{perm(accesscontrol.ActionSettingsRead, "settings:*")},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			ns := types.NamespaceInfo{Value: "stacks-12", OrgID: 1, StackID: 12}
			userID := &store.UserIdentifiers{UID: "test-uid", ID: 112}

			matching := make([]accesscontrol.Permission, 0, len(tc.permissions))
			for _, p := range tc.permissions {
				if p.Action == tc.action || slices.Contains(tc.actionSets, p.Action) {
					matching = append(matching, p)
				}
			}
			s := setupService()
			want := s.getScopeMap(matching)

			fake := &probeCountingStore{fakeStore: &fakeStore{
				userID:          userID,
				basicRole:       &store.BasicRole{Role: "Editor"},
				userPermissions: tc.permissions,
				disableNsCheck:  true,
			}}
			s.store = fake
			s.permissionStore = fake
			s.identityStore = &fakeIdentityStore{disableNsCheck: true}

			got, err := s.getIdentityPermissions(ctx, ns, types.TypeServiceAccount, userID.UID, tc.action, tc.actionSets)
			require.NoError(t, err)
			require.Equal(t, want, got, "the probe must not change the full fetch result")
			require.Equal(t, 1, fake.hasCalls)
			require.Equal(t, wildcardScopes(tc.action), fake.hasScopes)
			if tc.wantFullFetch {
				require.Equal(t, 1, fake.getCalls)
			} else {
				require.Zero(t, fake.getCalls)
			}

			cached, ok := s.permCache.Get(ctx, userPermCacheKey(ns.Value, userID.UID, tc.action, tc.actionSets))
			require.True(t, ok)
			require.Equal(t, want, cached)
		})
	}

	t.Run("probe error fails the lookup", func(t *testing.T) {
		probeErr := errors.New("database unavailable")
		s := setupService()
		fake := &probeCountingStore{
			fakeStore: &fakeStore{
				userID:          &store.UserIdentifiers{UID: "test-uid", ID: 112},
				basicRole:       &store.BasicRole{Role: "Editor"},
				userPermissions: []accesscontrol.Permission{perm("dashboards:write", "dashboards:*")},
				disableNsCheck:  true,
			},
			hasErr: probeErr,
		}
		s.store = fake
		s.permissionStore = fake
		s.identityStore = &fakeIdentityStore{disableNsCheck: true}
		ns := types.NamespaceInfo{Value: "stacks-12", OrgID: 1, StackID: 12}

		_, err := s.getIdentityPermissions(t.Context(), ns, types.TypeServiceAccount, "test-uid", "dashboards:write", nil)
		require.ErrorIs(t, err, probeErr)
		require.Zero(t, fake.getCalls)
		_, ok := s.permCache.Get(t.Context(), userPermCacheKey(ns.Value, "test-uid", "dashboards:write", nil))
		require.False(t, ok)
	})
}

func TestWildcardScopes(t *testing.T) {
	s := setupService()
	for _, action := range []string{"dashboards:write", "folders:read", "alert.rules:read", "library.panels:write", "teams:read", accesscontrol.ActionSettingsRead} {
		t.Run(action, func(t *testing.T) {
			scopes := wildcardScopes(action)
			require.Contains(t, scopes, "*")
			require.Contains(t, scopes, "folders:*")
			seen := map[string]bool{}
			for _, scope := range scopes {
				require.False(t, seen[scope], "duplicate scope %q", scope)
				seen[scope] = true
				kind, attribute, identifier := accesscontrol.SplitScope(scope)
				got := s.getScopeMap([]accesscontrol.Permission{{Action: action, Scope: scope, Kind: kind, Attribute: attribute, Identifier: identifier}})
				require.Equal(t, map[string]bool{"*": true}, got, "scope %q must collapse to a wildcard", scope)
			}
		})
	}

	for _, action := range []string{"", "nocolon", ":read"} {
		require.Nil(t, wildcardScopes(action), "action %q", action)
	}
}

func TestService_listPermission(t *testing.T) {
	type testCase struct {
		name            string
		permissions     []accesscontrol.Permission
		folders         []store.Folder
		list            listRequest
		expectedItems   []string
		expectedFolders []string
		expectedAll     bool
	}

	testCases := []testCase{
		{
			name: "unscoped snapshot read grants access to all snapshots",
			permissions: []accesscontrol.Permission{
				{Action: "snapshots:read", Scope: ""},
			},
			list: listRequest{
				Action:   "snapshots:read",
				Group:    "dashboard.grafana.app",
				Resource: "snapshots",
				Verb:     utils.VerbList,
				Options:  &ListRequestOptions{},
			},
			expectedAll: true,
		},
		{
			name: "no snapshot read grant returns no snapshots",
			list: listRequest{
				Action:   "snapshots:read",
				Group:    "dashboard.grafana.app",
				Resource: "snapshots",
				Verb:     utils.VerbList,
				Options:  &ListRequestOptions{},
			},
		},
		{
			name: "should return wildcard if user has a wildcard permission",
			permissions: []accesscontrol.Permission{
				{
					Action: "dashboards:read",
					Scope:  "*",
					Kind:   "*",
				},
			},
			list: listRequest{
				Action:   "dashboards:read",
				Group:    "dashboard.grafana.app",
				Resource: "dashboards",
				Options:  &ListRequestOptions{},
			},
			expectedAll: true,
		},
		{
			name: "should return dashboards and folders that user has direct access to",
			permissions: []accesscontrol.Permission{
				{
					Action:     "dashboards:read",
					Scope:      "dashboards:uid:some_dashboard",
					Kind:       "dashboards",
					Attribute:  "uid",
					Identifier: "some_dashboard",
				},
				{
					Action:     "dashboards:read",
					Scope:      "folders:uid:some_folder_1",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "some_folder_1",
				},
				{
					Action:     "dashboards:read",
					Scope:      "folders:uid:some_folder_2",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "some_folder_2",
				},
			},
			folders: []store.Folder{
				{UID: "some_folder_1"},
				{UID: "some_folder_2"},
			},
			list: listRequest{
				Action:   "dashboards:read",
				Group:    "dashboard.grafana.app",
				Resource: "dashboards",
				Options:  &ListRequestOptions{},
			},
			expectedItems:   []string{"some_dashboard"},
			expectedFolders: []string{"some_folder_1", "some_folder_2"},
		},
		{
			name: "should include both root sentinels when user has general folder access",
			permissions: []accesscontrol.Permission{
				{
					Action:     "variables:read",
					Scope:      "folders:uid:general",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "general",
				},
			},
			folders: []store.Folder{},
			list: listRequest{
				Action:   "variables:read",
				Group:    "dashboard.grafana.app",
				Resource: "variables",
				Options:  &ListRequestOptions{},
			},
			expectedFolders: []string{accesscontrol.GeneralFolderUID, ""},
		},
		{
			name: "should not include root sentinels for a non-root folder grant",
			permissions: []accesscontrol.Permission{
				{
					Action:     "variables:read",
					Scope:      "folders:uid:folder-a",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "folder-a",
				},
			},
			folders: []store.Folder{{UID: "folder-a"}},
			list: listRequest{
				Action:   "variables:read",
				Group:    "dashboard.grafana.app",
				Resource: "variables",
				Options:  &ListRequestOptions{},
			},
			expectedFolders: []string{"folder-a"},
		},
		{
			name: "should not inherit general folder grants for dashboard list",
			permissions: []accesscontrol.Permission{
				{
					Action:     "dashboards:read",
					Scope:      "folders:uid:general",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "general",
				},
			},
			folders: []store.Folder{},
			list: listRequest{
				Action:   "dashboards:read",
				Group:    "dashboard.grafana.app",
				Resource: "dashboards",
				Options:  &ListRequestOptions{},
			},
		},
		{
			name: "should return dashboards that user has annotation read access to via subresource",
			permissions: []accesscontrol.Permission{
				{
					Action:     "annotations:read",
					Scope:      "dashboards:uid:dash1",
					Kind:       "dashboards",
					Attribute:  "uid",
					Identifier: "dash1",
				},
				{
					Action:     "annotations:read",
					Scope:      "dashboards:uid:dash2",
					Kind:       "dashboards",
					Attribute:  "uid",
					Identifier: "dash2",
				},
			},
			folders: []store.Folder{},
			list: listRequest{
				Action:      "annotations:read",
				Group:       "dashboard.grafana.app",
				Resource:    "dashboards",
				Subresource: "annotations",
				Options:     &ListRequestOptions{},
			},
			expectedItems: []string{"dash1", "dash2"},
		},
		{
			name: "should return folders when user has annotation access via subresource and folder scope",
			permissions: []accesscontrol.Permission{
				{
					Action:     "annotations:read",
					Scope:      "dashboards:uid:dash1",
					Kind:       "dashboards",
					Attribute:  "uid",
					Identifier: "dash1",
				},
				{
					Action:     "annotations:read",
					Scope:      "folders:uid:some_folder",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "some_folder",
				},
			},
			folders: []store.Folder{
				{UID: "some_folder"},
			},
			list: listRequest{
				Action:      "annotations:read",
				Group:       "dashboard.grafana.app",
				Resource:    "dashboards",
				Subresource: "annotations",
				Options:     &ListRequestOptions{},
			},
			expectedItems:   []string{"dash1"},
			expectedFolders: []string{"some_folder"},
		},
		{
			name: "should return folders that user has inherited access to",
			permissions: []accesscontrol.Permission{
				{
					Action:     "dashboards:read",
					Scope:      "folders:uid:some_folder_parent",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "some_folder_1",
				},
			},
			folders: []store.Folder{
				{UID: "some_folder_parent"},
				{UID: "some_folder_child", ParentUID: new("some_folder_parent")},
				{UID: "some_folder_subchild1", ParentUID: new("some_folder_child")},
				{UID: "some_folder_subchild2", ParentUID: new("some_folder_child")},
				{UID: "some_folder_subsubchild", ParentUID: new("some_folder_subchild2")},
				{UID: "some_folder_1", ParentUID: new("some_other_folder")},
			},
			list: listRequest{
				Action:   "dashboards:read",
				Group:    "dashboard.grafana.app",
				Resource: "dashboards",
				Options:  &ListRequestOptions{},
			},
			expectedFolders: []string{"some_folder_parent", "some_folder_child", "some_folder_subchild1", "some_folder_subchild2", "some_folder_subsubchild"},
		},
		{
			name: "should return folders that user has inherited access to as well as dashboards that user has direct access to",
			permissions: []accesscontrol.Permission{
				{
					Action:     "dashboards:read",
					Scope:      "dashboards:uid:some_dashboard",
					Kind:       "dashboards",
					Attribute:  "uid",
					Identifier: "some_dashboard",
				},
				{
					Action:     "dashboards:read",
					Scope:      "folders:uid:some_folder_parent",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "some_folder_parent",
				},
			},
			folders: []store.Folder{
				{UID: "some_folder_parent"},
				{UID: "some_folder_child", ParentUID: new("some_folder_parent")},
			},
			list: listRequest{
				Action:   "dashboards:read",
				Group:    "dashboard.grafana.app",
				Resource: "dashboards",
				Options:  &ListRequestOptions{},
			},
			expectedItems:   []string{"some_dashboard"},
			expectedFolders: []string{"some_folder_parent", "some_folder_child"},
		},
		{
			name: "should deduplicate folders that user has inherited as well as direct access to",
			permissions: []accesscontrol.Permission{
				{
					Action:     "dashboards:read",
					Scope:      "folders:uid:some_folder_child",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "some_folder_child",
				},
				{
					Action:     "dashboards:read",
					Scope:      "folders:uid:some_folder_parent",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "some_folder_parent",
				},
			},
			folders: []store.Folder{
				{UID: "some_folder_parent"},
				{UID: "some_folder_child", ParentUID: new("some_folder_parent")},
				{UID: "some_folder_subchild", ParentUID: new("some_folder_child")},
				{UID: "some_folder_child2", ParentUID: new("some_folder_parent")},
			},
			list: listRequest{
				Action:   "dashboards:read",
				Group:    "dashboard.grafana.app",
				Resource: "dashboards",
				Options:  &ListRequestOptions{},
			},
			expectedFolders: []string{"some_folder_parent", "some_folder_child", "some_folder_child2", "some_folder_subchild"},
		},
		{
			name:        "return no dashboards and folders if the user doesn't have access to any resources",
			permissions: []accesscontrol.Permission{},

			folders: []store.Folder{
				{UID: "some_folder_1"},
			},
			list: listRequest{
				Action:   "dashboards:read",
				Group:    "dashboard.grafana.app",
				Resource: "dashboards",
				Options:  &ListRequestOptions{},
			},
		},
		{
			name: "should collect folder permissions into items",
			permissions: []accesscontrol.Permission{
				{
					Action:     "folders:read",
					Scope:      "folders:uid:some_folder_parent",
					Kind:       "folders",
					Attribute:  "uid",
					Identifier: "some_folder_parent",
				},
			},
			folders: []store.Folder{
				{UID: "some_folder_parent"},
				{UID: "some_folder_child", ParentUID: new("some_folder_parent")},
			},
			list: listRequest{
				Action:   "folders:read",
				Group:    "folder.grafana.app",
				Resource: "folders",
				Options:  &ListRequestOptions{},
			},
			expectedItems: []string{"some_folder_parent", "some_folder_child"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			s := setupService()
			if tc.folders != nil {
				s.folderCache.Set(t.Context(), folderCacheKey("default"), newFolderTree(tc.folders))
			}

			tc.list.Namespace = types.NamespaceInfo{Value: "default", OrgID: 1}
			got, err := s.listPermission(t.Context(), s.getScopeMap(tc.permissions), &tc.list)
			require.NoError(t, err)
			assert.Equal(t, tc.expectedAll, got.All)
			assert.ElementsMatch(t, tc.expectedItems, got.Items)
			assert.ElementsMatch(t, tc.expectedFolders, got.Folders)
		})
	}
}

func TestService_listPermissionWithFolderAuthz(t *testing.T) {
	const group = "widget.ext.grafana.app"

	folderPerm := func(action, folderUID string) accesscontrol.Permission {
		return accesscontrol.Permission{
			Action:     action,
			Scope:      "folders:uid:" + folderUID,
			Kind:       "folders",
			Attribute:  "uid",
			Identifier: folderUID,
		}
	}

	type testCase struct {
		name string
		// resourceScopeMap is the scope map for the resource action passed to
		// listPermission (scopeMap[""] signals the stack role).
		resourceScopeMap map[string]bool
		// folderPerms are the user's folder grants, queried second.
		folderPerms     []accesscontrol.Permission
		folders         []store.Folder
		verb            string
		expectedAll     bool
		expectedFolders []string
	}

	testCases := []testCase{
		{
			name:             "no stack role returns empty response",
			resourceScopeMap: map[string]bool{},
			folderPerms:      []accesscontrol.Permission{folderPerm("folders:read", "f1")},
			folders:          []store.Folder{{UID: "f1"}},
			verb:             utils.VerbList,
		},
		{
			name:             "resource-type wildcard does not auto-allow without folder grant",
			resourceScopeMap: map[string]bool{"*": true},
			folderPerms:      []accesscontrol.Permission{},
			folders:          []store.Folder{{UID: "f1"}},
			verb:             utils.VerbList,
		},
		{
			name:             "stack role and folders:read on parent returns folder and descendants",
			resourceScopeMap: map[string]bool{"": true},
			folderPerms:      []accesscontrol.Permission{folderPerm("folders:read", "parent")},
			folders:          []store.Folder{{UID: "parent"}, {UID: "child", ParentUID: new("parent")}},
			verb:             utils.VerbList,
			expectedFolders:  []string{"parent", "child"},
		},
		{
			name:             "stack role and folder grant via action-set name is matched",
			resourceScopeMap: map[string]bool{"": true},
			folderPerms:      []accesscontrol.Permission{folderPerm("folders:edit", "f1")},
			folders:          []store.Folder{{UID: "f1"}},
			verb:             utils.VerbList,
			expectedFolders:  []string{"f1"},
		},
		{
			name:             "stack role and folder wildcard returns all",
			resourceScopeMap: map[string]bool{"": true},
			folderPerms:      []accesscontrol.Permission{{Action: "folders:read", Scope: "*", Kind: "*"}},
			folders:          []store.Folder{{UID: "f1"}},
			verb:             utils.VerbList,
			expectedAll:      true,
		},
		{
			name:             "watch verb behaves like list",
			resourceScopeMap: map[string]bool{"": true},
			folderPerms:      []accesscontrol.Permission{folderPerm("folders:read", "f1")},
			folders:          []store.Folder{{UID: "f1"}},
			verb:             utils.VerbWatch,
			expectedFolders:  []string{"f1"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			s := setupService()
			userID := &store.UserIdentifiers{UID: "test-uid", ID: 1}
			fStore := &fakeStore{userID: userID, userPermissions: tc.folderPerms, folders: tc.folders, disableNsCheck: true}
			s.store = fStore
			s.permissionStore = fStore
			s.folderStore = fStore
			s.identityStore = &fakeIdentityStore{disableNsCheck: true}

			if tc.folders != nil {
				s.folderCache.Set(t.Context(), folderCacheKey("default"), newFolderTree(tc.folders))
			}

			list := listRequest{
				Namespace:    types.NamespaceInfo{Value: "default", OrgID: 1},
				IdentityType: types.TypeUser,
				UserUID:      "test-uid",
				Group:        group,
				Resource:     "widgets",
				Verb:         tc.verb,
				Action:       group + "/widgets:get",
				Options:      &ListRequestOptions{},
			}

			got, err := s.listPermission(t.Context(), tc.resourceScopeMap, &list)
			require.NoError(t, err)
			assert.Equal(t, tc.expectedAll, got.All)
			assert.ElementsMatch(t, tc.expectedFolders, got.Folders)
			// The folder-authz path expresses access only through Folders (or
			// All), never Items: Items matches by object name, which is
			// meaningless for folder-scoped CRDs. A regression that swapped
			// buildItemList for buildFolderList would leak folder UIDs here and
			// silently deny every object, so we assert it stays empty.
			assert.Empty(t, got.Items)
		})
	}
}

func TestService_Check(t *testing.T) {
	callingService := authn.NewAccessTokenAuthInfo(authn.Claims[authn.AccessTokenClaims]{
		Claims: jwt.Claims{
			Subject:  types.NewTypeID(types.TypeAccessPolicy, "some-service"),
			Audience: []string{"authzservice"},
		},
		Rest: authn.AccessTokenClaims{Namespace: "org-12"},
	})

	type testCase struct {
		name        string
		req         *authzv1.CheckRequest
		permissions []accesscontrol.Permission
		expected    bool
		expectErr   bool
	}

	t.Run("Require auth info", func(t *testing.T) {
		s := setupService()
		ctx := t.Context()
		_, err := s.Check(ctx, &authzv1.CheckRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Group:     "dashboard.grafana.app",
			Resource:  "dashboards",
			Verb:      "get",
			Name:      "dash1",
		})
		require.Error(t, err)
		require.Contains(t, err.Error(), "could not get auth info")
	})

	testCases := []testCase{
		{
			name: "should error if no namespace is provided",
			req: &authzv1.CheckRequest{
				Namespace: "",
				Subject:   "user:test-uid",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
				Name:      "dash1",
			},
			expectErr: true,
		},
		{
			name: "should error if caller namespace does not match request namespace",
			req: &authzv1.CheckRequest{
				Namespace: "org-13",
				Subject:   "user:test-uid",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
				Name:      "dash1",
			},
			expectErr: true,
		},
		{
			name: "should error if no subject is provided",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
				Name:      "dash1",
			},
			expectErr: true,
		},
		{
			name: "should error if an unsupported subject type is provided",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "api-key:12",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
				Name:      "dash1",
			},
			expectErr: true,
		},
		{
			name: "should error if an invalid subject is provided",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "invalid:12",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
				Name:      "dash1",
			},
			expectErr: true,
		},
		{
			name: "should error if an unknown verb is provided",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "unknown",
				Name:      "u1",
			},
			expectErr: true,
		},
	}
	t.Run("Request validation", func(t *testing.T) {
		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				s := setupService()
				ctx := types.WithAuthInfo(t.Context(), callingService)
				userID := &store.UserIdentifiers{UID: "test-uid", ID: 1}
				store := &fakeStore{
					userID:          userID,
					userPermissions: tc.permissions,
				}
				s.store = store
				s.permissionStore = store
				s.identityStore = &fakeIdentityStore{}

				_, err := s.Check(ctx, tc.req)
				require.Error(t, err)
			})
		}
	})

	testCases = []testCase{
		{
			name: "should allow user with permission",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
				Name:      "dash1",
			},
			permissions: []accesscontrol.Permission{{Action: "dashboards:read", Scope: "dashboards:uid:dash1"}},
			expected:    true,
		},
		{
			name: "should deny user without permission",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
				Name:      "dash1",
			},
			permissions: []accesscontrol.Permission{{Action: "dashboards:read", Scope: "dashboards:uid:dash2"}},
			expected:    false,
		},
		{
			name: "should translate from id to uid based permissions",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "iam.grafana.app",
				Resource:  "teams",
				Verb:      "get",
				Name:      "t1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "teams:read", Scope: "teams:id:1"},
			},
			expected: true,
		},
		{
			name: "should take into account action sets",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
				Name:      "dash1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "dashboards:admin", Scope: "dashboards:uid:dash1"},
			},
			expected: true,
		},
		{
			name: "should take into account folder action sets for dashboard access",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
				Name:      "dash1",
				Folder:    "some_folder",
			},
			permissions: []accesscontrol.Permission{
				{Action: "folders:edit", Scope: "folders:uid:some_folder"},
			},
			expected: true,
		},
		{
			name: "should take into account folder action sets for variable access",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "dashboard.grafana.app",
				Resource:  "variables",
				Verb:      "create",
				Name:      "region",
				Folder:    "some_folder",
			},
			permissions: []accesscontrol.Permission{
				{Action: "folders:edit", Scope: "folders:uid:some_folder"},
			},
			expected: true,
		},
		{
			name: "folder view action set should not grant variable create",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "dashboard.grafana.app",
				Resource:  "variables",
				Verb:      "create",
				Name:      "region",
				Folder:    "some_folder",
			},
			permissions: []accesscontrol.Permission{
				{Action: "folders:view", Scope: "folders:uid:some_folder"},
			},
			expected: false,
		},
		{
			name: "lower level action set or action set on a different resource should not grant higher level access",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "folder.grafana.app",
				Resource:  "folders",
				Verb:      "delete",
				Name:      "folder1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "folders:view", Scope: "folders:uid:folder1"},
				{Action: "folders:edit", Scope: "folders:uid:other_folder"},
			},
			expected: false,
		},
		{
			// We've had cases where permissions were saved to the database
			// without splitting the scope into 'kind', 'attribute', and 'identifier'.
			// Our wildcard check depends on this separation to work correctly.
			// This test makes sure we can still handle those unsplit permissions.
			name: "should split wildcard scope if needed",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "iam.grafana.app",
				Resource:  "teams",
				Verb:      "get",
				Name:      "t1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "teams:read", Scope: "teams:*"},
			},
			expected: true,
		},
		{
			name: "should allow user with annotation create permission on dashboard (subresource)",
			req: &authzv1.CheckRequest{
				Namespace:   "org-12",
				Subject:     "user:test-uid",
				Group:       "dashboard.grafana.app",
				Resource:    "dashboards",
				Subresource: "annotations",
				Verb:        "create",
				Name:        "dash1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "annotations:create", Scope: "dashboards:uid:dash1"},
			},
			expected: true,
		},
		{
			name: "should deny user without annotation permission on dashboard (subresource)",
			req: &authzv1.CheckRequest{
				Namespace:   "org-12",
				Subject:     "user:test-uid",
				Group:       "dashboard.grafana.app",
				Resource:    "dashboards",
				Subresource: "annotations",
				Verb:        "create",
				Name:        "dash1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "annotations:create", Scope: "dashboards:uid:dash2"},
			},
			expected: false,
		},
		{
			name: "rolebindings wildcard check should deny when user holds the delegate scope on a different action",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "iam.grafana.app",
				Resource:  "rolebindings",
				Verb:      utils.VerbCreate,
				Name:      "*",
			},
			permissions: []accesscontrol.Permission{
				{Action: "roles:write", Scope: "permissions:type:delegate"},
			},
			expected: false,
		},
		{
			name: "rolebindings wildcard check should allow when user holds the delegate scope on that same action",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "iam.grafana.app",
				Resource:  "rolebindings",
				Verb:      utils.VerbCreate,
				Name:      "*",
			},
			permissions: []accesscontrol.Permission{
				{Action: "users.roles:add", Scope: "permissions:type:delegate"},
			},
			expected: true,
		},
		{
			name: "delegate-scoped grant must not authorize the action itself",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
				Name:      "dash1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "dashboards:read", Scope: "permissions:type:delegate"},
			},
			expected: false,
		},
		{
			name: "should allow datasources get with datasources:read scoped to uid",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "loki.datasource.grafana.app",
				Resource:  "datasources",
				Verb:      "get",
				Name:      "ds1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "datasources:read", Scope: "datasources:uid:ds1"},
			},
			expected: true,
		},
		{
			name: "should deny datasources get without matching scope",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "loki.datasource.grafana.app",
				Resource:  "datasources",
				Verb:      "get",
				Name:      "ds1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "datasources:read", Scope: "datasources:uid:ds2"},
			},
			expected: false,
		},
		{
			name: "delegate-scoped grant still authorizes role management",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "iam.grafana.app",
				Resource:  "roles",
				Verb:      "update",
				Name:      "some-role",
			},
			permissions: []accesscontrol.Permission{
				{Action: "roles:write", Scope: "permissions:type:delegate"},
			},
			expected: true,
		},
		{
			name: "should allow datasources get via datasources:query action set",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "loki.datasource.grafana.app",
				Resource:  "datasources",
				Verb:      "get",
				Name:      "ds1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "datasources:query", Scope: "datasources:uid:ds1"},
			},
			expected: true,
		},
		{
			name: "should allow datasources create with unscoped datasources:create (create skips scope)",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "loki.datasource.grafana.app",
				Resource:  "datasources",
				Verb:      "create",
			},
			permissions: []accesscontrol.Permission{
				{Action: "datasources:create", Scope: ""},
			},
			expected: true,
		},
		{
			name: "should allow playlists create with wildcard-scoped playlists:write (skipped scope accepts wildcard)",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "playlist.grafana.app",
				Resource:  "playlists",
				Verb:      "create",
			},
			permissions: []accesscontrol.Permission{
				{Action: "playlists:write", Scope: "playlists:*", Kind: "playlists", Attribute: "*"},
			},
			expected: true,
		},
		{
			name: "should allow banners update with unscoped banners:write",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "banners.grafana.app",
				Resource:  "announcement-banners",
				Verb:      "update",
				Name:      "banner1",
			},
			permissions: []accesscontrol.Permission{{Action: "banners:write", Scope: ""}},
			expected:    true,
		},
		{
			name: "should allow banners get with unscoped banners:write (update reads the current object as the caller)",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "banners.grafana.app",
				Resource:  "announcement-banners",
				Verb:      "get",
				Name:      "banner1",
			},
			permissions: []accesscontrol.Permission{{Action: "banners:write", Scope: ""}},
			expected:    true,
		},
		{
			name: "should deny banners get without banners:write",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "banners.grafana.app",
				Resource:  "announcement-banners",
				Verb:      "get",
				Name:      "banner1",
			},
			permissions: []accesscontrol.Permission{{Action: "dashboards:read", Scope: "dashboards:*"}},
			expected:    false,
		},
		{
			name: "should deny banners update without banners:write",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "banners.grafana.app",
				Resource:  "announcement-banners",
				Verb:      "update",
				Name:      "banner1",
			},
			permissions: []accesscontrol.Permission{{Action: "dashboards:read", Scope: "dashboards:*"}},
			expected:    false,
		},
		{
			name: "should allow named playlists update with unscoped playlists:write",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "playlist.grafana.app",
				Resource:  "playlists",
				Verb:      "update",
				Name:      "pl1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "playlists:write", Scope: ""},
			},
			expected: true,
		},
		{
			name: "should deny named playlists update without playlists:write",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "playlist.grafana.app",
				Resource:  "playlists",
				Verb:      "update",
				Name:      "pl1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "playlists:read", Scope: ""},
			},
			expected: false,
		},
		{
			name: "should allow named dashboardtemplates get with unscoped dashboardtemplates:read",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "dashboardtemplates.grafana.app",
				Resource:  "dashboardtemplates",
				Verb:      "get",
				Name:      "tpl1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "dashboardtemplates:read", Scope: ""},
			},
			expected: true,
		},
		{
			name: "should allow named dashboardtemplates delete with unscoped dashboardtemplates:write",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "dashboardtemplates.grafana.app",
				Resource:  "dashboardtemplates",
				Verb:      "delete",
				Name:      "tpl1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "dashboardtemplates:write", Scope: ""},
			},
			expected: true,
		},
		{
			name: "should deny dashboardtemplates create with only dashboardtemplates:read",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "dashboardtemplates.grafana.app",
				Resource:  "dashboardtemplates",
				Verb:      "create",
			},
			permissions: []accesscontrol.Permission{
				{Action: "dashboardtemplates:read", Scope: ""},
			},
			expected: false,
		},
		{
			name: "should allow named templategroups get with unscoped alert.notifications.templates:read",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "notifications.alerting.grafana.app",
				Resource:  "templategroups",
				Verb:      "get",
				Name:      "tpl1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "alert.notifications.templates:read", Scope: ""},
			},
			expected: true,
		},
		{
			name: "should deny templategroups delete with only alert.notifications.templates:write",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "notifications.alerting.grafana.app",
				Resource:  "templategroups",
				Verb:      "delete",
				Name:      "tpl1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "alert.notifications.templates:write", Scope: ""},
			},
			expected: false,
		},
		{
			name: "should allow queries create with unscoped queries:write",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "queries.grafana.app",
				Resource:  "queries",
				Verb:      "create",
			},
			permissions: []accesscontrol.Permission{
				{Action: "queries:write", Scope: ""},
			},
			expected: true,
		},
		{
			name: "should allow inhibitionrules get with inhibition-rules:read scoped to its uid",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "notifications.alerting.grafana.app",
				Resource:  "inhibitionrules",
				Verb:      "get",
				Name:      "rule1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "alert.notifications.inhibition-rules:read", Scope: "inhibition-rules:uid:rule1"},
			},
			expected: true,
		},
		{
			name: "should deny inhibitionrules get with inhibition-rules:read scoped to another uid",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "notifications.alerting.grafana.app",
				Resource:  "inhibitionrules",
				Verb:      "get",
				Name:      "rule1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "alert.notifications.inhibition-rules:read", Scope: "inhibition-rules:uid:rule2"},
			},
			expected: false,
		},
		{
			name: "should allow datasources update via datasources:edit action set scoped to uid",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "loki.datasource.grafana.app",
				Resource:  "datasources",
				Verb:      "update",
				Name:      "ds1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "datasources:edit", Scope: "datasources:uid:ds1"},
			},
			expected: true,
		},
		{
			name: "should deny datasources update without matching scope",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "loki.datasource.grafana.app",
				Resource:  "datasources",
				Verb:      "update",
				Name:      "ds1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "datasources:edit", Scope: "datasources:uid:other"},
			},
			expected: false,
		},
		{
			name: "should allow datasources delete with datasources:delete scoped to uid",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "loki.datasource.grafana.app",
				Resource:  "datasources",
				Verb:      "delete",
				Name:      "ds1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "datasources:delete", Scope: "datasources:uid:ds1"},
			},
			expected: true,
		},
		{
			name: "should deny datasources delete when only holding read permission",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "loki.datasource.grafana.app",
				Resource:  "datasources",
				Verb:      "delete",
				Name:      "ds1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "datasources:read", Scope: "datasources:uid:ds1"},
			},
			expected: false,
		},
		{
			// Coarse by design: a list request carries no name, so holding the
			// action on any single datasource authorizes the call. Narrowing the
			// results to the readable subset is the datasource service's job, not
			// this check's.
			name: "should allow datasources list when user can read at least one datasource",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "loki.datasource.grafana.app",
				Resource:  "datasources",
				Verb:      "list",
			},
			permissions: []accesscontrol.Permission{
				{Action: "datasources:read", Scope: "datasources:uid:ds1"},
			},
			expected: true,
		},
		{
			name: "should deny datasources list when user holds no read permission",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "loki.datasource.grafana.app",
				Resource:  "datasources",
				Verb:      "list",
			},
			permissions: []accesscontrol.Permission{
				{Action: "datasources:write", Scope: "datasources:uid:ds1"},
			},
			expected: false,
		},
		{
			name: "should allow datasources query subresource with datasources:query scoped to uid",
			req: &authzv1.CheckRequest{
				Namespace:   "org-12",
				Subject:     "user:test-uid",
				Group:       "loki.datasource.grafana.app",
				Resource:    "datasources",
				Subresource: "query",
				Verb:        "create",
				Name:        "ds1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "datasources:query", Scope: "datasources:uid:ds1"},
			},
			expected: true,
		},
		{
			name: "should deny datasources query subresource without matching scope",
			req: &authzv1.CheckRequest{
				Namespace:   "org-12",
				Subject:     "user:test-uid",
				Group:       "loki.datasource.grafana.app",
				Resource:    "datasources",
				Subresource: "query",
				Verb:        "create",
				Name:        "ds1",
			},
			permissions: []accesscontrol.Permission{
				{Action: "datasources:query", Scope: "datasources:uid:ds2"},
			},
			expected: false,
		},
	}
	t.Run("User permission check", func(t *testing.T) {
		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				s := setupService()
				ctx := types.WithAuthInfo(t.Context(), callingService)
				userID := &store.UserIdentifiers{UID: "test-uid", ID: 1}
				store := &fakeStore{
					userID:          userID,
					userPermissions: tc.permissions,
				}
				s.store = store
				s.permissionStore = store
				s.identityStore = &fakeIdentityStore{
					teams: []team.Team{{ID: 1, UID: "t1", OrgID: 1}},
				}

				resp, err := s.Check(ctx, tc.req)
				require.NoError(t, err)
				require.Equal(t, tc.expected, resp.Allowed)

				// Check cache
				id, ok := s.idCache.Get(ctx, userIdentifierCacheKey("org-12", "test-uid"))
				require.True(t, ok)
				require.Equal(t, id.UID, "test-uid")

				// Derive the same action and action sets the service used.
				expAction, expActionSets, err := s.validateAction(ctx, tc.req.Group, tc.req.Resource, tc.req.Subresource, tc.req.Verb)
				require.NoError(t, err)

				perms, ok := s.permCache.Get(ctx, userPermCacheKey("org-12", "test-uid", expAction, expActionSets))
				require.True(t, ok)

				// The fake store returns permissions matching action or action sets,
				// so the cached perm count equals the number of permissions the store returns.
				// Rather than recomputing action sets, just verify the cache was populated.
				if tc.expected {
					require.NotEmpty(t, perms)
				}
			})
		}
	})

	testCases = []testCase{
		{
			name: "should allow anonymous with permission",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "anonymous:0",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
				Name:      "dash1",
			},
			permissions: []accesscontrol.Permission{{Action: "dashboards:read", Scope: "dashboards:uid:dash1"}},
			expected:    true,
		},
		{
			name: "should deny anonymous without permission",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "anonymous:0",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
				Name:      "dash1",
			},
			permissions: []accesscontrol.Permission{{Action: "dashboards:read", Scope: "dashboards:uid:dash2"}},
			expected:    false,
		},
	}
	t.Run("Anonymous permission check", func(t *testing.T) {
		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				s := setupService()
				ctx := types.WithAuthInfo(t.Context(), callingService)
				store := &fakeStore{userPermissions: tc.permissions}
				s.store = store
				s.permissionStore = store
				s.identityStore = &fakeIdentityStore{}

				resp, err := s.Check(ctx, tc.req)
				require.NoError(t, err)
				assert.Equal(t, tc.expected, resp.Allowed)

				// Check cache
				perms, ok := s.permCache.Get(ctx, anonymousPermCacheKey("org-12", "dashboards:read", actionSetsForVerb(t, "dashboard.grafana.app", "dashboards", "", "get")))
				require.True(t, ok)
				require.Len(t, perms, 1)
			})
		}
	})

	testCases = []testCase{
		{
			name: "should allow rendering with permission",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "render:0",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
				Name:      "dash1",
			},
			expected: true,
		},
		{
			name: "should allow rendering to list plugin metas",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "render:0",
				Group:     "plugins.grafana.app",
				Resource:  "metas",
				Verb:      "list",
			},
			expected: true,
		},
		{
			name: "should allow rendering to list variables",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "render:0",
				Group:     "dashboard.grafana.app",
				Resource:  "variables",
				Verb:      "list",
			},
			expected: true,
		},
		{
			name: "should allow rendering to get a variable",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "render:0",
				Group:     "dashboard.grafana.app",
				Resource:  "variables",
				Verb:      "get",
				Name:      "region",
			},
			expected: true,
		},
		{
			// Unregistered groups fall back to the K8s-native mapping. The renderer has no
			// permissions for K8s-native actions, so the check is denied without an error.
			name: "should deny rendering access to unregistered app resources",
			req: &authzv1.CheckRequest{
				Namespace: "org-12",
				Subject:   "render:0",
				Group:     "another.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
				Name:      "dash1",
			},
			expected: false,
		},
	}
	t.Run("Rendering permission check", func(t *testing.T) {
		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				s := setupService()
				ctx := types.WithAuthInfo(t.Context(), callingService)

				resp, err := s.Check(ctx, tc.req)
				if tc.expectErr {
					require.Error(t, err)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, tc.expected, resp.Allowed)
			})
		}
	})
}

func TestService_K8sNativeFallback(t *testing.T) {
	callingService := authn.NewAccessTokenAuthInfo(authn.Claims[authn.AccessTokenClaims]{
		Claims: jwt.Claims{
			Subject:  types.NewTypeID(types.TypeAccessPolicy, "some-service"),
			Audience: []string{"authzservice"},
		},
		Rest: authn.AccessTokenClaims{Namespace: "org-12"},
	})

	setup := func(permissions []accesscontrol.Permission) *Service {
		s := setupService()
		userID := &store.UserIdentifiers{UID: "test-uid", ID: 1}
		fStore := &fakeStore{userID: userID, userPermissions: permissions}
		s.store = fStore
		s.permissionStore = fStore
		s.identityStore = &fakeIdentityStore{}
		return s
	}

	ctx := types.WithAuthInfo(t.Context(), callingService)

	t.Run("Check: unregistered group denied when no permissions", func(t *testing.T) {
		s := setup([]accesscontrol.Permission{})
		resp, err := s.Check(ctx, &authzv1.CheckRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Group:     "unregistered.grafana.app",
			Resource:  "widgets",
			Verb:      "get",
			Name:      "w1",
		})
		require.NoError(t, err)
		assert.False(t, resp.Allowed)
	})

	t.Run("Check: unregistered group allowed with stack-role grant and no folder (folder verification is on storage layer)", func(t *testing.T) {
		s := setup([]accesscontrol.Permission{
			{Action: "unregistered.grafana.app/widgets:get", Scope: ""},
			{Action: "folders:read", Scope: "folders:*"},
		})
		resp, err := s.Check(ctx, &authzv1.CheckRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Group:     "unregistered.grafana.app",
			Resource:  "widgets",
			Verb:      "get",
			Name:      "w1",
		})
		require.NoError(t, err)
		assert.True(t, resp.Allowed)
	})

	t.Run("Check: unregistered group denied with resource-scoped grant but no stack role", func(t *testing.T) {
		// A scoped grant on the resource is no longer a stack role, so without
		// an empty-scope grant the folder-authz path denies access.
		s := setup([]accesscontrol.Permission{
			{Action: "unregistered.grafana.app/widgets:get", Scope: "unregistered.grafana.app/widgets:uid:w1"},
		})
		resp, err := s.Check(ctx, &authzv1.CheckRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Group:     "unregistered.grafana.app",
			Resource:  "widgets",
			Verb:      "get",
			Name:      "w1",
		})
		require.NoError(t, err)
		assert.False(t, resp.Allowed)
	})

	t.Run("Check: unknown verb still errors", func(t *testing.T) {
		s := setup([]accesscontrol.Permission{})
		_, err := s.Check(ctx, &authzv1.CheckRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Group:     "unregistered.grafana.app",
			Resource:  "widgets",
			Verb:      "unknownverb",
			Name:      "w1",
		})
		require.Error(t, err)
	})

	t.Run("List: unregistered group returns empty without error", func(t *testing.T) {
		s := setup([]accesscontrol.Permission{})
		resp, err := s.List(ctx, &authzv1.ListRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Group:     "unregistered.grafana.app",
			Resource:  "widgets",
			Verb:      "get",
		})
		require.NoError(t, err)
		assert.Empty(t, resp.Items)
		assert.Empty(t, resp.Folders)
		assert.False(t, resp.All)
	})

	t.Run("List: unregistered group with resource-scoped grant but no stack role returns empty", func(t *testing.T) {
		// A scoped grant on the resource is no longer a stack role, so without
		// an empty-scope grant the folder-authz list path returns nothing.
		s := setup([]accesscontrol.Permission{
			{Action: "unregistered.grafana.app/widgets:get", Scope: "unregistered.grafana.app/widgets:uid:w1"},
			{Action: "unregistered.grafana.app/widgets:get", Scope: "unregistered.grafana.app/widgets:uid:w2"},
		})
		resp, err := s.List(ctx, &authzv1.ListRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Group:     "unregistered.grafana.app",
			Resource:  "widgets",
			Verb:      "list",
		})
		require.NoError(t, err)
		assert.Empty(t, resp.Items)
		assert.Empty(t, resp.Folders)
		assert.False(t, resp.All)
	})

	t.Run("List: unregistered group with stack role and folder grant returns folders", func(t *testing.T) {
		s := setup([]accesscontrol.Permission{
			{Action: "unregistered.grafana.app/widgets:get", Scope: ""},
			{Action: "folders:read", Scope: "folders:uid:f1", Kind: "folders", Attribute: "uid", Identifier: "f1"},
		})
		s.folderStore = s.store.(*fakeStore)
		s.store.(*fakeStore).folders = []store.Folder{{UID: "f1"}}
		resp, err := s.List(ctx, &authzv1.ListRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Group:     "unregistered.grafana.app",
			Resource:  "widgets",
			Verb:      "list",
		})
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{"f1"}, resp.Folders)
		assert.Empty(t, resp.Items)
		assert.False(t, resp.All)
	})

	t.Run("List: dashboards/annotations subresource resolves correct mapper entry", func(t *testing.T) {
		s := setup([]accesscontrol.Permission{
			{Action: "annotations:read", Scope: "dashboards:uid:dash1", Kind: "dashboards", Attribute: "uid", Identifier: "dash1"},
			{Action: "annotations:read", Scope: "dashboards:uid:dash2", Kind: "dashboards", Attribute: "uid", Identifier: "dash2"},
		})
		resp, err := s.List(ctx, &authzv1.ListRequest{
			Namespace:   "org-12",
			Subject:     "user:test-uid",
			Group:       "dashboard.grafana.app",
			Resource:    "dashboards",
			Subresource: "annotations",
			Verb:        "get",
		})
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{"dash1", "dash2"}, resp.Items)
	})
}

func TestService_checkPermissionWithFolderAuthz(t *testing.T) {
	callingService := authn.NewAccessTokenAuthInfo(authn.Claims[authn.AccessTokenClaims]{
		Claims: jwt.Claims{
			Subject:  types.NewTypeID(types.TypeAccessPolicy, "some-service"),
			Audience: []string{"authzservice"},
		},
		Rest: authn.AccessTokenClaims{Namespace: "org-12"},
	})
	ctx := types.WithAuthInfo(t.Context(), callingService)

	const group = "widget.ext.grafana.app"

	// stackRole returns an empty-scope grant for the given resource action,
	// which the folder-authz path treats as the stack role.
	stackRole := func(action string) accesscontrol.Permission {
		return accesscontrol.Permission{Action: action, Scope: ""}
	}
	folderPerm := func(action, folderUID string) accesscontrol.Permission {
		return accesscontrol.Permission{
			Action:     action,
			Scope:      "folders:uid:" + folderUID,
			Kind:       "folders",
			Attribute:  "uid",
			Identifier: folderUID,
		}
	}

	type testCase struct {
		name        string
		permissions []accesscontrol.Permission
		folders     []store.Folder
		req         *authzv1.CheckRequest
		expected    bool
	}

	testCases := make([]testCase, 0, 43)
	testCases = append(testCases, []testCase{
		{
			name: "resource with stack role and folder read permission",
			permissions: []accesscontrol.Permission{
				stackRole("widget.ext.grafana.app/widgets:get"),
				folderPerm("folders:read", "f1"),
			},
			folders:  []store.Folder{{UID: "f1"}},
			req:      &authzv1.CheckRequest{Group: group, Resource: "widgets", Verb: utils.VerbGet, Name: "w1", Folder: "f1"},
			expected: true,
		},
		{
			name: "subresource with stack role and folder read permission",
			permissions: []accesscontrol.Permission{
				stackRole("widget.ext.grafana.app/widgets/status:get"),
				folderPerm("folders:read", "f1"),
			},
			folders:  []store.Folder{{UID: "f1"}},
			req:      &authzv1.CheckRequest{Group: group, Resource: "widgets", Subresource: "status", Verb: utils.VerbGet, Name: "w1", Folder: "f1"},
			expected: true,
		},
		{
			name:        "capabilities probe (no Parent folder) allowed with stack role",
			permissions: []accesscontrol.Permission{stackRole("widget.ext.grafana.app/widgets:get")},
			req:         &authzv1.CheckRequest{Group: group, Resource: "widgets", Verb: utils.VerbGet},
			expected:    true,
		},
		{
			name:        "capabilities probe (no Parent folder) denied without stack role",
			permissions: []accesscontrol.Permission{},
			req:         &authzv1.CheckRequest{Group: group, Resource: "widgets", Verb: utils.VerbGet},
			expected:    false,
		},
		{
			name: "write verb allowed with stack role and folder write permission",
			permissions: []accesscontrol.Permission{
				stackRole("widget.ext.grafana.app/widgets:update"),
				folderPerm("folders:write", "f1"),
			},
			folders:  []store.Folder{{UID: "f1"}},
			req:      &authzv1.CheckRequest{Group: group, Resource: "widgets", Verb: utils.VerbUpdate, Name: "w1", Folder: "f1"},
			expected: true,
		},
		{
			name:        "stack role but no folder permission denied",
			permissions: []accesscontrol.Permission{stackRole("widget.ext.grafana.app/widgets:get")},
			folders:     []store.Folder{{UID: "f1"}},
			req:         &authzv1.CheckRequest{Group: group, Resource: "widgets", Verb: utils.VerbGet, Name: "w1", Folder: "f1"},
			expected:    false,
		},
		{
			name: "folder inheritance: permission on ancestor allows child",
			permissions: []accesscontrol.Permission{
				stackRole("widget.ext.grafana.app/widgets:get"),
				folderPerm("folders:read", "parent"),
			},
			folders:  []store.Folder{{UID: "parent"}, {UID: "child", ParentUID: new("parent")}},
			req:      &authzv1.CheckRequest{Group: group, Resource: "widgets", Verb: utils.VerbGet, Name: "w1", Folder: "child"},
			expected: true,
		},
		{
			name: "folder inheritance miss: permission on unrelated folder denied",
			permissions: []accesscontrol.Permission{
				stackRole("widget.ext.grafana.app/widgets:get"),
				folderPerm("folders:read", "other"),
			},
			folders:  []store.Folder{{UID: "parent"}, {UID: "child", ParentUID: new("parent")}, {UID: "other"}},
			req:      &authzv1.CheckRequest{Group: group, Resource: "widgets", Verb: utils.VerbGet, Name: "w1", Folder: "child"},
			expected: false,
		},
		{
			name: "wildcard folder grant allows without walking the tree",
			permissions: []accesscontrol.Permission{
				stackRole("widget.ext.grafana.app/widgets:get"),
				{Action: "folders:read", Scope: "*", Kind: "*"},
			},
			folders:  []store.Folder{{}},
			req:      &authzv1.CheckRequest{Group: group, Resource: "widgets", Verb: utils.VerbGet, Name: "w1", Folder: "f1"},
			expected: true,
		},
		{
			name: "permission verb allowed with folder admin",
			permissions: []accesscontrol.Permission{
				stackRole("widget.ext.grafana.app/widgets:get_permissions"),
				folderPerm("folders.permissions:write", "f1"),
			},
			folders:  []store.Folder{{UID: "f1"}},
			req:      &authzv1.CheckRequest{Group: group, Resource: "widgets", Verb: utils.VerbGetPermissions, Name: "w1", Folder: "f1"},
			expected: true,
		},
		{
			name: "permission verb denied with only folder write",
			permissions: []accesscontrol.Permission{
				stackRole("widget.ext.grafana.app/widgets:set_permissions"),
				folderPerm("folders:write", "f1"),
			},
			folders:  []store.Folder{{UID: "f1"}},
			req:      &authzv1.CheckRequest{Group: group, Resource: "widgets", Verb: utils.VerbSetPermissions, Name: "w1", Folder: "f1"},
			expected: false,
		},
	}...)

	for _, parent := range []string{"", accesscontrol.GeneralFolderUID} {
		for _, name := range []string{"", "w1"} {
			for _, verb := range []string{utils.VerbCreate, utils.VerbGet, utils.VerbUpdate, utils.VerbDelete} {
				for _, hasStackRole := range []bool{false, true} {
					var permissions []accesscontrol.Permission
					if hasStackRole {
						permissions = []accesscontrol.Permission{stackRole(group + "/widgets:" + verb)}
					} else {
						permissions = []accesscontrol.Permission{folderPerm("folders:read", accesscontrol.GeneralFolderUID), folderPerm("folders:write", accesscontrol.GeneralFolderUID)}
					}
					testCases = append(testCases, testCase{
						name:        fmt.Sprintf("root parent=%q name=%q verb=%s stackRole=%t", parent, name, verb, hasStackRole),
						permissions: permissions,
						req:         &authzv1.CheckRequest{Group: group, Resource: "widgets", Verb: verb, Name: name, Folder: parent},
						expected:    hasStackRole,
					})
				}
			}
		}
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			s := setupService()
			userID := &store.UserIdentifiers{UID: "test-uid", ID: 1}
			fStore := &fakeStore{userID: userID, userPermissions: tc.permissions, folders: tc.folders}
			s.store = fStore
			s.permissionStore = fStore
			s.folderStore = fStore
			s.identityStore = &fakeIdentityStore{}

			tc.req.Namespace = "org-12"
			tc.req.Subject = "user:test-uid"

			resp, err := s.Check(ctx, tc.req)
			require.NoError(t, err)
			assert.Equal(t, tc.expected, resp.Allowed)
		})
	}
}

func TestService_CacheCheck(t *testing.T) {
	callingService := authn.NewAccessTokenAuthInfo(authn.Claims[authn.AccessTokenClaims]{
		Claims: jwt.Claims{
			Subject:  types.NewTypeID(types.TypeAccessPolicy, "some-service"),
			Audience: []string{"authzservice"},
		},
		Rest: authn.AccessTokenClaims{Namespace: "org-12"},
	})

	ctx := types.WithAuthInfo(t.Context(), callingService)
	userID := &store.UserIdentifiers{UID: "test-uid", ID: 1}

	t.Run("Allow based on cached permissions", func(t *testing.T) {
		s := setupService()

		s.idCache.Set(ctx, userIdentifierCacheKey("org-12", "test-uid"), *userID)
		dashGetActionSets := actionSetsForVerb(t, "dashboard.grafana.app", "dashboards", "", "get")
		s.permCache.Set(ctx, userPermCacheKey("org-12", "test-uid", "dashboards:read", dashGetActionSets), map[string]bool{"dashboards:uid:dash1": true})

		resp, err := s.Check(ctx, &authzv1.CheckRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Group:     "dashboard.grafana.app",
			Resource:  "dashboards",
			Verb:      "get",
			Name:      "dash1",
		})
		require.NoError(t, err)
		assert.True(t, resp.Allowed)
	})
	t.Run("Fallback to the database on cache miss", func(t *testing.T) {
		s := setupService()

		// Populate database permission but not the cache
		store := &fakeStore{
			userID:          userID,
			userPermissions: []accesscontrol.Permission{{Action: "dashboards:read", Scope: "dashboards:uid:dash2"}},
		}

		s.store = store
		s.permissionStore = store

		s.idCache.Set(ctx, userIdentifierCacheKey("org-12", "test-uid"), *userID)

		resp, err := s.Check(ctx, &authzv1.CheckRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Group:     "dashboard.grafana.app",
			Resource:  "dashboards",
			Verb:      "get",
			Name:      "dash2",
		})
		require.NoError(t, err)
		assert.True(t, resp.Allowed)
	})
	t.Run("Fallback to the database on outdated cache", func(t *testing.T) {
		s := setupService()

		store := &fakeStore{
			userID:          userID,
			userPermissions: []accesscontrol.Permission{{Action: "dashboards:read", Scope: "dashboards:uid:dash2"}},
		}

		s.store = store
		s.permissionStore = store

		s.idCache.Set(ctx, userIdentifierCacheKey("org-12", "test-uid"), *userID)
		// The cache does not have the permission for dash2 (outdated)
		s.permCache.Set(ctx, userPermCacheKey("org-12", "test-uid", "dashboards:read", actionSetsForVerb(t, "dashboard.grafana.app", "dashboards", "", "get")), map[string]bool{"dashboards:uid:dash1": true})

		resp, err := s.Check(ctx, &authzv1.CheckRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Group:     "dashboard.grafana.app",
			Resource:  "dashboards",
			Verb:      "get",
			Name:      "dash2",
		})
		require.NoError(t, err)
		assert.True(t, resp.Allowed)
	})
	t.Run("Should deny on explicit cache deny entry", func(t *testing.T) {
		s := setupService()

		s.idCache.Set(ctx, userIdentifierCacheKey("org-12", "test-uid"), *userID)

		// Explicitly deny access to the dashboard
		s.permDenialCache.Set(ctx, userPermDenialCacheKey("org-12", "test-uid", "dashboards:read", actionSetsForVerb(t, "dashboard.grafana.app", "dashboards", "", "get"), "dash1", "fold1"), true)

		// Allow access to the dashboard to prove this is not checked
		s.permCache.Set(ctx, userPermCacheKey("org-12", "test-uid", "dashboards:read", actionSetsForVerb(t, "dashboard.grafana.app", "dashboards", "", "get")), map[string]bool{"dashboards:uid:dash1": false})

		resp, err := s.Check(ctx, &authzv1.CheckRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Group:     "dashboard.grafana.app",
			Resource:  "dashboards",
			Verb:      "get",
			Name:      "dash1",
			Folder:    "fold1",
		})
		require.NoError(t, err)
		assert.False(t, resp.Allowed)
	})
}

func TestService_List(t *testing.T) {
	callingService := authn.NewAccessTokenAuthInfo(authn.Claims[authn.AccessTokenClaims]{
		Claims: jwt.Claims{
			Subject:  types.NewTypeID(types.TypeAccessPolicy, "some-service"),
			Audience: []string{"authzservice"},
		},
		Rest: authn.AccessTokenClaims{Namespace: "org-12"},
	})

	type testCase struct {
		name        string
		req         *authzv1.ListRequest
		permissions []accesscontrol.Permission
		expected    *authzv1.ListResponse
		expectErr   bool
	}

	t.Run("Require auth info", func(t *testing.T) {
		s := setupService()
		ctx := t.Context()
		_, err := s.List(ctx, &authzv1.ListRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Group:     "dashboard.grafana.app",
			Resource:  "dashboards",
			Verb:      "get",
		})
		require.Error(t, err)
		require.Contains(t, err.Error(), "could not get auth info")
	})

	testCases := []testCase{
		{
			name: "should error if no namespace is provided",
			req: &authzv1.ListRequest{
				Namespace: "",
				Subject:   "user:test-uid",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
			},
			expectErr: true,
		},
		{
			name: "should error if caller namespace does not match request namespace",
			req: &authzv1.ListRequest{
				Namespace: "org-13",
				Subject:   "user:test-uid",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
			},
			expectErr: true,
		},
		{
			name: "should error if no subject is provided",
			req: &authzv1.ListRequest{
				Namespace: "org-12",
				Subject:   "",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
			},
			expectErr: true,
		},
		{
			name: "should error if an unsupported subject type is provided",
			req: &authzv1.ListRequest{
				Namespace: "org-12",
				Subject:   "api-key:12",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
			},
			expectErr: true,
		},
		{
			name: "should error if an invalid subject is provided",
			req: &authzv1.ListRequest{
				Namespace: "org-12",
				Subject:   "invalid:12",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
			},
			expectErr: true,
		},
		{
			name: "should error if an unknown verb is provided",
			req: &authzv1.ListRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "unknown",
			},
			expectErr: true,
		},
	}
	t.Run("Request validation", func(t *testing.T) {
		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				s := setupService()
				ctx := types.WithAuthInfo(t.Context(), callingService)
				userID := &store.UserIdentifiers{UID: "test-uid", ID: 1}
				store := &fakeStore{
					userID:          userID,
					userPermissions: tc.permissions,
				}
				s.store = store
				s.permissionStore = store
				s.identityStore = &fakeIdentityStore{}

				_, err := s.List(ctx, tc.req)
				require.Error(t, err)
			})
		}
	})

	testCases = []testCase{
		{
			name: "should list permissions for user with permission",
			req: &authzv1.ListRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
			},
			permissions: []accesscontrol.Permission{
				{Action: "dashboards:read", Scope: "dashboards:uid:dash1"},
				{Action: "dashboards:read", Scope: "dashboards:uid:dash2"},
				{Action: "dashboards:read", Scope: "folders:uid:fold1"},
			},
			expected: &authzv1.ListResponse{
				Items:   []string{"dash1", "dash2"},
				Folders: []string{"fold1"},
			},
		},
		{
			name: "should list permissions for user with permission or action set permissions",
			req: &authzv1.ListRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
			},
			permissions: []accesscontrol.Permission{
				{Action: "dashboards:read", Scope: "dashboards:uid:dash1"},
				{Action: "dashboards:read", Scope: "dashboards:uid:dash2"},
				{Action: "dashboards:read", Scope: "folders:uid:fold1"},
				{Action: "dashboards:edit", Scope: "dashboards:uid:dash3"},
				{Action: "folders:view", Scope: "folders:uid:fold2"},
			},
			expected: &authzv1.ListResponse{
				Items:   []string{"dash1", "dash2", "dash3"},
				Folders: []string{"fold1", "fold2"},
			},
		},
		{
			name: "should return empty list for user without permission",
			req: &authzv1.ListRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
			},
			permissions: []accesscontrol.Permission{},
			expected:    &authzv1.ListResponse{},
		},
	}
	t.Run("User permission list", func(t *testing.T) {
		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				s := setupService()
				ctx := types.WithAuthInfo(t.Context(), callingService)
				userID := &store.UserIdentifiers{UID: "test-uid", ID: 1}
				store := &fakeStore{
					userID:          userID,
					userPermissions: tc.permissions,
				}
				s.store = store
				s.permissionStore = store
				s.identityStore = &fakeIdentityStore{}

				resp, err := s.List(ctx, tc.req)
				require.NoError(t, err)
				require.ElementsMatch(t, resp.Items, tc.expected.Items)
				require.ElementsMatch(t, resp.Folders, tc.expected.Folders)

				// Check cache
				id, ok := s.idCache.Get(ctx, userIdentifierCacheKey("org-12", "test-uid"))
				require.True(t, ok)
				require.Equal(t, id.UID, "test-uid")
				perms, ok := s.permCache.Get(ctx, userPermCacheKey("org-12", "test-uid", "dashboards:read", actionSetsForVerb(t, tc.req.Group, tc.req.Resource, tc.req.Subresource, tc.req.Verb)))
				require.True(t, ok)
				require.Len(t, perms, len(tc.expected.Items)+len(tc.expected.Folders))
			})
		}
	})

	testCases = []testCase{
		{
			name: "should list permissions for anonymous with permission",
			req: &authzv1.ListRequest{
				Namespace: "org-12",
				Subject:   "anonymous:0",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
			},
			permissions: []accesscontrol.Permission{
				{Action: "dashboards:read", Scope: "dashboards:uid:dash1"},
				{Action: "dashboards:read", Scope: "dashboards:uid:dash2"},
				{Action: "dashboards:read", Scope: "folders:uid:fold1"},
			},
			expected: &authzv1.ListResponse{
				Items:   []string{"dash1", "dash2"},
				Folders: []string{"fold1"},
			},
		},
		{
			name: "should return empty list for anonymous without permission",
			req: &authzv1.ListRequest{
				Namespace: "org-12",
				Subject:   "anonymous:0",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
			},
			permissions: []accesscontrol.Permission{},
			expected:    &authzv1.ListResponse{},
		},
	}
	t.Run("Anonymous permission list", func(t *testing.T) {
		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				s := setupService()
				ctx := types.WithAuthInfo(t.Context(), callingService)
				store := &fakeStore{userPermissions: tc.permissions}
				s.store = store
				s.permissionStore = store
				s.identityStore = &fakeIdentityStore{}

				resp, err := s.List(ctx, tc.req)
				require.NoError(t, err)
				require.ElementsMatch(t, resp.Items, tc.expected.Items)
				require.ElementsMatch(t, resp.Folders, tc.expected.Folders)

				// Check cache
				perms, ok := s.permCache.Get(ctx, anonymousPermCacheKey("org-12", "dashboards:read", actionSetsForVerb(t, tc.req.Group, tc.req.Resource, tc.req.Subresource, tc.req.Verb)))
				require.True(t, ok)
				require.Len(t, perms, len(tc.expected.Items)+len(tc.expected.Folders))
			})
		}
	})

	testCases = []testCase{
		{
			name: "should list permissions for rendering",
			req: &authzv1.ListRequest{
				Namespace: "org-12",
				Subject:   "render:0",
				Group:     "dashboard.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
			},
			expected: &authzv1.ListResponse{
				All: true,
			},
		},
		{
			name: "should list plugin metas for rendering",
			req: &authzv1.ListRequest{
				Namespace: "org-12",
				Subject:   "render:0",
				Group:     "plugins.grafana.app",
				Resource:  "metas",
				Verb:      "list",
			},
			expected: &authzv1.ListResponse{
				All: true,
			},
		},
		{
			name: "should list variables for rendering",
			req: &authzv1.ListRequest{
				Namespace: "org-12",
				Subject:   "render:0",
				Group:     "dashboard.grafana.app",
				Resource:  "variables",
				Verb:      "list",
			},
			expected: &authzv1.ListResponse{
				All: true,
			},
		},
		{
			// Unregistered groups fall back to the K8s-native mapping. The renderer has no
			// permissions for K8s-native actions, so the list is empty rather than an error.
			name: "should deny rendering access to unregistered app resources",
			req: &authzv1.ListRequest{
				Namespace: "org-12",
				Subject:   "render:0",
				Group:     "another.grafana.app",
				Resource:  "dashboards",
				Verb:      "get",
			},
			expected: &authzv1.ListResponse{},
		},
	}
	t.Run("Rendering permission list", func(t *testing.T) {
		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				s := setupService()
				ctx := types.WithAuthInfo(t.Context(), callingService)

				resp, err := s.List(ctx, tc.req)
				if tc.expectErr {
					require.Error(t, err)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, tc.expected.All, resp.All)
			})
		}
	})
}

func TestService_getAnonymousPermissions(t *testing.T) {
	type testCase struct {
		name          string
		permissions   []accesscontrol.Permission
		action        string
		expectedPerms map[string]bool
		expectedError bool
		anonRole      string
	}

	testCases := []testCase{
		{
			name: "should return permissions from store if not in cache",
			permissions: []accesscontrol.Permission{
				{Action: "dashboards:read", Scope: "dashboards:uid:some_dashboard"},
			},
			action:        "dashboards:read",
			expectedPerms: map[string]bool{"dashboards:uid:some_dashboard": true},
			expectedError: false,
			anonRole:      "Viewer",
		},
		{
			name:          "should return error if store fails",
			permissions:   nil,
			action:        "dashboards:read",
			expectedPerms: nil,
			expectedError: true,
			anonRole:      "Viewer",
		},
		{
			name: "should handle wildcard permissions",
			permissions: []accesscontrol.Permission{
				{Action: "dashboards:read", Scope: "*", Kind: "*"},
			},
			action:        "dashboards:read",
			expectedPerms: map[string]bool{"*": true},
			expectedError: false,
			anonRole:      "Viewer",
		},
		{
			name: "should use custom anonymous role when specified",
			permissions: []accesscontrol.Permission{
				{Action: "dashboards:read", Scope: "dashboards:uid:some_dashboard"},
			},
			action:        "dashboards:read",
			expectedPerms: map[string]bool{"dashboards:uid:some_dashboard": true},
			expectedError: false,
			anonRole:      "Editor",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s := setupService()
			if tc.anonRole != "" {
				s.settings.AnonOrgRole = tc.anonRole
			}
			ns := types.NamespaceInfo{Value: "stacks-12", OrgID: 1, StackID: 12}
			store := &fakeStore{
				userPermissions: tc.permissions,
				err:             tc.expectedError,
				disableNsCheck:  true,
			}
			s.store = store
			s.permissionStore = store

			perms, err := s.getAnonymousPermissions(ctx, ns, tc.action, []string{})
			if tc.expectedError {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.expectedPerms, perms)

			// cache should then be set
			cached, ok := s.permCache.Get(ctx, anonymousPermCacheKey(ns.Value, tc.action, nil))
			require.True(t, ok)
			require.Equal(t, tc.expectedPerms, cached)
		})
	}
}

func TestService_CacheList(t *testing.T) {
	callingService := authn.NewAccessTokenAuthInfo(authn.Claims[authn.AccessTokenClaims]{
		Claims: jwt.Claims{
			Subject:  types.NewTypeID(types.TypeAccessPolicy, "some-service"),
			Audience: []string{"authzservice"},
		},
		Rest: authn.AccessTokenClaims{Namespace: "org-12"},
	})

	t.Run("List based on cached permissions", func(t *testing.T) {
		s := setupService()
		ctx := types.WithAuthInfo(t.Context(), callingService)
		userID := &store.UserIdentifiers{UID: "test-uid", ID: 1}
		s.idCache.Set(ctx, userIdentifierCacheKey("org-12", "test-uid"), *userID)
		s.permCache.Set(ctx,
			userPermCacheKey("org-12", "test-uid", "dashboards:read", actionSetsForVerb(t, "dashboard.grafana.app", "dashboards", "", "list")),
			map[string]bool{"dashboards:uid:dash1": true, "dashboards:uid:dash2": true, "folders:uid:fold1": true},
		)
		s.identityStore = &fakeIdentityStore{}

		resp, err := s.List(ctx, &authzv1.ListRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Group:     "dashboard.grafana.app",
			Resource:  "dashboards",
			Verb:      "list",
		})

		require.NoError(t, err)
		require.ElementsMatch(t, resp.Items, []string{"dash1", "dash2"})
		require.ElementsMatch(t, resp.Folders, []string{"fold1"})
	})
}

// actionSetsForVerb resolves the action sets a request maps to.
func actionSetsForVerb(t *testing.T, group, resource, subresource, verb string) []string {
	t.Helper()
	_, actionSets, err := setupService().validateAction(t.Context(), group, resource, subresource, verb)
	require.NoError(t, err)
	return actionSets
}

func TestService_BatchCheck(t *testing.T) {
	callingService := authn.NewAccessTokenAuthInfo(authn.Claims[authn.AccessTokenClaims]{
		Claims: jwt.Claims{
			Subject:  types.NewTypeID(types.TypeAccessPolicy, "some-service"),
			Audience: []string{"authzservice"},
		},
		Rest: authn.AccessTokenClaims{Namespace: "org-12"},
	})

	type testCase struct {
		name        string
		req         *authzv1.BatchCheckRequest
		permissions []accesscontrol.Permission
		folders     []store.Folder
		expected    map[string]bool
		expectErr   map[string]bool
	}

	t.Run("Require auth info", func(t *testing.T) {
		s := setupService()
		ctx := t.Context()
		_, err := s.BatchCheck(ctx, &authzv1.BatchCheckRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Checks: []*authzv1.BatchCheckItem{
				{
					CorrelationId: "check1",
					Group:         "dashboard.grafana.app",
					Resource:      "dashboards",
					Verb:          "get",
					Name:          "dash1",
				},
			},
		})
		require.Error(t, err)
		require.Contains(t, err.Error(), "could not get auth info")
	})

	t.Run("Empty checks list", func(t *testing.T) {
		s := setupService()
		ctx := types.WithAuthInfo(t.Context(), callingService)
		resp, err := s.BatchCheck(ctx, &authzv1.BatchCheckRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Checks:    []*authzv1.BatchCheckItem{},
		})
		require.NoError(t, err)
		require.NotNil(t, resp)
		require.Equal(t, 0, len(resp.Results))
	})

	t.Run("Invalid namespace", func(t *testing.T) {
		s := setupService()
		ctx := types.WithAuthInfo(t.Context(), callingService)
		resp, err := s.BatchCheck(ctx, &authzv1.BatchCheckRequest{
			Namespace: "", // Empty namespace
			Subject:   "user:test-uid",
			Checks: []*authzv1.BatchCheckItem{
				{
					CorrelationId: "check1",
					Group:         "dashboard.grafana.app",
					Resource:      "dashboards",
					Verb:          "get",
					Name:          "dash1",
				},
			},
		})
		require.NoError(t, err)
		require.NotNil(t, resp)
		require.Equal(t, 1, len(resp.Results))
		require.False(t, resp.Results["check1"].Allowed)
		require.Contains(t, resp.Results["check1"].Error, "namespace is required")
	})

	t.Run("Mismatched namespace", func(t *testing.T) {
		s := setupService()
		ctx := types.WithAuthInfo(t.Context(), callingService)
		resp, err := s.BatchCheck(ctx, &authzv1.BatchCheckRequest{
			Namespace: "org-13", // Different from calling service namespace
			Subject:   "user:test-uid",
			Checks: []*authzv1.BatchCheckItem{
				{
					CorrelationId: "check1",
					Group:         "dashboard.grafana.app",
					Resource:      "dashboards",
					Verb:          "get",
					Name:          "dash1",
				},
			},
		})
		require.NoError(t, err)
		require.NotNil(t, resp)
		require.Equal(t, 1, len(resp.Results))
		require.False(t, resp.Results["check1"].Allowed)
		require.Contains(t, resp.Results["check1"].Error, "namespace does not match")
	})

	t.Run("Invalid subject", func(t *testing.T) {
		s := setupService()
		ctx := types.WithAuthInfo(t.Context(), callingService)
		resp, err := s.BatchCheck(ctx, &authzv1.BatchCheckRequest{
			Namespace: "org-12",
			Subject:   "", // Empty subject
			Checks: []*authzv1.BatchCheckItem{
				{
					CorrelationId: "check1",
					Group:         "dashboard.grafana.app",
					Resource:      "dashboards",
					Verb:          "get",
					Name:          "dash1",
				},
			},
		})
		require.NoError(t, err)
		require.NotNil(t, resp)
		require.Equal(t, 1, len(resp.Results))
		require.False(t, resp.Results["check1"].Allowed)
		require.Contains(t, resp.Results["check1"].Error, "subject is required")
	})

	testCases := []testCase{
		{
			name: "should handle single check",
			req: &authzv1.BatchCheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Checks: []*authzv1.BatchCheckItem{
					{
						CorrelationId: "check1",
						Group:         "dashboard.grafana.app",
						Resource:      "dashboards",
						Verb:          "get",
						Name:          "dash1",
					},
				},
			},
			permissions: []accesscontrol.Permission{
				{Action: "dashboards:read", Scope: "dashboards:uid:dash1"},
			},
			expected: map[string]bool{
				"check1": true,
			},
		},
		{
			name: "should handle multiple checks with same action",
			req: &authzv1.BatchCheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Checks: []*authzv1.BatchCheckItem{
					{
						CorrelationId: "check1",
						Group:         "dashboard.grafana.app",
						Resource:      "dashboards",
						Verb:          "get",
						Name:          "dash1",
					},
					{
						CorrelationId: "check2",
						Group:         "dashboard.grafana.app",
						Resource:      "dashboards",
						Verb:          "get",
						Name:          "dash2",
					},
					{
						CorrelationId: "check3",
						Group:         "dashboard.grafana.app",
						Resource:      "dashboards",
						Verb:          "get",
						Name:          "dash3",
					},
				},
			},
			permissions: []accesscontrol.Permission{
				{Action: "dashboards:read", Scope: "dashboards:uid:dash1"},
				{Action: "dashboards:read", Scope: "dashboards:uid:dash2"},
			},
			expected: map[string]bool{
				"check1": true,
				"check2": true,
				"check3": false,
			},
		},
		{
			name: "should handle multiple checks with different actions",
			req: &authzv1.BatchCheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Checks: []*authzv1.BatchCheckItem{
					{
						CorrelationId: "check1",
						Group:         "dashboard.grafana.app",
						Resource:      "dashboards",
						Verb:          "get",
						Name:          "dash1",
					},
					{
						CorrelationId: "check2",
						Group:         "folder.grafana.app",
						Resource:      "folders",
						Verb:          "get",
						Name:          "folder1",
					},
					{
						CorrelationId: "check3",
						Group:         "dashboard.grafana.app",
						Resource:      "dashboards",
						Verb:          "delete",
						Name:          "dash1",
					},
				},
			},
			permissions: []accesscontrol.Permission{
				{Action: "dashboards:read", Scope: "dashboards:uid:dash1"},
				{Action: "folders:read", Scope: "folders:uid:folder1"},
			},
			expected: map[string]bool{
				"check1": true,
				"check2": true,
				"check3": false,
			},
		},
		{
			name: "delegate grant allows role writes but denies rolebinding creation in the same batch",
			req: &authzv1.BatchCheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Checks: []*authzv1.BatchCheckItem{
					{
						CorrelationId: "delegate-roles",
						Group:         "iam.grafana.app",
						Resource:      "roles",
						Verb:          utils.VerbPatch,
						Name:          "*",
					},
					{
						CorrelationId: "delegate-users",
						Group:         "iam.grafana.app",
						Resource:      "rolebindings",
						Verb:          utils.VerbCreate,
						Name:          "*",
					},
				},
			},
			permissions: []accesscontrol.Permission{
				{Action: "roles:write", Scope: "permissions:type:delegate"},
			},
			expected: map[string]bool{
				"delegate-roles": true,
				"delegate-users": false,
			},
		},
		{
			name: "should handle wildcard permissions",
			req: &authzv1.BatchCheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Checks: []*authzv1.BatchCheckItem{
					{
						CorrelationId: "check1",
						Group:         "dashboard.grafana.app",
						Resource:      "dashboards",
						Verb:          "get",
						Name:          "dash1",
					},
					{
						CorrelationId: "check2",
						Group:         "dashboard.grafana.app",
						Resource:      "dashboards",
						Verb:          "get",
						Name:          "dash2",
					},
					{
						CorrelationId: "check3",
						Group:         "dashboard.grafana.app",
						Resource:      "dashboards",
						Verb:          "get",
						Name:          "dash3",
					},
				},
			},
			permissions: []accesscontrol.Permission{
				{Action: "dashboards:read", Scope: "dashboards:uid:*"},
			},
			expected: map[string]bool{
				"check1": true,
				"check2": true,
				"check3": true,
			},
		},
		{
			name: "should handle folder inheritance",
			req: &authzv1.BatchCheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Checks: []*authzv1.BatchCheckItem{
					{
						CorrelationId: "check1",
						Group:         "dashboard.grafana.app",
						Resource:      "dashboards",
						Verb:          "get",
						Name:          "dash1",
						Folder:        "folder1",
					},
					{
						CorrelationId: "check2",
						Group:         "dashboard.grafana.app",
						Resource:      "dashboards",
						Verb:          "get",
						Name:          "dash2",
						Folder:        "folder2",
					},
				},
			},
			permissions: []accesscontrol.Permission{
				{Action: "dashboards:read", Scope: "folders:uid:folder1"},
			},
			folders: []store.Folder{
				{UID: "folder1", ParentUID: nil},
				{UID: "folder2", ParentUID: nil},
			},
			expected: map[string]bool{
				"check1": true,
				"check2": false,
			},
		},
		{
			// An unregistered group falls back to the K8s-native mapping and is denied
			// (no permissions in the store) rather than returning an error.
			name: "should handle unregistered group in one check",
			req: &authzv1.BatchCheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Checks: []*authzv1.BatchCheckItem{
					{
						CorrelationId: "check1",
						Group:         "dashboard.grafana.app",
						Resource:      "dashboards",
						Verb:          "get",
						Name:          "dash1",
					},
					{
						CorrelationId: "check2",
						Group:         "unregistered.grafana.app",
						Resource:      "widgets",
						Verb:          "get",
						Name:          "widget1",
					},
				},
			},
			permissions: []accesscontrol.Permission{
				{Action: "dashboards:read", Scope: "dashboards:uid:dash1"},
			},
			expected: map[string]bool{
				"check1": true,
				"check2": false, // denied: no permissions granted for this group/resource
			},
		},
		{
			name: "should use action sets",
			req: &authzv1.BatchCheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Checks: []*authzv1.BatchCheckItem{
					{
						CorrelationId: "check1",
						Group:         "dashboard.grafana.app",
						Resource:      "dashboards",
						Verb:          "get",
						Name:          "dash1",
					},
					{
						CorrelationId: "check2",
						Group:         "dashboard.grafana.app",
						Resource:      "dashboards",
						Verb:          "update",
						Name:          "dash1",
					},
				},
			},
			permissions: []accesscontrol.Permission{
				{Action: "dashboards:admin", Scope: "dashboards:uid:dash1"},
			},
			expected: map[string]bool{
				"check1": true,
				"check2": true,
			},
		},
		{
			name: "should handle subresource annotation checks in batch",
			req: &authzv1.BatchCheckRequest{
				Namespace: "org-12",
				Subject:   "user:test-uid",
				Checks: []*authzv1.BatchCheckItem{
					{
						CorrelationId: "check_anno_create",
						Group:         "dashboard.grafana.app",
						Resource:      "dashboards",
						Subresource:   "annotations",
						Verb:          "create",
						Name:          "dash1",
					},
					{
						CorrelationId: "check_anno_read",
						Group:         "dashboard.grafana.app",
						Resource:      "dashboards",
						Subresource:   "annotations",
						Verb:          "get",
						Name:          "dash1",
					},
					{
						CorrelationId: "check_dash_read",
						Group:         "dashboard.grafana.app",
						Resource:      "dashboards",
						Verb:          "get",
						Name:          "dash1",
					},
				},
			},
			permissions: []accesscontrol.Permission{
				{Action: "annotations:create", Scope: "dashboards:uid:dash1"},
				{Action: "annotations:read", Scope: "dashboards:uid:dash1"},
				{Action: "dashboards:read", Scope: "dashboards:uid:dash1"},
			},
			expected: map[string]bool{
				"check_anno_create": true,
				"check_anno_read":   true,
				"check_dash_read":   true,
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			s := setupService()
			ctx := types.WithAuthInfo(t.Context(), callingService)
			userID := &store.UserIdentifiers{UID: "test-uid", ID: 1}
			store := &fakeStore{
				userID:          userID,
				userPermissions: tc.permissions,
				folders:         tc.folders,
			}
			s.store = store
			s.permissionStore = store
			s.folderStore = store
			s.identityStore = &fakeIdentityStore{}

			resp, err := s.BatchCheck(ctx, tc.req)
			require.NoError(t, err)
			require.NotNil(t, resp)
			require.NotNil(t, resp.Results)

			// Check expected allowed results
			for checkID, expectedAllowed := range tc.expected {
				result, ok := resp.Results[checkID]
				require.True(t, ok, "Expected result for %s", checkID)
				assert.Equal(t, expectedAllowed, result.Allowed, "Check %s: expected %v, got %v", checkID, expectedAllowed, result.Allowed)
				if result.Error != "" {
					t.Logf("Check %s error: %s", checkID, result.Error)
				}
			}

			// Check expected error results
			for checkID, expectError := range tc.expectErr {
				result, ok := resp.Results[checkID]
				require.True(t, ok, "Expected result for %s", checkID)
				if expectError {
					assert.False(t, result.Allowed, "Check %s should be denied", checkID)
					assert.NotEmpty(t, result.Error, "Check %s should have an error", checkID)
				}
			}
		})
	}

	t.Run("should batch permission lookups efficiently", func(t *testing.T) {
		s := setupService()
		ctx := types.WithAuthInfo(t.Context(), callingService)
		userID := &store.UserIdentifiers{UID: "test-uid", ID: 1}
		fStore := &fakeStore{
			userID: userID,
			userPermissions: []accesscontrol.Permission{
				{Action: "dashboards:read", Scope: "dashboards:uid:*"},
			},
		}
		s.store = fStore
		s.permissionStore = fStore
		s.folderStore = fStore
		s.identityStore = &fakeIdentityStore{}

		// Make multiple checks with the same action
		// Should only fetch permissions once per action group
		resp, err := s.BatchCheck(ctx, &authzv1.BatchCheckRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Checks: []*authzv1.BatchCheckItem{
				{
					CorrelationId: "check1",
					Group:         "dashboard.grafana.app",
					Resource:      "dashboards",
					Verb:          "get",
					Name:          "dash1",
				},
				{
					CorrelationId: "check2",
					Group:         "dashboard.grafana.app",
					Resource:      "dashboards",
					Verb:          "get",
					Name:          "dash2",
				},
				{
					CorrelationId: "check3",
					Group:         "dashboard.grafana.app",
					Resource:      "dashboards",
					Verb:          "get",
					Name:          "dash3",
				},
			},
		})

		require.NoError(t, err)
		require.NotNil(t, resp)

		// All should be allowed
		require.True(t, resp.Results["check1"].Allowed)
		require.True(t, resp.Results["check2"].Allowed)
		require.True(t, resp.Results["check3"].Allowed)

		// Should have called GetUserPermissions only once (plus GetBasicRoles, GetUserIdentifiers, and GetFolders once each)
		// Total calls should be 4: GetUserIdentifiers(1), GetBasicRoles(1), GetUserPermissions(1), GetFolders(1)
		assert.LessOrEqual(t, fStore.calls, 4, "Should batch permission lookups efficiently")
	})

	t.Run("should skip cache when freshness_timestamp is recent", func(t *testing.T) {
		s := setupService()
		s.settings.CacheTTL = 30 * time.Second
		ctx := types.WithAuthInfo(t.Context(), callingService)
		userID := &store.UserIdentifiers{UID: "test-uid", ID: 1}
		fStore := &fakeStore{
			userID: userID,
			userPermissions: []accesscontrol.Permission{
				{Action: "dashboards:read", Scope: "dashboards:uid:dash1"},
			},
		}
		s.store = fStore
		s.permissionStore = fStore
		s.folderStore = fStore
		s.identityStore = &fakeIdentityStore{}

		// First call to populate cache
		resp1, err := s.BatchCheck(ctx, &authzv1.BatchCheckRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Checks: []*authzv1.BatchCheckItem{
				{
					CorrelationId: "check1",
					Group:         "dashboard.grafana.app",
					Resource:      "dashboards",
					Verb:          "get",
					Name:          "dash1",
				},
			},
		})
		require.NoError(t, err)
		require.True(t, resp1.Results["check1"].Allowed)
		initialCalls := fStore.calls

		// Second call with fresh timestamp (within cache TTL) should skip cache
		freshTimestamp := time.Now().Add(-10 * time.Second).UnixMilli()
		resp2, err := s.BatchCheck(ctx, &authzv1.BatchCheckRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Checks: []*authzv1.BatchCheckItem{
				{
					CorrelationId:      "check2",
					Group:              "dashboard.grafana.app",
					Resource:           "dashboards",
					Verb:               "get",
					Name:               "dash1",
					FreshnessTimestamp: freshTimestamp,
				},
			},
		})
		require.NoError(t, err)
		require.True(t, resp2.Results["check2"].Allowed)

		// Should have made additional calls to fetch fresh data
		assert.Greater(t, fStore.calls, initialCalls, "Should skip cache and fetch fresh data")
	})

	t.Run("should use cache when freshness_timestamp is old", func(t *testing.T) {
		s := setupService()
		s.settings.CacheTTL = 30 * time.Second
		ctx := types.WithAuthInfo(t.Context(), callingService)
		userID := &store.UserIdentifiers{UID: "test-uid", ID: 1}
		fStore := &fakeStore{
			userID: userID,
			userPermissions: []accesscontrol.Permission{
				{Action: "dashboards:read", Scope: "dashboards:uid:dash1"},
			},
		}
		s.store = fStore
		s.permissionStore = fStore
		s.folderStore = fStore
		s.identityStore = &fakeIdentityStore{}

		// First call to populate cache
		resp1, err := s.BatchCheck(ctx, &authzv1.BatchCheckRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Checks: []*authzv1.BatchCheckItem{
				{
					CorrelationId: "check1",
					Group:         "dashboard.grafana.app",
					Resource:      "dashboards",
					Verb:          "get",
					Name:          "dash1",
				},
			},
		})
		require.NoError(t, err)
		require.True(t, resp1.Results["check1"].Allowed)
		initialCalls := fStore.calls

		// Second call with old timestamp (outside cache TTL) should use cache
		oldTimestamp := time.Now().Add(-60 * time.Second).UnixMilli()
		resp2, err := s.BatchCheck(ctx, &authzv1.BatchCheckRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Checks: []*authzv1.BatchCheckItem{
				{
					CorrelationId:      "check2",
					Group:              "dashboard.grafana.app",
					Resource:           "dashboards",
					Verb:               "get",
					Name:               "dash1",
					FreshnessTimestamp: oldTimestamp,
				},
			},
		})
		require.NoError(t, err)
		require.True(t, resp2.Results["check2"].Allowed)

		// Should not have made additional calls (used cache)
		assert.Equal(t, initialCalls, fStore.calls, "Should use cache for old freshness timestamp")
	})

	t.Run("should skip cache for entire group if any item requires fresh data", func(t *testing.T) {
		s := setupService()
		s.settings.CacheTTL = 30 * time.Second
		ctx := types.WithAuthInfo(t.Context(), callingService)
		userID := &store.UserIdentifiers{UID: "test-uid", ID: 1}
		fStore := &fakeStore{
			userID: userID,
			userPermissions: []accesscontrol.Permission{
				{Action: "dashboards:read", Scope: "dashboards:uid:*"},
			},
		}
		s.store = fStore
		s.permissionStore = fStore
		s.folderStore = fStore
		s.identityStore = &fakeIdentityStore{}

		// First call to populate cache
		resp1, err := s.BatchCheck(ctx, &authzv1.BatchCheckRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Checks: []*authzv1.BatchCheckItem{
				{
					CorrelationId: "check1",
					Group:         "dashboard.grafana.app",
					Resource:      "dashboards",
					Verb:          "get",
					Name:          "dash1",
				},
			},
		})
		require.NoError(t, err)
		require.True(t, resp1.Results["check1"].Allowed)
		initialCalls := fStore.calls

		// Second call with multiple items, one with fresh timestamp
		freshTimestamp := time.Now().Add(-10 * time.Second).UnixMilli()
		resp2, err := s.BatchCheck(ctx, &authzv1.BatchCheckRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Checks: []*authzv1.BatchCheckItem{
				{
					CorrelationId: "check2",
					Group:         "dashboard.grafana.app",
					Resource:      "dashboards",
					Verb:          "get",
					Name:          "dash2",
					// No freshness timestamp - would normally use cache
				},
				{
					CorrelationId:      "check3",
					Group:              "dashboard.grafana.app",
					Resource:           "dashboards",
					Verb:               "get",
					Name:               "dash3",
					FreshnessTimestamp: freshTimestamp, // Fresh timestamp - skip cache
				},
			},
		})
		require.NoError(t, err)
		require.True(t, resp2.Results["check2"].Allowed)
		require.True(t, resp2.Results["check3"].Allowed)

		// Should have made additional calls because one item required fresh data
		assert.Greater(t, fStore.calls, initialCalls, "Should skip cache for entire group if any item requires fresh data")
	})

	// setupBatchCheckWithTracking creates a service with noop folder cache (TTL=0)
	// to match production configs where CacheTTL=0, and a trackingFolderStore.
	setupBatchCheckWithTracking := func(t *testing.T) (*Service, *trackingFolderStore, context.Context) {
		t.Helper()
		s := setupService()
		// Override folder cache to noop to match production with CacheTTL=0.
		s.folderCache = newCacheWrap[folderTree](nil, log.New("test"), tracing.NewNoopTracerService(), 0)
		fStore := &fakeStore{
			disableNsCheck: true,
			userID:         &store.UserIdentifiers{UID: "test-uid"},
			basicRole:      &store.BasicRole{Role: "Viewer", IsAdmin: false},
			userPermissions: []accesscontrol.Permission{
				{Action: "dashboards:read", Scope: "folders:uid:fold1"},
				{Action: "dashboards:write", Scope: "folders:uid:fold1"},
				{Action: "dashboards:delete", Scope: "folders:uid:fold1"},
				{Action: "annotations:create", Scope: "folders:uid:fold1"},
			},
			folders: []store.Folder{{UID: "fold1"}},
		}
		s.store = fStore
		s.permissionStore = fStore
		ts := &trackingFolderStore{inner: fStore}
		s.folderStore = ts
		s.identityStore = &fakeIdentityStore{disableNsCheck: true}
		return s, ts, types.WithAuthInfo(t.Context(), callingService)
	}

	dashCheck := func(id, verb string) *authzv1.BatchCheckItem {
		return &authzv1.BatchCheckItem{
			CorrelationId: id, Group: "dashboard.grafana.app",
			Resource: "dashboards", Verb: verb, Name: "dash1", Folder: "fold1",
		}
	}

	t.Run("should share folder tree across groups including subresources", func(t *testing.T) {
		s, ts, ctx := setupBatchCheckWithTracking(t)

		resp, err := s.BatchCheck(ctx, &authzv1.BatchCheckRequest{
			Namespace: "org-12", Subject: "user:test-uid",
			Checks: []*authzv1.BatchCheckItem{
				dashCheck("dash_read", "get"),
				dashCheck("dash_write", "update"),
				dashCheck("dash_delete", "delete"),
				{
					CorrelationId: "annot_create", Group: "dashboard.grafana.app",
					Resource: "dashboards", Subresource: "annotations",
					Verb: "create", Name: "dash1", Folder: "fold1",
				},
			},
		})

		require.NoError(t, err)
		require.Equal(t, 4, len(resp.Results))
		assert.Equal(t, 1, ts.listFoldersCalls,
			"ListFolders should be called once across all BatchCheck groups")
	})

	t.Run("mixed batch: fresh and non-fresh groups share getters", func(t *testing.T) {
		s, ts, ctx := setupBatchCheckWithTracking(t)

		freshTs := time.Now().Add(30 * time.Second).UnixMilli()
		freshWrite := dashCheck("dash_write", "update")
		freshWrite.FreshnessTimestamp = freshTs
		freshDelete := dashCheck("dash_delete_fresh", "delete")
		freshDelete.FreshnessTimestamp = freshTs

		resp, err := s.BatchCheck(ctx, &authzv1.BatchCheckRequest{
			Namespace: "org-12", Subject: "user:test-uid",
			Checks: []*authzv1.BatchCheckItem{
				dashCheck("dash_read", "get"),
				freshWrite,
				freshDelete,
			},
		})

		require.NoError(t, err)
		require.Equal(t, 3, len(resp.Results))
		assert.Equal(t, 1, ts.listFoldersCalls,
			"ListFolders should be called once (single shared getter), not once per group")
	})

	const extGroup = "widget.ext.grafana.app"

	extCheck := func(id, name, folder string) *authzv1.BatchCheckItem {
		return &authzv1.BatchCheckItem{
			CorrelationId: id, Group: extGroup,
			Resource: "widgets", Verb: "get", Name: name, Folder: folder,
		}
	}

	stackRole := func(action string) accesscontrol.Permission {
		return accesscontrol.Permission{Action: action, Scope: ""}
	}
	folderPerm := func(action, folderUID string) accesscontrol.Permission {
		return accesscontrol.Permission{
			Action:     action,
			Scope:      "folders:uid:" + folderUID,
			Kind:       "folders",
			Attribute:  "uid",
			Identifier: folderUID,
		}
	}

	setupExtBatchCheck := func(t *testing.T, perms []accesscontrol.Permission, folders []store.Folder) (*Service, *trackingPermissionStore, context.Context) {
		t.Helper()
		s := setupService()
		s.folderCache = newCacheWrap[folderTree](nil, log.New("test"), tracing.NewNoopTracerService(), 0)
		fStore := &fakeStore{
			disableNsCheck:  true,
			userID:          &store.UserIdentifiers{UID: "test-uid", ID: 1},
			basicRole:       &store.BasicRole{Role: "Viewer", IsAdmin: false},
			userPermissions: perms,
			folders:         folders,
		}
		s.store = fStore
		ts := &trackingPermissionStore{inner: fStore}
		s.permissionStore = ts
		s.folderStore = fStore
		s.identityStore = &fakeIdentityStore{disableNsCheck: true}
		return s, ts, types.WithAuthInfo(t.Context(), callingService)
	}

	t.Run("folder authz batch: mixed allowed and denied items", func(t *testing.T) {
		s, _, ctx := setupExtBatchCheck(t, []accesscontrol.Permission{
			stackRole("widget.ext.grafana.app/widgets:get"),
			folderPerm("folders:read", "f1"),
		}, []store.Folder{{UID: "f1"}, {UID: "f2"}})

		resp, err := s.BatchCheck(ctx, &authzv1.BatchCheckRequest{
			Namespace: "org-12", Subject: "user:test-uid",
			Checks: []*authzv1.BatchCheckItem{
				extCheck("allowed", "widget1", "f1"),
				extCheck("denied", "widget2", "f2"),
			},
		})
		require.NoError(t, err)
		assert.True(t, resp.Results["allowed"].Allowed)
		assert.False(t, resp.Results["denied"].Allowed)
	})

	t.Run("folder authz batch: one folder permission lookup per group", func(t *testing.T) {
		s, ts, ctx := setupExtBatchCheck(t, []accesscontrol.Permission{
			stackRole("widget.ext.grafana.app/widgets:get"),
			folderPerm("folders:read", "f1"),
		}, []store.Folder{{UID: "f1"}})

		resp, err := s.BatchCheck(ctx, &authzv1.BatchCheckRequest{
			Namespace: "org-12", Subject: "user:test-uid",
			Checks: []*authzv1.BatchCheckItem{
				extCheck("w1", "widget1", "f1"),
				extCheck("w2", "widget2", "f1"),
				extCheck("w3", "widget3", "f1"),
			},
		})
		require.NoError(t, err)
		assert.True(t, resp.Results["w1"].Allowed)
		assert.True(t, resp.Results["w2"].Allowed)
		assert.True(t, resp.Results["w3"].Allowed)
		assert.Equal(t, 1, ts.folderPermCalls,
			"folder permission lookup should happen once per group, not once per item")
	})
}

func TestGetScopeMap_Settings(t *testing.T) {
	s := setupService()

	t.Run("section wildcard is not promoted to global grant", func(t *testing.T) {
		// settings:auth.saml:* splits to Kind=settings, Attribute=auth.saml, Identifier=*
		// Without the settings-aware branch this would trigger the generic Identifier=="*"
		// wildcard collapse and return {"*": true} — an over-grant.
		perms := []accesscontrol.Permission{
			{
				Action:     accesscontrol.ActionSettingsRead,
				Scope:      "settings:auth.saml:*",
				Kind:       "settings",
				Attribute:  "auth.saml",
				Identifier: "*",
			},
		}
		scopeMap := s.getScopeMap(perms)
		assert.True(t, scopeMap["settings:uid:auth.saml"], "section grant must collapse to settings:uid:auth.saml")
		assert.False(t, scopeMap["*"], "section wildcard must not produce a global grant")
	})

	t.Run("per-key grant is not widened to the section (no up-grant)", func(t *testing.T) {
		// settings:smtp:host splits to Kind=settings, Attribute=smtp, Identifier=host.
		// A per-key grant must NOT authorize the whole section — widening it would be a
		// privilege escalation. It is left as its literal scope, which never matches a
		// section-level check (settings:uid:smtp).
		perms := []accesscontrol.Permission{
			{
				Action:     accesscontrol.ActionSettingsRead,
				Scope:      "settings:smtp:host",
				Kind:       "settings",
				Attribute:  "smtp",
				Identifier: "host",
			},
		}
		scopeMap := s.getScopeMap(perms)
		assert.False(t, scopeMap["settings:uid:smtp"], "per-key grant must not be widened to the section")
		assert.False(t, scopeMap["*"], "per-key grant must not produce a global grant")
		assert.False(t, scopeMap["settings:smtp:host"], "per-key grant is kept as its literal scope")
	})

	t.Run("global settings grant produces wildcard", func(t *testing.T) {
		// settings:* splits to Kind=settings, Attribute=*, Identifier=*
		perms := []accesscontrol.Permission{
			{
				Action:    accesscontrol.ActionSettingsRead,
				Scope:     "settings:*",
				Kind:      "settings",
				Attribute: "*",
			},
		}
		scopeMap := s.getScopeMap(perms)
		assert.True(t, scopeMap["*"], "global settings grant must produce wildcard")
	})

	t.Run("Check allows auth.saml section and denies smtp section", func(t *testing.T) {
		callingService := authn.NewAccessTokenAuthInfo(authn.Claims[authn.AccessTokenClaims]{
			Claims: jwt.Claims{
				Subject:  types.NewTypeID(types.TypeAccessPolicy, "some-service"),
				Audience: []string{"authzservice"},
			},
			Rest: authn.AccessTokenClaims{Namespace: "org-12"},
		})
		ctx := types.WithAuthInfo(t.Context(), callingService)

		userID := &store.UserIdentifiers{UID: "test-uid", ID: 1}
		fakeStr := &fakeStore{
			userID: userID,
			userPermissions: []accesscontrol.Permission{
				{
					Action:     accesscontrol.ActionSettingsRead,
					Scope:      "settings:auth.saml:*",
					Kind:       "settings",
					Attribute:  "auth.saml",
					Identifier: "*",
				},
			},
		}

		svc := setupService()
		svc.store = fakeStr
		svc.permissionStore = fakeStr

		// auth.saml section is granted
		resp, err := svc.Check(ctx, &authzv1.CheckRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Group:     "setting.grafana.app",
			Resource:  "settings",
			Verb:      "get",
			Name:      "auth.saml",
		})
		require.NoError(t, err)
		assert.True(t, resp.Allowed, "user with settings:auth.saml:* should be allowed to get auth.saml")

		// smtp section is not granted
		resp, err = svc.Check(ctx, &authzv1.CheckRequest{
			Namespace: "org-12",
			Subject:   "user:test-uid",
			Group:     "setting.grafana.app",
			Resource:  "settings",
			Verb:      "get",
			Name:      "smtp",
		})
		require.NoError(t, err)
		assert.False(t, resp.Allowed, "user with settings:auth.saml:* should not be allowed to get smtp")
	})
}

// trackingFolderStore wraps a folder store and counts ListFolders calls.
type trackingFolderStore struct {
	inner            store.FolderStore
	listFoldersCalls int
}

func (t *trackingFolderStore) ListFolders(ctx context.Context, ns types.NamespaceInfo) ([]store.Folder, error) {
	t.listFoldersCalls++
	return t.inner.ListFolders(ctx, ns)
}

// trackingPermissionStore wraps a permission store and counts folder-action lookups.
type trackingPermissionStore struct {
	inner           store.PermissionStore
	folderPermCalls int
}

func (t *trackingPermissionStore) GetUserPermissions(ctx context.Context, ns types.NamespaceInfo, query store.PermissionsQuery) ([]accesscontrol.Permission, error) {
	switch query.Action {
	case "folders:read", "folders:write", "folders.permissions:write":
		t.folderPermCalls++
	}
	return t.inner.GetUserPermissions(ctx, ns, query)
}

func (t *trackingPermissionStore) HasUserPermissions(
	ctx context.Context,
	ns types.NamespaceInfo,
	query store.PermissionsQuery,
) (bool, error) {
	return t.inner.HasUserPermissions(ctx, ns, query)
}

// Checking a folder that is missing from the tree rebuilds the tree, and a batch can
// be mostly missing folders: a trash listing names the folders things were deleted
// from. Rebuilding per item lists every folder in the namespace once per item.
func TestService_BatchCheckRebuildsFolderTreeAtMostOnce(t *testing.T) {
	callingService := authn.NewAccessTokenAuthInfo(authn.Claims[authn.AccessTokenClaims]{
		Claims: jwt.Claims{
			Subject:  types.NewTypeID(types.TypeAccessPolicy, "some-service"),
			Audience: []string{"authzservice"},
		},
		Rest: authn.AccessTokenClaims{Namespace: "org-12"},
	})

	s := setupService()
	ctx := types.WithAuthInfo(t.Context(), callingService)

	// The tree holds one folder, so every check below asks about a folder missing
	// from it.
	fStore := &fakeStore{
		userID:          &store.UserIdentifiers{UID: "test-uid", ID: 1},
		userPermissions: []accesscontrol.Permission{{Action: "dashboards:read", Scope: "folders:uid:known"}},
		folders:         []store.Folder{{UID: "known"}},
	}
	s.store = fStore
	s.permissionStore = fStore
	s.folderStore = fStore

	checks := make([]*authzv1.BatchCheckItem, 0, 20)
	for i := range 20 {
		checks = append(checks, &authzv1.BatchCheckItem{
			CorrelationId: fmt.Sprintf("check%d", i),
			Group:         "dashboard.grafana.app",
			Resource:      "dashboards",
			Verb:          "get",
			Name:          fmt.Sprintf("dash%d", i),
			Folder:        fmt.Sprintf("missing-%d", i),
		})
	}

	resp, err := s.BatchCheck(ctx, &authzv1.BatchCheckRequest{
		Namespace: "org-12",
		Subject:   "user:test-uid",
		Checks:    checks,
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, len(checks))

	assert.LessOrEqual(t, fStore.folderListCalls, 2,
		"the folder list is fetched once and rebuilt at most once, not once per item")
}

func TestRootFolderInheritance(t *testing.T) {
	s := &Service{}
	for _, resource := range []string{"dashboards", "folders"} {
		for _, verb := range []string{utils.VerbGet, utils.VerbUpdate, utils.VerbDelete} {
			allowed, err := s.checkInheritedPermissions(t.Context(), map[string]bool{"folders:uid:general": true}, &checkRequest{Resource: resource, Verb: verb, ParentFolder: "general"}, func(bool) (*folderTree, error) {
				t.Fatal("root is not a parent to inherit from")
				return nil, nil
			})
			require.NoError(t, err)
			require.False(t, allowed)
		}
	}
	tree := newFolderTree(nil)
	scopes := map[string]bool{"folders:uid:general": true}
	require.Empty(t, buildItemList(scopes, tree, "dashboards:uid:", false, false).Folders)
	require.ElementsMatch(t, []string{"general"}, buildItemList(scopes, tree, "dashboards:uid:", false, true).Folders)
	require.ElementsMatch(t, []string{"", "general"}, buildItemList(scopes, tree, "", true, false).Folders)
}

func TestRootFolderPermissionMapping(t *testing.T) {
	for _, resource := range []string{"variables", "librarypanels", "dashboards"} {
		for _, parent := range []string{"", "general"} {
			for _, verb := range []string{utils.VerbGet, utils.VerbUpdate, utils.VerbDelete} {
				for _, scope := range []string{"general", "other-folder"} {
					t.Run(fmt.Sprintf("%s/%q/%s/%s", resource, parent, verb, scope), func(t *testing.T) {
						s := setupService()
						ns := types.NamespaceInfo{Value: "default", OrgID: 1}
						s.folderCache.Set(t.Context(), folderCacheKey(ns.Value), newFolderTree(nil))
						req := &checkRequest{Namespace: ns, Group: "dashboard.grafana.app", Resource: resource, Name: "resource", Verb: verb, ParentFolder: parent}
						allowed, err := s.checkPermission(t.Context(), map[string]bool{"folders:uid:" + scope: true}, nil, req, s.newFolderTreeGetter(t.Context(), ns, false))
						require.NoError(t, err)
						require.Equal(t, resource != "dashboards" && scope == "general", allowed)
					})
				}
			}
		}
		for _, verb := range []string{utils.VerbList, utils.VerbWatch} {
			t.Run(resource+"/"+verb, func(t *testing.T) {
				s := setupService()
				ns := types.NamespaceInfo{Value: "default", OrgID: 1}
				s.folderCache.Set(t.Context(), folderCacheKey(ns.Value), newFolderTree(nil))
				action := "variables:read"
				switch resource {
				case "librarypanels":
					action = "library.panels:read"
				case "dashboards":
					action = "dashboards:read"
				}
				result, err := s.listPermission(t.Context(), map[string]bool{"folders:uid:general": true}, &listRequest{Namespace: ns, Group: "dashboard.grafana.app", Resource: resource, Verb: verb, Action: action, Options: &ListRequestOptions{}})
				require.NoError(t, err)
				if resource == "dashboards" {
					require.Empty(t, result.Folders)
				} else {
					require.ElementsMatch(t, []string{"", "general"}, result.Folders)
				}
			})
		}
	}
}
