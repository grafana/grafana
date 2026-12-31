package clientmiddleware

import (
	"context"

	"github.com/open-feature/go-sdk/openfeature"

	"github.com/grafana/grafana-plugin-sdk-go/backend"

	"github.com/grafana/grafana/pkg/plugins/backendplugin/chunked"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
)

// NewChunkedQueryMiddleware creates a backend.HandlerMiddleware that routes
// QueryData calls through QueryChunkedData when the datasources.chunkedQueries
// feature toggle is enabled, buffering chunks into a QueryDataResponse.
func NewChunkedQueryMiddleware() backend.HandlerMiddleware {
	featureClient := openfeature.NewDefaultClient()
	return backend.HandlerMiddlewareFunc(func(next backend.Handler) backend.Handler {
		return &ChunkedQueryMiddleware{
			BaseHandler:   backend.NewBaseHandler(next),
			featureClient: featureClient,
		}
	})
}

// ChunkedQueryMiddleware switches single-tenant QueryData calls to QueryChunkedData
// when enabled via feature toggle. Because it runs above CachingMiddleware and
// instrumentation, chunked queries automatically bypass the query cache and report
// under EndpointQueryChunkedData.
type ChunkedQueryMiddleware struct {
	backend.BaseHandler
	featureClient openfeature.IClient
}

func (m *ChunkedQueryMiddleware) QueryData(ctx context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
	if req == nil || !m.featureClient.Boolean(ctx, featuremgmt.FlagDatasourcesChunkedQueries, false, openfeature.EvaluationContextFromContext(ctx)) {
		return m.BaseHandler.QueryData(ctx, req)
	}

	ctx = backend.WithEndpoint(ctx, backend.EndpointQueryChunkedData)
	collector := chunked.NewResponseCollector(req.Queries...)
	chunkedReq := &backend.QueryChunkedDataRequest{
		PluginContext: req.PluginContext,
		Headers:       req.Headers,
		Queries:       req.Queries,
		Format:        backend.DataFrameFormat_ARROW,
	}

	if err := m.BaseHandler.QueryChunkedData(ctx, chunkedReq, collector); err != nil {
		return nil, err
	}
	return collector.Response(), nil
}

// QueryChunkedData passes chunked requests straight through. It is declared
// explicitly to satisfy TestQueryDataQueryChunkedDataParity.
func (m *ChunkedQueryMiddleware) QueryChunkedData(ctx context.Context, req *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error {
	return m.BaseHandler.QueryChunkedData(ctx, req, w)
}
