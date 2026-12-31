package common

import (
	"testing"

	authzv1 "github.com/grafana/authlib/authz/proto/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	iamv0alpha1 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
)

func TestResourceInfoResourceIdent_FolderScope(t *testing.T) {
	tests := []struct {
		desc   string
		name   string
		folder string
		want   string
	}{
		{desc: "concrete folder scope", folder: "f1", want: "folder:f1"},
		{desc: "wildcard folder scope", folder: "*", want: ""},
		{desc: "explicit wildcard name", name: "*", folder: "f1", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			t.Run("Check", func(t *testing.T) {
				info := NewResourceInfoFromCheck(&authzv1.CheckRequest{
					Verb:     utils.VerbGet,
					Group:    folders.GROUP,
					Resource: folders.RESOURCE,
					Name:     tt.name,
					Folder:   tt.folder,
				})
				require.Equal(t, tt.want, info.ResourceIdent(), tt.desc)
			})

			t.Run("BatchCheck", func(t *testing.T) {
				info := NewResourceInfoFromBatchCheckItem(&authzv1.BatchCheckItem{
					Verb:     utils.VerbGet,
					Group:    folders.GROUP,
					Resource: folders.RESOURCE,
					Name:     tt.name,
					Folder:   tt.folder,
				})
				require.Equal(t, tt.want, info.ResourceIdent(), tt.desc)
			})
		})
	}
}

func TestNewResourceInfoFromCheck_FolderCreateUnderParentUsesParentForPermissionTarget(t *testing.T) {
	parentUID := "dfjngc949fr40e"
	r := &authzv1.CheckRequest{
		Verb:      utils.VerbCreate,
		Group:     folders.FolderResourceInfo.GroupResource().Group,
		Resource:  folders.FolderResourceInfo.GroupResource().Resource,
		Namespace: "default",
		Name:      "",
		Folder:    parentUID,
	}
	info := NewResourceInfoFromCheck(r)
	require.Equal(t, parentUID, info.name)
	require.Empty(t, info.folder)
	require.Equal(t, NewTypedIdent(TypeFolder, parentUID), info.ResourceIdent())
}

// TestResourceInfoIsValidRelation_TypedResources locks the per-type relation sets to the
// OpenFGA model. The List/Check/BatchCheck paths gate their per-object ListObjects/Check on
// IsValidRelation, so an inaccurate set makes the server issue a relation OpenFGA rejects
// (e.g. user#create). The `false` rows are the ones that matter.
func TestResourceInfoIsValidRelation_TypedResources(t *testing.T) {
	listReq := func(group, resource string) *authzv1.ListRequest {
		return &authzv1.ListRequest{Group: group, Resource: resource}
	}

	type relCase struct {
		relation string
		valid    bool
	}

	tests := []struct {
		name     string
		group    string
		resource string
		cases    []relCase
	}{
		{
			name:     "team",
			group:    iamv0alpha1.TeamResourceInfo.GroupResource().Group,
			resource: iamv0alpha1.TeamResourceInfo.GroupResource().Resource,
			cases: []relCase{
				{RelationGet, true},
				// teams have no per-object create; creation is governed by the group_resource.
				{RelationCreate, false},
				{RelationUpdate, true},
				{RelationDelete, true},
				{RelationGetPermissions, true},
				{RelationSetPermissions, true},
				{RelationSubresourceGet, true},
				{RelationSubresourceCreate, true},
				{RelationSubresourceGetPermissions, false},
				{RelationSubresourceSetPermissions, false},
			},
		},
		{
			name:     "user",
			group:    iamv0alpha1.UserResourceInfo.GroupResource().Group,
			resource: iamv0alpha1.UserResourceInfo.GroupResource().Resource,
			cases: []relCase{
				{RelationGet, true},
				{RelationCreate, false},
				{RelationUpdate, true},
				{RelationDelete, true},
				{RelationGetPermissions, true},
				{RelationSetPermissions, true},
				{RelationSubresourceGet, true},
				{RelationSubresourceGetPermissions, false},
			},
		},
		{
			name:     "service-account",
			group:    iamv0alpha1.ServiceAccountResourceInfo.GroupResource().Group,
			resource: iamv0alpha1.ServiceAccountResourceInfo.GroupResource().Resource,
			cases: []relCase{
				{RelationGet, true},
				{RelationCreate, false},
				{RelationUpdate, true},
				{RelationDelete, true},
				{RelationGetPermissions, true},
				{RelationSetPermissions, true},
				{RelationSubresourceGet, true},
				{RelationSubresourceGetPermissions, false},
			},
		},
		{
			name:     "folder",
			group:    folders.FolderResourceInfo.GroupResource().Group,
			resource: folders.FolderResourceInfo.GroupResource().Resource,
			cases: []relCase{
				{RelationGet, true},
				{RelationCreate, true},
				{RelationGetPermissions, true},
				{RelationSubresourceGetPermissions, true},
				{RelationSubresourceSetPermissions, true},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := NewResourceInfoFromList(listReq(tt.group, tt.resource))
			require.Equal(t, tt.name, info.Type())
			for _, c := range tt.cases {
				assert.Equalf(t, c.valid, info.IsValidRelation(c.relation),
					"%s: relation %q expected valid=%v", tt.name, c.relation, c.valid)
			}
		})
	}
}

