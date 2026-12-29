package pluginroute

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana-plugin-sdk-go/v3/routes"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/baasbridge" //nolint:staticcheck
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/kube-openapi/pkg/spec3"
)

type recordingAccessClient struct {
	allowed bool
	err     error
	checks  []authlib.CheckRequest
	folders []string
}

func (c *recordingAccessClient) Check(_ context.Context, _ authlib.AuthInfo, req authlib.CheckRequest, folder string) (authlib.CheckResponse, error) {
	c.checks = append(c.checks, req)
	c.folders = append(c.folders, folder)
	return authlib.CheckResponse{Allowed: c.allowed}, c.err
}

// A route's declared access check runs before the plugin is called, filled in
// from the request.
func TestRouteHandlerDeclaredAccess(t *testing.T) {
	gv := schema.GroupVersion{Group: "example.ext.grafana.app", Version: "v1alpha1"}
	parent := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": gv.String(), "kind": "TestKind",
		"metadata": map[string]any{
			"name": "thing-1", "namespace": "org-2",
			"annotations": map[string]any{utils.AnnoKeyFolder: "folder-a"},
		},
	}}
	kindRoute := func(check authlib.CheckRequest) routes.Route {
		return routes.Route{
			Declared: "/namespaces/{namespace}/testkinds/{name}/reload", Namespaced: true, Subresource: "reload",
			Kind:       &manifest.KindDefinition{Resource: "testkinds"},
			KindName:   "TestKind",
			Operations: spec3.PathProps{Post: &spec3.Operation{}, Get: &spec3.Operation{}},
			Authz:      map[string]authlib.CheckRequest{http.MethodPost: check, http.MethodGet: check},
		}
	}
	versionRoute := routes.Route{
		Declared: "/namespaces/{namespace}/report", Namespaced: true,
		Operations: spec3.PathProps{Get: &spec3.Operation{}},
		Authz:      map[string]authlib.CheckRequest{http.MethodGet: {Resource: "reports", Verb: "list"}},
	}

	serve := func(t *testing.T, access authlib.AccessChecker, route routes.Route, method string, verb string) (*httptest.ResponseRecorder, *fakeRouteClient) {
		t.Helper()
		client := &fakeRouteClient{}
		b := &manifestBuilder{group: manifest.GroupDefinition{Group: gv.Group}, clientV3: client, getter: (&recordingGetter{obj: parent}).get, accessClient: access}
		req := httptest.NewRequest(method, "/x", nil)
		ctx := identity.WithRequester(req.Context(), &identity.StaticRequester{Type: authlib.TypeUser, UserID: 1, OrgID: 2, Namespace: "org-2"})
		if verb != "" {
			ctx = request.WithRequestInfo(ctx, &request.RequestInfo{Verb: verb})
		}
		req = withPathValues(req.WithContext(ctx), namespaceParameter, "org-2", nameParameter, "thing-1")
		rec := httptest.NewRecorder()
		b.routeHandler(gv, route).ServeHTTP(rec, req)
		return rec, client
	}

	t.Run("a check on the parent's resource names the parent and its folder", func(t *testing.T) {
		access := &recordingAccessClient{allowed: true}
		_, client := serve(t, access, kindRoute(authlib.CheckRequest{Resource: "testkinds", Subresource: "reload", Verb: "create"}), http.MethodPost, "create")
		require.NotNil(t, client.req, "the plugin is called")
		require.Equal(t, []authlib.CheckRequest{{
			Group: gv.Group, Resource: "testkinds", Subresource: "reload",
			Namespace: "org-2", Name: "thing-1", Verb: "create",
		}}, access.checks)
		require.Equal(t, []string{"folder-a"}, access.folders)
	})

	t.Run("a subresource declared on the operation is checked", func(t *testing.T) {
		route := kindRoute(authlib.CheckRequest{Resource: "testkinds", Verb: "create"})
		post := &spec3.Operation{}
		post.AddExtension(authzSubresourceExtension, "reload")
		route.Operations.Post = post
		access := &recordingAccessClient{allowed: true}
		serve(t, access, route, http.MethodPost, "create")
		require.Equal(t, []authlib.CheckRequest{{
			Group: gv.Group, Resource: "testkinds", Subresource: "reload",
			Namespace: "org-2", Name: "thing-1", Verb: "create",
		}}, access.checks)
	})

	t.Run("a check on another resource does not name the parent", func(t *testing.T) {
		access := &recordingAccessClient{allowed: true}
		serve(t, access, kindRoute(authlib.CheckRequest{Resource: "reports", Verb: "get"}), http.MethodPost, "create")
		require.Equal(t, []authlib.CheckRequest{{Group: gv.Group, Resource: "reports", Namespace: "org-2", Verb: "get"}}, access.checks)
		require.Equal(t, []string{""}, access.folders)
	})

	t.Run("a version route is checked too", func(t *testing.T) {
		access := &recordingAccessClient{allowed: true}
		_, client := serve(t, access, versionRoute, http.MethodGet, "get")
		require.NotNil(t, client.req)
		require.Equal(t, []authlib.CheckRequest{{Group: gv.Group, Resource: "reports", Namespace: "org-2", Verb: "list"}}, access.checks)
		require.True(t, baasbridge.DeclaredAccessChecked(client.ctx), "the plugin is told the route was authorized") //nolint:staticcheck
	})

	t.Run("HEAD gets the GET operation's check", func(t *testing.T) {
		withHead := versionRoute
		withHead.Operations.Head = &spec3.Operation{}
		for name, route := range map[string]routes.Route{
			"served by the GET operation":         versionRoute,
			"declared without a check of its own": withHead,
		} {
			access := &recordingAccessClient{allowed: false}
			rec, client := serve(t, access, route, http.MethodHead, "get")
			require.Equal(t, http.StatusForbidden, rec.Code, name)
			require.Nil(t, client.req, name)
			require.Len(t, access.checks, 1, name)
		}
	})

	t.Run("a denied check stops the request", func(t *testing.T) {
		access := &recordingAccessClient{allowed: false}
		rec, client := serve(t, access, kindRoute(authlib.CheckRequest{Resource: "testkinds", Verb: "create"}), http.MethodPost, "create")
		require.Equal(t, http.StatusForbidden, rec.Code)
		require.Contains(t, rec.Body.String(), "create testkinds is not allowed")
		require.Nil(t, client.req, "the plugin is never called")
	})

	t.Run("a failing check is an error, not an allow", func(t *testing.T) {
		access := &recordingAccessClient{allowed: true, err: errors.New("authz unavailable")}
		rec, client := serve(t, access, versionRoute, http.MethodGet, "get")
		require.Equal(t, http.StatusInternalServerError, rec.Code)
		require.Nil(t, client.req)
	})

	t.Run("a declared check without an access client is refused", func(t *testing.T) {
		rec, client := serve(t, nil, versionRoute, http.MethodGet, "get")
		require.Equal(t, http.StatusForbidden, rec.Code)
		require.Contains(t, rec.Body.String(), "no access client is configured")
		require.Nil(t, client.req)
	})

	// The verb comes from the manifest, so how the route is called cannot
	// change which permission it checks: the query string and the path's shape
	// change the API server's verb for the request, not the route's.
	t.Run("the check does not depend on how the route is called", func(t *testing.T) {
		get := &spec3.Operation{}
		get.AddExtension(routes.ExtensionAuthzResource, "reports")
		parsed, problems := routes.Parse(manifest.GroupDefinition{
			Group: "example.ext.grafana.app",
			Versions: []manifest.VersionDefinition{{
				Name:    "v1alpha1",
				OpenAPI: manifest.VersionOpenAPI{Paths: map[string]spec3.PathProps{"/namespaces/{namespace}/report": {Get: get}}},
			}},
		}, "v1alpha1", routeOptions)
		require.Empty(t, problems)
		require.Len(t, parsed, 1)

		for verb, target := range map[string]string{
			"list":  "/report",
			"watch": "/report?watch=true",
			"get":   "/report/abc",
		} {
			access := &recordingAccessClient{allowed: true}
			client := &fakeRouteClient{}
			b := &manifestBuilder{group: manifest.GroupDefinition{Group: gv.Group}, clientV3: client, accessClient: access}
			req := httptest.NewRequest(http.MethodGet, target, nil)
			ctx := identity.WithRequester(req.Context(), &identity.StaticRequester{Type: authlib.TypeUser, UserID: 1, OrgID: 2, Namespace: "org-2"})
			ctx = request.WithRequestInfo(ctx, &request.RequestInfo{Verb: verb})
			req = withPathValues(req.WithContext(ctx), namespaceParameter, "org-2")
			b.routeHandler(gv, parsed[0]).ServeHTTP(httptest.NewRecorder(), req)
			require.Equal(t, []authlib.CheckRequest{{Group: gv.Group, Resource: "reports", Namespace: "org-2", Verb: "get"}}, access.checks,
				"called as %s, the declared GET is still checked as get", target)
		}
	})

	t.Run("a request without an identity is refused", func(t *testing.T) {
		access := &recordingAccessClient{allowed: true}
		client := &fakeRouteClient{}
		b := &manifestBuilder{group: manifest.GroupDefinition{Group: gv.Group}, clientV3: client, accessClient: access}
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req = withPathValues(req.WithContext(request.WithRequestInfo(req.Context(), &request.RequestInfo{Verb: "get"})),
			namespaceParameter, "org-2")
		rec := httptest.NewRecorder()
		b.routeHandler(gv, versionRoute).ServeHTTP(rec, req)
		require.Equal(t, http.StatusUnauthorized, rec.Code)
		require.Nil(t, client.req)
		require.Empty(t, access.checks)
	})

	t.Run("a route without a declared check needs no access client", func(t *testing.T) {
		_, client := serve(t, nil, testVersionRoute, http.MethodGet, "get")
		require.NotNil(t, client.req)
		require.False(t, baasbridge.DeclaredAccessChecked(client.ctx), "the plugin authorizes the route itself") //nolint:staticcheck
	})
}
