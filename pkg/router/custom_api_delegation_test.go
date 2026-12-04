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

	authlibtypes "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	appclientv3 "github.com/grafana/grafana-app-sdk/plugin/client/v3"
	pluginv3 "github.com/grafana/grafana-app-sdk/plugin/genproto/grafana/plugin/v3"
	appgrpcplugin "github.com/grafana/grafana-app-sdk/plugin/grpcplugin"
	"github.com/grafana/grafana-app-sdk/plugin/httpadapter"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
	"github.com/grafana/grafana/apps/custom/pkg/manifests"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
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
	pluginv3.UnimplementedAdmissionServiceServer

	mu      sync.Mutex
	reviews []string
	routes  []string
}

func (p *fakeDelegatePlugin) AdmissionReview(_ context.Context, req *pluginv3.AdmissionReviewRequest) (*pluginv3.AdmissionReviewResponse, error) {
	p.mu.Lock()
	p.reviews = append(p.reviews, fmt.Sprintf("%s %s/%s", req.GetOperation(), req.GetKind().GetGroup(), req.GetKind().GetKind()))
	p.mu.Unlock()

	var obj map[string]any
	raw := req.GetObjectBytes()
	if req.GetOperation() == pluginv3.AdmissionReviewRequest_OPERATION_DELETE {
		raw = req.GetOldObjectBytes()
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, err
	}
	spec, _ := obj["spec"].(map[string]any)
	if spec["title"] == "forbidden" {
		return pluginv3.AdmissionReviewResponse_builder{
			Allowed: proto.Bool(false),
			Error: pluginv3.StatusResult_builder{
				Message: proto.String("the plugin refuses forbidden titles"),
				Code:    proto.Int32(http.StatusUnprocessableEntity),
			}.Build(),
		}.Build(), nil
	}
	if req.GetOperation() != pluginv3.AdmissionReviewRequest_OPERATION_CREATE {
		return pluginv3.AdmissionReviewResponse_builder{Allowed: proto.Bool(true)}.Build(), nil
	}
	spec["stamp"] = "from-plugin"
	mutated, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	return pluginv3.AdmissionReviewResponse_builder{Allowed: proto.Bool(true), ObjectBytes: mutated}.Build(), nil
}

func (p *fakeDelegatePlugin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	info, _ := httpadapter.RouteInfoFromContext(r.Context())
	p.mu.Lock()
	p.routes = append(p.routes, r.Method+" "+info.Path)
	p.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"plugin": testDelegatePlugin, "namespace": info.Namespace})
}

func (p *fakeDelegatePlugin) client(t *testing.T) appclientv3.Client {
	t.Helper()
	client, stop, err := v3.NewInProcessClient(appgrpcplugin.ServeOpts{
		AdmissionServer:            p,
		RouteServer:                httpadapter.NewServer(p),
		InsecureSkipAuthentication: true,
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
		Validation: []customv0alpha1.CustomKindAdmissionOperation{customv0alpha1.CustomKindAdmissionOperationCREATE, customv0alpha1.CustomKindAdmissionOperationUPDATE, customv0alpha1.CustomKindAdmissionOperationDELETE},
		Mutation:   []customv0alpha1.CustomKindAdmissionOperation{customv0alpha1.CustomKindAdmissionOperationCREATE},
	}
	return manifests.Definitions{
		APIs:  []customv0alpha1.CustomAPI{api},
		Kinds: []customv0alpha1.CustomKind{widgets},
		Routes: []customv0alpha1.CustomRoute{{
			ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: manifests.RouteName("summary", "inventory")},
			Spec: customv0alpha1.CustomRouteSpec{
				Api: "inventory", Path: "summary",
				Methods: []customv0alpha1.CustomRouteRouteMethod{customv0alpha1.CustomRouteRouteMethodGET},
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
		h.ServeHTTP(w, r.WithContext(identity.WithRequester(r.Context(), user)))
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
	group := delegatedGroup(t, func(_ context.Context, id string) (plugins.Client, appclientv3.Client, error) {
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
