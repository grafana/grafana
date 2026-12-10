package router

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
	"github.com/grafana/grafana/apps/custom/pkg/manifests"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

func BenchmarkCustomAPISnapshot(b *testing.B) {
	for _, count := range []int{10, 100, 1000} {
		b.Run(fmt.Sprintf("groups=%d", count), func(b *testing.B) {
			c, err := newStoredCustomAPIs(PluginDependencies{}, time.Hour)
			if err != nil {
				b.Fatal(err)
			}
			backends := make([]Backend, count)
			for i := range backends {
				backends[i] = newNSBackend(fmt.Sprintf("api%04d.default.x.grafana.app", i), "key")
			}
			c.cache.Add("default", &storedNamespace{backends: backends, readAt: time.Now()})
			group := backends[count-1].Group().Name
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if !c.IsCurrent("default", group, "key") {
					b.Fatal("missing snapshot")
				}
			}
		})
	}
}

func BenchmarkCustomAPIRouting(b *testing.B) {
	for _, count := range []int{10, 100, 1000} {
		b.Run(fmt.Sprintf("groups=%d", count), func(b *testing.B) {
			c, err := newStoredCustomAPIs(PluginDependencies{}, time.Hour)
			if err != nil {
				b.Fatal(err)
			}
			backends := make([]Backend, count)
			for i := range backends {
				backends[i] = newNSBackend(fmt.Sprintf("api%04d.stacks-1.x.grafana.app", i), fmt.Sprintf("key-%d", i))
			}
			c.cache.Add("stacks-1", &storedNamespace{backends: backends, readAt: time.Now()})
			r := NewGrafanaRouter(staticLoader{}, nil)
			r.SetCustomAPIs(c, CustomAPILimits{})
			if err := r.reconcile(b.Context()); err != nil {
				b.Fatal(err)
			}
			b.Cleanup(r.closeWatches)
			for _, path := range []string{"/apis", "/apis/" + backends[count-1].Group().Name + "/v1/namespaces/stacks-1/widgets"} {
				b.Run(path, func(b *testing.B) {
					req := newRequestAs(http.MethodGet, path, userIn1)
					rec := httptest.NewRecorder()
					r.HandleFunc(rec, req)
					if rec.Code != http.StatusOK {
						b.Fatalf("status %d: %s", rec.Code, rec.Body.String())
					}
					w := &benchmarkResponseWriter{header: make(http.Header)}
					b.ReportAllocs()
					for b.Loop() {
						clear(w.header)
						r.HandleFunc(w, req)
					}
				})
			}
		})
	}
}

func BenchmarkCustomAPIHandlerLoad(b *testing.B) {
	for _, count := range []int{1, 10} {
		b.Run(fmt.Sprintf("kinds=%d", count), func(b *testing.B) {
			c, err := newStoredCustomAPIs(PluginDependencies{Unified: &resource.MockResourceClient{}}, time.Hour)
			if err != nil {
				b.Fatal(err)
			}
			kinds := make([]customv0alpha1.CustomKind, count)
			for i := range kinds {
				kinds[i] = testCustomKind("stacks-1", "inventory", fmt.Sprintf("Kind%d", i), fmt.Sprintf("kinds%d", i))
			}
			built, errs := manifests.Build([]customv0alpha1.CustomAPI{testCustomAPI("stacks-1", "inventory")}, kinds)
			if len(errs) != 0 {
				b.Fatal(errs)
			}
			backend, err := c.backend(manifests.API{Manifest: built[0]})
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				h, err := backend.Load(b.Context())
				if err != nil {
					b.Fatal(err)
				}
				h.(destroyer).Destroy()
			}
		})
	}
}

func BenchmarkCustomAPIStaleRefresh(b *testing.B) {
	c, err := newStoredCustomAPIs(PluginDependencies{}, time.Minute)
	if err != nil {
		b.Fatal(err)
	}
	started, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	c.read = func(context.Context, string) (manifests.Definitions, error) {
		close(started)
		<-release
		return manifests.Definitions{}, nil
	}
	c.SetOnChange(func(context.Context, string, []Backend) { close(finished) })
	c.cache.Add("default", &storedNamespace{readAt: time.Now().Add(-time.Hour)})
	b.Cleanup(func() { close(release); <-finished })
	if _, err := c.Backends(b.Context(), "default"); err != nil {
		b.Fatal(err)
	}
	<-started
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := c.Backends(b.Context(), "default"); err != nil {
			b.Fatal(err)
		}
	}
}
