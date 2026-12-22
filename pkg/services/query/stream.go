package query

import (
	"context"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana/pkg/api/dtos"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/expr"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/chunked"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/dsquerierclient"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/validations"
)

// QueryDataStream runs a request and hands each record of the datasource response to sink as it
// arrives, instead of returning one QueryDataResponse. It returns handled=true when it did.
//
// Only single-datasource requests without expressions can stream. The only rule
// queries supported are single instant Prometheus recording queries. Otherwise it returns handled=false, a nil
// response and an unused sink, and the caller is expected to use QueryData.
//
// A client that cannot stream the request answers it as a regular query: QueryDataStream then returns
// that response with handled=false, and the caller answers with it instead of running the query again.
//
// A returned error is only a stream error when sink received at least one record. Otherwise nothing
// was written and the caller can report it like any other query error.
func QueryDataStream(
	ctx context.Context,
	log log.Logger,
	dscache datasources.CacheService,
	exprService *expr.Service,
	reqDTO dtos.MetricRequest,
	qsDatasourceClientBuilder dsquerierclient.QSDatasourceClientBuilder,
	headers map[string]string,
	concurrentQueryLimit int,
	sink chunked.RawChunkReceiver,
) (rsp *backend.QueryDataResponse, handled bool, err error) {
	s := &ServiceImpl{
		log:                        log,
		dataSourceCache:            dscache,
		expressionService:          exprService,
		dataSourceRequestValidator: validations.ProvideValidator(),
		qsDatasourceClientBuilder:  qsDatasourceClientBuilder,
		headers:                    headers,
		concurrentQueryLimit:       concurrentQueryLimit,
	}

	user, err := identity.GetRequester(ctx)
	if err != nil {
		return nil, false, err
	}

	return s.queryDataStream(ctx, user, reqDTO, sink)
}

func (s *ServiceImpl) queryDataStream(ctx context.Context, user identity.Requester, reqDTO dtos.MetricRequest, sink chunked.RawChunkReceiver) (*backend.QueryDataResponse, bool, error) {
	recording := s.headers[models.FromAlertHeaderName] == "true"
	if recording {
		// The ruler converts instant vectors to numbers itself. Other rules
		// still need the expression engine, even without explicit expressions.
		if s.headers["X-Rule-Type"] != string(models.RuleTypeRecording) || len(reqDTO.Queries) != 1 {
			return nil, false, nil
		}
		q := reqDTO.Queries[0]
		if !q.Get("instant").MustBool() || q.Get("range").MustBool() {
			return nil, false, nil
		}
	}

	parsedReq, err := parseMetricRequest(ctx, s.log, s.dataSourceCache, user, false, reqDTO, true)
	if err != nil {
		return nil, false, err
	}

	// Expressions need every input before they can run, so they cannot be streamed.
	if parsedReq.hasExpression || len(parsedReq.parsedQueries) != 1 {
		return nil, false, nil
	}

	req, ds, err := s.singleDatasourceRequest(parsedReq)
	if err != nil {
		return nil, false, err
	}
	if recording && ds.Type != datasources.DS_PROMETHEUS {
		return nil, false, nil
	}

	qsDsClient, ok, err := s.qsDatasourceClientBuilder.BuildClient(ds.Type, ds.UID)
	if err != nil {
		return nil, false, err
	}
	if !ok {
		return nil, false, nil // the classic /api/ds/query service has no query-service client
	}

	k8sReq, err := expr.ConvertBackendRequestToDataRequest(req)
	if err != nil {
		return nil, false, err
	}

	rsp, err := qsDsClient.QueryChunkedData(ctx, *k8sReq, sink)
	// A response means the client did not stream: nothing went to the sink.
	return rsp, rsp == nil, err
}
