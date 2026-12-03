package datasource

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/open-feature/go-sdk/openfeature"
	"go.opentelemetry.io/otel/attribute"
	grpccodes "google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/endpoints/handlers/responsewriters"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/config"
	data "github.com/grafana/grafana-plugin-sdk-go/experimental/apis/datasource/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/errutil"
	dsV0 "github.com/grafana/grafana/pkg/apis/datasource/v0alpha1"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/chunked"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/web"
)

type subQueryREST struct {
	builder *DataSourceAPIBuilder
}

var (
	_ rest.Storage         = (*subQueryREST)(nil)
	_ rest.Connecter       = (*subQueryREST)(nil)
	_ rest.StorageMetadata = (*subQueryREST)(nil)
	_ rest.Scoper          = (*subQueryREST)(nil)
)

func (r *subQueryREST) New() runtime.Object {
	// This is added as the "ResponseType" regarless what ProducesObject() says :)
	return &dsV0.QueryDataResponse{}
}

func (r *subQueryREST) Destroy() {}

func (r *subQueryREST) NamespaceScoped() bool {
	return true
}

func (r *subQueryREST) ProducesMIMETypes(verb string) []string {
	return []string{"application/json"} // and parquet!
}

func (r *subQueryREST) ProducesObject(verb string) interface{} {
	return &dsV0.QueryDataResponse{}
}

func (r *subQueryREST) ConnectMethods() []string {
	return []string{"POST"}
}

func (r *subQueryREST) NewConnectOptions() (runtime.Object, bool, string) {
	return nil, false, "" // true means you can use the trailing path as a variable
}

