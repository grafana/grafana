package keys

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	claims "github.com/grafana/authlib/types"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	storagev0 "github.com/grafana/grafana/pkg/apis/storage/v0alpha1"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// Records the request, so a test can assert on what the handler sent.
type fakeStore struct {
	resourcepb.ResourceStoreClient

	calls []*resourcepb.ListRequest
	rsp   *resourcepb.ListResponse
	err   error
}

func (f *fakeStore) List(_ context.Context, req *resourcepb.ListRequest, _ ...grpc.CallOption) (*resourcepb.ListResponse, error) {
	f.calls = append(f.calls, req)
	if f.err != nil {
		return nil, f.err
	}
	if f.rsp != nil {
		return f.rsp, nil
	}
	return &resourcepb.ListResponse{ResourceVersion: 1}, nil
}

const (
	testGroup    = "dashboard.grafana.app"
	testVersion  = "v1beta1"
	testResource = "dashboards"
	testKind     = "Dashboard"
)

func testKind_() kindRef {
	return kindRef{group: testGroup, version: testVersion, resource: testResource}
}

// The identity a controller gets from identity.WithServiceIdentity, built the
// same way so the test cannot drift from it.
func serviceIdentity() *identity.StaticRequester {
	_, requester := identity.WithServiceIdentity(context.Background(), 1)
	return requester.(*identity.StaticRequester)
}

// Drives the handler as the apiserver would for a cluster-scoped route: no
// namespace in the context.
func do(t *testing.T, store *fakeStore, ident claims.AuthInfo, body string) *httptest.ResponseRecorder {
	t.Helper()

	h := NewHandler(store, noop.NewTracerProvider().Tracer("test"))

	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(http.MethodPost, "/list-keys", reader)

	ctx := req.Context()
	if ident != nil {
		ctx = claims.WithAuthInfo(ctx, ident)
	}

	rec := httptest.NewRecorder()
	h.ListKeysFor(testKind_())(rec, req.WithContext(ctx))
	return rec
}

func TestListKeys_ProjectsOntoListKeyResponse(t *testing.T) {
	store := &fakeStore{rsp: &resourcepb.ListResponse{
		ResourceVersion: 4242,
		NextPageToken:   "next-please",
		Items: []*resourcepb.ResourceWrapper{
			{Namespace: "ns-one", Name: "aaa", Folder: "folder-a", ResourceVersion: 11},
			{Namespace: "ns-two", Name: "bbb", ResourceVersion: 22},
		},
	}}

	rec := do(t, store, serviceIdentity(), `{"limit":2}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// Decoded with the real type, not just JSON that looks like one.
	var got storagev0.ListKeyResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))

	assert.Equal(t, storagev0.KindListKeyResponse, got.Kind)
	assert.Equal(t, storagev0.APIVERSION, got.APIVersion)

	assert.Equal(t, "4242", got.ResourceVersion)
	assert.Equal(t, "next-please", got.Continue)

	require.Len(t, got.Items, 2)
	assert.Equal(t, "ns-one", got.Items[0].Namespace)
	assert.Equal(t, "aaa", got.Items[0].Name)
	assert.Equal(t, "11", got.Items[0].ResourceVersion)
	assert.Equal(t, "folder-a", got.Items[0].Folder)

	assert.Equal(t, "ns-two", got.Items[1].Namespace)
	assert.Equal(t, "bbb", got.Items[1].Name)
	assert.Equal(t, "22", got.Items[1].ResourceVersion)
	assert.Empty(t, got.Items[1].Folder)

	// No folder stays absent rather than becoming an empty string.
	var raw struct {
		Items []map[string]any `json:"items"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &raw))
	require.Len(t, raw.Items, 2)
	assert.NotContains(t, raw.Items[1], "folder")

	require.Len(t, store.calls, 1)
	sent := store.calls[0]
	assert.True(t, sent.KeysOnly, "the handler must set keys_only or it reads whole objects")
	assert.Equal(t, int64(2), sent.Limit)
	assert.Equal(t, testGroup, sent.Options.Key.Group)
	assert.Equal(t, testResource, sent.Options.Key.Resource)
	assert.Empty(t, sent.Options.Key.Namespace,
		"a cluster-scoped list must not pin a namespace, or it silently covers only one")
}

// ListKeyRequest fields must reach the store request unchanged, and an absent body
// must mean defaults rather than an error.
func TestListKeys_TranslatesRequest(t *testing.T) {
	for name, tc := range map[string]struct {
		body      string
		wantLimit int64
		wantToken string
		wantRV    int64
	}{
		"empty body means defaults": {body: ""},
		"limit only":                {body: `{"limit":5}`, wantLimit: 5},
		"continue token":            {body: `{"continue":"tok"}`, wantToken: "tok"},
		"resource version":          {body: `{"resourceVersion":"999"}`, wantRV: 999},
		// Kubernetes reads "0" as "any version", which is what latest gives.
		"resource version zero": {body: `{"resourceVersion":"0"}`, wantRV: 0},
		"declared envelope": {
			body:      `{"apiVersion":"storage.grafana.app/v0alpha1","kind":"ListKeyRequest","limit":5}`,
			wantLimit: 5,
		},
		"all three": {
			body:      `{"continue":"tok","resourceVersion":"999","limit":5}`,
			wantLimit: 5, wantToken: "tok", wantRV: 999,
		},
	} {
		t.Run(name, func(t *testing.T) {
			store := &fakeStore{}
			rec := do(t, store, serviceIdentity(), tc.body)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

			require.Len(t, store.calls, 1)
			sent := store.calls[0]
			assert.True(t, sent.KeysOnly)
			assert.Equal(t, tc.wantLimit, sent.Limit)
			assert.Equal(t, tc.wantToken, sent.NextPageToken)
			assert.Equal(t, tc.wantRV, sent.ResourceVersion)
		})
	}
}

