package custom

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	authnlib "github.com/grafana/authlib/authn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/kube-openapi/pkg/spec3"

	"github.com/grafana/grafana-plugin-sdk-go/v3/auth"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	sdkplugin "github.com/grafana/grafana-plugin-sdk-go/v3/plugin"
	v3grpcplugin "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
	"github.com/grafana/grafana-plugin-sdk-go/v3/routes"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
	"github.com/grafana/grafana/apps/custom/pkg/manifests"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/plugins"
	v3 "github.com/grafana/grafana/pkg/plugins/backendplugin/v3"
	"github.com/grafana/grafana/pkg/plugins/log"
	"github.com/grafana/grafana/pkg/plugins/manager/pluginfakes"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

const delegatePluginID = "test-delegate-app"

// TestIntegrationCustomAPIPluginDelegation shows a plugin owning a custom API:
// only the plugin defines it, and the router sends its kinds' admission hooks
// and its routes to the plugin.
func TestIntegrationCustomAPIPluginDelegation(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	// The plugin calls Grafana as its own access policy, with a token whose
	// service identity names it, as tokens from the plugin token exchange do.
	tokens := newTestTokenSigner(t)
	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
		AppModeProduction:    false,
		DisableAnonymous:     true,
		ExtJWTJWKSURL:        tokens.jwksURL,
		EnableFeatureToggles: []string{featuremgmt.FlagGrafanaUseRouterMiddleware},
		RouterSettings: map[string]string{
			"custom_apis_enabled": "true",
			"custom_apis_ttl":     "1s",
		},
	})
	t.Cleanup(func() { helper.Shutdown() })
	ctx := t.Context()
	helper.WaitForRouterGroup(customv0alpha1.APIGroup, "custom-apis")

	plugin := &fakeDelegatePlugin{}
	registerDelegatePlugin(t, helper, plugin)

	admin := helper.Org1.Admin
	namespace := helper.Namespacer(admin.Identity.GetOrgID())
	group := manifests.GroupName("inventory", namespace)
	widgets := schema.GroupVersionResource{Group: group, Version: manifests.Version, Resource: "widgets"}
	apisGVR := customv0alpha1.CustomAPIKind().GroupVersionResource()
	kindsGVR := customv0alpha1.CustomKindKind().GroupVersionResource()
	routesGVR := customv0alpha1.CustomRoutesKind().GroupVersionResource()

	asPlugin := tokens.client(t, helper, delegatePluginID, namespace)
	asOtherPlugin := tokens.client(t, helper, "other-app", namespace)
	asAdmin, err := dynamic.NewForConfig(admin.NewRestConfig())
	require.NoError(t, err)

	t.Run("only the plugin defines an API it owns", func(t *testing.T) {
		for name, client := range map[string]dynamic.Interface{"an admin": asAdmin, "another plugin": asOtherPlugin} {
			_, err := client.Resource(apisGVR).Namespace(namespace).Create(ctx, ownedAPIObject("inventory", delegatePluginID), metav1.CreateOptions{})
			require.True(t, apierrors.IsForbidden(err), "%s: got %v", name, err)
			assert.ErrorContains(t, err, `owned by plugin "test-delegate-app"`, name)
		}
	})

	t.Run("the plugin defines its API, kinds and routes", func(t *testing.T) {
		created, err := asPlugin.Resource(apisGVR).Namespace(namespace).Create(ctx, ownedAPIObject("inventory", delegatePluginID), metav1.CreateOptions{})
		require.NoError(t, err)
		meta, err := utils.MetaAccessor(created)
		require.NoError(t, err)
		assert.Equal(t, "access-policy:"+delegatePluginID, meta.GetCreatedBy())

		_, err = asPlugin.Resource(kindsGVR).Namespace(namespace).Create(ctx, hookedKindObject("inventory", "Widget", "widgets"), metav1.CreateOptions{})
		require.NoError(t, err)
		routes := customRoutesObject("inventory", map[string][]string{"summary": {"GET", "POST"}})
		summary := manifests.NamespacePathPrefix + "summary"
		require.NoError(t, unstructured.SetNestedField(routes.Object, "getSummary", "spec", "paths", summary, "get", "operationId"))
		require.NoError(t, unstructured.SetNestedField(routes.Object, "postSummary", "spec", "paths", summary, "post", "operationId"))
		require.NoError(t, unstructured.SetNestedMap(routes.Object, map[string]any{"200": map[string]any{"$ref": "#/components/responses/SummaryResponse"}}, "spec", "paths", summary, "get", "responses"))
		require.NoError(t, unstructured.SetNestedMap(routes.Object, map[string]any{"content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Summary"}}}}, "spec", "paths", summary, "post", "requestBody"))
		require.NoError(t, unstructured.SetNestedMap(routes.Object, map[string]any{
			"schemas":   map[string]any{"Summary": map[string]any{"type": "object", "properties": map[string]any{"count": map[string]any{"type": "integer"}}}},
			"responses": map[string]any{"SummaryResponse": map[string]any{"description": "Summary", "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Summary"}}}}},
			"examples":  map[string]any{"SummaryExample": map[string]any{"value": map[string]any{"count": int64(3)}}},
		}, "spec", "components"))
		_, err = asPlugin.Resource(routesGVR).Namespace(namespace).Create(ctx, routes, metav1.CreateOptions{})
		require.NoError(t, err)
	})

	t.Run("no one else changes them", func(t *testing.T) {
		_, err := asAdmin.Resource(routesGVR).Namespace(namespace).Get(ctx, "inventory.v0alpha1", metav1.GetOptions{})
		require.NoError(t, err, "the reader role includes routes")
		kind, err := asAdmin.Resource(kindsGVR).Namespace(namespace).Get(ctx, "inventory.widgets", metav1.GetOptions{})
		require.NoError(t, err, "anyone with the reader role reads them")
		require.NoError(t, unstructured.SetNestedField(kind.Object, true, "spec", "folderScoped"))
		_, err = asAdmin.Resource(kindsGVR).Namespace(namespace).Update(ctx, kind, metav1.UpdateOptions{})
		require.True(t, apierrors.IsForbidden(err), "got %v", err)

		err = asAdmin.Resource(routesGVR).Namespace(namespace).Delete(ctx, "inventory.v0alpha1", metav1.DeleteOptions{})
		require.True(t, apierrors.IsForbidden(err), "got %v", err)
		err = asAdmin.Resource(apisGVR).Namespace(namespace).Delete(ctx, "inventory", metav1.DeleteOptions{})
		require.True(t, apierrors.IsForbidden(err), "got %v", err)

		api, err := asPlugin.Resource(apisGVR).Namespace(namespace).Get(ctx, "inventory", metav1.GetOptions{})
		require.NoError(t, err)
		require.NoError(t, unstructured.SetNestedField(api.Object, "other-app", "spec", "plugin"))
		_, err = asPlugin.Resource(apisGVR).Namespace(namespace).Update(ctx, api, metav1.UpdateOptions{})
		assert.ErrorContains(t, err, "spec.plugin can't be changed", "not even by the plugin")
	})

	t.Run("an API without a plugin has no hooks or routes", func(t *testing.T) {
		plain := asAdmin.Resource(apisGVR).Namespace(namespace)
		_, err := plain.Create(ctx, customAPIObject("plain"), metav1.CreateOptions{})
		require.NoError(t, err)
		t.Cleanup(func() { _ = plain.Delete(context.WithoutCancel(ctx), "plain", metav1.DeleteOptions{}) })

		_, err = asAdmin.Resource(routesGVR).Namespace(namespace).Create(ctx, customRoutesObject("plain", map[string][]string{"summary": {"GET"}}), metav1.CreateOptions{})
		assert.ErrorContains(t, err, manifests.ErrRoutesNeedPlugin.Error())
		_, err = asAdmin.Resource(kindsGVR).Namespace(namespace).Create(ctx, hookedKindObject("plain", "Widget", "widgets"), metav1.CreateOptions{})
		assert.ErrorContains(t, err, "spec.admission needs a custom API with a plugin")
	})

	editor := helper.GetResourceClient(apis.ResourceClientArgs{User: helper.Org1.Editor, GVR: widgets})

	t.Run("the plugin admits the kind's objects", func(t *testing.T) {
		// The router reads a namespace's definitions again after custom_apis_ttl.
		var created *unstructured.Unstructured
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			var err error
			created, err = editor.Resource.Create(ctx, widgetObject(group, "first"), metav1.CreateOptions{})
			assert.NoError(c, err)
		}, 10*time.Second, 200*time.Millisecond)
		stamp, _, _ := unstructured.NestedString(created.Object, "spec", "stamp")
		assert.Equal(t, "from-plugin", stamp, "the plugin's mutation is stored")
		meta, err := utils.MetaAccessor(created)
		require.NoError(t, err)
		assert.Equal(t, helper.Org1.Editor.Identity.GetUID(), meta.GetCreatedBy())

		forbidden := widgetObject(group, "second")
		require.NoError(t, unstructured.SetNestedField(forbidden.Object, "forbidden", "spec", "title"))
		_, err = editor.Resource.Create(ctx, forbidden, metav1.CreateOptions{})
		require.True(t, apierrors.IsInvalid(err), "got %v", err)
		assert.ErrorContains(t, err, "the plugin refuses forbidden titles")

		assert.Contains(t, plugin.calls(), "OPERATION_CREATE "+group+"/Widget")
	})

	t.Run("the plugin manages the API's objects as itself", func(t *testing.T) {
		mine := asPlugin.Resource(widgets).Namespace(namespace)
		created, err := mine.Create(ctx, widgetObject(group, "by-plugin"), metav1.CreateOptions{})
		require.NoError(t, err)
		meta, err := utils.MetaAccessor(created)
		require.NoError(t, err)
		assert.Equal(t, "access-policy:"+delegatePluginID, meta.GetCreatedBy())

		list, err := mine.List(ctx, metav1.ListOptions{})
		require.NoError(t, err)
		assert.Len(t, list.Items, 2, "it sees every object, not only its own")

		// Including the objects users created.
		first, err := mine.Get(ctx, "first", metav1.GetOptions{})
		require.NoError(t, err)
		require.NoError(t, unstructured.SetNestedField(first.Object, "renamed by the plugin", "spec", "title"))
		updated, err := mine.Update(ctx, first, metav1.UpdateOptions{})
		require.NoError(t, err)
		meta, err = utils.MetaAccessor(updated)
		require.NoError(t, err)
		assert.Equal(t, "access-policy:"+delegatePluginID, meta.GetUpdatedBy())
		require.NoError(t, mine.Delete(ctx, "by-plugin", metav1.DeleteOptions{}))

		theirs := asOtherPlugin.Resource(widgets).Namespace(namespace)
		_, err = theirs.List(ctx, metav1.ListOptions{})
		require.True(t, apierrors.IsForbidden(err), "another plugin can't read them: %v", err)
		_, err = theirs.Create(ctx, widgetObject(group, "by-other"), metav1.CreateOptions{})
		require.True(t, apierrors.IsForbidden(err), "another plugin can't write them: %v", err)
	})

	t.Run("the plugin serves the API's routes", func(t *testing.T) {
		path := fmt.Sprintf("/apis/%s/%s/namespaces/%s/summary", group, manifests.Version, namespace)
		var summary map[string]string
		rsp := apis.DoRequest(helper, apis.RequestParams{User: helper.Org1.Viewer, Path: path}, &summary)
		require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
		assert.Equal(t, map[string]string{"plugin": delegatePluginID, "namespace": namespace}, summary)
		assert.Contains(t, plugin.calls(), "GET summary")

		spec := apis.DoRequest(helper, apis.RequestParams{User: helper.Org1.Viewer, Path: "/openapi/v3/apis/" + group + "/" + manifests.Version}, &json.RawMessage{})
		require.Equal(t, http.StatusOK, spec.Response.StatusCode, string(spec.Body))
		var document spec3.OpenAPI
		require.NoError(t, json.Unmarshal(spec.Body, &document))
		require.NotNil(t, document.Paths)
		pathItem := document.Paths.Paths["/apis/"+group+"/"+manifests.Version+"/namespaces/{namespace}/summary"]
		require.NotNil(t, pathItem)
		require.NotNil(t, pathItem.Get)
		require.Equal(t, "getSummary", pathItem.Get.OperationId)
		require.NotNil(t, pathItem.Get.Responses)
		response := pathItem.Get.Responses.StatusCodeResponses[http.StatusOK]
		require.NotNil(t, response)
		require.Equal(t, "#/components/responses/SummaryResponse", response.Ref.String())
		require.NotNil(t, pathItem.Post)
		require.Equal(t, "postSummary", pathItem.Post.OperationId)
		require.NotNil(t, pathItem.Post.RequestBody)
		body := pathItem.Post.RequestBody.Content["application/json"]
		require.NotNil(t, body)
		require.NotNil(t, body.Schema)
		require.Equal(t, "#/components/schemas/Summary", body.Schema.Ref.String())
		require.NotNil(t, document.Components)
		require.Contains(t, document.Components.Schemas, "Summary")
		require.Contains(t, document.Components.Responses, "SummaryResponse")
		require.Contains(t, document.Components.Examples, "SummaryExample")

		none := apis.DoRequest(helper, apis.RequestParams{User: helper.Org1.None, Path: path}, &json.RawMessage{})
		assert.Equal(t, http.StatusForbidden, none.Response.StatusCode, "routes need a basic role like the kinds: %s", none.Body)
	})

	t.Run("the plugin removes what it defined", func(t *testing.T) {
		require.NoError(t, asPlugin.Resource(widgets).Namespace(namespace).Delete(ctx, "first", metav1.DeleteOptions{}))
		require.NoError(t, asPlugin.Resource(routesGVR).Namespace(namespace).Delete(ctx, "inventory.v0alpha1", metav1.DeleteOptions{}))
		require.NoError(t, asPlugin.Resource(kindsGVR).Namespace(namespace).Delete(ctx, "inventory.widgets", metav1.DeleteOptions{}))
		require.NoError(t, asPlugin.Resource(apisGVR).Namespace(namespace).Delete(ctx, "inventory", metav1.DeleteOptions{}))
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			rsp := apis.DoRequest(helper, apis.RequestParams{User: admin, Path: "/apis/" + group}, &json.RawMessage{})
			assert.Equal(c, http.StatusNotFound, rsp.Response.StatusCode)
		}, 10*time.Second, 200*time.Millisecond)
	})
}

