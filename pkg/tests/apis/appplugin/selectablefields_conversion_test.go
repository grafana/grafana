package appplugin

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	authlib "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/client-go/dynamic"
	k8srest "k8s.io/client-go/rest"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	"github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/manifestcompat"
	"github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginroute"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

type selectableFieldConverter struct {
	pluginproto.UnimplementedConversionServiceServer
}

func (selectableFieldConverter) ConvertObjects(_ context.Context, req *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
	converted := make([]*pluginproto.ConvertObjectsResponse_Object, 0, len(req.GetObjects()))
	for _, raw := range req.GetObjects() {
		obj := &unstructured.Unstructured{}
		if err := obj.UnmarshalJSON(raw); err != nil {
			return nil, err
		}
		value, _, err := unstructured.NestedString(obj.Object, "spec", "foo")
		if err != nil {
			return nil, err
		}
		if req.GetTarget().GetVersion() == "v2" {
			value = "converted:" + value
		} else {
			value = strings.TrimPrefix(value, "converted:")
		}
		if err := unstructured.SetNestedField(obj.Object, value, "spec", "foo"); err != nil {
			return nil, err
		}
		obj.SetAPIVersion(req.GetTarget().GetGroup() + "/" + req.GetTarget().GetVersion())
		raw, err = obj.MarshalJSON()
		if err != nil {
			return nil, err
		}
		out := &pluginproto.ConvertObjectsResponse_Object{}
		out.SetRaw(raw)
		converted = append(converted, out)
	}
	rsp := &pluginproto.ConvertObjectsResponse{}
	rsp.SetUid(req.GetUid())
	rsp.SetConverted(converted)
	return rsp, nil
}