func (r *subQueryREST) Connect(ctx context.Context, name string, opts runtime.Object, responder rest.Responder) (http.Handler, error) {
	namespace := request.NamespaceValue(ctx)
	ctx, connectSpan := tracing.Start(ctx, "datasource.query.connect",
		attribute.String("namespace", namespace),
		attribute.String("plugin_id", r.builder.pluginJSON.ID),
		attribute.String("datasource_uid", name),
	)
	defer connectSpan.End()

	m := newConnectMetric("query", r.builder.pluginJSON.ID)

	pluginCtx, err := r.builder.getPluginContext(ctx, name)
	if err != nil {
		err = tracing.Error(connectSpan, err)
		if errors.Is(err, datasources.ErrDataSourceNotFound) {
			m.SetNotFound()
			m.Record()
			return nil, r.builder.datasourceResourceInfo.NewNotFound(name)
		}
		m.SetError()
		m.Record()
		return nil, err
	}

	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		defer m.Record()
		if r.builder.cfg.HandlerOrigin != "" {
			w.Header().Set("X-Grafana-DS-Apiserver", r.builder.cfg.HandlerOrigin)
		}

		reqCtx, reqSpan := tracing.Start(ctx, "datasource.query.request",
			attribute.String("namespace", namespace),
			attribute.String("plugin_id", r.builder.pluginJSON.ID),
			attribute.String("datasource_uid", name),
		)
		defer reqSpan.End()

		dqr := data.QueryDataRequest{}
		_, bindSpan := tracing.Start(reqCtx, "datasource.query.bindRequest")
		err := web.Bind(req, &dqr)
		bindSpan.End()
		if err != nil {
			_ = tracing.Error(reqSpan, err)
			m.SetError()
			responder.Error(err)
			return
		}

		_, convertSpan := tracing.Start(reqCtx, "datasource.query.convertQueries")
		queries, dsRef, err := data.ToDataSourceQueries(dqr)
		convertSpan.End()
		if err != nil {
			_ = tracing.Error(reqSpan, err)
			m.SetError()
			responder.Error(err)
			return
		}
		if dsRef != nil && dsRef.UID != name {
			err := fmt.Errorf("expected query body datasource and request to match")
			_ = tracing.Error(reqSpan, err)
			m.SetError()
			responder.Error(err)
			return
		}

		callCtx := config.WithGrafanaConfig(reqCtx, pluginCtx.GrafanaConfig)
		callCtx = contextualMiddlewares(callCtx)

		if chunked.IsRequestingChunkedResponse(req.Header.Get("accept")) {
			if !r.builder.cfg.EnableChunkedQueryStreaming {
				responder.Error(fmt.Errorf("chunked query streaming is not enabled"))
				return
			}

			cw := chunked.NewChunkedHTTPWriter(w)
			if err = r.builder.client.QueryChunkedData(callCtx, &backend.QueryChunkedDataRequest{
				Queries:       queries,
				PluginContext: pluginCtx,
				Headers:       map[string]string{},
				Format:        backend.DataFrameFormat_JSON, // encode directly in the plugin
			}, cw); err != nil {
				_ = tracing.Error(reqSpan, err)
				m.SetError()

				if cw.Started() {
					// HTTP 200 and text/jsonl headers have already been committed; write a compact
					// single-line Kubernetes Status record so readers always discard partial frames.
					_ = cw.WriteJSONLine(chunkedErrorStatus(callCtx, err))
					return
				}

				// Unify chunked request timeouts to 504 Timeout both pre-stream and mid-stream.
				if isChunkedDeadlineExceeded(callCtx, err) {
					w.Header().Del("Content-Type")
					responder.Error(&k8serrors.StatusError{ErrStatus: *chunkedErrorStatus(callCtx, err)})
					return
				}

				// Before any chunk is written, mirror the unary path's downstream attribution
				// or hand the unwrapped error to responder.Error so errutil status/public message survive.
				if dataResponse, ok := downstreamDataResponse(err); ok {
					writeChunkedDownstreamErrors(callCtx, cw, queries, dataResponse)
					return
				}

				w.Header().Del("Content-Type")
				responder.Error(&k8serrors.StatusError{ErrStatus: *chunkedErrorStatus(callCtx, err)})
			}
			return
		}

		queryCtx, querySpan := tracing.Start(callCtx, "datasource.query.pluginClient.QueryData",
			attribute.Int("queries_count", len(queries)),
		)

		rsp, err := r.builder.client.QueryData(queryCtx, &backend.QueryDataRequest{
			Queries:       queries,
			PluginContext: pluginCtx,
			Headers:       map[string]string{},
			Format:        queryDataFrameFormat(queryCtx, r.builder.pluginJSON.ID, namespace),
		})
		querySpan.End()

		if err != nil {
			_ = tracing.Error(reqSpan, err)
			m.SetError()

			// responder.Error converts errors into Kubernetes Status responses, which do not
			// preserve the datasource error source. Return downstream errors as QDR instead.
			if dataResponse, ok := downstreamDataResponse(err); ok {
				refIDs := uniqueRefIDs(queries)
				responses := make(map[string]backend.DataResponse, len(refIDs))
				for _, refID := range refIDs {
					responses[refID] = dataResponse
				}

				responder.Object(int(dataResponse.Status), &dsV0.QueryDataResponse{
					QueryDataResponse: backend.QueryDataResponse{Responses: responses},
				})
				return
			}

			responder.Error(err)
			return
		}

		responder.Object(dsV0.GetResponseCode(rsp),
			&dsV0.QueryDataResponse{QueryDataResponse: *rsp},
		)
	}), nil
}

// queryJSONTypesFlag is the plugin ID allowlist for requesting JSON frames from the plugin.
const queryJSONTypesFlag = "datasources.apiserver.query-json-types"

// queryDataFrameFormat returns the frame encoding to request from the plugin. Arrow is the
// zero value and the default; JSON is only requested for plugin IDs listed in the flag. The
// namespace is added to the evaluation context so the rollout can also be targeted per stack.
func queryDataFrameFormat(ctx context.Context, pluginID, namespace string) backend.DataFrameFormat {
	if namespace != "" {
		ctx = openfeature.MergeTransactionContext(ctx, openfeature.NewEvaluationContext(namespace, map[string]any{"namespace": namespace}))
	}
	value := openfeature.NewDefaultClient().Object(ctx, queryJSONTypesFlag, map[string]any{"types": []any{}}, openfeature.TransactionContext(ctx))
	object, ok := value.(map[string]any)
	if !ok {
		return backend.DataFrameFormat_ARROW
	}
	types, ok := object["types"].([]any)
	if !ok {
		return backend.DataFrameFormat_ARROW
	}
	if slices.Contains(types, any(pluginID)) {
		return backend.DataFrameFormat_JSON
	}
	return backend.DataFrameFormat_ARROW
}