// fakeDelegatePlugin is the plugin that owns the inventory API. It stamps the
// objects it creates, refuses a forbidden title, and answers its summary route.
type fakeDelegatePlugin struct {
	pluginproto.UnimplementedAdmissionServiceServer

	mu  sync.Mutex
	log []string
}

func (p *fakeDelegatePlugin) record(call string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.log = append(p.log, call)
}

func (p *fakeDelegatePlugin) calls() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.log...)
}

func (p *fakeDelegatePlugin) AdmissionReview(_ context.Context, req *pluginproto.AdmissionReviewRequest) (*pluginproto.AdmissionReviewResponse, error) {
	p.record(fmt.Sprintf("%s %s/%s", req.GetOperation(), req.GetKind().GetGroup(), req.GetKind().GetKind()))
	var obj map[string]any
	if err := json.Unmarshal(req.GetObjectBytes(), &obj); err != nil {
		return nil, err
	}
	spec, _ := obj["spec"].(map[string]any)
	if spec["title"] == "forbidden" {
		return pluginproto.AdmissionReviewResponse_builder{
			Allowed: proto.Bool(false),
			Error: pluginproto.StatusResult_builder{
				Message: proto.String("the plugin refuses forbidden titles"),
				Reason:  proto.String(string(metav1.StatusReasonInvalid)),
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
	req := routes.RequestFromContext(r.Context())
	p.record(r.Method + " " + req.GetPath())
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"plugin": delegatePluginID, "namespace": req.GetNamespace()})
}

// delegateBackend is the fake plugin's backend as the plugin registry holds
// it, with the v3 client the router calls it through.
type delegateBackend struct {
	*pluginfakes.FakeBackendPlugin
	client v3grpcplugin.Client
}

func (b delegateBackend) ClientV3(context.Context) (v3grpcplugin.Client, bool) {
	return b.client, true
}

// registerDelegatePlugin adds the fake plugin to the running server's
// registry, served over gRPC in this process.
func registerDelegatePlugin(t *testing.T, helper *apis.K8sTestHelper, plugin *fakeDelegatePlugin) {
	t.Helper()
	client, stop, err := v3grpcplugin.NewInProcessClient(sdkplugin.Handlers{
		Admission: plugin,
		CallRoute: routes.NewHandler(plugin),
	}, v3grpcplugin.ServiceOptions{
		// Grafana signs no tokens for it: the test configures its own signing keys.
		Authentication: auth.Settings{InsecureSkipAuthentication: true},
	})
	require.NoError(t, err)
	t.Cleanup(stop)

	p := &plugins.Plugin{
		JSONData: plugins.JSONData{ID: delegatePluginID, Type: plugins.TypeApp, Backend: true},
		Class:    plugins.ClassExternal,
	}
	p.SetLogger(log.New(delegatePluginID))
	p.RegisterClient(delegateBackend{FakeBackendPlugin: pluginfakes.NewFakeBackendPlugin(false), client: client})
	require.NoError(t, helper.GetEnv().PluginRegistry.Add(t.Context(), p))
}

// testTokenSigner signs access tokens that the test server trusts.
type testTokenSigner struct {
	jwksURL string
	signer  jose.Signer
}

func newTestTokenSigner(t *testing.T) *testTokenSigner {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{
			Key: &key.PublicKey, KeyID: "custom-delegation-key", Algorithm: string(jose.ES256), Use: "sig",
		}}})
	}))
	t.Cleanup(jwks.Close)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key},
		(&jose.SignerOptions{}).WithType(jose.ContentType(authnlib.TokenTypeAccess)).WithHeader("kid", "custom-delegation-key"))
	require.NoError(t, err)
	return &testTokenSigner{jwksURL: jwks.URL, signer: signer}
}

