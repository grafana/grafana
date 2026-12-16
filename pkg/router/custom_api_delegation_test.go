package router

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/grafana/authlib/authn"
	authlibtypes "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana-plugin-sdk-go/v3/auth"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	v3plugin "github.com/grafana/grafana-plugin-sdk-go/v3/plugin"
	v3grpcplugin "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/v3/httpadapter"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
	"github.com/grafana/grafana/apps/custom/pkg/manifests"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/plugins"
	v3 "github.com/grafana/grafana/pkg/plugins/backendplugin/v3"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
)

const testDelegatePlugin = "test-delegate-app"

// fakeDelegatePlugin is the plugin a CustomAPI delegates to, served over gRPC
// in this process: it stamps the objects it creates, refuses a forbidden
// title, and answers its summary route.
type fakeDelegatePlugin struct {
	pluginproto.UnimplementedAdmissionServiceServer

	mu      sync.Mutex
	reviews []string
	routes  []string
}

func (p *fakeDelegatePlugin) AdmissionReview(_ context.Context, req *pluginproto.AdmissionReviewRequest) (*pluginproto.AdmissionReviewResponse, error) {
	p.mu.Lock()
	p.reviews = append(p.reviews, fmt.Sprintf("%s %s/%s", req.GetOperation(), req.GetKind().GetGroup(), req.GetKind().GetKind()))
	p.mu.Unlock()

	var obj map[string]any
	raw := req.GetObjectBytes()
	if req.GetOperation() == pluginproto.AdmissionReviewRequest_OPERATION_DELETE {
		raw = req.GetOldObjectBytes()
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, err
	}
	spec, _ := obj["spec"].(map[string]any)
	if spec["title"] == "forbidden" {
		return pluginproto.AdmissionReviewResponse_builder{
			Allowed: proto.Bool(false),
			Error: pluginproto.StatusResult_builder{
				Message: proto.String("the plugin refuses forbidden titles"),
				Code:    proto.Int32(http.StatusUnprocessableEntity),
			}.Build(),
		}.Build(), nil
	}
	if req.GetOperation() != pluginproto.AdmissionReviewRequest_OPERATION_CREATE {
		return pluginproto.AdmissionReviewResponse_builder{Allowed: proto.Bool(true)}.Build(), nil
	}
	spec["stamp"] = "from-plugin"
	mutated, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	return pluginproto.AdmissionReviewResponse_builder{Allowed: proto.Bool(true), ObjectBytes: mutated}.Build(), nil
}

func (p *fakeDelegatePlugin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	info, _ := httpadapter.RouteInfoFromContext(r.Context())
	p.mu.Lock()
	p.routes = append(p.routes, r.Method+" "+info.Path)
	p.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"plugin": testDelegatePlugin, "namespace": info.Namespace})
}

func (p *fakeDelegatePlugin) client(t *testing.T) v3grpcplugin.Client {
	t.Helper()
	client, stop, err := v3grpcplugin.NewInProcessClient(v3plugin.Handlers{
		Admission:    p,
		RouteHandler: httpadapter.NewServer(p),
	}, v3grpcplugin.ServiceOptions{
		Authentication: auth.Settings{InsecureSkipAuthentication: true},
	})
	require.NoError(t, err)
	t.Cleanup(stop)
	return client
}

// delegatedDefinitions are an inventory API owned by testDelegatePlugin, with
// a widgets kind the plugin admits and a summary route it serves.
func delegatedDefinitions(namespace string) manifests.Definitions {
	plugin := testDelegatePlugin
	api := testCustomAPI(namespace, "inventory")
	api.Spec.Plugin = &plugin
	widgets := testCustomKind(namespace, "inventory", "Widget", "widgets")
	widgets.Spec.Versions[0].Schema["properties"].(map[string]any)["stamp"] = map[string]any{"type": "string"}
	widgets.Spec.Admission = &customv0alpha1.CustomKindKindAdmission{
		Create: new(customv0alpha1.CustomKindAdmissionHookMutate),
		Update: new(customv0alpha1.CustomKindAdmissionHookValidate),
		Delete: new(customv0alpha1.CustomKindAdmissionHookValidate),
	}
	return manifests.Definitions{
		APIs:  []customv0alpha1.CustomAPI{api},
		Kinds: []customv0alpha1.CustomKind{widgets},
		Routes: []customv0alpha1.CustomRoutes{{
			ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: manifests.RoutesName("inventory", manifests.Version)},
			Spec: customv0alpha1.CustomRoutesSpec{
				Api: "inventory", Version: manifests.Version,
				Paths: map[string]any{manifests.NamespacePathPrefix + "summary": map[string]any{
					"get": map[string]any{"responses": map[string]any{"200": map[string]any{"description": "OK"}}},
				}},
			},
		}},
	}
}

