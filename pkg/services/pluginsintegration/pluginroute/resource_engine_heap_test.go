package pluginroute

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
)

// Keep a batch alive through GC to distinguish resident state from the temporary
// allocations reported by BenchmarkResourceEngineBuild. Run each engine in a
// separate process when comparing numbers; global metrics can retain state.
func BenchmarkResourceEngineRetained(b *testing.B) {
	for _, engine := range []struct {
		name  string
		build func(string, *app.ManifestData, Options) (*Handler, error)
	}{{"server", NewHandler}, {"endpoints", newEndpointPrototype}, {"endpoints-lazy-v2", newLazyEndpointPrototype}, {"endpoints-lazy-v2-warmed", newWarmedLazyEndpointPrototype}} {
		b.Run(engine.name, func(b *testing.B) {
			const groups = 20
			build := func(i int) *Handler {
				manifest := testPlugin().Manifests[0]
				manifest.Group = fmt.Sprintf("plugin%d.ext.grafana.app", i)
				h, err := engine.build(fmt.Sprintf("example-app-%d", i), manifest, allowAll(testOptions()))
				if err != nil {
					b.Fatal(err)
				}
				return h
			}
			for i := range groups {
				build(i).Destroy()
			}
			var retained int64
			for b.Loop() {
				runtime.GC()
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				handlers := make([]*Handler, groups)
				for i := range groups {
					handlers[i] = build(i)
				}
				runtime.GC()
				runtime.ReadMemStats(&after)
				retained += int64(after.HeapAlloc) - int64(before.HeapAlloc)
				runtime.KeepAlive(handlers)
				for _, h := range handlers {
					h.Destroy()
				}
			}
			b.ReportMetric(float64(retained)/float64(b.N*groups), "retained-B/group")
		})
	}
}

func newWarmedLazyEndpointPrototype(pluginID string, manifest *app.ManifestData, opts Options) (*Handler, error) {
	h, err := newLazyEndpointPrototype(pluginID, manifest, opts)
	if err != nil {
		return nil, err
	}
	res := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/openapi/v2", nil)
	req.Header.Set("Accept", "application/json")
	withRequester(h).ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		h.Destroy()
		return nil, fmt.Errorf("warming OpenAPI: status %d", res.Code)
	}
	return h, nil
}