// client calls the API as plugin's own access policy in namespace, allowed to
// write the definitions.
func (s *testTokenSigner) client(t *testing.T, helper *apis.K8sTestHelper, plugin, namespace string) dynamic.Interface {
	t.Helper()
	token, err := jwt.Signed(s.signer).Claims(authnlib.Claims[authnlib.AccessTokenClaims]{
		Claims: jwt.Claims{
			Subject: "access-policy:" + plugin, Audience: jwt.Audience{"grafana"},
			IssuedAt: jwt.NewNumericDate(time.Now()), Expiry: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
		Rest: authnlib.AccessTokenClaims{
			Namespace:       namespace,
			ServiceIdentity: v3.LocalServiceIdentity(plugin),
			Permissions: []string{
				"custom.grafana.app/customapis:*", "custom.grafana.app/customkinds:*", "custom.grafana.app/customroutes:*",
			},
		},
	}).Serialize()
	require.NoError(t, err)
	cfg := helper.Org1.Admin.NewRestConfig()
	cfg.Username, cfg.Password = "", ""
	cfg.Wrap(func(next http.RoundTripper) http.RoundTripper {
		return roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			req = req.Clone(req.Context())
			req.Header.Set("X-Access-Token", token)
			return next.RoundTrip(req)
		})
	})
	client, err := dynamic.NewForConfig(cfg)
	require.NoError(t, err)
	return client
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func ownedAPIObject(name, plugin string) *unstructured.Unstructured {
	api := customAPIObject(name)
	api.Object["spec"].(map[string]any)["plugin"] = plugin
	return api
}

