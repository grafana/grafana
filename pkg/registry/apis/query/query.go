package query

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	errorsK8s "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/registry/rest"

	"github.com/grafana/authlib/authn"
	claims "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/experimental/apis/datasource/v0alpha1"
	"github.com/grafana/grafana/pkg/api/dtos"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	query "github.com/grafana/grafana/pkg/apis/datasource/v0alpha1"
	"github.com/grafana/grafana/pkg/components/simplejson"
	"github.com/grafana/grafana/pkg/expr"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/chunked"
	"github.com/grafana/grafana/pkg/services/datasources"
	ds_service "github.com/grafana/grafana/pkg/services/datasources/service"
	"github.com/grafana/grafana/pkg/services/dsquerierclient"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	service "github.com/grafana/grafana/pkg/services/query"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/util/errhttp"
	"github.com/grafana/grafana/pkg/web"
)

type MyCacheService struct {
	legacy ds_service.LegacyDataSourceLookup
}

func (mcs *MyCacheService) GetDatasource(ctx context.Context, datasourceID int64, _ identity.Requester, _ bool) (*datasources.DataSource, error) {
	ref, err := mcs.legacy.GetDataSourceFromDeprecatedFields(ctx, "", datasourceID)
	if err != nil {
		return nil, err
	}
	return &datasources.DataSource{
		UID:  ref.UID,
		Type: ref.Type,
	}, nil
}

func (mcs *MyCacheService) GetDatasourceByUID(ctx context.Context, datasourceUID string, _ identity.Requester, _ bool) (*datasources.DataSource, error) {
	ref, err := mcs.legacy.GetDataSourceFromDeprecatedFields(ctx, datasourceUID, 0)
	if err != nil {
		return nil, err
	}
	return &datasources.DataSource{
		UID:  ref.UID,
		Type: ref.Type,
	}, nil
}

