package query

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/experimental/apis/datasource/v0alpha1"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/chunked"
	"github.com/grafana/grafana/pkg/registry/apis/query/clientapi"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

type recordingSink struct {
	chunks []*pluginv2.QueryChunkedDataResponse
}

func (s *recordingSink) OnChunk(c *pluginv2.QueryChunkedDataResponse) error {
	s.chunks = append(s.chunks, c)
	return nil
}

// chunkedTestClient is a testClient that can also forward chunked responses.
type chunkedTestClient struct {
	testClient
	chunks      []*pluginv2.QueryChunkedDataResponse
	chunkErr    error
	fallback    *backend.QueryDataResponse // answered instead of streaming
	chunkCalls  int
	chunkedWith v0alpha1.QueryDataRequest
}

func (c *chunkedTestClient) QueryChunkedData(_ context.Context, req v0alpha1.QueryDataRequest, sink chunked.RawChunkReceiver) (*backend.QueryDataResponse, error) {
	c.chunkCalls++
	c.chunkedWith = req
	if c.fallback != nil {
		return c.fallback, nil
	}
	for _, chunk := range c.chunks {
		if err := sink.OnChunk(chunk); err != nil {
			return nil, err
		}
	}
	return nil, c.chunkErr
}

const (
	streamQueryA = `{"refId":"A","datasource":{"uid":"gIEkMvIVz","type":"postgres"}}`
	streamQueryB = `{"refId":"B","datasource":{"uid":"gIEkMvIVz","type":"postgres"}}`
	// a query for another datasource
	streamQueryC = `{"refId":"C","datasource":{"uid":"sEx6ZvSVk","type":"testdata"}}`
	// an expression on top of query A
	streamExpr = `{"refId":"E","datasource":{"uid":"__expr__","type":"__expr__"},"type":"math","expression":"$A + 1"}`
)