func delegatedGroup(t *testing.T, delegates PluginClientProvider) Backend {
	t.Helper()
	cfg := setting.NewCfg()
	c, err := newStoredCustomAPIs(PluginDependencies{
		Unified:            newTestUnifiedStorage(t),
		AccessClient:       authlibtypes.FixedAccessClient(true),
		Features:           featuremgmt.WithFeatures(),
		Cfg:                cfg,
		CustomAPIDelegates: delegates,
	}, defaultCustomAPIsTTL)
	require.NoError(t, err)
	c.read = func(_ context.Context, namespace string) (manifests.Definitions, error) {
		return delegatedDefinitions(namespace), nil
	}
	backends, err := c.Backends(t.Context(), "stacks-1")
	require.NoError(t, err)
	require.Len(t, backends, 1)
	return backends[0]
}

// serveCustomAPIOverHTTP is serveCustomAPI over a real connection, which a
// route needs: the API server only lets a handler flush a writer that can.
func serveCustomAPIOverHTTP(t *testing.T, backend Backend, user identity.Requester, method, path string) (int, string) {
	t.Helper()
	h, err := backend.Load(t.Context())
	require.NoError(t, err)
	if d, ok := h.(destroyer); ok {
		t.Cleanup(d.Destroy)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info, err := utils.NewRequestInfo(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		h.ServeHTTP(w, r.WithContext(request.WithRequestInfo(identity.WithRequester(r.Context(), user), info)))
	}))
	t.Cleanup(srv.Close)
	req, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, nil)
	require.NoError(t, err)
	res, err := srv.Client().Do(req)
	require.NoError(t, err)
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	return res.StatusCode, string(body)
}

func widgetBody(name, title string) map[string]any {
	return map[string]any{
		"apiVersion": manifests.GroupName("inventory", "stacks-1") + "/" + manifests.Version, "kind": "Widget",
		"metadata": map[string]any{"name": name},
		"spec":     map[string]any{"title": title},
	}
}

func TestCustomAPIDelegatesHooksAndRoutesToItsPlugin(t *testing.T) {
	plugin := &fakeDelegatePlugin{}
	client := plugin.client(t)
	var asked []string
	group := delegatedGroup(t, func(_ context.Context, id string) (plugins.Client, v3grpcplugin.Client, error) {
		asked = append(asked, id)
		return nil, client, nil
	})
	editor := &identity.StaticRequester{Type: authlibtypes.TypeUser, UserID: 2, UserUID: "editor", OrgID: 1, OrgRole: authlibtypes.RoleEditor, Namespace: "stacks-1"}
	base := fmt.Sprintf("/apis/%s/%s/namespaces/stacks-1/", manifests.GroupName("inventory", "stacks-1"), manifests.Version)

	rec := serveCustomAPI(t, group, editor, http.MethodPost, base+"widgets", widgetBody("first", "first"))
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var widget unstructured.Unstructured
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &widget.Object))
	stamp, _, _ := unstructured.NestedString(widget.Object, "spec", "stamp")
	require.Equal(t, "from-plugin", stamp, "the plugin's mutation is stored")

	rec = serveCustomAPI(t, group, editor, http.MethodPost, base+"widgets", widgetBody("second", "forbidden"))
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "the plugin refuses forbidden titles")

	require.NoError(t, unstructured.SetNestedField(widget.Object, "forbidden", "spec", "title"))
	rec = serveCustomAPI(t, group, editor, http.MethodPut, base+"widgets/first", widget.Object)
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "the plugin refuses forbidden titles", "validation runs without a mutation hook on update")

	rec = serveCustomAPI(t, group, editor, http.MethodDelete, base+"widgets/first", nil)
	require.Equal(t, http.StatusOK, rec.Code, "delete reviews the old object, which the rejected update left unchanged: %s", rec.Body.String())

	code, body := serveCustomAPIOverHTTP(t, group, editor, http.MethodGet, base+"summary")
	require.Equal(t, http.StatusOK, code, body)
	require.JSONEq(t, `{"plugin":"test-delegate-app","namespace":"stacks-1"}`, body)

	require.Contains(t, asked, testDelegatePlugin, "the clients are those of the API's plugin")
	plugin.mu.Lock()
	defer plugin.mu.Unlock()
	require.Equal(t, []string{
		"OPERATION_CREATE inventory.stacks-1.x.grafana.app/Widget",
		"OPERATION_CREATE inventory.stacks-1.x.grafana.app/Widget",
		"OPERATION_UPDATE inventory.stacks-1.x.grafana.app/Widget",
		"OPERATION_DELETE inventory.stacks-1.x.grafana.app/Widget",
	}, plugin.reviews)
	require.Equal(t, []string{"GET summary"}, plugin.routes)
}

