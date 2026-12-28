package keys

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/kube-openapi/pkg/spec3"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	storagev0 "github.com/grafana/grafana/pkg/apis/storage/v0alpha1"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/tests/testsuite"
	"github.com/grafana/grafana/pkg/util/testutil"
)

var gvr = schema.GroupVersionResource{
	Group:    "dashboard.grafana.app",
	Version:  "v1beta1",
	Resource: "dashboards",
}

// Spelled out, so a test cannot pass comparing the projection against itself.
const listKind = storagev0.KindListKeyResponse

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

func setupTest(t *testing.T) *apis.K8sTestHelper {
	t.Helper()
	return newHelper(t, testinfra.GrafanaOpts{
		AppModeProduction: false,
		DisableAnonymous:  true,
		EnableKeysAPI:     true,
	})
}

// Mirrors the shipped default: the gate is off and absent from defaults.ini.
func setupWithoutKeysAPI(t *testing.T) *apis.K8sTestHelper {
	t.Helper()
	return newHelper(t, testinfra.GrafanaOpts{
		AppModeProduction: false,
		DisableAnonymous:  true,
	})
}

func newHelper(t *testing.T, opts testinfra.GrafanaOpts) *apis.K8sTestHelper {
	t.Helper()
	testutil.SkipIntegrationTestInShortMode(t)
	return apis.NewK8sTestHelper(t, opts)
}

func adminNamespace(helper *apis.K8sTestHelper) string {
	return helper.Org1.Admin.Identity.GetNamespace()
}

// The two paths the host builds from one route path.
func clusterPath() string {
	return "/apis/" + gvr.Group + "/" + gvr.Version + "/" + gvr.Resource + "/" + utils.ListKeysPathSegment
}

func namespacedPath(namespace string) string {
	return "/apis/" + gvr.Group + "/" + gvr.Version +
		"/namespaces/" + namespace + "/" + gvr.Resource + "/" + utils.ListKeysPathSegment
}

func specPath() string {
	return "/openapi/v3/apis/" + gvr.Group + "/" + gvr.Version
}

func dashboardClient(t *testing.T, helper *apis.K8sTestHelper) *apis.K8sResourceClient {
	t.Helper()
	return helper.GetResourceClient(apis.ResourceClientArgs{User: helper.Org1.Admin, GVR: gvr})
}

func orgBDashboardClient(t *testing.T, helper *apis.K8sTestHelper) *apis.K8sResourceClient {
	t.Helper()
	return helper.GetResourceClient(apis.ResourceClientArgs{User: helper.OrgB.Admin, GVR: gvr})
}

func createDashboard(t *testing.T, client *apis.K8sResourceClient, name, title string) error {
	t.Helper()
	_, err := client.Resource.Create(t.Context(), &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": gvr.Group + "/" + gvr.Version,
			"kind":       "Dashboard",
			"metadata":   map[string]any{"name": name},
			"spec":       map[string]any{"title": title},
		},
	}, metav1.CreateOptions{})
	return err
}

// Returns the raw response, so a test asserts on what was actually served.
func request(t *testing.T, helper *apis.K8sTestHelper, method, path, body string) (int, string) {
	t.Helper()
	params := apis.RequestParams{Method: method, Path: path, User: helper.Org1.Admin}
	if body != "" {
		params.Body = []byte(body)
	}
	rsp := apis.DoRequest(helper, params, &metav1.Status{})
	require.NotNil(t, rsp.Response)
	return rsp.Response.StatusCode, string(rsp.Body)
}

func servedSpecPaths(t *testing.T, helper *apis.K8sTestHelper) map[string]any {
	t.Helper()
	rsp := apis.DoRequest(helper, apis.RequestParams{
		Method: http.MethodGet, Path: specPath(), User: helper.Org1.Admin,
	}, &spec3.OpenAPI{})
	require.Equal(t, http.StatusOK, rsp.Response.StatusCode)

	var doc map[string]any
	require.NoError(t, json.Unmarshal(rsp.Body, &doc))
	paths, ok := doc["paths"].(map[string]any)
	require.True(t, ok, "served spec has no paths")
	return paths
}

func dig(v any, keys ...string) any {
	for _, k := range keys {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	return v
}

func TestIntegrationListKeys_RouteAccess(t *testing.T) {
	helper := setupTest(t)
	code, body := request(t, helper, http.MethodPost, clusterPath(), `{}`)
	require.Equal(t, http.StatusForbidden, code, body)

	path := namespacedPath(adminNamespace(helper))
	code, body = request(t, helper, http.MethodPost, path, `{}`)
	require.Contains(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed}, code, body)
	assert.NotContains(t, body, listKind)

	code, body = request(t, helper, http.MethodGet, path, "")
	require.Equal(t, http.StatusNotFound, code, body)
}

