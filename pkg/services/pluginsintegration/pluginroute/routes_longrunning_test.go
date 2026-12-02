package pluginroute

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/kube-openapi/pkg/spec3"

	"github.com/grafana/grafana/pkg/plugins/definition"
)

// The API server's request deadline ends a request that is not long-running.
// A route operation that declares extensionLongRunning is not given one, with
// or without an API server, and every other request still is.
func TestLongRunningRoutes(t *testing.T) {
	for name, plugin := range map[string]func() definition.PluginDefinition{
		"api server":  testPlugin,
		"routes only": routesOnlyPlugin,
	} {
		t.Run(name, func(t *testing.T) {
			p := plugin()
			p.Manifests[0].Versions[0].OpenAPI.Paths["/things"].Get.AddExtension(extensionLongRunning, true)
			stream := testOperation("stream")
			stream.AddExtension(extensionLongRunning, true)
			p.Manifests[0].Versions[0].OpenAPI.Paths["/%73tream"] = spec3.PathProps{Get: stream}
			p.Manifests[0].Versions[0].OpenAPI.Paths["/stream"] = spec3.PathProps{Post: testOperation("postStream")}
			client := &fakeRouteClient{}
			opts := allowAll(testOptions())
			opts.ClientV3 = client
			handler := withRequester(loadHandler(t, p, opts))
			root := "/apis/example.ext.grafana.app/v1alpha1"

			hasDeadline := func(path string) bool {
				t.Helper()
				client.ctx = nil
				get(t, handler, path)
				require.NotNil(t, client.ctx, "%s did not reach the plugin", path)
				_, ok := client.ctx.Deadline()
				return ok
			}
			require.False(t, hasDeadline(root+"/things"), "a long-running route has no deadline")
			require.False(t, hasDeadline(root+"/stream"), "an escaped route pattern has no deadline")
			require.False(t, hasDeadline(root+"/%73tream"), "an escaped request path has no deadline")
			require.True(t, hasDeadline(root+"/namespaces/default/widgets"), "any other route keeps its deadline")
		})
	}
}

// Only a boolean true declares an operation long-running.
func TestIsLongRunningOperation(t *testing.T) {
	for value, want := range map[any]bool{true: true, false: false, "true": false, 1: false} {
		op := testOperation("op")
		op.AddExtension(extensionLongRunning, value)
		require.Equal(t, want, isLongRunningOperation(op), "%#v", value)
	}
	require.False(t, isLongRunningOperation(testOperation("op")))
}
