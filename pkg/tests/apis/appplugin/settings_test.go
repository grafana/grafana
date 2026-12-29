package appplugin

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/tests/testsuite"
	"github.com/grafana/grafana/pkg/util/testutil"
)

const instanceName = "instance" // the name is always "instance"
const testAppID = "test-app-with-backend"
const testAppGroup = testAppID + ".ext.grafana.app"

var gvrSettings = schema.GroupVersionResource{
	Group:    testAppID,
	Version:  "v0alpha1",
	Resource: "app",
}

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

func TestIntegrationAppPluginSettings(t *testing.T) {
	testIntegrationAppPluginSettings(t, "")
}

func TestIntegrationAppPluginSettingsWithManifest(t *testing.T) {
	testIntegrationAppPluginSettings(t, "app-sdk-manifest.json")
}

func TestIntegrationAutoEnabledAppPluginSettings(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	for _, mode := range []rest.DualWriterMode{rest.Mode0, rest.Mode2, rest.Mode5} {
		t.Run(fmt.Sprintf("DualWriterMode %d", mode), func(t *testing.T) {
			helper := setupHelperWithPlugin(t, mode, testAppSetup{autoEnabled: true})
			client := helper.GetResourceClient(apis.ResourceClientArgs{User: helper.Org1.Admin, GVR: gvrSettings})
			ctx := t.Context()
			current, err := client.Resource.Get(ctx, instanceName, metav1.GetOptions{})
			require.NoError(t, err)
			require.Equal(t, "0", current.GetResourceVersion())
			stale := current.DeepCopy()

			for _, opts := range []metav1.CreateOptions{{}, {DryRun: []string{metav1.DryRunAll}}} {
				settings := current.DeepCopy()
				settings.SetResourceVersion("")
				settings.SetUID("")
				settings.Object["spec"] = map[string]any{"url": "https://create.example.com"}
				_, err := client.Resource.Create(ctx, settings, opts)
				require.True(t, apierrors.IsAlreadyExists(err), "auto-enabled settings already exist, including during dry-run: %v", err)
			}
			current, err = client.Resource.Get(ctx, instanceName, metav1.GetOptions{})
			require.NoError(t, err)
			require.Equal(t, "0", current.GetResourceVersion())
			require.Empty(t, current.Object["spec"])

			current.Object["spec"] = map[string]any{"url": "https://dry-run.example.com"}
			_, err = client.Resource.Update(ctx, current, metav1.UpdateOptions{DryRun: []string{metav1.DryRunAll}})
			require.NoError(t, err)
			current, err = client.Resource.Get(ctx, instanceName, metav1.GetOptions{})
			require.NoError(t, err)
			require.Equal(t, "0", current.GetResourceVersion())

			patch := []byte(`[{"op":"test","path":"/metadata/resourceVersion","value":"0"},{"op":"add","path":"/spec/url","value":"https://patched.example.com"}]`)
			current, err = client.Resource.Patch(ctx, instanceName, types.JSONPatchType, patch, metav1.PatchOptions{})
			require.NoError(t, err)
			require.Equal(t, map[string]any{"url": "https://patched.example.com"}, current.Object["spec"])
			_, err = client.Resource.Update(ctx, stale, metav1.UpdateOptions{})
			require.True(t, apierrors.IsConflict(err), "a stale synthetic object must not overwrite saved settings: %v", err)

			current.Object["spec"] = map[string]any{"url": "https://updated.example.com"}
			_, err = client.Resource.Update(ctx, current, metav1.UpdateOptions{})
			require.NoError(t, err)
			err = client.Resource.Delete(ctx, instanceName, metav1.DeleteOptions{})
			require.True(t, apierrors.IsBadRequest(err), err)
		})
	}
}

