package query

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apiserver/pkg/server/filters"

	claims "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	dataapi "github.com/grafana/grafana-plugin-sdk-go/experimental/apis/datasource/v0alpha1"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/expr"
	"github.com/grafana/grafana/pkg/expr/metrics"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/chunked"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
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
			name:           "a successful stream without records sends JSONL headers and an empty body",
			client:         &streamHandlerClient{},
			wantHTTPStatus: http.StatusOK,
			wantStreamed:   true,
			wantLines:      0,
			wantReported:   http.StatusOK,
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
			var reported []int
			builder := &QueryAPIBuilder{
				metrics: metrics.NewQueryServiceExpressionsMetrics(prometheus.NewRegistry()),
				converter: &expr.ResultConverter{
					Features: featuremgmt.WithFeatures(),
					Tracer:   tracing.InitializeTracerForTest(),
				},
				instanceProvider:       mockInstanceProvider{client: tt.client},
				tracer:                 tracing.InitializeTracerForTest(),
				log:                    log.New("test"),
				legacyDatasourceLookup: &mockLegacyDataSourceLookup{},
				reportStatus:           func(_ context.Context, code int) { reported = append(reported, code) },
			}
			ctx := claims.WithAuthInfo(identity.WithRequester(t.Context(), mockUser{}), &mockAuthInfo{})
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/query", bytes.NewReader([]byte(streamHandlerQuery)))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "text/jsonl")
			rec := httptest.NewRecorder()

			// The API server timeout filter buffers headers until Write or WriteHeader.
			handler := filters.WithTimeout(http.HandlerFunc(builder.QueryDatasources), func(r *http.Request) (*http.Request, bool, func(), *k8serrors.StatusError) {
				return r, false, func() {}, nil
			})
			handler.ServeHTTP(rec, req)
			resp := rec.Result()
			t.Cleanup(func() { assert.NoError(t, resp.Body.Close()) })

			assert.Equal(t, tt.wantHTTPStatus, rec.Code)
			assert.Equal(t, []int{tt.wantReported}, reported, "reportStatus is called once, with the status of the response")
			assert.Zero(t, tt.client.queryDataCalls, "the query runs once, through QueryChunkedData")
			if !tt.wantStreamed {
				assert.NotContains(t, resp.Header.Get("Content-Type"), "jsonl")
				assert.Empty(t, resp.Header.Get("X-Accel-Buffering"))
				assert.NotEqual(t, "no-store", resp.Header.Get("Cache-Control"))
				assert.True(t, json.Valid(rec.Body.Bytes()), "a regular response is one JSON body: %s", rec.Body.String())
				return
			}
			assert.Equal(t, "text/jsonl", resp.Header.Get("Content-Type"))
			assert.Equal(t, "no", resp.Header.Get("X-Accel-Buffering"))
			assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
			if tt.wantLines == 0 {
				assert.Empty(t, rec.Body.String())
				return
			}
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
}
