package pluginroute

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/kube-openapi/pkg/spec3"

	manifestroutes "github.com/grafana/grafana-plugin-sdk-go/v3/routes"
)

// The API server's request deadline ends a request that is not long-running.
// A route operation that declares extensionLongRunning is not given one, with
// or without an API server, and every other request still is.
func TestLongRunningRoutes(t *testing.T) {
	for name, plugin := range map[string]func() testAppPlugin{
		"api server":  testPlugin,
		"routes only": routesOnlyPlugin,
	} {
		t.Run(name, func(t *testing.T) {
			p := plugin()
			paths := p.Group.Versions[0].OpenAPI.Paths
			paths["/things"].Get.AddExtension(manifestroutes.ExtensionLongRunning, true)
			stream := testOperation("stream")
			stream.AddExtension(manifestroutes.ExtensionLongRunning, true)
			paths["/%73tream"] = spec3.PathProps{Get: stream}
			paths["/stream"] = spec3.PathProps{Post: testOperation("postStream")}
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
