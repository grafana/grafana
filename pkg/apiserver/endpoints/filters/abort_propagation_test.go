package filters

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/apimachinery/pkg/util/sets"
	genericapifilters "k8s.io/apiserver/pkg/endpoints/filters"
	"k8s.io/apiserver/pkg/endpoints/metrics"
	"k8s.io/apiserver/pkg/endpoints/request"
	genericfilters "k8s.io/apiserver/pkg/server/filters"
	"k8s.io/component-base/metrics/legacyregistry"
)

const abortTestFirstLine = `{"refId":"A","frameId":"1"}` + "\n"

func TestWithAbortPropagation(t *testing.T) {
	disableReallyCrash(t)
	metrics.Register()

	for _, tc := range []struct {
		name  string
		http2 bool
	}{
		{name: "HTTP/1.1"},
		{name: "HTTP/2", http2: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("timeout after the first line aborts the stream instead of a clean EOF", func(t *testing.T) {
				release := make(chan struct{})
				srv := newAbortTestServer(t, tc.http2, func(w http.ResponseWriter, req *http.Request) {
					w.Header().Set("Content-Type", "text/jsonl")
					_, _ = io.WriteString(w, abortTestFirstLine)
					w.(http.Flusher).Flush()

					// Stands in for the request deadline, and then ignores it like a stuck plugin.
					req.Context().Value(abortTestCancelKey{}).(context.CancelFunc)()
					<-release
				})
				t.Cleanup(func() { close(release) })

				abortsBefore := requestAbortsTotal(t)
				resp := postAbortTestRequest(t, srv, tc.http2)
				defer func() { _ = resp.Body.Close() }()

				require.Equal(t, http.StatusOK, resp.StatusCode)
				body, err := io.ReadAll(resp.Body)
				require.Error(t, err, "a truncated stream must not end with a clean EOF")
				require.Equal(t, abortTestFirstLine, string(body))
				require.Equal(t, abortsBefore+1, requestAbortsTotal(t))
			})

			t.Run("panic before the first write still returns 500", func(t *testing.T) {
				srv := newAbortTestServer(t, tc.http2, func(http.ResponseWriter, *http.Request) {
					panic("handler failure")
				})

				resp := postAbortTestRequest(t, srv, tc.http2)
				defer func() { _ = resp.Body.Close() }()

				require.Equal(t, http.StatusInternalServerError, resp.StatusCode)
				body, err := io.ReadAll(resp.Body)
				require.NoError(t, err)
				require.Contains(t, string(body), "This request caused apiserver to panic.")
			})
		})
	}
}

func TestWithAbortPropagationPanicHandler(t *testing.T) {
	disableReallyCrash(t)
	WithAbortPropagation(http.NotFoundHandler(), nil)

	require.NotPanics(t, func() {
		defer utilruntime.HandleCrash()
		panic("background goroutine failure")
	}, "other panics keep the ReallyCrash = false behavior")

	require.PanicsWithValue(t, http.ErrAbortHandler, func() {
		defer utilruntime.HandleCrash()
		panic(http.ErrAbortHandler)
	})
}

func disableReallyCrash(t *testing.T) {
	t.Helper()
	prev := utilruntime.ReallyCrash
	utilruntime.ReallyCrash = false
	t.Cleanup(func() { utilruntime.ReallyCrash = prev })
}

type abortTestCancelKey struct{}

// newAbortTestServer serves inner behind the same timeout and panic recovery filters, in the
// same order, as DefaultBuildHandlerChain. The request context carries a cancel function so
// that a handler can end the request without a real timer.
func newAbortTestServer(t *testing.T, useHTTP2 bool, inner http.HandlerFunc) *httptest.Server {
	t.Helper()

	resolver := &request.RequestInfoFactory{APIPrefixes: sets.NewString("apis"), GrouplessAPIPrefixes: sets.NewString("api")}
	var handler http.Handler = inner
	handler = genericfilters.WithTimeoutForNonLongRunningRequests(handler, func(*http.Request, *request.RequestInfo) bool { return false })
	handler = withAbortTestCancel(handler)
	handler = genericapifilters.WithRequestInfo(handler, resolver)
	handler = genericfilters.WithPanicRecovery(handler, resolver)
	handler = WithAbortPropagation(handler, resolver)

	srv := httptest.NewUnstartedServer(handler)
	srv.EnableHTTP2 = useHTTP2
	if useHTTP2 {
		srv.StartTLS()
	} else {
		srv.Start()
	}
	t.Cleanup(srv.Close)
	return srv
}

func withAbortTestCancel(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		ctx, cancel := context.WithCancel(req.Context())
		defer cancel()
		handler.ServeHTTP(w, req.WithContext(context.WithValue(ctx, abortTestCancelKey{}, cancel)))
	})
}

func postAbortTestRequest(t *testing.T, srv *httptest.Server, useHTTP2 bool) *http.Response {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/apis/query.grafana.app/v0alpha1/namespaces/default/query", strings.NewReader(`{}`))
	require.NoError(t, err)
	req.Header.Set("Accept", "text/jsonl")

	resp, err := srv.Client().Do(req)
	require.NoError(t, err)

	wantProtoMajor := 1
	if useHTTP2 {
		wantProtoMajor = 2
	}
	require.Equal(t, wantProtoMajor, resp.ProtoMajor)
	return resp
}

func requestAbortsTotal(t *testing.T) float64 {
	t.Helper()

	families, err := legacyregistry.DefaultGatherer.Gather()
	require.NoError(t, err)
	var total float64
	for _, family := range families {
		if family.GetName() != "apiserver_request_aborts_total" {
			continue
		}
		for _, m := range family.GetMetric() {
			total += m.GetCounter().GetValue()
		}
	}
	return total
}
