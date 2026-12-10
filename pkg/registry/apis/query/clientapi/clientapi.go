package clientapi

import (
	"context"
	"net/http"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	data "github.com/grafana/grafana-plugin-sdk-go/experimental/apis/datasource/v0alpha1"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/chunked"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
)

type Response struct {
	QDR     *backend.QueryDataResponse
	Headers http.Header
}

type QueryDataClient interface {
	QueryData(ctx context.Context, req data.QueryDataRequest) (*backend.QueryDataResponse, error)

	// QueryChunkedData runs the query and calls sink.OnChunk once per record, in order, instead of
	// collecting the frames into one QueryDataResponse, and returns a nil response.
	//
	// A client that cannot stream the request runs it as a regular query and returns the response
	// without having called sink.OnChunk, so the caller answers it the regular way.
	//
	// When it returns an error after sink.OnChunk was called, the receiver has already been given part of the result.
	//
	// When it returns both a response and an error, nothing was sent to sink: the caller answers with the response, which
	// carries the error, as it does for the response of a regular query.
	QueryChunkedData(ctx context.Context, req data.QueryDataRequest, sink chunked.RawChunkReceiver) (*backend.QueryDataResponse, error)
}

type InstanceConfigurationSettings struct {
	FeatureToggles                featuremgmt.FeatureToggles
	SQLExpressionCellLimit        int64
	SQLExpressionOutputCellLimit  int64
	SQLExpressionQueryLengthLimit int64
	SQLExpressionTimeout          time.Duration
	ExpressionsEnabled            bool
}

type Instance interface {
	GetDataSourceClient(ctx context.Context, ref data.DataSourceRef) (QueryDataClient, error)
	// fetch information on the grafana instance (e.g. feature toggles)
	GetSettings() InstanceConfigurationSettings
	GetLogger() log.Logger // returns the instance's logger. this logs instance-specific data too
	ReportMetrics()        // some metrics are only reported at the end
}

type InstanceProvider interface {
	GetInstance(ctx context.Context, logger log.Logger, headers map[string]string) (Instance, error)
	GetMode() string
}