func (b *QueryAPIBuilder) QueryDatasources(w http.ResponseWriter, httpreq *http.Request) {
	w.Header().Set("X-Ds-Querier", b.instanceProvider.GetMode())

	ctx, span := b.tracer.Start(httpreq.Context(), "QueryService.Query")
	defer span.End()
	traceId := span.SpanContext().TraceID()
	connectLogger := b.log.New(
		"traceId", traceId.String(),
		"rule_uid", httpreq.Header.Get("X-Rule-Uid"),
		"client", getClient(ctx),
	)
	responderOnObjectFn := func(statusCode *int, obj runtime.Object) {
		if *statusCode/100 == 4 {
			span.SetStatus(codes.Error, strconv.Itoa(*statusCode))
		}

		if *statusCode >= 500 {
			o, ok := obj.(*query.QueryDataResponse)
			if ok && o.Responses != nil {
				for refId, response := range o.Responses {
					if response.ErrorSource == backend.ErrorSourceDownstream {
						*statusCode = http.StatusBadRequest //force this to be a 400 since it's downstream
						span.SetStatus(codes.Error, strconv.Itoa(*statusCode))
						span.SetAttributes(attribute.String("error.source", "downstream"))
						break
					} else if response.Error != nil {
						connectLogger.Debug("500 error without downstream error source", "error", response.Error, "errorSource", response.ErrorSource, "refId", refId)
						span.SetStatus(codes.Error, "500 error without downstream error source")
					} else {
						span.SetStatus(codes.Error, "500 error without downstream error source and no Error message")
						span.SetAttributes(attribute.String("error.ref_id", refId))
					}
				}
			}
		}
		connectLogger.Debug("responder sending status code", "statusCode", statusCode, "client", getClient(ctx))
		b.reportStatus(ctx, *statusCode)
	}
	responderOnErrorFn := func(err error) {
		connectLogger.Error("error caught in handler", "err", err, "client", getClient(ctx))
		span.SetStatus(codes.Error, "query error")

		if err == nil {
			return
		}

		span.RecordError(err)

		statusCode := 0
		var k8sErr *errorsK8s.StatusError
		switch {
		case errors.As(err, &k8sErr):
			statusCode = int(k8sErr.Status().Code)
		case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded):
			statusCode = http.StatusGatewayTimeout
		case errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled):
			// 499 follows the widely used "client closed request" convention.
			statusCode = 499
		default:
			// we do not know what kind of error it is,
			// we do not know what status code will get assigned to it,
			// so we use the zero to indicate the unknown.
			connectLogger.Debug("Connect: unknown error returned", "error", err)
		}
		b.reportStatus(ctx, statusCode)
	}

	responder := newRawResponderWrapper(ctx, w, responderOnObjectFn, responderOnErrorFn)

	raw := &query.QueryDataRequest{}
	err := web.Bind(httpreq, raw)
	if err != nil {
		connectLogger.Error("Hit unexpected error when reading query", "err", err, "err_type", fmt.Sprintf("%T", err))
		err = errorsK8s.NewBadRequest("error reading query")
		// TODO: can we wrap the error so details are not lost?!
		// errutil.BadRequest(
		// 	"query.bind",
		// 	errutil.WithPublicMessage("Error reading query")).
		// 	Errorf("error reading: %w", err)
		responder.Error(err)
		return
	}

	qdr, streamed, err := handleQueryOrStream(ctx, *raw, *b, httpreq, w, responder, connectLogger)
	if streamed {
		return // the response was already written to w, record by record
	}

	if err != nil {
		connectLogger.Error("execute error", "http code", query.GetResponseCode(qdr), "err", err, "err_type", fmt.Sprintf("%T", err))
		logEmptyRefids(raw.Queries, connectLogger)
		if qdr != nil { // if we have a response, we assume the err is set in the response
			responder.Object(query.GetResponseCode(qdr), &query.QueryDataResponse{
				QueryDataResponse: *qdr,
			})
			return
		}

		var errorDataResponse backend.DataResponse
		badRequestErrors := []error{
			service.ErrInvalidDatasourceID,
			service.ErrNoQueriesFound,
			service.ErrMissingDataSourceInfo,
			service.ErrQueryParamMismatch,
			service.ErrDuplicateRefId,
			datasources.ErrDataSourceNotFound,
		}
		isTypedBadRequestError := false
		for _, badRequestError := range badRequestErrors {
			if errors.Is(err, badRequestError) {
				isTypedBadRequestError = true
			}
		}
		switch {
		case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded):
			connectLogger.Warn(
				"query-service request deadline exceeded",
				"ctx_err", ctx.Err(),
				"cause", context.Cause(ctx),
			)
			errorDataResponse = backend.ErrDataResponseWithSource(408, backend.ErrorSourceDownstream, err.Error())
		case errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled):
			connectLogger.Warn(
				"query-service request cancelled",
				"ctx_err", ctx.Err(),
				"cause", context.Cause(ctx),
			)
			// Client-initiated cancellation — never the apiserver's fault.
			// Tag downstream + status 499 so the response body stays a QueryDataResponse and
			// errhttp.Write doesn't fall back to errutil.Internal (500).
			errorDataResponse = backend.ErrDataResponseWithSource(499, backend.ErrorSourceDownstream, err.Error())
		case isTypedBadRequestError:
			errorDataResponse = backend.ErrDataResponseWithSource(backend.StatusBadRequest, backend.ErrorSourceDownstream, err.Error())
		case strings.Contains(err.Error(), "expression request error"):
			connectLogger.Error("Error calling TransformData in an expression", "err", err)
			errorDataResponse = backend.ErrDataResponseWithSource(backend.StatusBadRequest, backend.ErrorSourceDownstream, err.Error())
		default:
			connectLogger.Error("unknown error, treated as a 500", "err", err)
			responder.Error(err)
			return
		}
		// TODO ensure errors also return the refId wherever possible
		errorRefId := raw.Queries[0].RefID
		if errorRefId == "" {
			errorRefId = "A"
		}

		qdr = &backend.QueryDataResponse{
			Responses: map[string]backend.DataResponse{
				errorRefId: errorDataResponse,
			},
		}
		responder.Object(query.GetResponseCode(qdr), &query.QueryDataResponse{
			QueryDataResponse: *qdr,
		})
		return
	}

	responder.Object(query.GetResponseCode(qdr), &query.QueryDataResponse{
		QueryDataResponse: *qdr, // wrap the backend response as a QueryDataResponse
	})
}