// Silently ignoring a selector would hand a reconciliation loop an unfiltered
// list, so this is a trust boundary rather than input tidiness.
func TestListKeys_RejectsUnsupportedFields(t *testing.T) {
	for name, tc := range map[string]struct {
		body      string
		wantInMsg string
	}{
		"watch":            {body: `{"watch":true}`, wantInMsg: "watch"},
		"labelSelector":    {body: `{"labelSelector":"team=a"}`, wantInMsg: "labelSelector"},
		"fieldSelector":    {body: `{"fieldSelector":"metadata.name=a"}`, wantInMsg: "fieldSelector"},
		"timeoutSeconds":   {body: `{"timeoutSeconds":5}`, wantInMsg: "timeoutSeconds"},
		"wrong kind":       {body: `{"kind":"ListOptions"}`, wantInMsg: "kind"},
		"wrong apiVersion": {body: `{"apiVersion":"meta.k8s.io/v1"}`, wantInMsg: "apiVersion"},
		"right kind, wrong version": {
			body: `{"apiVersion":"storage.grafana.app/v1","kind":"ListKeyRequest"}`, wantInMsg: "apiVersion",
		},
		"unknown field":           {body: `{"nonsense":true}`, wantInMsg: "nonsense"},
		"supported plus rejected": {body: `{"limit":5,"labelSelector":"team=a"}`, wantInMsg: "labelSelector"},
	} {
		t.Run(name, func(t *testing.T) {
			store := &fakeStore{}
			rec := do(t, store, serviceIdentity(), tc.body)
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), tc.wantInMsg, "the error should name the offending field")
			assert.Empty(t, store.calls, "a rejected request must not reach the store")
		})
	}
}

func TestListKeys_RejectsMalformedRequests(t *testing.T) {
	for name, body := range map[string]string{
		"two objects":         `{}{}`,
		"negative limit":      `{"limit":-1}`,
		"bad resourceVersion": `{"resourceVersion":"not-a-number"}`,
		// Parses, but both backends read <= 0 as unset and serve the latest.
		"negative resourceVersion": `{"resourceVersion":"-1"}`,
		"oversized body":           `{"continue":"` + strings.Repeat("x", maxRequestBody) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			store := &fakeStore{}
			rec := do(t, store, serviceIdentity(), body)
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Empty(t, store.calls, "a rejected request must not reach the store")
		})
	}
}

// Asserting the store was never called matters more than the status code: it is
// what shows the gate runs before any read.
func TestListKeys_RefusesWithoutIdentity(t *testing.T) {
	store := &fakeStore{}
	rec := do(t, store, nil, `{}`)

	require.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())
	assert.Empty(t, store.calls, "a refused caller must not reach the store")
}

// An access policy is admitted whatever it is called. Service credentials are named
// per deployment, and per cluster in multi-tenant, so a check against known names
// refuses the very callers the endpoint exists for.
func TestListKeys_AdmitsAnyServiceAccessPolicy(t *testing.T) {
	ident := serviceIdentity()
	// A real service policy: the right shape, a name no literal list holds.
	ident.UserUID = "provisioning-connection-operator-system"

	store := &fakeStore{}
	rec := do(t, store, ident, `{}`)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Len(t, store.calls, 1)
	assert.Empty(t, store.calls[0].Options.Key.Namespace, "the read must stay cluster-wide")
}

// A wildcard namespace does not make a caller a service. On-behalf-of copies the
// service token's namespace onto an identity typed as the actor (ext_jwt.go), so a
// user can hold "*", and per-item authorization allows groups outside its RBAC
// allowlist wholesale (resource/access.go). Without the type check those two let an
// on-behalf-of user enumerate metadata in every tenant namespace.
func TestListKeys_RefusesNonServiceCallersScopedToAllNamespaces(t *testing.T) {
	for _, typ := range []claims.IdentityType{
		claims.TypeUser,
		claims.TypeServiceAccount,
		claims.TypeRenderService,
		claims.TypeAnonymous,
		claims.TypeAPIKey,
		claims.TypeEmpty,
	} {
		t.Run(string(typ), func(t *testing.T) {
			ident := serviceIdentity()
			ident.Type = typ
			require.Equal(t, "*", ident.GetNamespace(), "the scope check must not be what refuses these")

			store := &fakeStore{}
			rec := do(t, store, ident, `{}`)

			require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
			assert.Empty(t, store.calls, "a refused caller must not reach the store")
		})
	}
}