func TestQueryDataStream(t *testing.T) {
	frameChunks := []*pluginv2.QueryChunkedDataResponse{
		{RefId: "A", FrameId: "0", Frame: []byte(`{"schema":{"fields":[]},"data":{"values":[]}}`), Format: pluginv2.DataFrameFormat_JSON},
		{RefId: "A", FrameId: "0", Frame: []byte(`{"data":{"values":[]}}`), Format: pluginv2.DataFrameFormat_JSON},
		{RefId: "B", FrameId: "0", Frame: []byte(`{"schema":{"fields":[]},"data":{"values":[]}}`), Format: pluginv2.DataFrameFormat_JSON},
	}

	t.Run("returns the response of a client that did not stream, with nothing sent to the sink", func(t *testing.T) {
		fallback := &backend.QueryDataResponse{Responses: backend.Responses{"A": {Status: backend.StatusOK}}}
		client := &chunkedTestClient{fallback: fallback}
		tc := setup(t, true, client)
		sink := &recordingSink{}

		rsp, handled, err := tc.queryService.queryDataStream(t.Context(), tc.signedInUser, metricRequestWithQueries(t, streamQueryA), sink)

		require.NoError(t, err)
		assert.False(t, handled, "the caller answers it the regular way")
		assert.Same(t, fallback, rsp)
		assert.Empty(t, sink.chunks)
		assert.Zero(t, client.queryDataCalls, "the query must not run a second time")
	})

	t.Run("forwards every record of a single datasource query without buffering", func(t *testing.T) {
		client := &chunkedTestClient{chunks: frameChunks}
		tc := setup(t, true, client)
		sink := &recordingSink{}

		_, handled, err := tc.queryService.queryDataStream(t.Context(), tc.signedInUser, metricRequestWithQueries(t, streamQueryA, streamQueryB), sink)

		require.NoError(t, err)
		assert.True(t, handled)
		assert.Equal(t, frameChunks, sink.chunks, "records are forwarded as they are, in order")
		assert.Equal(t, 1, client.chunkCalls)
		assert.Zero(t, client.queryDataCalls, "the buffered QueryData must not run as well")
		require.Len(t, client.chunkedWith.Queries, 2)
	})

	t.Run("reports an error before the first record without writing anything", func(t *testing.T) {
		client := &chunkedTestClient{chunkErr: errors.New("boom")}
		tc := setup(t, true, client)
		sink := &recordingSink{}

		_, handled, err := tc.queryService.queryDataStream(t.Context(), tc.signedInUser, metricRequestWithQueries(t, streamQueryA), sink)

		assert.True(t, handled)
		require.ErrorContains(t, err, "boom")
		assert.Empty(t, sink.chunks)
	})

	t.Run("returns the error that ends a stream after some records", func(t *testing.T) {
		client := &chunkedTestClient{chunks: frameChunks[:1], chunkErr: errors.New("interrupted")}
		tc := setup(t, true, client)
		sink := &recordingSink{}

		_, handled, err := tc.queryService.queryDataStream(t.Context(), tc.signedInUser, metricRequestWithQueries(t, streamQueryA), sink)

		assert.True(t, handled)
		require.ErrorContains(t, err, "interrupted")
		assert.Len(t, sink.chunks, 1)
	})

	notStreamable := []struct {
		name    string
		client  func() clientapi.QueryDataClient
		queries []string
		headers map[string]string
	}{
		{
			name:    "a request with an expression",
			client:  func() clientapi.QueryDataClient { return &chunkedTestClient{} },
			queries: []string{streamQueryA, streamExpr},
		},
		{
			// An expression on top of a query is a second datasource, so only a request with nothing but
			// expressions reaches the expression check.
			name:    "a request with only expressions",
			client:  func() clientapi.QueryDataClient { return &chunkedTestClient{} },
			queries: []string{streamExpr},
		},
		{
			name:    "a request for more than one datasource",
			client:  func() clientapi.QueryDataClient { return &chunkedTestClient{} },
			queries: []string{streamQueryA, streamQueryC},
		},
		{
			name:    "a request that comes from alerting",
			client:  func() clientapi.QueryDataClient { return &chunkedTestClient{} },
			queries: []string{streamQueryA},
			headers: map[string]string{models.FromAlertHeaderName: "true"},
		},
		{
			name:    "a recording rule with a range query",
			client:  func() clientapi.QueryDataClient { return &chunkedTestClient{} },
			queries: []string{`{"refId":"A","datasource":{"uid":"demo","type":"prometheus"},"instant":true,"range":true}`},
			headers: map[string]string{models.FromAlertHeaderName: "true", "X-Rule-Type": "recording"},
		},
		{
			name:    "a recording rule with an expression",
			client:  func() clientapi.QueryDataClient { return &chunkedTestClient{} },
			queries: []string{streamQueryA, streamExpr},
			headers: map[string]string{models.FromAlertHeaderName: "true", "X-Rule-Type": "recording"},
		},
		{
			name:    "a non-Prometheus recording rule",
			client:  func() clientapi.QueryDataClient { return &chunkedTestClient{} },
			queries: []string{`{"refId":"A","datasource":{"uid":"gIEkMvIVz","type":"postgres"},"instant":true}`},
			headers: map[string]string{models.FromAlertHeaderName: "true", "X-Rule-Type": "recording"},
		},
	}
	for _, tt := range notStreamable {
		t.Run("falls back to the buffered path for "+tt.name, func(t *testing.T) {
			client := tt.client()
			tc := setup(t, true, client)
			tc.queryService.headers = tt.headers
			sink := &recordingSink{}

			_, handled, err := tc.queryService.queryDataStream(t.Context(), tc.signedInUser, metricRequestWithQueries(t, tt.queries...), sink)

			require.NoError(t, err)
			assert.False(t, handled)
			assert.Empty(t, sink.chunks)
			if c, ok := client.(*chunkedTestClient); ok {
				assert.Zero(t, c.chunkCalls)
			}
		})
	}

	t.Run("falls back to the buffered path in a single tenant setup", func(t *testing.T) {
		tc := setup(t, false, nil)
		sink := &recordingSink{}

		_, handled, err := tc.queryService.queryDataStream(t.Context(), tc.signedInUser, metricRequestWithQueries(t, streamQueryA), sink)

		require.NoError(t, err)
		assert.False(t, handled)
	})
}