type preparedQuery struct {
	mReq          dtos.MetricRequest
	cache         datasources.CacheService
	headers       map[string]string
	logger        log.Logger
	builder       dsquerierclient.QSDatasourceClientBuilder
	exprSvc       *expr.Service
	reportMetrics func()
}

func prepareQuery(
	ctx context.Context,
	raw query.QueryDataRequest,
	b QueryAPIBuilder,
	httpreq *http.Request,
	connectLogger log.Logger,
) (context.Context, *preparedQuery, error) {
	// Normalize DS refs and build []*simplejson.Json
	jsonQueries := make([]*simplejson.Json, 0, len(raw.Queries))
	for _, q := range raw.Queries {
		if dsRef, derr := getValidDataSourceRef(ctx, q.Datasource, q.DatasourceID, b.legacyDatasourceLookup); derr != nil {
			connectLogger.Error("error getting valid datasource ref", "err", derr)
		} else if dsRef != nil {
			q.Datasource = dsRef
		}

		jsonBytes, err := json.Marshal(q)
		if err != nil {
			connectLogger.Error("error marshalling query", "err", err)
		}

		sjQuery, err := simplejson.NewJson(jsonBytes)
		if err != nil {
			connectLogger.Error("error creating simplejson for query", "err", err)
		}

		jsonQueries = append(jsonQueries, sjQuery)
	}

	mReq := dtos.MetricRequest{
		From:    raw.From,
		To:      raw.To,
		Queries: jsonQueries,
	}

	cache := &MyCacheService{
		legacy: b.legacyDatasourceLookup,
	}
	headers := ExtractKnownHeaders(httpreq.Header)

	instance, err := b.instanceProvider.GetInstance(ctx, connectLogger, headers)
	if err != nil {
		connectLogger.Error("failed to get instance configuration settings", "err", err)
		return nil, nil, err
	}

	instanceConfig := instance.GetSettings()

	logLabels := instance.GetLogContext()
	ctx = log.WithContextualAttributes(ctx, logLabels)
	dsQuerierLoggerWithSlug := connectLogger.New(logLabels...)

	// Datasource client qsDsClientBuilder
	qsDsClientBuilder := dsquerierclient.NewQsDatasourceClientBuilderWithInstance(
		instance,
		ctx,
		dsQuerierLoggerWithSlug,
	)

	// Expressions service
	exprService := expr.NewServiceWithMetrics(
		&setting.Cfg{
			ExpressionsEnabled:            instanceConfig.ExpressionsEnabled,
			SQLExpressionCellLimit:        instanceConfig.SQLExpressionCellLimit,
			SQLExpressionOutputCellLimit:  instanceConfig.SQLExpressionOutputCellLimit,
			SQLExpressionTimeout:          instanceConfig.SQLExpressionTimeout,
			SQLExpressionQueryLengthLimit: instanceConfig.SQLExpressionQueryLengthLimit,
		},
		nil,
		nil,
		instanceConfig.FeatureToggles,
		b.metrics,
		b.tracer,
		qsDsClientBuilder,
	)

	return ctx, &preparedQuery{
		mReq:          mReq,
		cache:         cache,
		headers:       headers,
		logger:        dsQuerierLoggerWithSlug,
		builder:       qsDsClientBuilder,
		exprSvc:       exprService,
		reportMetrics: func() { instance.ReportMetrics() },
	}, nil
}

func handlePreparedQuery(ctx context.Context, pq *preparedQuery, concurrentQueryLimit int) (*backend.QueryDataResponse, error) {
	resp, err := service.QueryData(ctx, pq.logger, pq.cache, pq.exprSvc, pq.mReq, pq.builder, pq.headers, concurrentQueryLimit)
	pq.reportMetrics()
	return resp, err
}

