package datasource

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/open-feature/go-sdk/openfeature"
	"go.opentelemetry.io/otel/attribute"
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

			if err = r.builder.client.QueryChunkedData(callCtx, &backend.QueryChunkedDataRequest{
				Queries:       queries,
				PluginContext: pluginCtx,
				Headers:       map[string]string{},
				Format:        backend.DataFrameFormat_JSON, // encode directly in the plugin
			}, chunked.NewChunkedHTTPWriter(w)); err != nil {
				responder.Error(fmt.Errorf("error running chunked query %w", err))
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
				responses := make(map[string]backend.DataResponse, len(queries))
				for _, query := range queries {
					refID := query.RefID
					if refID == "" {
						refID = "A"
					}
					responses[refID] = dataResponse
				}
				if len(responses) == 0 {
					responses["A"] = dataResponse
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
