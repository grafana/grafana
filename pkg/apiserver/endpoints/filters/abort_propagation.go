package filters

import (
	"context"
	"errors"
	"net/http"
	"sync"

	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/apiserver/pkg/endpoints/metrics"
	"k8s.io/apiserver/pkg/endpoints/request"
)

var registerAbortRepanic sync.Once

// WithAbortPropagation lets an http.ErrAbortHandler panic reach net/http. Then a response
// that is aborted after its headers were sent ends with a closed connection (HTTP/1.1) or a
// stream reset (HTTP/2). Without it, the response ends with a clean EOF, and a reader takes a
// truncated text/jsonl stream as complete.
//
// WithTimeoutForNonLongRunningRequests panics with http.ErrAbortHandler when a request times
// out after the handler started to write. WithPanicRecovery swallows that panic when
// utilruntime.ReallyCrash is false, which Grafana sets so that other panics return a 500.
// The process-wide panic handler that this function registers re-panics only
// http.ErrAbortHandler. That also skips the abort metric and log in WithPanicRecovery, so
// this filter records them before it re-panics.
//
// This filter must be installed outside DefaultBuildHandlerChain.
func WithAbortPropagation(handler http.Handler, resolver request.RequestInfoResolver) http.Handler {
	registerAbortRepanic.Do(func() {
		utilruntime.PanicHandlers = append(utilruntime.PanicHandlers, func(_ context.Context, r any) {
			if isAbortHandlerPanic(r) {
				panic(r)
			}
		})
	})

	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		defer func() {
			if r := recover(); r != nil {
				if isAbortHandlerPanic(r) {
					recordRequestAbort(req, resolver)
				}
				panic(r)
			}
		}()
		handler.ServeHTTP(w, req)
	})
}

func isAbortHandlerPanic(r any) bool {
	err, ok := r.(error)
	return ok && errors.Is(err, http.ErrAbortHandler)
}

// recordRequestAbort records the same metric and log as WithPanicRecovery in
// k8s.io/apiserver/pkg/server/filters.
func recordRequestAbort(req *http.Request, resolver request.RequestInfoResolver) {
	var info *request.RequestInfo
	if resolver != nil {
		if resolved, err := resolver.NewRequestInfo(req); err == nil {
			info = resolved
		}
	}
	metrics.RecordRequestAbort(req, info)
	utilruntime.HandleErrorWithContext(req.Context(), nil, "Timeout or abort while handling", "method", req.Method, "URI", req.RequestURI)
}