// Service identities are only available in process.
func clusterRequest(t *testing.T, helper *apis.K8sTestHelper, body string) *httptest.ResponseRecorder {
	t.Helper()
	handler := keysapi.NewHandler(helper.GetEnv().ResourceClient, noop.NewTracerProvider().Tracer("test")).
		ListKeysRoute(gvr.Group, gvr.Version, gvr.Resource, "Dashboard").Handler
	req := httptest.NewRequest(http.MethodPost, clusterPath(), strings.NewReader(body))
	rec := httptest.NewRecorder()
	handler(rec, req.WithContext(identity.WithServiceIdentityContext(t.Context(), 1)))
	return rec
}

func TestIntegrationListKeys_RefusesInvalidRequests(t *testing.T) {
	helper := setupTest(t)
	for name, tc := range map[string]struct {
		body       string
		wantInBody string
	}{
		// Dropping it silently would return an unfiltered list.
		"a selector is refused by name": {
			body:       `{"labelSelector":"team=a"}`,
			wantInBody: "labelSelector",
		},
		"a field the endpoint does not read is refused": {
			body:       `{"shardSelector":"shard-1"}`,
			wantInBody: "shardSelector",
		},
		"a mismatched kind is refused": {
			body:       `{"kind":"ListOptions"}`,
			wantInBody: "kind",
		},
		"a mismatched apiVersion is refused": {
			body:       `{"apiVersion":"meta.k8s.io/v1"}`,
			wantInBody: "apiVersion",
		},
		"an unknown field is refused": {
			body: `{"nonsense":true}`,
		},
		// Parses, but backends read <= 0 as unset and serve the latest.
		"a negative resourceVersion is refused": {
			body: `{"resourceVersion":"-1"}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			rec := clusterRequest(t, helper, tc.body)
			body := rec.Body.String()
			require.Equal(t, http.StatusBadRequest, rec.Code, body)
			if tc.wantInBody != "" {
				assert.Contains(t, body, tc.wantInBody)
			}
			assert.NotContains(t, body, listKind, "a refused request must not serve keys")
		})
	}
}

// The name is reserved, so the route can never be shadowed by an object. POST-only
// means it would not be today, but reserving keeps it consistent with search and
// trash and safe if a POST is ever registered on {resource}/{name}.
func TestIntegrationListKeys_NameIsReserved(t *testing.T) {
	helper := setupTest(t)
	client := dashboardClient(t, helper)

	err := createDashboard(t, client, utils.ListKeysPathSegment, "shadows the route")
	require.Error(t, err, "saving an object named %q must be refused", utils.ListKeysPathSegment)
	assert.Contains(t, err.Error(), "reserved", "it must be refused for being reserved, not for some other reason")
}

// Otherwise the endpoint works but is absent from generated clients.
func TestIntegrationListKeys_IsAdvertisedInTheSpec(t *testing.T) {
	helper := setupTest(t)
	paths := servedSpecPaths(t, helper)

	assert.NotContains(t, paths, namespacedPath("{namespace}"))
	want := clusterPath()
	entry, found := paths[want]
	require.True(t, found, "served spec is missing %s", want)

	ops, ok := entry.(map[string]any)
	require.True(t, ok)
	assert.Contains(t, ops, "post", "%s must be a POST", want)
	assert.NotContains(t, ops, "get", "%s must not offer GET", want)

	// Swagger UI pre-fills the body from the served example.
	example, err := json.Marshal(dig(ops, "post", "requestBody", "content", "application/json", "example"))
	require.NoError(t, err)
	assert.JSONEq(t, `{"apiVersion":"storage.grafana.app/v0alpha1","kind":"ListKeyRequest","limit":100}`, string(example))
}

// Routes and spec come from one slice, so off must mean absent at both.
func TestIntegrationListKeys_AbsentWhenDisabled(t *testing.T) {
	helper := setupWithoutKeysAPI(t)

	t.Run("the endpoint does not serve keys", func(t *testing.T) {
		code, body := request(t, helper, http.MethodPost, clusterPath(), `{}`)
		assert.NotEqual(t, http.StatusOK, code, body)
		assert.NotContains(t, body, listKind)
	})

	t.Run("the spec does not advertise it", func(t *testing.T) {
		for _, path := range []string{clusterPath(), namespacedPath("{namespace}")} {
			assert.NotContains(t, servedSpecPaths(t, helper), path)
		}
	})
}

func TestIntegrationListKeys_ClusterWideSpansNamespaces(t *testing.T) {
	helper := setupTest(t)

	org1, orgB := adminNamespace(helper), helper.OrgB.Admin.Identity.GetNamespace()
	require.NotEqual(t, org1, orgB, "the test only proves anything across two namespaces")

	require.NoError(t, createDashboard(t, dashboardClient(t, helper), "keys-org1", "A"))
	require.NoError(t, createDashboard(t, orgBDashboardClient(t, helper), "keys-orgb", "B"))

	rec := clusterRequest(t, helper, `{}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var list storagev0.ListKeyResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
	assert.Equal(t, listKind, list.Kind)
	assert.Equal(t, storagev0.APIVERSION, list.APIVersion)
	assert.NotEmpty(t, list.ResourceVersion)
	assert.NotContains(t, rec.Body.String(), `"spec"`)

	got := map[string]string{}
	for _, item := range list.Items {
		assert.NotEmpty(t, item.ResourceVersion)
		got[item.Name] = item.Namespace
	}
	assert.Equal(t, org1, got["keys-org1"])
	assert.Equal(t, orgB, got["keys-orgb"], "a pinned namespace would serve only one org")
}

// The gRPC lister against a real store: the only way to show its per-key
// resourceVersion is byte-identical to the object's, which is what a caller
// carrying an unchanged key forward compares.
func TestIntegrationListKeys_GRPCListerReadsRealStorage(t *testing.T) {
	helper := setupTest(t)
	require.NoError(t, createDashboard(t, dashboardClient(t, helper), "keys-grpc-lister", "A"))

	obj, err := dashboardClient(t, helper).Resource.Get(t.Context(), "keys-grpc-lister", metav1.GetOptions{})
	require.NoError(t, err)

	// The lister stamps the service identity itself; a bare context would be
	// rejected by the in-process client with "no claims found".
	listRV, seq := keysapi.NewGRPCLister(helper.GetEnv().ResourceClient, gvr).ListKeys(t.Context())
	assert.NotZero(t, listRV, "the snapshot version callers arbitrate races with")

	keys := map[string]keysapi.Key{}
	for k, err := range seq {
		require.NoError(t, err, "the server must honour keys_only")
		keys[k.Name] = k
	}

	got, found := keys["keys-grpc-lister"]
	require.True(t, found, "the created dashboard must appear in the keys list, got %v", keys)
	assert.Equal(t, adminNamespace(helper), got.Namespace)
	assert.Equal(t, obj.GetResourceVersion(), got.ResourceVersion,
		"the projection's version must match the object's, or every key reads as changed")
}

// The HTTP lister against the real route and real storage. Only the
// authentication layer is stood in for: a service identity is built in process,
// so no test client can hold one over HTTP.
func TestIntegrationListKeys_HTTPListerReadsRealStorage(t *testing.T) {
	helper := setupTest(t)
	require.NoError(t, createDashboard(t, dashboardClient(t, helper), "keys-http-lister", "A"))

	route := keysapi.NewHandler(helper.GetEnv().ResourceClient, noop.NewTracerProvider().Tracer("test")).
		ListKeysRoute(gvr.Group, gvr.Version, gvr.Resource, "Dashboard")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route.Handler(w, r.WithContext(identity.WithServiceIdentityContext(r.Context(), 1)))
	}))
	t.Cleanup(srv.Close)

	gv := gvr.GroupVersion()
	client, err := rest.RESTClientFor(&rest.Config{
		Host:          srv.URL,
		APIPath:       "/apis",
		ContentConfig: rest.ContentConfig{GroupVersion: &gv, NegotiatedSerializer: scheme.Codecs.WithoutConversion()},
	})
	require.NoError(t, err)

	listRV, seq := keysapi.NewHTTPLister(client, gvr).ListKeys(t.Context())
	assert.NotZero(t, listRV, "the snapshot version callers arbitrate races with")

	keys := map[string]keysapi.Key{}
	for k, err := range seq {
		require.NoError(t, err, "the endpoint must serve a keys projection over HTTP")
		keys[k.Name] = k
	}

	got, found := keys["keys-http-lister"]
	require.True(t, found, "the created dashboard must appear, got %v", keys)
	assert.Equal(t, adminNamespace(helper), got.Namespace)
	assert.NotEmpty(t, got.ResourceVersion, "the per-key version is what a caller diffs on")
}
