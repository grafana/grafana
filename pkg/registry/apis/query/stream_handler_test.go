package query

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"syscall"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	claims "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	dataapi "github.com/grafana/grafana-plugin-sdk-go/experimental/apis/datasource/v0alpha1"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/expr"
	"github.com/grafana/grafana/pkg/expr/metrics"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/middleware"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/chunked"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/web"
)

// streamHandlerClient is a datasource client for the handler tests. It sends chunks to the sink and then returns err,
// or, when fallback is set, answers with it without streaming.
type streamHandlerClient struct {
	chunks         []*pluginv2.QueryChunkedDataResponse
	err            error
	fallback       *backend.QueryDataResponse
	queryDataCalls int
}

func (c *streamHandlerClient) QueryData(context.Context, dataapi.QueryDataRequest) (*backend.QueryDataResponse, error) {
	c.queryDataCalls++
	return &backend.QueryDataResponse{Responses: backend.Responses{"A": {Status: backend.StatusOK}}}, nil
}

func (c *streamHandlerClient) QueryChunkedData(_ context.Context, _ dataapi.QueryDataRequest, sink chunked.RawChunkReceiver) (*backend.QueryDataResponse, error) {
	if c.fallback != nil {
		return c.fallback, c.err
	}
	for _, chunk := range c.chunks {
		if err := sink.OnChunk(chunk); err != nil {
			return nil, err
		}
	}
	return nil, c.err
}

const streamHandlerQuery = `{
	"queries": [{"refId": "A", "datasource": {"type": "prometheus", "uid": "demo-prom"}, "expr": "1"}],
	"from": "now-1h",
	"to": "now"
}`

func newStreamingQuery(t *testing.T, client *streamHandlerClient, wantReported int) (*QueryAPIBuilder, *http.Request) {
	t.Helper()
	var reported []int
	builder := &QueryAPIBuilder{
		metrics: metrics.NewQueryServiceExpressionsMetrics(prometheus.NewRegistry()),
		converter: &expr.ResultConverter{
			Features: featuremgmt.WithFeatures(),
			Tracer:   tracing.InitializeTracerForTest(),
		},
		instanceProvider:       mockInstanceProvider{client: client},
		tracer:                 tracing.InitializeTracerForTest(),
		log:                    log.New("test"),
		legacyDatasourceLookup: &mockLegacyDataSourceLookup{},
		reportStatus:           func(_ context.Context, code int) { reported = append(reported, code) },
	}
	ctx := claims.WithAuthInfo(identity.WithRequester(t.Context(), mockUser{}), &mockAuthInfo{})
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/query", bytes.NewReader([]byte(streamHandlerQuery)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/jsonl")

	t.Cleanup(func() {
		assert.Equal(t, []int{wantReported}, reported, "reportStatus is called once, with the status of the response")
		assert.Zero(t, client.queryDataCalls, "the query runs once, through QueryChunkedData")
	})
	return builder, req
}