func testIntegrationAppPluginSettings(t *testing.T, manifestFile string, features ...string) {
	t.Helper()
	testutil.SkipIntegrationTestInShortMode(t)

	modes := []rest.DualWriterMode{rest.Mode0, rest.Mode2, rest.Mode5}
	for _, mode := range modes {
		t.Run(fmt.Sprintf("DualWriterMode %d", mode), func(t *testing.T) {
			helper := setupHelperFull(t, mode, manifestFile, features...)
			ctx := t.Context()

			client := helper.GetResourceClient(apis.ResourceClientArgs{
				User: helper.Org1.Admin,
				GVR:  gvrSettings,
			})

			// Render the openapi spec
			if mode == rest.Mode5 {
				apis.VerifyOpenAPISnapshots(t, "testdata", gvrSettings.GroupVersion(), helper)
			}

			// writeSettings writes a known settings state with a fresh secret and returns
			// the resulting object. Each subtest calls this to establish its own baseline.
			writeSettings := func(t *testing.T) *unstructured.Unstructured {
				t.Helper()
				settings := &unstructured.Unstructured{
					Object: map[string]any{
						"apiVersion": testAppID + "/v0alpha1",
						"kind":       "Settings",
						"metadata":   map[string]any{"name": instanceName},
						"spec":       map[string]any{"url": "https://api.example.com"},
						"secure": map[string]any{
							"apiKey": map[string]any{"create": "my-secret-value"},
						},
					},
				}
				// Settings that exist are enabled, so the first write creates them.
				_, err := client.Resource.Create(ctx, settings, metav1.CreateOptions{})
				if apierrors.IsAlreadyExists(err) {
					_, err = client.Resource.Update(ctx, settings, metav1.UpdateOptions{})
				}
				require.NoError(t, err)
				obj, err := client.Resource.Get(ctx, instanceName, metav1.GetOptions{})
				require.NoError(t, err)
				return obj
			}

			// The settings of a plugin exist once it is installed, which creating them does.
			t.Run("settings do not exist until they are created", func(t *testing.T) {
				_, err := client.Resource.Get(ctx, instanceName, metav1.GetOptions{})
				require.True(t, apierrors.IsNotFound(err), "expected not found, got %v", err)

				list, err := client.Resource.List(ctx, metav1.ListOptions{})
				require.NoError(t, err)
				require.Empty(t, list.Items)
			})

			t.Run("patch updates settings using resourceVersion test", func(t *testing.T) {
				current := writeSettings(t)
				require.NotEmpty(t, current.GetResourceVersion(), "PATCH test op needs a resourceVersion")

				patchData, err := json.Marshal([]map[string]any{
					{
						"op":    "test",
						"path":  "/metadata/resourceVersion",
						"value": current.GetResourceVersion(),
					},
					{
						"op":    "replace",
						"path":  "/spec/url",
						"value": "https://patched.example.com",
					},
				})
				require.NoError(t, err)

				obj, err := client.Resource.Patch(ctx, instanceName, types.JSONPatchType, patchData, metav1.PatchOptions{})
				require.NoError(t, err)

				require.Equal(t, instanceName, obj.GetName())
				if mode < rest.Mode5 {
					require.NotEmpty(t, obj.GetUID(), "PATCH needs the legacy-backed settings resource to look persisted")
				}
				require.NotEmpty(t, obj.GetResourceVersion(), "PATCH response should include a resourceVersion")

				spec, ok := obj.Object["spec"].(map[string]any)
				require.True(t, ok)
				require.Equal(t, map[string]any{"url": "https://patched.example.com"}, spec)
			})

			t.Run("patch with stale resourceVersion test fails after separate update", func(t *testing.T) {
				current := writeSettings(t)
				staleRV := current.GetResourceVersion()
				require.NotEmpty(t, staleRV, "stale patch test needs an initial resourceVersion")

				update := func(url string) {
					_, err := client.Resource.Update(ctx, &unstructured.Unstructured{
						Object: map[string]any{
							"apiVersion": testAppID + "/v0alpha1",
							"kind":       "Settings",
							"metadata":   map[string]any{"name": instanceName},
							"spec":       map[string]any{"url": url},
						},
					}, metav1.UpdateOptions{})
					require.NoError(t, err)
				}

				// The legacy resource version has a precision of a millisecond, so
				// update until it advances.
				n := 0
				require.Eventually(t, func() bool {
					n++
					update(fmt.Sprintf("https://updated-%d.example.com", n))
					latest, err := client.Resource.Get(ctx, instanceName, metav1.GetOptions{})
					require.NoError(t, err)
					return latest.GetResourceVersion() != staleRV
				}, 3*time.Second, 25*time.Millisecond, "separate update should advance resourceVersion")

				patchData, err := json.Marshal([]map[string]any{
					{
						"op":    "test",
						"path":  "/metadata/resourceVersion",
						"value": staleRV,
					},
					{
						"op":    "replace",
						"path":  "/spec/url",
						"value": "https://stale.example.com",
					},
				})
				require.NoError(t, err)

				_, err = client.Resource.Patch(ctx, instanceName, types.JSONPatchType, patchData, metav1.PatchOptions{})
				helper.RequireApiErrorStatus(err, metav1.StatusReasonInvalid, http.StatusUnprocessableEntity)
			})

			t.Run("update persists jsonData and returns secure key references", func(t *testing.T) {
				obj := writeSettings(t)

				require.Equal(t, instanceName, obj.GetName())

				spec, ok := obj.Object["spec"].(map[string]any)
				require.True(t, ok)
				require.Equal(t, map[string]any{"url": "https://api.example.com"}, spec)

				// Secure values are top-level and must be returned as opaque name references, never raw values.
				secure, ok := obj.Object["secure"].(map[string]any)
				require.True(t, ok, "expected top-level secure field")
				apiKeyVal, ok := secure["apiKey"].(map[string]any)
				require.True(t, ok, "expected apiKey entry in secure")
				name, _ := apiKeyVal["name"].(string)
				require.NotEmpty(t, name, "expected name reference for apiKey")
				if mode < rest.Mode5 {
					// Legacy storage uses a deterministic hash prefix.
					require.Contains(t, name, "lps-sv-", "name should use the legacy plugin secure value prefix")
				}
			})

			t.Run("stores settings under the plugin ID in the shared group", func(t *testing.T) {
				if mode == rest.Mode0 {
					t.Skip("legacy-only storage")
				}
				served := writeSettings(t)
				require.Equal(t, instanceName, served.GetName())
				require.Equal(t, testAppID+"/v0alpha1", served.GetAPIVersion())
				svcCtx, _ := identity.WithServiceIdentity(ctx, helper.Org1.OrgID)
				require.EventuallyWithT(t, func(c *assert.CollectT) {
					if mode == rest.Mode2 {
						// Mirrored writes run in the background, so one can be lost or land out of order. Rewrite until ours is stored.
						writeSettings(t)
					}
					rsp, err := helper.GetEnv().ResourceClient.Read(svcCtx, &resourcepb.ReadRequest{Key: &resourcepb.ResourceKey{
						Namespace: client.Args.Namespace,
						Group:     apppluginV0.GROUP,
						Resource:  apppluginV0.APP_RESOURCE_NAME,
						Name:      testAppID,
					}})
					require.NoError(c, err)
					stored := &unstructured.Unstructured{}
					require.NoError(c, stored.UnmarshalJSON(rsp.Value))
					require.Equal(c, testAppID, stored.GetName())
					require.Equal(c, apppluginV0.GROUP+"/v0alpha1", stored.GetAPIVersion())
					require.Equal(c, served.Object["spec"], stored.Object["spec"])
				}, 10*time.Second, 250*time.Millisecond)
			})

			t.Run("list returns the settings resource after write", func(t *testing.T) {
				writeSettings(t)

				list, err := client.Resource.List(ctx, metav1.ListOptions{})
				require.NoError(t, err)
				require.Len(t, list.Items, 1)
				require.Equal(t, instanceName, list.Items[0].GetName())
			})

			t.Run("update with name-only entry keeps existing value", func(t *testing.T) {
				// Establish a known state with a fresh secret, then capture the name reference.
				obj := writeSettings(t)
				secure, ok := obj.Object["secure"].(map[string]any)
				require.True(t, ok, "expected top-level secure field")
				apiKeyVal, ok := secure["apiKey"].(map[string]any)
				require.True(t, ok, "expected apiKey entry in secure")
				existingName, ok := apiKeyVal["name"].(string)
				require.True(t, ok, "expected name string in apiKey")

				// Update sending back the name reference — should be a no-op for the secure value.
				_, err := client.Resource.Update(ctx, &unstructured.Unstructured{
					Object: map[string]any{
						"apiVersion": testAppID + "/v0alpha1",
						"kind":       "Settings",
						"metadata":   map[string]any{"name": instanceName},
						"spec":       map[string]any{"url": "https://api.example.com"},
						"secure": map[string]any{
							"apiKey": map[string]any{"name": existingName},
						},
					},
				}, metav1.UpdateOptions{})
				require.NoError(t, err)

				obj, err = client.Resource.Get(ctx, instanceName, metav1.GetOptions{})
				require.NoError(t, err)
				secure, ok = obj.Object["secure"].(map[string]any)
				require.True(t, ok, "expected top-level secure field")
				_, hasAPIKey := secure["apiKey"]
				require.True(t, hasAPIKey, "apiKey should still be present after name-only update")
			})

			t.Run("patch can add a new secure value", func(t *testing.T) {
				writeSettings(t)

				obj, err := client.Resource.Patch(ctx, instanceName, types.JSONPatchType, []byte(`[
						{"op":"add","path":"/secure/patchedSecret","value":{"create":"patched-secret-value"}}
					]`), metav1.PatchOptions{})
				require.NoError(t, err)

				secure, ok := obj.Object["secure"].(map[string]any)
				require.True(t, ok, "expected top-level secure field")

				patchedSecret, ok := secure["patchedSecret"].(map[string]any)
				require.True(t, ok, "expected patchedSecret entry in secure")

				name, _ := patchedSecret["name"].(string)
				require.NotEmpty(t, name, "expected name reference for patchedSecret")
				if mode < rest.Mode5 {
					require.Contains(t, name, "lps-sv-", "name should use the legacy plugin secure value prefix")
				}
			})

			t.Run("check health", func(t *testing.T) {
				t.Skip("backend plugin not loading yet")

				health, err := client.Resource.Get(ctx, instanceName, metav1.GetOptions{}, "health")
				require.NoError(t, err)

				status, _, _ := unstructured.NestedString(health.Object, "status")
				require.Equal(t, "OK", status)
			})

			t.Run("get not-found for wrong name", func(t *testing.T) {
				_, err := client.Resource.Get(ctx, "does-not-exist", metav1.GetOptions{})
				require.Error(t, err)
				statusErr := helper.AsStatusError(err)
				require.Equal(t, metav1.StatusReasonNotFound, statusErr.Status().Reason)
			})

			// ActionAppAccess is granted to RoleViewer (and therefore all org roles),
			// so editors and viewers can read plugin settings just like admins.
			t.Run("editor and viewer can get settings", func(t *testing.T) {
				writeSettings(t)
				for _, user := range []apis.User{helper.Org1.Editor, helper.Org1.Viewer} {
					t.Run(string(user.Identity.GetOrgRole()), func(t *testing.T) {
						c := helper.GetResourceClient(apis.ResourceClientArgs{
							User: user,
							GVR:  gvrSettings,
						})
						obj, err := c.Resource.Get(ctx, instanceName, metav1.GetOptions{})
						require.NoError(t, err)
						require.Equal(t, instanceName, obj.GetName())
					})
				}
			})

			t.Run("delete removes the settings and create restores them", func(t *testing.T) {
				writeSettings(t)

				require.NoError(t, client.Resource.Delete(ctx, instanceName, metav1.DeleteOptions{}))
				_, err := client.Resource.Get(ctx, instanceName, metav1.GetOptions{})
				require.True(t, apierrors.IsNotFound(err), "expected not found, got %v", err)
				list, err := client.Resource.List(ctx, metav1.ListOptions{})
				require.NoError(t, err)
				require.Empty(t, list.Items)

				obj := writeSettings(t)
				require.Equal(t, map[string]any{"url": "https://api.example.com"}, obj.Object["spec"])
			})

			// Creating and deleting settings installs and removes the plugin, which needs
			// plugins:install.
			t.Run("editor and viewer cannot create or delete settings", func(t *testing.T) {
				require.NoError(t, client.Resource.Delete(ctx, instanceName, metav1.DeleteOptions{}))
				for _, user := range []apis.User{helper.Org1.Editor, helper.Org1.Viewer} {
					t.Run(string(user.Identity.GetOrgRole()), func(t *testing.T) {
						c := helper.GetResourceClient(apis.ResourceClientArgs{User: user, GVR: gvrSettings})
						_, err := c.Resource.Create(ctx, &unstructured.Unstructured{Object: map[string]any{
							"apiVersion": testAppID + "/v0alpha1",
							"kind":       "Settings",
							"metadata":   map[string]any{"name": instanceName},
							"spec":       map[string]any{"url": "https://other.example.com"},
						}}, metav1.CreateOptions{})
						require.True(t, apierrors.IsForbidden(err), "expected forbidden, got %v", err)
					})
				}
				writeSettings(t)
				for _, user := range []apis.User{helper.Org1.Editor, helper.Org1.Viewer} {
					t.Run(string(user.Identity.GetOrgRole()), func(t *testing.T) {
						c := helper.GetResourceClient(apis.ResourceClientArgs{User: user, GVR: gvrSettings})
						err := c.Resource.Delete(ctx, instanceName, metav1.DeleteOptions{})
						require.True(t, apierrors.IsForbidden(err), "expected forbidden, got %v", err)
					})
				}
				_, err := client.Resource.Get(ctx, instanceName, metav1.GetOptions{})
				require.NoError(t, err, "the settings are kept")
			})

			// Writing settings needs plugins:write, as for the legacy settings endpoint.
			t.Run("editor and viewer cannot update settings", func(t *testing.T) {
				writeSettings(t)
				for _, user := range []apis.User{helper.Org1.Editor, helper.Org1.Viewer} {
					t.Run(string(user.Identity.GetOrgRole()), func(t *testing.T) {
						c := helper.GetResourceClient(apis.ResourceClientArgs{
							User: user,
							GVR:  gvrSettings,
						})
						_, err := c.Resource.Update(ctx, &unstructured.Unstructured{Object: map[string]any{
							"apiVersion": testAppID + "/v0alpha1",
							"kind":       "Settings",
							"metadata":   map[string]any{"name": instanceName},
							"spec":       map[string]any{"url": "https://other.example.com"},
						}}, metav1.UpdateOptions{})
						require.True(t, apierrors.IsForbidden(err), "expected forbidden, got %v", err)

						_, err = c.Resource.Patch(ctx, instanceName, types.MergePatchType,
							[]byte(`{"spec":{"url":"https://other.example.com"}}`), metav1.PatchOptions{})
						require.True(t, apierrors.IsForbidden(err), "expected forbidden, got %v", err)
					})
				}
				obj, err := client.Resource.Get(ctx, instanceName, metav1.GetOptions{})
				require.NoError(t, err)
				url, _, _ := unstructured.NestedString(obj.Object, "spec", "url")
				require.Equal(t, "https://api.example.com", url, "the settings are unchanged")
			})
		})
	}
}

