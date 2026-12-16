package appplugin

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	authnlib "github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	"github.com/grafana/dskit/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/dynamicinformer"
	k8srest "k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/retry"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	secretv1beta1 "github.com/grafana/grafana/apps/secret/pkg/apis/secret/v1beta1"
	"github.com/grafana/grafana/apps/secret/pkg/decrypt"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	searchv0 "github.com/grafana/grafana/pkg/apis/search/v0alpha1"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/v3/httpadapter"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/registry/apis/secret"
	"github.com/grafana/grafana/pkg/registry/apis/secret/clock"
	"github.com/grafana/grafana/pkg/registry/apis/secret/xkube"
	"github.com/grafana/grafana/pkg/router"
	"github.com/grafana/grafana/pkg/services/authn"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/secret/database"
	"github.com/grafana/grafana/pkg/storage/secret/metadata"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationPluginsOverRouter(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	const (
		group     = "router-test.ext.grafana.app"
		namespace = apis.DefaultNamespace
		audience  = "router-integration"
	)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key},
		(&jose.SignerOptions{}).WithType(jose.ContentType(authnlib.TokenTypeAccess)).WithHeader("kid", "router-test-key"))
	require.NoError(t, err)
	claims := authnlib.Claims[authnlib.AccessTokenClaims]{
		Claims: jwt.Claims{
			Subject: "access-policy:router-test", Audience: jwt.Audience{audience},
			IssuedAt: jwt.NewNumericDate(time.Now()), Expiry: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
		Rest: authnlib.AccessTokenClaims{
			Namespace: namespace,
			Actor: &authnlib.ActorClaims{
				Subject:       "user:42",
				IDTokenClaims: authnlib.IDTokenClaims{Type: types.TypeUser, Identifier: "router-test-user", Username: "router-test-user"},
			},
		},
	}
	sign := func(claims authnlib.Claims[authnlib.AccessTokenClaims]) string {
		t.Helper()
		token, err := jwt.Signed(signer).Claims(claims).Serialize()
		require.NoError(t, err)
		return token
	}
	token := sign(claims)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	pluginServer := grpc.NewServer()
	var routeCalls atomic.Int32
	var receivedSecureValues atomic.Value
	var receivedRoute atomic.Value // httpadapter.RouteInfo
	pluginproto.RegisterRouteServiceServer(pluginServer, httpadapter.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if info, ok := httpadapter.RouteInfoFromContext(r.Context()); ok {
			receivedRoute.Store(info)
		}
		parent := httpadapter.ResourceFromContext(r.Context())
		secureValues := parent.GetDecryptedSecureValues()
		if secureValues == nil {
			secureValues = map[string]string{}
		}
		receivedSecureValues.Store(secureValues)
		routeCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(parent.GetRaw())
	})))
	go func() { _ = pluginServer.Serve(listener) }()
	t.Cleanup(pluginServer.Stop)
	var decryptCalls atomic.Int32
	decrypter := routerTestDecrypter(func(ctx context.Context, serviceName, ns string, names ...string) (map[string]decrypt.DecryptResult, error) {
		decryptCalls.Add(1)
		assert.Equal(t, group, serviceName)
		assert.Equal(t, namespace, ns)
		assert.Equal(t, []string{"router-api-key"}, names)
		value := secretv1beta1.ExposedSecureValue("decrypted-api-key")
		return map[string]decrypt.DecryptResult{"router-api-key": decrypt.NewDecryptResultValue(&value)}, nil
	})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /plugins", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(strings.ReplaceAll(`{"plugins":[{"host":"PLUGIN_HOST","definition":{
   "jsonData":{"id":"router-test-app","type":"app"},
   "manifests":[{
    "appName":"router-test-app","group":"router-test.ext.grafana.app","preferredVersion":"v1",
    "versions":[{"name":"v1","served":true,
     "openapi":{"paths":{
      "/namespaces/{namespace}/things/{name}/reload":{"get":{"responses":{"200":{"description":"OK"}}}},
      "/files/{path:*}":{"get":{"responses":{"200":{"description":"OK"}}}},
      "/namespaces/{namespace}/files/{path...}":{"get":{"responses":{"200":{"description":"OK"}}},"put":{"responses":{"200":{"description":"OK"}}}},
      "/namespaces/{namespace}/things/{name}/files/{path:*}":{"get":{"responses":{"200":{"description":"OK"}}}}
     }},
     "kinds":[
     {"kind":"Thing","plural":"things","resource":"things","scope":"Namespaced","folderScoped":false,
      "schemas":{"Thing":{"type":"object","properties":{"secure":{"type":"object","additionalProperties":{"type":"object","properties":{"name":{"type":"string"}}}},"spec":{"type":"object","properties":{"value":{"type":"string"}}}}}}},
     {"kind":"Widget","plural":"widgets","resource":"widgets","scope":"Namespaced","folderScoped":true,
      "schemas":{"Widget":{"type":"object","properties":{"spec":{"type":"object","properties":{"value":{"type":"string"}}}}}}},
     {"kind":"Gadget","plural":"gadgets","resource":"gadgets","scope":"Cluster",
      "schemas":{"Gadget":{"type":"object","properties":{"spec":{"type":"object","properties":{"value":{"type":"string"}}}}}}}
    ]}]
   }]
  }}]}`, "PLUGIN_HOST", listener.Addr().String())))
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{
			Key: &key.PublicKey, KeyID: "router-test-key", Algorithm: string(jose.ES256), Use: "sig",
		}}})
	})
	manifests := httptest.NewServer(mux)
	t.Cleanup(manifests.Close)

	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{DisableAnonymous: true, SecretsManagerEnableDBMigrations: true})
	t.Cleanup(helper.Shutdown)
	// Unified storage validates ownership of secure references before saving the parent.
	tracer := noop.NewTracerProvider().Tracer("router-test")
	secretStore, err := metadata.ProvideSecureValueMetadataStorage(clock.ProvideClock(), database.ProvideDatabase(helper.GetEnv().SQLStore, tracer), tracer, nil)
	require.NoError(t, err)
	secureValue, err := secretStore.Create(t.Context(), "system", &secretv1beta1.SecureValue{
		ObjectMeta: metav1.ObjectMeta{
			Name: "router-api-key", Namespace: namespace,
			OwnerReferences: []metav1.OwnerReference{{APIVersion: group + "/v1", Kind: "Thing", Name: "route-with-secure"}},
		},
		Spec: secretv1beta1.SecureValueSpec{Description: "Router integration test"},
	}, "router-test-user")
	require.NoError(t, err)
	require.NoError(t, secretStore.SetVersionToActive(t.Context(), xkube.Namespace(namespace), secureValue.Name, secureValue.Status.Version, 0))

	const folderUID = "router-widgets"
	createFolder(t, t.Context(), helper, folderUID, "Router widgets")
	routerHandler := http.NewServeMux()
	cfg := setting.NewCfg()
	cfg.ExtJWTAuth.JWKSUrl = manifests.URL + "/jwks"
	cfg.ExtJWTAuth.Audiences = []string{audience}
	grpcConfig, err := router.ParsePluginGRPCConfig(cfg)
	require.NoError(t, err)
	remotePlugins, err := router.NewRemotePlugins("plugins", grpcConfig, router.PluginDependencies{
		Cfg: cfg, Unified: helper.GetEnv().ResourceClient,
		RESTConfigProvider: router.NewLoopbackRestConfigProvider(routerHandler),
		SecureValues:       secret.NewMockInlineSecureValueSupport(t), Decrypter: decrypter,
	}, allowRouterTestAppAccess)
	require.NoError(t, err)
	plugins := router.NewPolledSource("plugins", routerTestManifests{
		url: manifests.URL + "/plugins", client: manifests.Client(), plugins: remotePlugins,
	}, time.Second)
	loader := router.NewSourcesLoader(router.SourcesLoaderOptions{Sources: []*router.PolledSource{plugins}})
	lifecycle, ok := loader.(services.Service)
	require.True(t, ok)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	require.NoError(t, services.StartAndAwaitRunning(ctx, lifecycle))
	t.Cleanup(func() {
		require.NoError(t, services.StopAndAwaitTerminated(context.WithoutCancel(t.Context()), lifecycle))
	})
	tokens, err := authn.NewGrafanaTokenAuthenticator(cfg)
	require.NoError(t, err)
	apiRouter := router.NewGrafanaRouter(loader, tokens)
	require.NoError(t, apiRouter.Run(ctx))
	routerHandler.Handle("/apis", apiRouter.HandleAPIs())
	routerHandler.Handle("/apis/", apiRouter.HandleAPIs())
	routerHandler.Handle("/openapi/v3", apiRouter.HandleOpenAPIv3())
	routerHandler.Handle("/openapi/v3/", apiRouter.HandleOpenAPIv3())
	server := httptest.NewServer(routerHandler)
	t.Cleanup(server.Close)
	newClient := func(token string) dynamic.Interface {
		t.Helper()
		clientCfg := &k8srest.Config{Host: server.URL}
		clientCfg.Wrap(func(next http.RoundTripper) http.RoundTripper {
			return pluginRouterTokenTransport{next: next, token: token}
		})
		client, err := dynamic.NewForConfig(clientCfg)
		require.NoError(t, err)
		return client
	}
	client := newClient(token)

	for _, kind := range []struct{ name, plural string }{{"Thing", "things"}, {"Widget", "widgets"}} {
		t.Run(kind.name, func(t *testing.T) {
			resource := client.Resource(schema.GroupVersionResource{Group: group, Version: "v1", Resource: kind.plural}).Namespace(namespace)
			ctx := t.Context()
			require.EventuallyWithT(t, func(c *assert.CollectT) {
				_, err := resource.List(ctx, metav1.ListOptions{})
				assert.NoError(c, err, "%#v", err)
			}, 30*time.Second, 100*time.Millisecond, "router should load the polled manifest")

			ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()

			// Watch from the current resource version, so every change below
			// must also arrive as an event through the router.
			initial, err := resource.List(ctx, metav1.ListOptions{})
			require.NoError(t, err)
			watcher, err := resource.Watch(ctx, metav1.ListOptions{ResourceVersion: initial.GetResourceVersion()})
			require.NoError(t, err)
			defer watcher.Stop()

			object := &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": group + "/v1", "kind": kind.name,
				"metadata": map[string]any{"name": "example"},
				"spec":     map[string]any{"value": "initial"},
			}}
			if kind.name == "Widget" {
				_, err := resource.Create(ctx, object.DeepCopy(), metav1.CreateOptions{})
				require.True(t, apierrors.IsInvalid(err), "%v", err)
				object.SetAnnotations(map[string]string{utils.AnnoKeyFolder: "missing-folder"})
				_, err = resource.Create(ctx, object.DeepCopy(), metav1.CreateOptions{})
				require.True(t, apierrors.IsNotFound(err), "%v", err)
				object.SetName("")
				object.SetGenerateName("widget-")
				object.SetAnnotations(map[string]string{utils.AnnoKeyFolder: folderUID})
			}
			created, err := resource.Create(ctx, object, metav1.CreateOptions{})
			require.NoError(t, err)
			if kind.name == "Widget" {
				require.Equal(t, folderUID, created.GetAnnotations()[utils.AnnoKeyFolder])
				require.NotEmpty(t, created.GetName())
			}
			require.NotEmpty(t, created.GetUID())
			require.NotEmpty(t, created.GetResourceVersion())
			require.Equal(t, created.GetUID(), nextWatchEvent(ctx, t, watcher, watch.Added, created.GetName()).GetUID())

			got, err := resource.Get(ctx, created.GetName(), metav1.GetOptions{})
			require.NoError(t, err)
			require.Equal(t, created.GetUID(), got.GetUID())
			require.Equal(t, "initial", got.Object["spec"].(map[string]any)["value"])

			require.NoError(t, unstructured.SetNestedField(got.Object, "updated", "spec", "value"))
			updated, err := resource.Update(ctx, got, metav1.UpdateOptions{})
			require.NoError(t, err)
			require.NotEqual(t, created.GetResourceVersion(), updated.GetResourceVersion())
			modified := nextWatchEvent(ctx, t, watcher, watch.Modified, created.GetName())
			require.Equal(t, updated.GetResourceVersion(), modified.GetResourceVersion())
			require.Equal(t, "updated", modified.Object["spec"].(map[string]any)["value"])
			got, err = resource.Get(ctx, created.GetName(), metav1.GetOptions{})
			require.NoError(t, err)
			require.Equal(t, "updated", got.Object["spec"].(map[string]any)["value"])
			if kind.name == "Widget" {
				require.Equal(t, folderUID, got.GetAnnotations()[utils.AnnoKeyFolder])
			}

			list, err := resource.List(ctx, metav1.ListOptions{})
			require.NoError(t, err)
			require.Equal(t, kind.name+"List", list.GetKind())
			require.Equal(t, group+"/v1", list.GetAPIVersion())
			require.Len(t, list.Items, 1)
			require.Equal(t, created.GetUID(), list.Items[0].GetUID())

			// No DELETED event is asserted: unified storage sends deletes with an
			// empty value, which the apistore watch decoder rejects.
			require.NoError(t, resource.Delete(ctx, created.GetName(), metav1.DeleteOptions{}))
			_, err = resource.Get(ctx, created.GetName(), metav1.GetOptions{})
			require.True(t, apierrors.IsNotFound(err), "expected NotFound after deletion, got %v", err)
			list, err = resource.List(ctx, metav1.ListOptions{})
			require.NoError(t, err)
			require.Empty(t, list.Items)
		})
	}

	t.Run("kind route decrypts parent secure values", func(t *testing.T) {
		resource := client.Resource(schema.GroupVersionResource{Group: group, Version: "v1", Resource: "things"}).Namespace(namespace)
		for _, withSecure := range []bool{false, true} {
			name := "route-without-secure"
			if withSecure {
				name = "route-with-secure"
			}
			t.Run(name, func(t *testing.T) {
				object := &unstructured.Unstructured{Object: map[string]any{
					"apiVersion": group + "/v1", "kind": "Thing",
					"metadata": map[string]any{"name": name},
					"spec":     map[string]any{"value": "route-parent"},
				}}
				if withSecure {
					object.Object["secure"] = map[string]any{"apiKey": map[string]any{"name": "router-api-key"}}
				}
				created, err := resource.Create(t.Context(), object, metav1.CreateOptions{})
				require.NoError(t, err)
				before := decryptCalls.Load()
				callsBefore := routeCalls.Load()
				got, err := resource.Get(t.Context(), name, metav1.GetOptions{}, "reload")
				require.NoError(t, err)
				require.Equal(t, created.GetUID(), got.GetUID())
				require.Equal(t, "route-parent", got.Object["spec"].(map[string]any)["value"])
				require.Equal(t, callsBefore+1, routeCalls.Load())
				if withSecure {
					require.Equal(t, before+1, decryptCalls.Load())
					require.Equal(t, map[string]string{"apiKey": "decrypted-api-key"}, receivedSecureValues.Load())
					require.Equal(t, object.Object["secure"], got.Object["secure"])
				} else {
					require.Equal(t, before, decryptCalls.Load())
					require.Empty(t, receivedSecureValues.Load())
				}
			})
		}
	})

	// A final {name:*} segment, or its {name...} alias, matches the rest of the
	// path. The plugin is sent the route it declared, as for any other route.
	t.Run("catch-all routes match the rest of the path", func(t *testing.T) {
		things := client.Resource(schema.GroupVersionResource{Group: group, Version: "v1", Resource: "things"}).Namespace(namespace)
		_, err := things.Create(t.Context(), &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": group + "/v1", "kind": "Thing",
			"metadata": map[string]any{"name": "with-files"},
			"spec":     map[string]any{"value": "files"},
		}}, metav1.CreateOptions{})
		require.NoError(t, err)
		t.Cleanup(func() { _ = things.Delete(context.WithoutCancel(t.Context()), "with-files", metav1.DeleteOptions{}) })

		httpClient := &http.Client{Transport: pluginRouterTokenTransport{next: http.DefaultTransport, token: token}}
		call := func(method, path string) (int, http.Header) {
			t.Helper()
			req, err := http.NewRequestWithContext(t.Context(), method, server.URL+"/apis/"+group+"/v1/"+path, nil)
			require.NoError(t, err)
			res, err := httpClient.Do(req)
			require.NoError(t, err)
			require.NoError(t, res.Body.Close())
			return res.StatusCode, res.Header
		}

		for _, tc := range []struct {
			name, method, path string
			route, namespace   string
		}{
			{"cluster", http.MethodGet, "files/reports/2026/q3.csv", "files/{path:*}", ""},
			{"namespaced alias", http.MethodGet, "namespaces/" + namespace + "/files/a/b/c.json", "files/{path...}", namespace},
			{"namespaced write", http.MethodPut, "namespaces/" + namespace + "/files/a/b/c.json", "files/{path...}", namespace},
			{"below an object", http.MethodGet, "namespaces/" + namespace + "/things/with-files/files/logs/today.txt", "files/{path:*}", namespace},
		} {
			t.Run(tc.name, func(t *testing.T) {
				before := routeCalls.Load()
				code, _ := call(tc.method, tc.path)
				require.Equal(t, http.StatusOK, code)
				require.Equal(t, before+1, routeCalls.Load(), "the route reached the plugin")
				info := receivedRoute.Load().(httpadapter.RouteInfo)
				require.Equal(t, tc.route, info.Path)
				require.Equal(t, tc.namespace, info.Namespace)
			})
		}

		t.Run("an undeclared method is refused", func(t *testing.T) {
			before := routeCalls.Load()
			code, header := call(http.MethodPost, "namespaces/"+namespace+"/files/a/b/c.json")
			require.Equal(t, http.StatusMethodNotAllowed, code)
			require.Equal(t, "GET, HEAD, PUT", header.Get("Allow"))
			require.Equal(t, before, routeCalls.Load())
		})
	})

	t.Run("an informer syncs and follows changes", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		gvr := schema.GroupVersionResource{Group: group, Version: "v1", Resource: "things"}
		factory := dynamicinformer.NewFilteredDynamicSharedInformerFactory(client, 0, namespace, nil)
		informer := factory.ForResource(gvr).Informer()
		added := make(chan string, 8)
		updated := make(chan string, 8)
		_, err := informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
			AddFunc: func(obj any) { added <- obj.(*unstructured.Unstructured).GetName() },
			UpdateFunc: func(_, obj any) {
				thing := obj.(*unstructured.Unstructured)
				if value, _, _ := unstructured.NestedString(thing.Object, "spec", "value"); value == "updated" {
					updated <- thing.GetName()
				}
			},
		})
		require.NoError(t, err)
		factory.Start(ctx.Done())
		t.Cleanup(factory.Shutdown)
		require.True(t, cache.WaitForCacheSync(ctx.Done(), informer.HasSynced), "the informer must sync through the router")

		resource := client.Resource(gvr).Namespace(namespace)
		created, err := resource.Create(ctx, &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": group + "/v1", "kind": "Thing",
			"metadata": map[string]any{"name": "informed"},
			"spec":     map[string]any{"value": "initial"},
		}}, metav1.CreateOptions{})
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = resource.Delete(context.WithoutCancel(t.Context()), created.GetName(), metav1.DeleteOptions{})
		})
		requireName := func(events <-chan string, what string) {
			t.Helper()
			// Initial sync also emits add events for objects from earlier subtests.
			for {
				select {
				case name := <-events:
					if name == created.GetName() {
						return
					}
				case <-ctx.Done():
					t.Fatalf("the informer saw no %s for %q: %v", what, created.GetName(), ctx.Err())
				}
			}
		}
		requireName(added, "add")

		// Update the latest copy, retrying on conflict, since another writer may
		// have changed the object since it was created.
		require.NoError(t, retry.RetryOnConflict(retry.DefaultRetry, func() error {
			current, err := resource.Get(ctx, created.GetName(), metav1.GetOptions{})
			if err != nil {
				return err
			}
			if err := unstructured.SetNestedField(current.Object, "updated", "spec", "value"); err != nil {
				return err
			}
			_, err = resource.Update(ctx, current, metav1.UpdateOptions{})
			return err
		}))
		requireName(updated, "update")
	})

	t.Run("rejects invalid access tokens", func(t *testing.T) {
		expired := claims
		expired.Expiry = jwt.NewNumericDate(time.Now().Add(-time.Hour))
		wrongAudience := claims
		wrongAudience.Audience = jwt.Audience{"another-service"}
		otherKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)
		otherSigner, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: otherKey},
			(&jose.SignerOptions{}).WithType(jose.ContentType(authnlib.TokenTypeAccess)).WithHeader("kid", "router-test-key"))
		require.NoError(t, err)
		invalidSignature, err := jwt.Signed(otherSigner).Claims(claims).Serialize()
		require.NoError(t, err)
		for name, token := range map[string]string{
			"missing": "", "malformed": "test-token", "expired": sign(expired),
			"wrong audience": sign(wrongAudience), "invalid signature": invalidSignature,
		} {
			t.Run(name, func(t *testing.T) {
				_, err := newClient(token).Resource(schema.GroupVersionResource{Group: group, Version: "v1", Resource: "things"}).Namespace(namespace).List(t.Context(), metav1.ListOptions{})
				require.True(t, apierrors.IsUnauthorized(err), "expected Unauthorized, got %v", err)
			})
		}
	})
	t.Run("rejects another namespace", func(t *testing.T) {
		_, err := client.Resource(schema.GroupVersionResource{Group: group, Version: "v1", Resource: "things"}).Namespace("stacks-5678").List(t.Context(), metav1.ListOptions{})
		require.True(t, apierrors.IsForbidden(err), "expected Forbidden, got %v", err)
	})

	// Storage is called with a token the router substitutes or exchanges, which
	// can carry more than the caller's own permissions.
	t.Run("limits access policies to their token's permissions", func(t *testing.T) {
		things := schema.GroupVersionResource{Group: group, Version: "v1", Resource: "things"}
		gadgets := schema.GroupVersionResource{Group: group, Version: "v1", Resource: "gadgets"}
		accessToken := func(subject string, permissions ...string) string {
			t.Helper()
			policy := claims
			policy.Subject = "access-policy:" + subject
			policy.Rest.Actor = nil
			policy.Rest.Permissions = permissions
			return sign(policy)
		}
		readUpdateToken := accessToken("read-update",
			group+"/things:get", group+"/things:update", group+"/gadgets:get", group+"/gadgets:update")
		unprivilegedToken := accessToken("unprivileged")
		owner := newClient(accessToken("owner", group+"/things:*", group+"/gadgets:*"))
		readUpdate, unprivileged := newClient(readUpdateToken), newClient(unprivilegedToken)

		for _, kind := range []struct {
			name     string
			resource func(dynamic.Interface) dynamic.ResourceInterface
		}{
			{"Thing", func(c dynamic.Interface) dynamic.ResourceInterface { return c.Resource(things).Namespace(namespace) }},
			{"Gadget", func(c dynamic.Interface) dynamic.ResourceInterface { return c.Resource(gadgets) }},
		} {
			t.Run(kind.name, func(t *testing.T) {
				ctx := t.Context()
				owned, limited, denied := kind.resource(owner), kind.resource(readUpdate), kind.resource(unprivileged)
				object := func(name string) *unstructured.Unstructured {
					return &unstructured.Unstructured{Object: map[string]any{
						"apiVersion": group + "/v1", "kind": kind.name,
						"metadata": map[string]any{"name": name},
						"spec":     map[string]any{"value": "initial"},
					}}
				}
				require.EventuallyWithT(t, func(c *assert.CollectT) {
					_, err := owned.List(ctx, metav1.ListOptions{})
					assert.NoError(c, err, "%#v", err)
				}, 30*time.Second, 100*time.Millisecond, "router should load the polled manifest")

				target, err := owned.Create(ctx, object("access-policy-target"), metav1.CreateOptions{})
				require.NoError(t, err)
				t.Cleanup(func() { _ = owned.Delete(context.WithoutCancel(t.Context()), target.GetName(), metav1.DeleteOptions{}) })

				_, err = limited.List(ctx, metav1.ListOptions{})
				require.NoError(t, err)
				got, err := limited.Get(ctx, target.GetName(), metav1.GetOptions{})
				require.NoError(t, err)
				require.NoError(t, unstructured.SetNestedField(got.Object, "updated", "spec", "value"))
				_, err = limited.Update(ctx, got, metav1.UpdateOptions{})
				require.NoError(t, err)

				_, err = limited.Create(ctx, object("access-policy-created"), metav1.CreateOptions{})
				require.True(t, apierrors.IsForbidden(err), "create without a create grant, got %v", err)
				err = limited.Delete(ctx, target.GetName(), metav1.DeleteOptions{})
				require.True(t, apierrors.IsForbidden(err), "delete without a delete grant, got %v", err)
				_, err = denied.List(ctx, metav1.ListOptions{})
				require.True(t, apierrors.IsForbidden(err), "list without permissions, got %v", err)
			})
		}

		// Search is posted, so Kubernetes parses it as a create, but it reads.
		t.Run("search", func(t *testing.T) {
			search := func(token string) int {
				t.Helper()
				query := `{"apiVersion":"` + searchv0.APIVERSION + `","kind":"` + searchv0.KindSearchQuery + `"}`
				req, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
					server.URL+"/apis/"+group+"/v1/namespaces/"+namespace+"/things/search", strings.NewReader(query))
				require.NoError(t, err)
				req.Header.Set("Content-Type", "application/json")
				res, err := (&http.Client{Transport: pluginRouterTokenTransport{next: http.DefaultTransport, token: token}}).Do(req)
				require.NoError(t, err)
				require.NoError(t, res.Body.Close())
				return res.StatusCode
			}
			require.Equal(t, http.StatusOK, search(readUpdateToken))
			require.Equal(t, http.StatusForbidden, search(unprivilegedToken))
		})
	})
}

// nextWatchEvent waits for the next event about name, skipping bookmarks and
// other objects, and requires it to be of type want.
func nextWatchEvent(ctx context.Context, t *testing.T, watcher watch.Interface, want watch.EventType, name string) *unstructured.Unstructured {
	t.Helper()
	for {
		select {
		case event, ok := <-watcher.ResultChan():
			require.True(t, ok, "watch closed before a %s event for %q", want, name)
			require.NotEqual(t, watch.Error, event.Type, "watch error: %v", event.Object)
			if event.Type == watch.Bookmark {
				continue
			}
			object, ok := event.Object.(*unstructured.Unstructured)
			require.True(t, ok, "unexpected %T in watch event", event.Object)
			if object.GetName() != name {
				continue
			}
			require.Equal(t, want, event.Type, "event for %q", name)
			return object
		case <-ctx.Done():
			require.FailNow(t, "no watch event", "waiting for %s of %q: %v", want, name, ctx.Err())
			return nil
		}
	}
}

// routerTestManifests polls the test's manifests server, as a cloud
// manifests source does, and builds each manifest's backend.
type routerTestManifests struct {
	url     string
	client  *http.Client
	plugins *router.RemotePlugins
}

func (m routerTestManifests) Fetch(ctx context.Context) ([]router.Backend, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.url, nil)
	if err != nil {
		return nil, 0, err
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("manifests server returned status %d", resp.StatusCode)
	}
	deployments := &definition.PluginDeployments{}
	if err := json.NewDecoder(resp.Body).Decode(deployments); err != nil {
		return nil, 0, err
	}
	var backends []router.Backend
	for _, entry := range deployments.Plugins {
		router.PrepareRemotePlugin(ctx, &entry.Definition)
		for _, manifest := range entry.Definition.Manifests {
			backend, err := m.plugins.Backend(entry, manifest, false)
			if err != nil {
				return nil, 0, err
			}
			backends = append(backends, backend)
		}
	}
	return backends, 0, nil
}

func (m routerTestManifests) Close() { m.plugins.Close() }

func allowRouterTestAppAccess(context.Context, identity.Requester, string) (authorizer.Decision, string, error) {
	return authorizer.DecisionAllow, "", nil
}

type pluginRouterTokenTransport struct {
	next  http.RoundTripper
	token string
}

func (t pluginRouterTokenTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	if t.token != "" {
		req.Header.Set("X-Access-Token", t.token)
	}
	return t.next.RoundTrip(req)
}

type routerTestDecrypter func(context.Context, string, string, ...string) (map[string]decrypt.DecryptResult, error)

func (f routerTestDecrypter) Decrypt(ctx context.Context, serviceName, namespace string, names ...string) (map[string]decrypt.DecryptResult, error) {
	return f(ctx, serviceName, namespace, names...)
}