// handleQueryOrStream runs the request. When the caller asked for a JSONL response and the request can be streamed
// (see [service.QueryDataStream]), the response is written to w as it arrives and streamed is true. Otherwise it
// behaves like [handlePreparedQuery]: the full response is returned for the caller to write.
func handleQueryOrStream(
	ctx context.Context,
	raw query.QueryDataRequest,
	b QueryAPIBuilder,
	httpreq *http.Request,
	w http.ResponseWriter,
	responder rest.Responder,
	connectLogger log.Logger,
) (qdr *backend.QueryDataResponse, streamed bool, err error) {
	ctx, pq, err := prepareQuery(ctx, raw, b, httpreq, connectLogger)
	if err != nil {
		responder.Error(err)
		return nil, false, err
	}

	fromAlert := pq.headers[models.FromAlertHeaderName] == "true"
	ruleType := models.RuleType(pq.headers["X-Rule-Type"])
	if fromAlert {
		// Count once before dispatch, including when streaming falls back to a buffered query.
		if ruleType != models.RuleTypeRecording && ruleType != models.RuleTypeAlerting {
			ruleType = "unknown"
		}
		inputs, expression := ruleQueryShape(pq.mReq.Queries)
		b.ruleRequests.WithLabelValues(string(ruleType), inputs, expression).Inc()
	}

	accept := httpreq.Header.Get("Accept")
	recording := accept == "application/jsonl" && fromAlert && ruleType == models.RuleTypeRecording
	if recording || (!fromAlert && chunked.IsRequestingChunkedResponse(accept)) {
		sink := newStreamSink(w)
		if recording {
			sink.contentType = accept
		}
		rsp, handled, err := service.QueryDataStream(ctx, pq.logger, pq.cache, pq.exprSvc, pq.mReq, pq.builder, pq.headers, b.concurrentQueryLimit, sink)
		switch {
		case rsp != nil && !sink.committed():
			// The client did not stream and already ran the query: answer with its response, the regular way,
			// together with its error if it has one, as the buffered path does.
			sink.abort()
			pq.reportMetrics()
			return rsp, false, err
		case err != nil && !sink.committed():
			// Nothing was written yet, so this is a regular query error.
			sink.abort()
			pq.reportMetrics()
			return nil, false, err
		case err != nil:
			connectLogger.Error("streamed query failed after part of the response was sent", "err", err, "client", getClient(ctx))
			code := sink.fail(ctx, err)
			setStreamSpanStatus(ctx, code, err)
			b.reportStatus(ctx, code)
			pq.reportMetrics()
			return nil, true, nil
		case handled:
			code := sink.finish()
			setStreamSpanStatus(ctx, code, nil)
			b.reportStatus(ctx, code)
			pq.reportMetrics()
			return nil, true, nil
		}
		// Not streamable: nothing was written and nothing ran, so run the query the regular way.
	}

	qdr, err = handlePreparedQuery(ctx, pq, b.concurrentQueryLimit)
	return qdr, false, err
}

// ruleQueryShape counts datasource queries, including hidden ones, independently of
// expression nodes. A join inside PromQL is still a single datasource query.
func ruleQueryShape(queries []*simplejson.Json) (inputs, expression string) {
	inputs, expression = "none", "none"
	for _, q := range queries {
		ds := q.Get("datasource")
		uid := ds.Get("uid").MustString()
		if uid == "" {
			uid = ds.MustString() // legacy string datasource
		}
		node := expr.NodeTypeFromDatasourceUID(uid)
		if node == expr.TypeDatasourceNode {
			switch {
			case inputs != "none":
				inputs = "multiple"
			case ds.Get("type").MustString() != datasources.DS_PROMETHEUS:
				inputs = "single_other"
			case q.Get("instant").MustBool() && !q.Get("range").MustBool():
				inputs = "single_prometheus_instant"
			default:
				inputs = "single_prometheus_other"
			}
			continue
		}

		// Only use command names recognized by the expression engine as label values.
		kind := "unknown"
		if node == expr.TypeCMDNode {
			if cmd, err := expr.GetExpressionCommandType(q.MustMap()); err == nil {
				kind = cmd.String()
			}
		}
		if expression == "none" {
			expression = kind
		} else if expression != kind {
			expression = "mixed"
		}
	}
	return inputs, expression
}

type rawResponderWrapper struct {
	w          http.ResponseWriter
	ctx        context.Context
	onObjectFn func(statusCode *int, obj runtime.Object)
	onErrorFn  func(err error)
}

