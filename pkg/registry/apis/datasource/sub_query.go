package datasource

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"go.opentelemetry.io/otel/attribute"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/config"
	data "github.com/grafana/grafana-plugin-sdk-go/experimental/apis/datasource/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/errutil"
	dsV0 "github.com/grafana/grafana/pkg/apis/datasource/v0alpha1"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/chunked"
	"github.com/grafana/grafana/pkg/registry/apis/datasource/querystatus"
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

			chunkCtx, cancelChunk := withChunkedTimeoutMargin(callCtx)
			defer cancelChunk()

			cw := chunked.NewChunkedHTTPWriter(w)
			if err = r.builder.client.QueryChunkedData(chunkCtx, &backend.QueryChunkedDataRequest{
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
					_ = cw.WriteJSONLine(querystatus.ErrorStatus(chunkCtx, err))
					return
				}

				// Unify chunked request timeouts to 504 Timeout both pre-stream and mid-stream.
				if querystatus.IsDeadlineExceeded(chunkCtx, err) {
					w.Header().Del("Content-Type")
					responder.Error(&k8serrors.StatusError{ErrStatus: *querystatus.ErrorStatus(chunkCtx, err)})
					return
				}

				// Before any chunk is written, mirror the unary path's downstream attribution
				// or hand the unwrapped error to responder.Error so errutil status/public message survive.
				if dataResponse, ok := downstreamDataResponse(err); ok {
					writeChunkedDownstreamErrors(callCtx, cw, queries, dataResponse)
					return
				}

				w.Header().Del("Content-Type")
				responder.Error(&k8serrors.StatusError{ErrStatus: *querystatus.ErrorStatus(chunkCtx, err)})
				return
			}
			if !cw.Started() {
				// The API server timeout filter only forwards the JSONL header on a write.
				// Without it, the querier tries to parse an empty stream as a unary response.
				w.WriteHeader(http.StatusOK)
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

// chunkedTimeoutMargin is the most time that a chunked query stops before the request deadline.
const chunkedTimeoutMargin = 500 * time.Millisecond

// withChunkedTimeoutMargin ends the plugin query a little before the request deadline. At the
// deadline, the apiserver timeout filter drops all later writes and aborts the stream, so the
// trailing 504 Status line must be written before then. The margin is at most a tenth of the
// remaining time, so a short deadline keeps most of its time.
func withChunkedTimeoutMargin(ctx context.Context) (context.Context, context.CancelFunc) {
	deadline, ok := ctx.Deadline()
	if !ok {
		return ctx, func() {}
	}
	margin := min(chunkedTimeoutMargin, time.Until(deadline)/10)
	if margin <= 0 {
		return ctx, func() {}
	}
	return context.WithDeadline(ctx, deadline.Add(-margin))
}