// setupHelperWithManifest installs and enables the test app manifest.
func setupHelperWithManifest(t *testing.T, mode rest.DualWriterMode, extraFeatures ...string) *apis.K8sTestHelper {
	return setupHelperFull(t, mode, "app-sdk-manifest.json", extraFeatures...)
}

// setupHelperFull installs the test app with the named testdata manifest, or
// with no manifest when manifestFile is empty.
func setupHelperFull(t *testing.T, mode rest.DualWriterMode, manifestFile string, extraFeatures ...string) *apis.K8sTestHelper {
	t.Helper()
	return setupHelperWithPlugin(t, mode, testAppSetup{manifestFile: manifestFile}, extraFeatures...)
}

// testAppSetup changes the test app before Grafana loads it.
type testAppSetup struct {
	pluginID string
	// manifestFile is a testdata manifest to install.
	manifestFile string
	// manifest is installed as the app's manifest, in place of manifestFile.
	manifest []byte
	// routes are added to the app's plugin.json.
	routes []map[string]any
	// noBackend loads the app without its backend, which has no binary to
	// start, so the plugin store registers it.
	noBackend bool
	// autoEnabled marks the app auto-enabled in its plugin.json.
	autoEnabled bool
	// noSettingsAPI keeps the test on the original plugin routes without router middleware.
	noSettingsAPI   bool
	pluginMetadata  bool
	noMetadataRoles bool
	noPluginRecord  bool
}

