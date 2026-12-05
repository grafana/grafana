package router

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/grafana/authlib/types"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
)

// filteringAll is a NamespaceGroups that is not the default one, so the router
// builds a view per namespace, though it hides nothing.
type filteringAll struct{}

func (filteringAll) Allowed(context.Context, string, string) (bool, error) { return true, nil }

// BenchmarkGrafanaRouterNamespaceViews measures the documents a caller with a
// namespace gets when the router filters by namespace: the view is scoped, so
// each document is the one for the groups installed there.
func BenchmarkGrafanaRouterNamespaceViews(b *testing.B) {
	backends := make([]Backend, 100)
	for i := range backends {
		group := fmt.Sprintf("app-%d.grafana.app", i)
		backends[i] = &fakeBackend{group: testAPIGroup(group, "v1"), key: "1"}
	}
	router := NewGrafanaRouter(staticLoader{backends: backends}, nil)
	if err := router.SetGroupVisibility(nil, filteringAll{}); err != nil {
		b.Fatal(err)
	}
	if err := router.reconcile(b.Context()); err != nil {
		b.Fatal(err)
	}
	user := &identity.StaticRequester{Type: types.TypeUser, UserUID: "user", OrgID: 1, Namespace: "stacks-1"}

	for name, target := range map[string]string{
		"apis":      "/apis",
		"openapi":   "/openapi/v3",
		"agents_md": discoveryAgentsMD,
		"agents":    discoveryAgentsHTML,
	} {
		b.Run(name, func(b *testing.B) {
			req := newRequestAs(http.MethodGet, target, user)
			req.Header.Set("Accept", "application/json")
			w := &benchmarkResponseWriter{header: http.Header{}}
			b.ReportAllocs()
			for b.Loop() {
				clear(w.header)
				router.HandleFunc(w, req)
			}
		})
	}
}