func TestCustomAPIWithAnUnreachablePluginFailsItsHooks(t *testing.T) {
	// The standalone router has no delegate clients yet.
	group := delegatedGroup(t, nil)
	editor := &identity.StaticRequester{Type: authlibtypes.TypeUser, UserID: 2, UserUID: "editor", OrgID: 1, OrgRole: authlibtypes.RoleEditor, Namespace: "stacks-1"}
	base := fmt.Sprintf("/apis/%s/%s/namespaces/stacks-1/", manifests.GroupName("inventory", "stacks-1"), manifests.Version)

	rec := serveCustomAPI(t, group, editor, http.MethodPost, base+"widgets", widgetBody("first", "first"))
	require.Equal(t, http.StatusServiceUnavailable, rec.Code, "a write never skips its hooks: %s", rec.Body.String())

	code, body := serveCustomAPIOverHTTP(t, group, editor, http.MethodGet, base+"summary")
	require.Equal(t, http.StatusServiceUnavailable, code, body)

	rec = serveCustomAPI(t, group, editor, http.MethodGet, base+"widgets", nil)
	require.Equal(t, http.StatusOK, rec.Code, "stored objects are still read: %s", rec.Body.String())
}

func TestCustomAPIDelegatedRouteAuthorization(t *testing.T) {
	plugin := &fakeDelegatePlugin{}
	client := plugin.client(t)
	group := delegatedGroup(t, func(context.Context, string) (plugins.Client, v3grpcplugin.Client, error) {
		return nil, client, nil
	})
	path := fmt.Sprintf("/apis/%s/%s/namespaces/stacks-1/summary", manifests.GroupName("inventory", "stacks-1"), manifests.Version)
	for _, tc := range []struct {
		name      string
		plugin    string
		identity  authlibtypes.IdentityType
		namespace string
		want      int
	}{
		{"owner", testDelegatePlugin, authlibtypes.TypeAccessPolicy, "stacks-1", http.StatusOK},
		{"other plugin", "other-app", authlibtypes.TypeAccessPolicy, "stacks-1", http.StatusForbidden},
		{"owner in another namespace", testDelegatePlugin, authlibtypes.TypeAccessPolicy, "stacks-2", http.StatusForbidden},
		{"owner on behalf of a user without a delegated grant", testDelegatePlugin, authlibtypes.TypeUser, "stacks-1", http.StatusForbidden},
		{"owner on behalf of a service account without a delegated grant", testDelegatePlugin, authlibtypes.TypeServiceAccount, "stacks-1", http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &identity.StaticRequester{
				Type: tc.identity, UserUID: "caller", OrgID: 1, OrgRole: authlibtypes.RoleViewer, Namespace: tc.namespace,
				AccessToken: "verified-token",
				AccessTokenClaims: &authn.Claims[authn.AccessTokenClaims]{Rest: authn.AccessTokenClaims{
					ServiceIdentity: v3.LocalServiceIdentity(tc.plugin),
				}},
			}
			code, body := serveCustomAPIOverHTTP(t, group, caller, http.MethodGet, path)
			require.Equal(t, tc.want, code, body)
		})
	}
	plugin.mu.Lock()
	defer plugin.mu.Unlock()
	require.Equal(t, []string{"GET summary"}, plugin.routes, "only the owner's request reaches the plugin")
}
