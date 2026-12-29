package rbac_test

import (
	"context"
	"testing"

	authzv1 "github.com/grafana/authlib/authz/proto/v1"
	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/authz/rbac"
	"github.com/grafana/grafana/pkg/services/authz/rbac/store"
	"github.com/grafana/grafana/pkg/services/libraryelements"
)

type libraryPanelResourceClient struct {
	types.AccessClient
	server *rbac.Service
}

func (c libraryPanelResourceClient) Check(ctx context.Context, requester types.AuthInfo, req types.CheckRequest, folder string) (types.CheckResponse, error) {
	// Model the authenticated transport caller separately from the checked user.
	ctx = types.WithAuthInfo(ctx, &identity.StaticRequester{Type: types.TypeAccessPolicy, UserUID: "grafana", Namespace: "org-12"})
	res, err := c.server.Check(ctx, &authzv1.CheckRequest{Namespace: req.Namespace, Subject: requester.GetUID(), Group: req.Group, Resource: req.Resource, Verb: req.Verb, Name: req.Name, Folder: folder})
	if err != nil {
		return types.CheckResponse{}, err
	}
	return types.CheckResponse{Allowed: res.Allowed}, nil
}

func TestLibraryPanelResourceChecksWithoutLegacyResolver(t *testing.T) {
	parent := "parent"
	tree := []store.Folder{{UID: parent}, {UID: "child", ParentUID: &parent}, {UID: "sibling"}}
	for _, operation := range []struct{ verb, action string }{{"get", libraryelements.ActionLibraryPanelsRead}, {"update", libraryelements.ActionLibraryPanelsWrite}, {"delete", libraryelements.ActionLibraryPanelsDelete}} {
		for _, tc := range []struct {
			name, scope, folder, namespace string
			want, err                      bool
		}{
			{name: "direct panel", scope: "library.panels:uid:panel", folder: "child", want: true},
			{name: "different panel", scope: "library.panels:uid:other", folder: "child"},
			{name: "parent folder", scope: "folders:uid:child", folder: "child", want: true},
			{name: "inherited ancestor", scope: "folders:uid:parent", folder: "child", want: true},
			{name: "sibling denied", scope: "folders:uid:sibling", folder: "child"},
			{name: "root normalization", scope: "folders:uid:general", want: true},
			{name: "wrong namespace", scope: "library.panels:*", folder: "child", namespace: "org-13", err: true},
		} {
			t.Run(operation.verb+"/"+tc.name, func(t *testing.T) {
				s := rbac.NewTestService("checked-user", []accesscontrol.Permission{{Action: operation.action, Scope: tc.scope}}, tree)
				// Deliberately do not install any legacy scope resolvers.
				requester := &identity.StaticRequester{Type: types.TypeUser, UserUID: "checked-user", OrgID: 12, Namespace: "org-12"}
				namespace := tc.namespace
				if namespace == "" {
					namespace = "org-12"
				}
				allowed, err := libraryelements.CheckLibraryPanelAccess(t.Context(), libraryPanelResourceClient{server: s}, requester, namespace, operation.verb, "panel", tc.folder)
				if tc.err {
					require.Error(t, err)
				} else {
					require.NoError(t, err)
				}
				require.Equal(t, tc.want, allowed)
			})
		}
	}
}
