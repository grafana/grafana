package router

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dgraph-io/badger/v4"
	authlibtypes "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
	"github.com/grafana/grafana/apps/custom/pkg/manifests"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// newTestUnifiedStorage is a unified storage server in memory, reached as
// Grafana reaches its own.
func newTestUnifiedStorage(t *testing.T) resource.ResourceClient {
	t.Helper()
	db, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	backend, err := resource.NewKVStorageBackend(resource.KVBackendOptions{
		KvStore:      resource.NewBadgerKV(db),
		WatchOptions: resource.WatchOptions{SettleDelay: time.Millisecond},
		Holder:       "custom-apis-storage-modes",
	})
	require.NoError(t, err)
	server, err := resource.NewResourceServer(resource.ResourceServerOptions{
		Backend:      backend,
		AccessClient: authlibtypes.FixedAccessClient(true),
	})
	require.NoError(t, err)
	return resource.NewLocalResourceClient(server)
}

// customAPIsMode is the router as Grafana's middleware or as the standalone
// router, over the same unified storage.
type customAPIsMode struct {
	name   string
	loader RoutesLoader
	apis   CustomAPIs
}

func newCustomAPIsMode(t *testing.T, name string, standalone bool, store resource.ResourceClient) customAPIsMode {
	t.Helper()
	cfg, err := setting.NewCfgFromBytes([]byte("[router]\ncustom_apis_enabled = true\ncustom_apis_ttl = 1ms"))
	require.NoError(t, err)
	features := featuremgmt.WithFeatures(featuremgmt.FlagGrafanaUseRouterMiddleware) //nolint:staticcheck
	if standalone {
		cfg.Target = []string{"router"}
		features = featuremgmt.WithFeatures()
	}
	loader, err := withCustomAPIs(t.Context(), cfg, PluginDependencies{
		Unified:      store,
		AccessClient: authlibtypes.FixedAccessClient(true),
		Features:     features,
		Cfg:          cfg,
	}, nil, noRoutesLoader{})
	require.NoError(t, err)
	source, ok := loader.(customAPIsSource)
	require.True(t, ok, "%s serves custom APIs", name)
	return customAPIsMode{name: name, loader: loader, apis: source.CustomAPIs()}
}