// TestQueryDatasourcesStreaming covers the outcomes of a request with Accept: text/jsonl in handleQueryOrStream.
func TestQueryDatasourcesStreaming(t *testing.T) {
	downstreamFailure := backend.DataResponse{Error: errors.New("bad query"), Status: backend.StatusInternal, ErrorSource: backend.ErrorSourceDownstream}

	tests := []struct {
		name   string
		client *streamHandlerClient

		wantHTTPStatus int
		wantStreamed   bool
		wantLines      int    // the number of JSONL lines of a streamed response
		wantLastKind   string // the kind of the last line, when it is a Status
		wantReported   int    // the status given to reportStatus
	}{
		{
			name:           "an error before the first record is a regular error response",
			client:         &streamHandlerClient{err: errors.New("the datasource is down")},
			wantHTTPStatus: http.StatusInternalServerError,
			wantReported:   0, // as on the buffered path, the responder reports an error of unknown kind as 0
		},
		{
			name: "a client that did not stream answers with a JSON body and the status of GetResponseCode",
			client: &streamHandlerClient{fallback: &backend.QueryDataResponse{Responses: backend.Responses{
				"A": downstreamFailure,
			}}},
			wantHTTPStatus: http.StatusBadRequest,
			wantReported:   http.StatusBadRequest,
		},
		{
			name: "a response that comes with an error is still answered, as on the buffered path",
			client: &streamHandlerClient{
				fallback: &backend.QueryDataResponse{Responses: backend.Responses{"A": downstreamFailure}},
				err:      errors.New("one query failed"),
			},
			wantHTTPStatus: http.StatusBadRequest,
			wantReported:   http.StatusBadRequest,
		},
		{
			name:           "a failure after some records ends the stream with a Status line",
			client:         &streamHandlerClient{chunks: []*pluginv2.QueryChunkedDataResponse{frameChunk("A", "0")}, err: errors.New("interrupted")},
			wantHTTPStatus: http.StatusOK,
			wantStreamed:   true,
			wantLines:      2,
			wantLastKind:   "Status",
			wantReported:   http.StatusInternalServerError,
		},
		{
			name:           "a stream without a failure has only records",
			client:         &streamHandlerClient{chunks: []*pluginv2.QueryChunkedDataResponse{frameChunk("A", "0"), frameChunk("A", "0")}},
			wantHTTPStatus: http.StatusOK,
			wantStreamed:   true,
			wantLines:      2,
			wantReported:   http.StatusOK,
		},
		{
			name: "a streamed downstream error counts as GetResponseCode counts it",
			client: &streamHandlerClient{chunks: []*pluginv2.QueryChunkedDataResponse{
				frameChunk("A", "0"),
				{RefId: "A", Error: "bad query", Status: 500, ErrorSource: string(backend.ErrorSourceDownstream)},
			}},
			wantHTTPStatus: http.StatusOK,
			wantStreamed:   true,
			wantLines:      2,
			wantReported:   http.StatusBadRequest,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			builder, req := newStreamingQuery(t, tt.client, tt.wantReported)
			rec := httptest.NewRecorder()

			builder.QueryDatasources(rec, req)

			assert.Equal(t, tt.wantHTTPStatus, rec.Code)
			if !tt.wantStreamed {
				assert.NotContains(t, rec.Header().Get("Content-Type"), "jsonl")
				assert.Empty(t, rec.Header().Get("X-Accel-Buffering"))
				assert.NotEqual(t, "no-store", rec.Header().Get("Cache-Control"))
				assert.True(t, json.Valid(rec.Body.Bytes()), "a regular response is one JSON body: %s", rec.Body.String())
				return
			}
			assert.Equal(t, "text/jsonl", rec.Header().Get("Content-Type"))
			assert.Equal(t, "no", rec.Header().Get("X-Accel-Buffering"))
			assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
			lines := readLines(t, rec.Body.String())
			require.Len(t, lines, tt.wantLines)
			last := lines[len(lines)-1]
			if tt.wantLastKind != "" {
				assert.Equal(t, tt.wantLastKind, last["kind"])
				assert.EqualValues(t, tt.wantReported, last["code"])
			} else {
				assert.Equal(t, "A", last["refId"], "the last line is a record")
			}
		})
	}

	t.Run("compresses JSONL when the client accepts gzip", func(t *testing.T) {
		client := &streamHandlerClient{chunks: []*pluginv2.QueryChunkedDataResponse{frameChunk("A", "0")}}
		builder, req := newStreamingQuery(t, client, http.StatusOK)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		builder.QueryDatasources(rec, req)
		require.Equal(t, "gzip", rec.Header().Get("Content-Encoding"))
		lines := readLines(t, gunzip(t, rec.Body.Bytes()))
		require.Len(t, lines, 1)
		assert.Equal(t, "A", lines[0]["refId"])
	})

	// The writer fails after the first flush. One record exercises Close, two exercise the next Flush.
	chunks := []*pluginv2.QueryChunkedDataResponse{frameChunk("A", "0"), frameChunk("A", "1")}
	for _, tt := range []struct {
		name         string
		records      int
		err          error
		wantReported int
	}{
		{"close error", 1, io.ErrClosedPipe, http.StatusInternalServerError},
		{"flush error", 2, io.ErrClosedPipe, http.StatusInternalServerError},
		{"disconnect", 2, syscall.EPIPE, 499},
		{"deadline", 2, context.DeadlineExceeded, http.StatusGatewayTimeout},
	} {
		t.Run("gzip "+tt.name, func(t *testing.T) {
			client := &streamHandlerClient{chunks: chunks[:tt.records]}
			builder, req := newStreamingQuery(t, client, tt.wantReported)
			req.Header.Set("Accept-Encoding", "gzip")
			rec := httptest.NewRecorder()
			builder.QueryDatasources(failingGzipWriter{rec, tt.err}, req)
			assert.Equal(t, http.StatusOK, rec.Code, "the first record committed the HTTP response")
		})
	}
}

func TestRewrittenQueryGzip(t *testing.T) {
	for _, tt := range []struct {
		name         string
		client       *streamHandlerClient
		wantReported int
	}{
		{"stream", &streamHandlerClient{chunks: []*pluginv2.QueryChunkedDataResponse{frameChunk("A", "0")}}, http.StatusOK},
		{"error before the first record", &streamHandlerClient{err: errors.New("datasource unavailable")}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			builder, req := newStreamingQuery(t, tt.client, tt.wantReported)
			req.URL.Path = "/api/ds/query"
			req.Header.Set("Accept-Encoding", "gzip")
			rec := httptest.NewRecorder()
			// queryServiceRewrite invokes the API handler with the response writer already wrapped by Gziper.
			handler := middleware.Gziper()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r.URL.Path = "/apis/datasource.grafana.app/v0alpha1/namespaces/default/query"
				builder.QueryDatasources(w, r)
				if tt.client.err == nil {
					require.True(t, rec.Flushed)
					assertFirstRecordFlushed(t, rec.Body.Bytes())
				}
			}))
			handler.ServeHTTP(web.NewResponseWriter(req.Method, rec), req)
			resp := rec.Result()
			t.Cleanup(func() { assert.NoError(t, resp.Body.Close()) })
			require.Equal(t, "gzip", resp.Header.Get("Content-Encoding"))
			require.Contains(t, resp.Header.Values("Vary"), "Accept-Encoding")
			body := gunzip(t, rec.Body.Bytes())
			require.True(t, json.Valid([]byte(body)), "one decompression must yield a JSON record or error")
		})
	}
}
