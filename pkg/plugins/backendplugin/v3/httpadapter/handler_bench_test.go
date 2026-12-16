package httpadapter

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"google.golang.org/grpc"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
)

// benchmarkRequest is a request as a host forwards it: the headers a browser
// and a proxy add, and the caller's credentials, which are not forwarded.
func benchmarkRequest(method string, body []byte) *http.Request {
	var reader io.Reader = http.NoBody
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req := httptest.NewRequest(method, "/apis/example.grafana.app/v1alpha1/namespaces/default/widgets/w-1/render?from=now-1h&to=now", reader)
	if body == nil {
		// A server sets NoBody on a request without one.
		req.Body = http.NoBody
	}
	for key, value := range map[string]string{
		"Accept":            "application/json, text/plain, */*",
		"Accept-Encoding":   "gzip, deflate, br",
		"Accept-Language":   "en-US,en;q=0.9",
		"Content-Type":      "application/json",
		"User-Agent":        "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36",
		"X-Forwarded-For":   "10.0.0.1",
		"X-Forwarded-Host":  "grafana.example.com",
		"X-Forwarded-Proto": "https",
		"X-Request-Id":      "2f0b8e6c-6a1e-4b8f-9c55-1d2e3f4a5b6c",
		"Traceparent":       "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
		"Authorization":     "Bearer not-a-real-token",
		"Cookie":            "grafana_session=not-a-real-session",
		"X-Grafana-Id":      "not-a-real-id-token",
	} {
		req.Header.Set(key, value)
	}
	ctx := WithRouteInfo(req.Context(), RouteInfo{
		Group:     "example.grafana.app",
		Version:   "v1alpha1",
		Namespace: "default",
		Path:      "widgets/{name}/render",
	})
	return req.WithContext(ctx)
}

func BenchmarkRequestFromHTTP(b *testing.B) {
	body := bytes.Repeat([]byte("x"), 4<<10)
	for _, bc := range []struct {
		name   string
		method string
		body   []byte
	}{
		{"get", http.MethodGet, nil},
		{"post 4KiB", http.MethodPost, body},
	} {
		b.Run(bc.name, func(b *testing.B) {
			req := benchmarkRequest(bc.method, bc.body)
			reader := bytes.NewReader(bc.body)
			if bc.body != nil {
				req.Body = io.NopCloser(reader)
			}
			b.ReportAllocs()
			for b.Loop() {
				if bc.body != nil {
					reader.Reset(bc.body)
				}
				if _, err := requestFromHTTP(req); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkReadBody(b *testing.B) {
	for _, size := range []int{64, 4 << 10, 1 << 20, 2 << 20} {
		body := bytes.Repeat([]byte("x"), size)
		for _, knownLength := range []bool{true, false} {
			length := int64(-1)
			name := strconv.Itoa(size) + "/unknown"
			if knownLength {
				length = int64(size)
				name = strconv.Itoa(size) + "/known"
			}
			b.Run(name, func(b *testing.B) {
				reader := bytes.NewReader(body)
				req := &http.Request{Body: io.NopCloser(reader), ContentLength: length}
				b.ReportAllocs()
				b.SetBytes(int64(size))
				for b.Loop() {
					reader.Reset(body)
					if _, err := readBody(req); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

// benchmarkClient answers every call with the same responses.
type benchmarkClient struct {
	responses []*pluginproto.CallRouteResponse
}

func (c *benchmarkClient) CallRoute(context.Context, *pluginproto.CallRouteRequest) (grpc.ServerStreamingClient[pluginproto.CallRouteResponse], error) {
	return &testCallRouteResponseReceiver{responses: c.responses}, nil
}

// benchmarkResponseWriter discards the response, and can flush, as a server's
// writer can.
type benchmarkResponseWriter struct {
	header http.Header
}

func (w *benchmarkResponseWriter) Header() http.Header         { return w.header }
func (w *benchmarkResponseWriter) Write(p []byte) (int, error) { return len(p), nil }
func (w *benchmarkResponseWriter) WriteHeader(int)             {}
func (w *benchmarkResponseWriter) Flush()                      {}

func BenchmarkHandlerFunc(b *testing.B) {
	headers := map[string][]string{
		"Content-Type":  {"application/json"},
		"Cache-Control": {"no-store"},
		"X-Request-Id":  {"2f0b8e6c-6a1e-4b8f-9c55-1d2e3f4a5b6c"},
	}
	chunk := bytes.Repeat([]byte("x"), 1024)
	streamed := make([]*pluginproto.CallRouteResponse, 0, 100)
	streamed = append(streamed, callRouteResponse(http.StatusOK, headers, chunk))
	for range 99 {
		streamed = append(streamed, callRouteResponse(0, nil, chunk))
	}
	for _, bc := range []struct {
		name      string
		responses []*pluginproto.CallRouteResponse
	}{
		{"one response", []*pluginproto.CallRouteResponse{callRouteResponse(http.StatusOK, headers, chunk)}},
		{"stream of " + strconv.Itoa(len(streamed)), streamed},
	} {
		b.Run(bc.name, func(b *testing.B) {
			handler := HandlerFunc(&benchmarkClient{responses: bc.responses})
			req := benchmarkRequest(http.MethodGet, nil)
			w := &benchmarkResponseWriter{header: http.Header{}}
			b.ReportAllocs()
			for b.Loop() {
				clear(w.header)
				handler(w, req)
			}
		})
	}
}