// serve sends a request as user to backend's handler.
func serveCustomAPI(t *testing.T, backend Backend, user identity.Requester, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	h, err := backend.Load(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() {
		if d, ok := h.(destroyer); ok {
			d.Destroy()
		}
	})
	var payload []byte
	if body != nil {
		payload, err = json.Marshal(body)
		require.NoError(t, err)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(identity.WithRequester(req.Context(), user))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func (m customAPIsMode) definitions(t *testing.T) Backend {
	t.Helper()
	backends, err := m.loader.Load(t.Context())
	require.NoError(t, err)
	require.Len(t, backends, 1)
	return backends[0]
}

func (m customAPIsMode) runtimeGroup(t *testing.T, namespace, group string) Backend {
	t.Helper()
	var found Backend
	require.Eventually(t, func() bool {
		backends, err := m.apis.Backends(t.Context(), namespace)
		require.NoError(t, err)
		for _, b := range backends {
			if b.Group().Name == group {
				found = b
				return true
			}
		}
		return false
	}, 5*time.Second, 5*time.Millisecond, "%s finds %s", m.name, group)
	return found
}

// Grafana's middleware and the standalone router keep the definitions and
// the runtime groups' objects in the same place in unified storage, under the
// same keys, so a stack can move between them without losing either.
func TestCustomAPIsStorageIsTheSameStandaloneAndMiddleware(t *testing.T) {
	store := newTestUnifiedStorage(t)
	middleware := newCustomAPIsMode(t, "middleware", false, store)
	standalone := newCustomAPIsMode(t, "standalone", true, store)

	const namespace = "stacks-1"
	admin := &identity.StaticRequester{Type: authlibtypes.TypeUser, UserID: 1, UserUID: "admin", OrgID: 1, OrgRole: authlibtypes.RoleAdmin, Namespace: namespace}
	editor := &identity.StaticRequester{Type: authlibtypes.TypeUser, UserID: 2, UserUID: "editor", OrgID: 1, OrgRole: authlibtypes.RoleEditor, Namespace: namespace}
	definitions := fmt.Sprintf("/apis/%s/namespaces/%s/", customv0alpha1.GroupVersion.String(), namespace)
	group := manifests.GroupName("inventory", namespace)
	widgets := fmt.Sprintf("/apis/%s/%s/namespaces/%s/widgets", group, manifests.Version, namespace)

	for _, tc := range []struct {
		writer, reader customAPIsMode
	}{
		{writer: middleware, reader: standalone},
		{writer: standalone, reader: middleware},
	} {
		t.Run(tc.writer.name+" writes, "+tc.reader.name+" reads", func(t *testing.T) {
			rec := serveCustomAPI(t, tc.writer.definitions(t), admin, http.MethodPost, definitions+"customapis", map[string]any{
				"apiVersion": customv0alpha1.GroupVersion.String(), "kind": "CustomAPI",
				"metadata": map[string]any{"name": "inventory"},
				"spec":     map[string]any{"title": "Inventory"},
			})
			require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
			rec = serveCustomAPI(t, tc.writer.definitions(t), admin, http.MethodPost, definitions+"customkinds", map[string]any{
				"apiVersion": customv0alpha1.GroupVersion.String(), "kind": "CustomKind",
				"metadata": map[string]any{"name": manifests.KindName("widgets", "inventory")},
				"spec": map[string]any{
					"api": "inventory", "kind": "Widget", "resource": "widgets",
					"versions": []any{map[string]any{
						"name":   manifests.Version,
						"schema": map[string]any{"type": "object", "properties": map[string]any{"title": map[string]any{"type": "string"}}},
					}},
				},
			})
			require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

			rec = serveCustomAPI(t, tc.reader.definitions(t), admin, http.MethodGet, definitions+"customapis/inventory", nil)
			require.Equal(t, http.StatusOK, rec.Code, "definitions written by %s are read by %s: %s", tc.writer.name, tc.reader.name, rec.Body.String())

			rec = serveCustomAPI(t, tc.writer.runtimeGroup(t, namespace, group), editor, http.MethodPost, widgets, map[string]any{
				"apiVersion": group + "/" + manifests.Version, "kind": "Widget",
				"metadata": map[string]any{"name": "first"},
				"spec":     map[string]any{"title": "first"},
			})
			require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

			reader := tc.reader.runtimeGroup(t, namespace, group)
			rec = serveCustomAPI(t, reader, editor, http.MethodGet, widgets+"/first", nil)
			require.Equal(t, http.StatusOK, rec.Code, "objects written by %s are read by %s: %s", tc.writer.name, tc.reader.name, rec.Body.String())
			var widget unstructured.Unstructured
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &widget.Object))
			meta, err := utils.MetaAccessor(&widget)
			require.NoError(t, err)
			require.Equal(t, editor.GetUID(), meta.GetCreatedBy(), "the caller is recorded in both modes")

			// The object is stored under its own group, in the caller's namespace.
			stored, err := store.Read(identity.WithServiceIdentityForSingleNamespaceContext(t.Context(), namespace), &resourcepb.ReadRequest{
				Key: &resourcepb.ResourceKey{Namespace: namespace, Group: group, Resource: "widgets", Name: "first"},
			})
			require.NoError(t, err)
			require.NotEmpty(t, stored.GetValue())

			// Clean up through the reader, so the next case starts empty.
			rec = serveCustomAPI(t, reader, editor, http.MethodDelete, widgets+"/first", nil)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			for _, path := range []string{definitions + "customkinds/" + manifests.KindName("widgets", "inventory"), definitions + "customapis/inventory"} {
				rec = serveCustomAPI(t, tc.reader.definitions(t), admin, http.MethodDelete, path, nil)
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			}
		})
	}
}
