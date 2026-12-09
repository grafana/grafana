package query

import (
	"context"

	"github.com/grafana/grafana/pkg/api/dtos"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/expr"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/chunked"
	"github.com/grafana/grafana/pkg/registry/apis/query/clientapi"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/dsquerierclient"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/validations"
)

// QueryDataStream runs a request and hands each record of the datasource response to sink as it
// arrives, instead of returning one QueryDataResponse.
//
// Only a request for a single datasource without expressions, that does not come from alerting and
// whose client can forward chunked responses is streamed. For any other request it returns
// handled=false and an unused sink, and the caller is expected to use QueryData.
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
) (handled bool, err error) {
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
		return false, err
	}

	return s.queryDataStream(ctx, user, reqDTO, sink)
}

func (s *ServiceImpl) queryDataStream(ctx context.Context, user identity.Requester, reqDTO dtos.MetricRequest, sink chunked.RawChunkReceiver) (bool, error) {
	if s.headers[models.FromAlertHeaderName] == "true" {
		return false, nil
	}

	parsedReq, err := parseMetricRequest(ctx, s.log, s.dataSourceCache, user, false, reqDTO, true)
	if err != nil {
		return false, err
	}

	// Expressions need every input before they can run, so they cannot be streamed.
	if parsedReq.hasExpression || len(parsedReq.parsedQueries) != 1 {
		return false, nil
	}

	req, ds, err := s.singleDatasourceRequest(parsedReq)
	if err != nil {
		return false, err
	}

	qsDsClient, ok, err := s.qsDatasourceClientBuilder.BuildClient(ds.Type, ds.UID)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil // single tenant flow
	}

	chunkedClient, ok := qsDsClient.(clientapi.ChunkedQueryDataClient)
	if !ok || !chunkedClient.CanQueryChunked(ctx) {
		return false, nil
	}

	k8sReq, err := expr.ConvertBackendRequestToDataRequest(req)
	if err != nil {
		return false, err
	}

	return true, chunkedClient.QueryChunkedData(ctx, *k8sReq, sink)
}