func setupHelperWithPlugin(t *testing.T, mode rest.DualWriterMode, setup testAppSetup, extraFeatures ...string) *apis.K8sTestHelper {
	t.Helper()
	pluginID := cmp.Or(setup.pluginID, testAppID)
	setup.pluginMetadata = setup.pluginMetadata || (!setup.noSettingsAPI && slices.Contains(extraFeatures, featuremgmt.FlagApppluginsRewriteLegacyAPIs))
	manifestFile := setup.manifestFile
	withManifest := manifestFile != ""

	// The settings API alone enables the router, which serves both the settings
	// and the manifest APIs.
	features := slices.Clone(extraFeatures)
	if !setup.noSettingsAPI {
		features = append(features, featuremgmt.FlagApppluginsRegisterAPIServer)
	}
	// Local plugins reach the metadata API through Plugin records, which
	// pluginInstallAPISync creates once pluginStoreServiceLoading has the plugin
	// store load them.
	if setup.pluginMetadata && !setup.noMetadataRoles {
		features = append(features, featuremgmt.FlagPluginStoreServiceLoading)
		if !setup.noPluginRecord {
			features = append(features, featuremgmt.FlagPluginInstallAPISync)
		}
	}

	baseOpts := testinfra.GrafanaOpts{
		DisableAnonymous:                 true,
		OpenFeatureStaticProvider:        true,
		SecretsManagerEnableDBMigrations: true,
		EnableFeatureToggles:             features,
		UnifiedStorageConfig: map[string]setting.UnifiedStorageConfig{
			fmt.Sprintf("app.%s", pluginID): {
				DualWriterMode: mode,
			},
		},
	}
	if setup.pluginMetadata {
		baseOpts.APIServerRuntimeConfig = "plugins.grafana.app/v0alpha1=true"
	}

	// Create the grafana dir, then copy the test-app plugin into its plugins directory
	// so the router discovers it and serves the test-app API group.
	dir, cfgPath := testinfra.CreateGrafDir(t, baseOpts)

	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	repoRoot := filepath.Join(filepath.Dir(thisFile), "..", "..", "..", "..")
	testAppSrc := filepath.Join(repoRoot, "pkg", "plugins", "manager", "testdata", pluginID)
	testAppDst := filepath.Join(dir, "plugins", pluginID)

	require.NoError(t, os.CopyFS(testAppDst, os.DirFS(testAppSrc)))

	manifestName := "app-sdk-manifest.json"
	if manifestFile == "plugin.api.json" {
		manifestName = manifestFile
	}
	manifestDst := filepath.Join(testAppDst, manifestName)
	switch {
	case setup.manifest != nil:
		require.NoError(t, os.WriteFile(manifestDst, setup.manifest, 0o600))
	case withManifest:
		manifest, err := os.ReadFile(filepath.Join(filepath.Dir(thisFile), "testdata", manifestFile)) //nolint:gosec // a fixture of this test
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(manifestDst, manifest, 0o600)) //nolint:gosec // the copy of the plugin this test made
	}

	if setup.routes != nil || setup.noBackend || setup.autoEnabled {
		pluginJSON := filepath.Join(testAppDst, "plugin.json")
		raw, err := os.ReadFile(pluginJSON) //nolint:gosec // the copy of plugin.json this test made
		require.NoError(t, err)
		var plugin map[string]any
		require.NoError(t, json.Unmarshal(raw, &plugin))
		if setup.routes != nil {
			plugin["routes"] = setup.routes
		}
		if setup.noBackend {
			plugin["backend"] = false
			delete(plugin, "executable")
		}
		if setup.autoEnabled {
			plugin["autoEnabled"] = true
		}
		raw, err = json.Marshal(plugin)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(pluginJSON, raw, 0o600))
	}

	helper := apis.NewK8sTestHelperWithOpts(t, apis.K8sTestHelperOpts{
		GrafanaOpts: testinfra.GrafanaOpts{
			Dir:     dir,
			DirPath: cfgPath,
		},
	})
	t.Cleanup(func() { helper.Shutdown() })
	if setup.pluginMetadata && !setup.noPluginRecord {
		if setup.noMetadataRoles {
			namespace := helper.Namespacer(helper.Org1.Admin.Identity.GetOrgID())
			value, err := json.Marshal(map[string]any{
				"apiVersion": "plugins.grafana.app/v0alpha1", "kind": "Plugin",
				"metadata": map[string]any{"name": pluginID, "namespace": namespace},
				"spec":     map[string]any{"id": pluginID, "version": "1.0.0"},
			})
			require.NoError(t, err)
			ctx := identity.WithServiceIdentityContext(t.Context(), helper.Org1.Admin.Identity.GetOrgID())
			_, err = helper.GetEnv().ResourceClient.Create(ctx, &resourcepb.CreateRequest{
				Key:   &resourcepb.ResourceKey{Group: "plugins.grafana.app", Resource: "plugins", Namespace: namespace, Name: pluginID},
				Value: value,
			})
			require.NoError(t, err)
		} else {
			client := helper.GetResourceClient(apis.ResourceClientArgs{User: helper.Org1.Admin, GVR: schema.GroupVersionResource{
				Group: "plugins.grafana.app", Version: "v0alpha1", Resource: "plugins",
			}})
			require.EventuallyWithT(t, func(c *assert.CollectT) {
				_, err := client.Resource.List(t.Context(), metav1.ListOptions{})
				require.NoError(c, err)
				plugin, err := client.Resource.Get(t.Context(), pluginID, metav1.GetOptions{})
				require.NoError(c, err, "pluginInstallAPISync creates the plugin's record")
				require.NotNil(c, plugin)
			}, 30*time.Second, 250*time.Millisecond)
		}
	}
	if !setup.noSettingsAPI {
		// Grafana can accept requests before the router has loaded the plugin's API.
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			rsp := apis.DoRequest(helper, apis.RequestParams{User: helper.Org1.Admin, Path: "/apis/" + pluginID + "/v0alpha1"}, &metav1.APIResourceList{})
			if !assert.Equal(c, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body)) {
				return
			}
			assert.True(c, slices.ContainsFunc(rsp.Result.APIResources, func(resource metav1.APIResource) bool {
				return resource.Name == "app"
			}))
		}, 30*time.Second, 100*time.Millisecond)
	}
	return helper
}