// The regression it covers, filtering before plugin conversion, doesn't depend
// on the SQL dialect, so it runs once against SQLite in the -short suite.
func TestPluginManifestSelectableFieldsAcrossVersions(t *testing.T) {
	if !db.IsTestDbSQLite() {
		t.Skip("only run on sqlite")
	}

	var manifest map[string]any
	require.NoError(t, json.Unmarshal(manifestWithSelectableFields(t), &manifest))
	spec := manifest["spec"].(map[string]any)
	v1 := spec["versions"].([]any)[0].(map[string]any)
	thing := v1["kinds"].([]any)[0].(map[string]any)
	thing["conversion"] = true
	v1["kinds"] = []any{thing}
	v1["served"] = true
	spec["preferredVersion"] = "v2"
	spec["versions"] = []any{v1, map[string]any{"name": "v2", "served": true, "kinds": []any{thing}}}
	raw, err := json.Marshal(manifest)
	require.NoError(t, err)
	parsed, err := definition.ParseManifest(raw)
	require.NoError(t, err)
	declared, err := manifestcompat.GroupDefinition(parsed)
	require.NoError(t, err)

	helper := setupHelperWithPlugin(t, rest.Mode5, testAppSetup{manifest: raw}, featuremgmt.FlagGrafanaUseRouterMiddleware)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	pluginServer := grpc.NewServer()
	pluginproto.RegisterConversionServiceServer(pluginServer, selectableFieldConverter{})
	go func() { _ = pluginServer.Serve(listener) }()
	t.Cleanup(pluginServer.Stop)
	conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	converter, err := grpcplugin.NewClientV3FromConn(conn, grpcplugin.ClientV3Options{})
	require.NoError(t, err)

	// Use the real storage and manifest registry, with a test plugin that can
	// convert over gRPC instead of the fixture plugin's v2-only backend.
	handler, err := pluginroute.NewHandler(testAppID, declared, pluginroute.Options{
		Storage:  pluginroute.UnifiedStorage(helper.GetEnv().ResourceClient, nil, nil),
		ClientV3: converter,
		AccessChecker: func(context.Context, identity.Requester, string) (authorizer.Decision, string, error) {
			return authorizer.DecisionAllow, "", nil
		},
	})
	require.NoError(t, err)
	t.Cleanup(handler.Destroy)
	user := &identity.StaticRequester{Type: authlib.TypeUser, UserID: 1, OrgID: 1, Namespace: "default", OrgRole: authlib.RoleAdmin}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r.WithContext(identity.WithRequester(r.Context(), user)))
	}))
	t.Cleanup(server.Close)
	client, err := dynamic.NewForConfig(&k8srest.Config{Host: server.URL})
	require.NoError(t, err)
	things := func(version string) dynamic.ResourceInterface {
		return client.Resource(schema.GroupVersionResource{Group: testAppGroup, Version: version, Resource: "things"}).Namespace("default")
	}
	ctx := t.Context()
	for _, item := range []struct{ name, version, foo string }{
		{"stored-v1", "v1", "hello"},
		{"stored-v2", "v2", "converted:hello"},
		{"nonmatching", "v1", "other"},
	} {
		obj := newThing(item.name, map[string]any{"foo": item.foo})
		obj.SetAPIVersion(testAppGroup + "/" + item.version)
		_, err := things(item.version).Create(ctx, obj, metav1.CreateOptions{})
		require.NoError(t, err)
	}

	// A scan would mask premature filtering on stored values. Wait until the
	// index demonstrably distinguishes the v1 and v2 representations.
	searchCtx := identity.WithRequester(ctx, user)
	key := &resourcepb.ResourceKey{Group: testAppGroup, Resource: "things", Namespace: "default"}
	for _, value := range []string{"hello", "converted:hello"} {
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			// Discovery may publish the fields after the first index was built;
			// request its rebuild without waiting for the five-minute scan.
			_, err := helper.GetEnv().ResourceClient.RebuildIndexes(searchCtx, &resourcepb.RebuildIndexesRequest{Namespace: "default", Keys: []*resourcepb.ResourceKey{key}})
			require.NoError(c, err)
			rsp, err := helper.GetEnv().ResourceClient.Search(searchCtx, &resourcepb.ResourceSearchRequest{
				Options: &resourcepb.ListOptions{
					Key:    key,
					Fields: []*resourcepb.Requirement{{Key: resource.SEARCH_SELECTABLE_FIELDS_PREFIX + "spec.foo", Operator: "=", Values: []string{value}}},
				},
				Limit:        10,
				ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
			})
			require.NoError(c, err)
			assert.EqualValues(c, 1, rsp.GetTotalHits())
		}, 90*time.Second, 200*time.Millisecond, "index must contain stored value %q", value)
	}

	for _, tc := range []struct{ version, value string }{{"v1", "hello"}, {"v2", "converted:hello"}} {
		t.Run(tc.version, func(t *testing.T) {
			list, err := things(tc.version).List(ctx, metav1.ListOptions{FieldSelector: "spec.foo=" + tc.value})
			require.NoError(t, err)
			names := make([]string, 0, len(list.Items))
			for _, obj := range list.Items {
				names = append(names, obj.GetName())
				require.Equal(t, testAppGroup+"/"+tc.version, obj.GetAPIVersion())
				value, _, err := unstructured.NestedString(obj.Object, "spec", "foo")
				require.NoError(t, err)
				require.Equal(t, tc.value, value)
			}
			require.ElementsMatch(t, []string{"stored-v1", "stored-v2"}, names)
		})
	}

	t.Run("watch matches converted values", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		list, err := things("v2").List(ctx, metav1.ListOptions{})
		require.NoError(t, err)
		watcher, err := things("v2").Watch(ctx, metav1.ListOptions{ResourceVersion: list.GetResourceVersion(), FieldSelector: "spec.foo=converted:watched"})
		require.NoError(t, err)
		defer watcher.Stop()
		for _, item := range []struct{ name, foo string }{{"watch-skipped", "other"}, {"watch-v1", "watched"}} {
			_, err := things("v1").Create(ctx, newThing(item.name, map[string]any{"foo": item.foo}), metav1.CreateOptions{})
			require.NoError(t, err)
		}
		for {
			select {
			case event, ok := <-watcher.ResultChan():
				require.True(t, ok)
				if event.Type == watch.Bookmark {
					continue
				}
				require.Equal(t, watch.Added, event.Type)
				obj, ok := event.Object.(*unstructured.Unstructured)
				require.True(t, ok)
				require.Equal(t, "watch-v1", obj.GetName())
				require.Equal(t, testAppGroup+"/v2", obj.GetAPIVersion())
				value, _, err := unstructured.NestedString(obj.Object, "spec", "foo")
				require.NoError(t, err)
				require.Equal(t, "converted:watched", value)
				return
			case <-ctx.Done():
				t.Fatal("no converted watch event", ctx.Err())
			}
		}
	})
}