// The read is cluster-wide, so only a caller scoped to every namespace may make
// it. A narrower one would otherwise reach the resource server and fail partway
// with a namespace mismatch over a partial page instead of a clean refusal.
func TestListKeys_RequiresWildcardNamespaceScope(t *testing.T) {
	for name, tc := range map[string]struct {
		namespace  string
		wantStatus int
	}{
		"all namespaces":                {"*", http.StatusOK},
		"single tenant service account": {"default", http.StatusForbidden},
		"multi tenant stack":            {"stacks-1234", http.StatusForbidden},
		"org scoped":                    {"org-3", http.StatusForbidden},
		"unscoped":                      {"", http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			store := &fakeStore{}
			ident := serviceIdentity()
			ident.Namespace = tc.namespace

			rec := do(t, store, ident, `{}`)
			require.Equal(t, tc.wantStatus, rec.Code, rec.Body.String())

			if tc.wantStatus != http.StatusOK {
				assert.Empty(t, store.calls, "a refused caller must not reach the store")
				return
			}
			require.Len(t, store.calls, 1)
			assert.Empty(t, store.calls[0].Options.Key.Namespace)
		})
	}
}

// Storage failures have to become an HTTP status rather than a 200 with no items.
func TestListKeys_SurfacesErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		store    *fakeStore
		wantCode int
		exact    bool
	}{
		"transport error": {
			store:    &fakeStore{err: fmt.Errorf("boom")},
			wantCode: http.StatusInternalServerError,
		},
		// A gRPC status carries the real result in its details; flattening the
		// error instead would report this as a 500.
		"grpc status details": {
			store:    &fakeStore{err: grpcStatusWithResult(http.StatusBadRequest, "Invalid", "bad selector")},
			wantCode: http.StatusBadRequest,
			exact:    true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			rec := do(t, tc.store, serviceIdentity(), `{}`)
			if tc.exact {
				require.Equal(t, tc.wantCode, rec.Code, rec.Body.String())
				return
			}
			assert.GreaterOrEqual(t, rec.Code, tc.wantCode, rec.Body.String())
			assert.NotEqual(t, http.StatusOK, rec.Code)
		})
	}
}

// An unstructured gRPC failure carries server internals in its message; the
// response keeps the status code but must not echo them to the caller.
func TestListKeys_HidesUnstructuredGRPCMessage(t *testing.T) {
	const internal = "sql: connection to 10.0.0.7 refused"
	rec := do(t, &fakeStore{err: status.Error(codes.Internal, internal)}, serviceIdentity(), `{}`)
	require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), internal)
}

// Mirrors how the resource server reports a failure over gRPC: a status whose
// details carry the structured ErrorResult.
func grpcStatusWithResult(code int32, reason, msg string) error {
	st, err := status.New(codes.InvalidArgument, msg).WithDetails(
		&resourcepb.ErrorResult{Code: code, Reason: reason, Message: msg},
	)
	if err != nil {
		panic(err)
	}
	return st.Err()
}

// Items from many namespaces come back in one page, each carrying its own.
func TestListKeys_ReportsPerItemNamespace(t *testing.T) {
	store := &fakeStore{rsp: &resourcepb.ListResponse{
		ResourceVersion: 7,
		Items: []*resourcepb.ResourceWrapper{
			{Namespace: "ns-one", Name: "aaa", ResourceVersion: 1},
			{Namespace: "ns-two", Name: "bbb", ResourceVersion: 2},
			{Namespace: "ns-two", Name: "ccc", ResourceVersion: 3},
		},
	}}

	rec := do(t, store, serviceIdentity(), `{}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var got storagev0.ListKeyResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.Len(t, got.Items, 3)

	byName := map[string]string{}
	for _, item := range got.Items {
		byName[item.Name] = item.Namespace
	}
	assert.Equal(t, map[string]string{"aaa": "ns-one", "bbb": "ns-two", "ccc": "ns-two"}, byName)
}

// An empty GroupResource leaves the caller guessing which kind refused them.
func TestListKeys_ForbiddenNamesTheResource(t *testing.T) {
	user := &identity.StaticRequester{Type: claims.TypeUser, Namespace: "default"}

	rec := do(t, &fakeStore{}, user, `{}`)
	require.Equal(t, http.StatusForbidden, rec.Code)

	var status metav1.Status
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &status))
	require.NotNil(t, status.Details)
	assert.Equal(t, testGroup, status.Details.Group)
	assert.Equal(t, testResource, status.Details.Kind)
}

func TestListKeys_RefusesTenantScopedCallers(t *testing.T) {
	for name, typ := range map[string]claims.IdentityType{
		"user":          claims.TypeUser,
		"access policy": claims.TypeAccessPolicy,
	} {
		t.Run("cluster-wide refuses "+name, func(t *testing.T) {
			store := &fakeStore{}
			rec := do(t, store, &identity.StaticRequester{Type: typ, Namespace: "stacks-1234"}, `{}`)
			require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
			assert.Empty(t, store.calls)
		})
	}
}
