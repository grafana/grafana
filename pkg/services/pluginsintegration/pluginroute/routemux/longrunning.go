package routemux

import (
	"net/http"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/kube-openapi/pkg/spec3"

	manifestroutes "github.com/grafana/grafana-app-sdk/routes"
)

// longRunningMarker is the handler registered for each operation on the mux
// LongRunning builds; it is looked up, never served.
type longRunningMarker bool

func (longRunningMarker) ServeHTTP(http.ResponseWriter, *http.Request) {}

// LongRunning returns whether a request is for an operation that
// isLongRunning reports, matched the way Wrap matches it, or nil when no
// operation is. It is called by the API server's filters, several times, on
// every request the group serves, so a request is rejected from its method
// alone when no route declares that method long-running, then from its path
// by the index, and only the rest are looked up in the mux.
func LongRunning(group string, versions []Version, isLongRunning func(*spec3.Operation) bool) func(*http.Request) bool {
	// Every operation is registered, not only the long-running ones, so the mux
	// picks between overlapping routes as Wrap's does, and a HEAD operation
	// declared on its own is not matched by its route's GET pattern.
	mux := http.NewServeMux()
	index := newRouteIndex(group)
	var methods methodSet
	for _, version := range versions {
		root := "/apis/" + schema.GroupVersion{Group: group, Version: version.Name}.String() + "/"
		for _, route := range version.Routes {
			ops := manifestroutes.Operations(&route.Operations)
			var long methodSet
			for method, op := range ops {
				isLong := isLongRunning(op)
				if isLong {
					long |= methodBit(method)
				}
				mux.Handle(method+" "+root+route.Pattern, longRunningMarker(isLong))
			}
			// ServeMux matches HEAD against a GET pattern.
			if ops[http.MethodHead] == nil && long&methodBit(http.MethodGet) != 0 {
				long |= methodBit(http.MethodHead)
			}
			if long != 0 {
				index.add(version.Name, route, long)
				methods |= long
			}
		}
	}
	if methods == 0 {
		return nil
	}
	return func(r *http.Request) bool {
		method := methodBit(r.Method)
		if methods&method == 0 || index.methods(r.URL.Path)&method == 0 {
			return false
		}
		h, _ := mux.Handler(r)
		long, ok := h.(longRunningMarker)
		return ok && bool(long)
	}
}