func newRawResponderWrapper(ctx context.Context, w http.ResponseWriter, onObjectFn func(statusCode *int, obj runtime.Object), onErrorFn func(err error)) rest.Responder {
	return &rawResponderWrapper{
		w:          w,
		ctx:        ctx,
		onObjectFn: onObjectFn,
		onErrorFn:  onErrorFn,
	}
}

func (r rawResponderWrapper) Object(statusCode int, obj runtime.Object) {
	if r.onObjectFn != nil {
		r.onObjectFn(&statusCode, obj)
	}

	// a marker so we can see in the browser that this mode was chosen
	r.w.Header().Set("X-Ds-Querier-Raw", "1")

	// Write the value as JSON
	r.w.Header().Set("Content-Type", "application/json")
	r.w.WriteHeader(statusCode)
	if err := json.NewEncoder(r.w).Encode(obj); err != nil {
		http.Error(r.w, err.Error(), http.StatusInternalServerError)
	}
}

func (r rawResponderWrapper) Error(err error) {
	if r.onErrorFn != nil {
		r.onErrorFn(err)
	}

	// a marker so we can see in the browser that this mode was chosen
	r.w.Header().Set("X-Ds-Querier-Raw", "1")

	errhttp.Write(r.ctx, err, r.w)
}

func logEmptyRefids(queries []v0alpha1.DataQuery, logger log.Logger) {
	emptyCount := 0

	for _, q := range queries {
		if q.RefID == "" {
			emptyCount += 1
		}
	}

	if emptyCount > 0 {
		logger.Info("empty refid found", "empty_count", emptyCount, "query_count", len(queries))
	}
}

func mergeHeaders(main http.Header, extra http.Header, l log.Logger) {
	for headerName, extraValues := range extra {
		mainValues := main.Values(headerName)
		for _, extraV := range extraValues {
			if !slices.Contains(mainValues, extraV) {
				main.Add(headerName, extraV)
			} else {
				l.Warn("skipped duplicate response header", "header", headerName, "value", extraV)
			}
		}
	}
}

/*
most queries are stored like this:

	{
		datasource: {
			uid: "123",
			type: "cool-ds",
		}
	}

but sometimes queries are stored like:

	{
		datasourceUid: "123",
		datasource: {
			type: "cool-ds",
		}
	}

this sets the second case to match the first and looks up missing types
*/
func getValidDataSourceRef(ctx context.Context, ds *v0alpha1.DataSourceRef, id int64, legacyDatasourceLookup ds_service.LegacyDataSourceLookup) (*v0alpha1.DataSourceRef, error) {
	if ds == nil {
		if id == 0 {
			return nil, fmt.Errorf("missing datasource reference or id")
		}
		if legacyDatasourceLookup == nil {
			return nil, fmt.Errorf("legacy datasource lookup unsupported (id:%d)", id)
		}
		return legacyDatasourceLookup.GetDataSourceFromDeprecatedFields(ctx, "", id)
	}

	// we need to special-case the "grafana" data source
	if ds.UID == "grafana" {
		return &v0alpha1.DataSourceRef{
			// it does not really matter what `type` we set here,
			// we will always detect this case by `uid` later.
			// here we go with what the data source's plugin.json says.
			Type: "grafana",
			UID:  "grafana",
		}, nil
	}

	if ds.Type == "" {
		if ds.UID == "" {
			return nil, fmt.Errorf("missing name/uid in data source reference")
		}
		if expr.IsDataSource(ds.UID) {
			return ds, nil
		}
		if legacyDatasourceLookup == nil {
			return nil, fmt.Errorf("legacy datasource lookup unsupported (name:%s)", ds.UID)
		}
		return legacyDatasourceLookup.GetDataSourceFromDeprecatedFields(ctx, ds.UID, 0)
	}

	if ds.UID == "" && expr.IsDataSource(ds.Type) {
		ds.UID = ds.Type
		return ds, nil
	}

	return ds, nil
}

func getClient(ctx context.Context) string {
	authInfo, ok := claims.AuthInfoFrom(ctx)
	if !ok {
		return "<auth-missing>"
	} else {
		return strings.Join(authInfo.GetExtra()[authn.ServiceIdentityKey], ",")
	}
}
