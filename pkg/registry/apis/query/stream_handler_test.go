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
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	claims "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	dataapi "github.com/grafana/grafana-plugin-sdk-go/experimental/apis/datasource/v0alpha1"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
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
	"queries": [{"refId": "A", "datasource": {"type": "prometheus", "uid": "demo-prom"}, "expr": "1", "instant": true}],
	"from": "now-1h",
	"to": "now"
}`

// TestQueryDatasourcesStreaming covers the outcomes of a request with Accept: text/jsonl in handleQueryOrStream.
func TestQueryDatasourcesStreaming(t *testing.T) {
	downstreamFailure := backend.DataResponse{Error: errors.New("bad query"), Status: backend.StatusInternal, ErrorSource: backend.ErrorSourceDownstream}

	tests := []struct {
		name      string
		client    *streamHandlerClient
		recording bool

		wantHTTPStatus int
		wantStreamed   bool
		wantLines      int    // the number of JSONL lines of a streamed response
		wantLastKind   string // the kind of the last line, when it is a Status
		wantReported   int    // the status given to reportStatus
	}{
		{
			name:           "a recording rule can request application/jsonl",
			recording:      true,
			client:         &streamHandlerClient{chunks: []*pluginv2.QueryChunkedDataResponse{frameChunk("A", "0")}},
			wantHTTPStatus: http.StatusOK,
			wantStreamed:   true,
			wantLines:      1,
			wantReported:   http.StatusOK,
		},
		{
			name:      "a recording rule can receive a buffered response from the streaming client",
			recording: true,
			client: &streamHandlerClient{fallback: &backend.QueryDataResponse{Responses: backend.Responses{
				"A": {Status: backend.StatusOK},
			}}},
			wantHTTPStatus: http.StatusOK,
			wantReported:   http.StatusOK,
		},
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
			var reported []int
			reg := prometheus.NewRegistry()
			builder, err := NewQueryAPIBuilder(featuremgmt.WithFeatures(), mockInstanceProvider{client: tt.client},
				nil, nil, reg, tracing.InitializeTracerForTest(), &mockLegacyDataSourceLookup{}, nil, 4,
				func(_ context.Context, code int) { reported = append(reported, code) })
			require.NoError(t, err)
			ctx := claims.WithAuthInfo(identity.WithRequester(t.Context(), mockUser{}), &mockAuthInfo{})
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/query", bytes.NewReader([]byte(streamHandlerQuery)))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "text/jsonl")
			if tt.recording {
				req.Header.Set("FromAlert", "true")
				req.Header.Set("X-Rule-Type", "recording")
				req.Header.Set("Accept", "application/jsonl")
			}
			rec := httptest.NewRecorder()

			builder.QueryDatasources(rec, req)

			if tt.recording {
				assert.Equal(t, 1.0, testutil.ToFloat64(builder.ruleRequests.WithLabelValues("recording", "1", "1", "0", "instant", "prometheus")))
			} else {
				assert.Zero(t, testutil.CollectAndCount(builder.ruleRequests))
			}
			assert.Equal(t, tt.wantHTTPStatus, rec.Code)
			assert.Equal(t, []int{tt.wantReported}, reported, "reportStatus is called once, with the status of the response")
			assert.Zero(t, tt.client.queryDataCalls, "the query runs once, through QueryChunkedData")
			if !tt.wantStreamed {
				assert.NotContains(t, rec.Header().Get("Content-Type"), "jsonl")
				assert.Empty(t, rec.Header().Get("X-Accel-Buffering"))
				assert.NotEqual(t, "no-store", rec.Header().Get("Cache-Control"))
				assert.True(t, json.Valid(rec.Body.Bytes()), "a regular response is one JSON body: %s", rec.Body.String())
				return
			}
			assert.Equal(t, req.Header.Get("Accept"), rec.Header().Get("Content-Type"))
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
}
