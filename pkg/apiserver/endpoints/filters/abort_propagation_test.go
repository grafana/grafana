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

	"github.com/grafana/grafana/pkg/apiserver/endpoints/responsewriter"
)

const abortTestFirstLine = `{"refId":"A","frameId":"1"}` + "\n"

func TestWithAbortPropagation(t *testing.T) {
	disableReallyCrash(t)
	metrics.Register()

	for _, tc := range []struct {
		name      string
		transport abortTestTransport
	}{
		{name: "HTTP/1.1", transport: abortTestHTTP1},
		{name: "HTTP/2", transport: abortTestHTTP2},
		// Grafana connects its internal clients to the handler chain without a net/http server.
		{name: "loopback", transport: abortTestLoopback},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("timeout after the first line aborts the stream instead of a clean EOF", func(t *testing.T) {
				release := make(chan struct{})
				client := newAbortTestClient(t, tc.transport, func(w http.ResponseWriter, req *http.Request) {
					w.Header().Set("Content-Type", "text/jsonl")
					_, _ = io.WriteString(w, abortTestFirstLine)
					w.(http.Flusher).Flush()

					// Stands in for the request deadline, and then ignores it like a stuck plugin.
					req.Context().Value(abortTestCancelKey{}).(context.CancelFunc)()
					<-release
				})
				t.Cleanup(func() { close(release) })

				abortsBefore := requestAbortsTotal(t)
				resp := postAbortTestRequest(t, client, tc.transport)
				defer func() { _ = resp.Body.Close() }()

				require.Equal(t, http.StatusOK, resp.StatusCode)
				body, err := io.ReadAll(resp.Body)
				require.Error(t, err, "a truncated stream must not end with a clean EOF")
				require.Equal(t, abortTestFirstLine, string(body))
				require.Equal(t, abortsBefore+1, requestAbortsTotal(t))
			})

			t.Run("panic before the first write still returns 500", func(t *testing.T) {
				client := newAbortTestClient(t, tc.transport, func(http.ResponseWriter, *http.Request) {
					panic("handler failure")
				})

				resp := postAbortTestRequest(t, client, tc.transport)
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

type abortTestTransport int

const (
	abortTestHTTP1 abortTestTransport = iota
	abortTestHTTP2
	abortTestLoopback
)

// abortTestClient sends requests to a handler chain over one transport.
type abortTestClient struct {
	*http.Client
	baseURL string
}

// newAbortTestClient serves inner behind the same timeout and panic recovery filters, in the
// same order, as DefaultBuildHandlerChain. The request context carries a cancel function so
// that a handler can end the request without a real timer.
func newAbortTestClient(t *testing.T, transport abortTestTransport, inner http.HandlerFunc) abortTestClient {
	t.Helper()

	resolver := &request.RequestInfoFactory{APIPrefixes: sets.NewString("apis"), GrouplessAPIPrefixes: sets.NewString("api")}
	var handler http.Handler = inner
	handler = genericfilters.WithTimeoutForNonLongRunningRequests(handler, func(*http.Request, *request.RequestInfo) bool { return false })
	handler = withAbortTestCancel(handler)
	handler = genericapifilters.WithRequestInfo(handler, resolver)
	handler = genericfilters.WithPanicRecovery(handler, resolver)
	handler = WithAbortPropagation(handler, resolver)

	if transport == abortTestLoopback {
		return abortTestClient{
			// The caller closes the response body.
			//nolint:bodyclose
			Client:  &http.Client{Transport: abortTestRoundTripper(responsewriter.WrapHandler(handler))},
			baseURL: "http://localhost",
		}
	}

	srv := httptest.NewUnstartedServer(handler)
	srv.EnableHTTP2 = transport == abortTestHTTP2
	if srv.EnableHTTP2 {
		srv.StartTLS()
	} else {
		srv.Start()
	}
	t.Cleanup(srv.Close)
	return abortTestClient{Client: srv.Client(), baseURL: srv.URL}
}

type abortTestRoundTripper func(*http.Request) (*http.Response, error)

func (f abortTestRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func withAbortTestCancel(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		ctx, cancel := context.WithCancel(req.Context())
		defer cancel()
		handler.ServeHTTP(w, req.WithContext(context.WithValue(ctx, abortTestCancelKey{}, cancel)))
	})
}

func postAbortTestRequest(t *testing.T, client abortTestClient, transport abortTestTransport) *http.Response {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, client.baseURL+"/apis/query.grafana.app/v0alpha1/namespaces/default/query", strings.NewReader(`{}`))
	require.NoError(t, err)
	req.Header.Set("Accept", "text/jsonl")

	resp, err := client.Do(req)
	require.NoError(t, err)

	wantProtoMajor := 1
	if transport == abortTestHTTP2 {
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