// hookedKindObject is a kind whose objects the API's plugin validates and
// mutates. Its schema has the field the plugin sets.
func hookedKindObject(api, kind, resource string) *unstructured.Unstructured {
	def := customKindObject(api, kind, resource)
	spec := def.Object["spec"].(map[string]any)
	schema := spec["versions"].([]any)[0].(map[string]any)["schema"].(map[string]any)
	schema["properties"].(map[string]any)["stamp"] = map[string]any{"type": "string"}
	spec["admission"] = map[string]any{"create": "mutate", "update": "validate"}
	return def
}

// customRoutesObject is api's CustomRoutes, with an operation per method for
// each path, given relative to the namespace.
func customRoutesObject(api string, paths map[string][]string) *unstructured.Unstructured {
	items := map[string]any{}
	for path, methods := range paths {
		item := map[string]any{}
		for _, method := range methods {
			item[strings.ToLower(method)] = map[string]any{"responses": map[string]any{"200": map[string]any{"description": "OK"}}}
		}
		items[manifests.NamespacePathPrefix+path] = item
	}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": customv0alpha1.GroupVersion.String(),
		"kind":       "CustomRoutes",
		"metadata":   map[string]any{"name": manifests.RoutesName(api, manifests.Version)},
		"spec":       map[string]any{"api": api, "version": manifests.Version, "paths": items},
	}}
}