func TestResourceInfoIsValidRelation_GenericResource(t *testing.T) {
	base := NewResourceInfoFromList(&authzv1.ListRequest{
		Group:    "loki.datasource.grafana.app",
		Resource: "datasources",
	})
	query := NewResourceInfoFromCheck(&authzv1.CheckRequest{
		Verb:        utils.VerbCreate,
		Group:       "loki.datasource.grafana.app",
		Resource:    "datasources",
		Subresource: "query",
		Name:        "ds-1",
	})

	require.Equal(t, TypeResource, base.Type())
	assert.False(t, base.IsValidRelation(RelationCreate))
	assert.True(t, query.IsValidRelation(RelationCreate))
}

func TestNewResourceInfoFromCheck_FolderCreateAtRootUsesGeneral(t *testing.T) {
	r := &authzv1.CheckRequest{
		Verb:      utils.VerbCreate,
		Group:     folders.FolderResourceInfo.GroupResource().Group,
		Resource:  folders.FolderResourceInfo.GroupResource().Resource,
		Namespace: "default",
		Name:      "",
		Folder:    "",
	}
	info := NewResourceInfoFromCheck(r)
	require.Equal(t, accesscontrol.GeneralFolderUID, info.name)
	require.Equal(t, NewTypedIdent(TypeFolder, accesscontrol.GeneralFolderUID), info.ResourceIdent())
}

func TestRootFolderSentinels(t *testing.T) {
	for _, verb := range []string{utils.VerbCreate, utils.VerbGet, utils.VerbUpdate, utils.VerbDelete} {
		for _, resource := range []string{"folders", "dashboards"} {
			t.Run(resource+"/"+verb, func(t *testing.T) {
				group := "dashboard.grafana.app"
				if resource == "folders" {
					group = "folder.grafana.app"
				}
				legacy := NewResourceInfoFromCheck(&authzv1.CheckRequest{Group: group, Resource: resource, Verb: verb})
				canonical := NewResourceInfoFromCheck(&authzv1.CheckRequest{Group: group, Resource: resource, Verb: verb, Folder: "general"})
				require.Equal(t, legacy, canonical)
				batch := NewResourceInfoFromBatchCheckItem(&authzv1.BatchCheckItem{Group: group, Resource: resource, Verb: verb, Folder: "general"})
				require.Equal(t, legacy, batch)
			})
		}
	}
}

func TestRootScopedResourcesPreserveFolderPermissionTarget(t *testing.T) {
	for _, resource := range []string{"variables", "librarypanels", "notebooks"} {
		for _, verb := range []string{utils.VerbCreate, utils.VerbGet, utils.VerbUpdate, utils.VerbDelete} {
			for _, parent := range []string{"", "general", "parent"} {
				t.Run(resource+"/"+verb+"/"+parent, func(t *testing.T) {
					expected := parent
					if expected == "" {
						expected = "general"
					}
					info := NewResourceInfoFromCheck(&authzv1.CheckRequest{Group: "dashboard.grafana.app", Resource: resource, Name: "resource", Verb: verb, Folder: parent})
					require.Equal(t, NewFolderIdent(expected), info.FolderIdent())
					batch := NewResourceInfoFromBatchCheckItem(&authzv1.BatchCheckItem{Group: "dashboard.grafana.app", Resource: resource, Name: "resource", Verb: verb, Folder: parent})
					require.Equal(t, info, batch)
					list := NewResourceInfoFromList(&authzv1.ListRequest{Group: "dashboard.grafana.app", Resource: resource})
					require.Empty(t, list.FolderIdent())
				})
			}
		}
	}
}

func TestDatasourceAuthorizationUsesSharedIdentity(t *testing.T) {
	for _, sub := range []string{"", "query", "caching"} {
		req := &authzv1.CheckRequest{Group: "loki.datasource.grafana.app", Resource: "datasources", Name: "ds1", Subresource: sub}
		info := NewResourceInfoFromCheck(req)
		expected := "datasource.grafana.app/datasources"
		if sub != "" {
			expected += "/" + sub
		}
		assert.Equal(t, expected, info.GroupResource())
		assert.Equal(t, "resource:"+expected+"/ds1", info.ResourceIdent())
		assert.Equal(t, "loki.datasource.grafana.app", req.Group)
		assert.Equal(t, expected, NewResourceInfoFromList(&authzv1.ListRequest{Group: req.Group, Resource: req.Resource, Subresource: sub}).GroupResource())
		assert.Equal(t, info.ResourceIdent(), NewResourceInfoFromBatchCheckItem(&authzv1.BatchCheckItem{Group: req.Group, Resource: req.Resource, Subresource: sub, Name: req.Name}).ResourceIdent())
	}
}

func TestDatasourceQueryAliases(t *testing.T) {
	for _, group := range []string{"query.grafana.app", "datasource.grafana.app"} {
		req := &authzv1.CheckRequest{Group: group, Resource: "query", Verb: "create", Name: "ds1"}
		info := NewResourceInfoFromCheck(req)
		assert.Equal(t, "resource:datasource.grafana.app/datasources/query/ds1", info.ResourceIdent())
		assert.Equal(t, "datasource.grafana.app/datasources/query", NewResourceInfoFromList(&authzv1.ListRequest{Group: group, Resource: "query", Verb: "create"}).GroupResource())
		assert.Equal(t, info.ResourceIdent(), NewResourceInfoFromBatchCheckItem(&authzv1.BatchCheckItem{Group: group, Resource: "query", Verb: "create", Name: "ds1"}).ResourceIdent())
	}
}