func downstreamDataResponse(err error) (backend.DataResponse, bool) {
	status := backend.StatusBadRequest
	message := err.Error()

	switch {
	case errors.Is(err, context.Canceled):
		status = backend.Status(499)
	case errors.Is(err, context.DeadlineExceeded):
		status = backend.Status(http.StatusRequestTimeout)
	default:
		var grafanaErr errutil.Error
		if errors.As(err, &grafanaErr) && grafanaErr.Source.IsDownstream() {
			message = grafanaErr.LogMessage
			break
		}

		var sourceErr backend.ErrorWithSource
		if !errors.As(err, &sourceErr) || sourceErr.ErrorSource() != backend.ErrorSourceDownstream {
			return backend.DataResponse{}, false
		}
	}

	return backend.ErrDataResponseWithSource(
		status,
		backend.ErrorSourceDownstream,
		message,
	), true
}

func uniqueRefIDs(queries []backend.DataQuery) []string {
	if len(queries) == 0 {
		return []string{"A"}
	}
	seen := make(map[string]struct{}, len(queries))
	refIDs := make([]string, 0, len(queries))
	for _, query := range queries {
		refID := query.RefID
		if refID == "" {
			refID = "A"
		}
		if _, dup := seen[refID]; dup {
			continue
		}
		seen[refID] = struct{}{}
		refIDs = append(refIDs, refID)
	}
	return refIDs
}

func writeChunkedDownstreamErrors(ctx context.Context, w backend.ChunkedDataWriter, queries []backend.DataQuery, dataResponse backend.DataResponse) {
	queryErr := dataResponse.Error
	if queryErr != nil && dataResponse.ErrorSource.IsValid() {
		queryErr = backend.NewErrorWithSource(queryErr, dataResponse.ErrorSource)
	}
	for _, refID := range uniqueRefIDs(queries) {
		_ = w.WriteError(ctx, refID, dataResponse.Status, queryErr)
	}
}

// isChunkedDeadlineExceeded matches any deadline error, including a gRPC DeadlineExceeded on a
// live request context, because a plugin can see the propagated gRPC deadline a little before
// ctx.Err() reports it. The trade-off: if a plugin returns its own upstream timeout (for example,
// a database timeout) as a whole-request error, the result is a 504 Timeout without downstream
// attribution. Per-query errors keep their errorSource, so they are not affected.
//
// An expired request context counts as a timeout whatever the error is. This accepts a narrow
// race where a plugin error arrives just as the deadline passes.
func isChunkedDeadlineExceeded(ctx context.Context, err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return true
	}
	if s, ok := grpcstatus.FromError(err); ok && s.Code() == grpccodes.DeadlineExceeded {
		return true
	}
	return false
}

func chunkedErrorStatus(ctx context.Context, err error) *metav1.Status {
	failure := func(code int32, reason metav1.StatusReason, msg string) *metav1.Status {
		return &metav1.Status{
			TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
			Status:   metav1.StatusFailure,
			Code:     code,
			Reason:   reason,
			Message:  msg,
		}
	}
	// Check context cancellation/deadlines before APIStatus unwrapping because the plugin manager
	// client wraps timeouts in ErrPluginRequestFailureErrorBase (500) and gRPC deadline errors
	// do not wrap context.DeadlineExceeded (and may arrive slightly before ctx.Err() updates).
	switch {
	// A canceled request context wins over the plugin error. This accepts the same narrow race as
	// the deadline case in isChunkedDeadlineExceeded.
	case errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled):
		return failure(499, "", "request canceled")
	case isChunkedDeadlineExceeded(ctx, err):
		return failure(http.StatusGatewayTimeout, metav1.StatusReasonTimeout, "request timed out")
	}
	// ErrorToAPIStatus uses a non-unwrapping type switch, so unwrap any APIStatus error first
	// to preserve its HTTP code, reason, details, and public message.
	var statusErr interface {
		error
		Status() metav1.Status
	}
	if errors.As(err, &statusErr) {
		return responsewriters.ErrorToAPIStatus(statusErr)
	}
	return responsewriters.ErrorToAPIStatus(err)
}
