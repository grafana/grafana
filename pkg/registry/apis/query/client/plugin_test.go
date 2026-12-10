package client

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/handlertest"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	sdkds "github.com/grafana/grafana-plugin-sdk-go/experimental/apis/datasource/v0alpha1"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/expr"
	"github.com/grafana/grafana/pkg/infra/localcache"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/chunked"
	"github.com/grafana/grafana/pkg/registry/apis/query/clientapi"
	"github.com/grafana/grafana/pkg/services/accesscontrol/actest"
	"github.com/grafana/grafana/pkg/services/datasources"
	fakeDatasources "github.com/grafana/grafana/pkg/services/datasources/fakes"
	"github.com/grafana/grafana/pkg/services/dsquerierclient"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/clientmiddleware"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginconfig"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/plugincontext"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
)

// recordingPlugin is the plugin at the end of the middleware chain. It
// records every request it gets.
type recordingPlugin struct {
	requests []*backend.QueryDataRequest
}

func (p *recordingPlugin) queryData(_ context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
	p.requests = append(p.requests, req)

	rsp := backend.NewQueryDataResponse()
	for _, q := range req.Queries {
		rsp.Responses[q.RefID] = backend.DataResponse{Frames: data.Frames{data.NewFrame("",
			data.NewField("time", nil, []time.Time{time.Unix(1, 0)}),
			data.NewField("value", nil, []float64{2}),
		)}}
	}
	return rsp, nil
}

// TestExpressionHeadersReachPluginThroughQueryService runs expressions through
// the single-tenant query service client, the path behind
// /apis/query.grafana.app, and checks the headers the plugin gets.
func TestExpressionHeadersReachPluginThroughQueryService(t *testing.T) {
	ds := &datasources.DataSource{ID: 1, OrgID: 1, UID: "ds1", Type: "test"}
	signedInUser := &user.SignedInUser{OrgID: 1, Login: "admin", OrgRole: org.RoleAdmin, Namespace: "default"}

	queries := []expr.Query{
		{
			RefID:      "A",
			DataSource: ds,
			JSON:       json.RawMessage(`{ "datasource": { "uid": "ds1", "type": "test" } }`),
			TimeRange:  expr.AbsoluteTimeRange{From: time.Unix(0, 0), To: time.Unix(60, 0)},
		},
		{
			RefID:      "B",
			DataSource: expr.DataSourceModel(),
			JSON:       json.RawMessage(`{ "datasource": { "uid": "__expr__", "type": "__expr__" }, "type": "math", "expression": "$A * 2" }`),
			TimeRange:  expr.AbsoluteTimeRange{From: time.Unix(0, 0), To: time.Unix(60, 0)},
		},
	}

	tests := []struct {
		name string
		// incoming are the headers on the HTTP request to the query API.
		incoming http.Header
		// exprHeaders are the headers the expression service gets with the request.
		exprHeaders map[string]string
		want        map[string]string
	}{
		{
			name: "API client that does not send the marker",
			want: map[string]string{"http_" + expr.HeaderFromExpression: "true"},
		},
		{
			name:        "incoming HTTP header wins over the expression header",
			incoming:    http.Header{"X-Dashboard-Uid": []string{"from-http-request"}},
			exprHeaders: map[string]string{"http_X-Dashboard-Uid": "from-expression"},
			want: map[string]string{
				"http_" + expr.HeaderFromExpression: "true",
				"http_X-Dashboard-Uid":              "from-http-request",
			},
		},
	}

	for _, tt := range tests {
		for _, grouped := range []bool{false, true} {
			name := tt.name
			if grouped {
				name += " grouped by data source"
			}
			t.Run(name, func(t *testing.T) {
				plugin := &recordingPlugin{}
				// The middleware that copies headers from the incoming HTTP request, as in production.
				pluginsClient, err := backend.HandlerFromMiddlewares(
					handlertest.Handler{QueryDataFunc: plugin.queryData},
					clientmiddleware.NewTracingHeaderMiddleware(),
				)
				require.NoError(t, err)

				ctx := identity.WithRequester(t.Context(), signedInUser)
				httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, "/apis/query.grafana.app/v0alpha1/namespaces/default/query", nil)
				require.NoError(t, err)
				httpReq.Header = tt.incoming.Clone()
				cdt := &handlertest.HandlerMiddlewareTest{T: t}
				clientmiddleware.WithReqContext(httpReq, signedInUser)(cdt)
				ctx = httpReq.Context()

				flags := []any{}
				if grouped {
					flags = append(flags, featuremgmt.FlagSseGroupByDatasource)
				}
				features := featuremgmt.WithFeatures(flags...)
				exprService := newExpressionService(t, ctx, ds, pluginsClient, features)

				_, err = exprService.TransformData(ctx, time.Now(), &expr.Request{
					OrgId:   1,
					User:    signedInUser,
					Headers: maps.Clone(tt.exprHeaders),
					Queries: queries,
				})
				require.NoError(t, err)

				require.Len(t, plugin.requests, 1)
				for k, v := range tt.want {
					require.Equal(t, v, plugin.requests[0].Headers[k], k)
				}
			})
		}
	}
}

// newExpressionService builds the expression service the way the query API
// does in single-tenant mode: every data source call goes through pluginClient.
func newExpressionService(t *testing.T, ctx context.Context, ds *datasources.DataSource, pluginsClient plugins.Client, features featuremgmt.FeatureToggles) *expr.Service {
	t.Helper()
	cfg := setting.NewCfg()
	pCtxProvider := plugincontext.ProvideService(
		cfg,
		localcache.ProvideService(),
		&pluginstore.FakePluginStore{PluginList: []pluginstore.Plugin{{JSONData: plugins.JSONData{ID: ds.Type}}}},
		&fakeDatasources.FakeCacheService{DataSources: []*datasources.DataSource{ds}},
		&fakeDatasources.FakeDataSourceService{DataSources: []*datasources.DataSource{ds}},
		&pluginsettings.FakePluginSettings{},
		pluginconfig.NewFakePluginRequestConfigProvider(),
	)

	provider := NewSingleTenantInstanceProvider(cfg, features, pluginsClient, pCtxProvider, actest.FakeAccessControl{ExpectedEvaluate: true})
	instance, err := provider.GetInstance(ctx, log.NewNopLogger(), nil)
	require.NoError(t, err)
	builder := dsquerierclient.NewQsDatasourceClientBuilderWithInstance(instance, ctx, log.NewNopLogger())

	return expr.ProvideService(&setting.Cfg{ExpressionsEnabled: true}, nil, nil, features, nil, tracing.InitializeTracerForTest(), builder)
}

// setChunkedStreamingFlag turns the chunked query streaming flag on or off for the test, through OpenFeature.
func setChunkedStreamingFlag(t *testing.T, enabled bool) {
	t.Helper()
	variant := "disabled"
	if enabled {
		variant = "enabled"
	}
	flag := featuremgmt.FlagDatasourcesChunkedQueryStreaming
	require.NoError(t, openfeature.SetProviderAndWait(memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{
		flag: {Key: flag, DefaultVariant: variant, Variants: map[string]any{"enabled": true, "disabled": false}},
	})))
	t.Cleanup(func() { _ = openfeature.SetProviderAndWait(openfeature.NoopProvider{}) })
}

// newChunkedTestClient returns the single-tenant query service client, as the query API gets it, for a plugin client.
func newChunkedTestClient(t *testing.T, ds *datasources.DataSource, pluginsClient plugins.Client, allowed bool, chunkedStreaming bool) (context.Context, clientapi.QueryDataClient) {
	t.Helper()
	signedInUser := &user.SignedInUser{OrgID: 1, Login: "admin", OrgRole: org.RoleAdmin, Namespace: "default"}
	ctx := identity.WithRequester(t.Context(), signedInUser)

	cfg := setting.NewCfg()
	pCtxProvider := plugincontext.ProvideService(
		cfg,
		localcache.ProvideService(),
		&pluginstore.FakePluginStore{PluginList: []pluginstore.Plugin{{JSONData: plugins.JSONData{ID: ds.Type}}}},
		&fakeDatasources.FakeCacheService{DataSources: []*datasources.DataSource{ds}},
		&fakeDatasources.FakeDataSourceService{DataSources: []*datasources.DataSource{ds}},
		&pluginsettings.FakePluginSettings{},
		pluginconfig.NewFakePluginRequestConfigProvider(),
	)

	setChunkedStreamingFlag(t, chunkedStreaming)
	provider := NewSingleTenantInstanceProvider(cfg, featuremgmt.WithFeatures(), pluginsClient, pCtxProvider, actest.FakeAccessControl{ExpectedEvaluate: allowed})
	instance, err := provider.GetInstance(ctx, log.NewNopLogger(), nil)
	require.NoError(t, err)
	client, err := instance.GetDataSourceClient(ctx, sdkds.DataSourceRef{Type: ds.Type, UID: ds.UID})
	require.NoError(t, err)
	return ctx, client
}

func chunkedTestRequest(t *testing.T) sdkds.QueryDataRequest {
	t.Helper()
	req, err := expr.ConvertBackendRequestToDataRequest(&backend.QueryDataRequest{Queries: []backend.DataQuery{{
		RefID: "A",
		JSON:  json.RawMessage(`{ "datasource": { "uid": "ds1", "type": "test" } }`),
		TimeRange: backend.TimeRange{
			From: time.Unix(0, 0), To: time.Unix(60, 0),
		},
	}}})
	require.NoError(t, err)
	return *req
}

type sinkRecorder struct {
	chunks []*pluginv2.QueryChunkedDataResponse
}

func (s *sinkRecorder) OnChunk(c *pluginv2.QueryChunkedDataResponse) error {
	s.chunks = append(s.chunks, c)
	return nil
}

func TestPluginClientQueryChunkedData(t *testing.T) {
	ds := &datasources.DataSource{ID: 1, OrgID: 1, UID: "ds1", Type: "test"}

	t.Run("hands the records of the plugin to the sink as they arrive", func(t *testing.T) {
		var got *backend.QueryChunkedDataRequest
		var writerIsReceiver bool
		pluginsClient, err := backend.HandlerFromMiddlewares(handlertest.Handler{
			QueryChunkedDataFunc: func(_ context.Context, req *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error {
				got = req
				// The plugin client passes the records of the plugin on without decoding them when the writer is a receiver.
				raw, ok := w.(chunked.RawChunkReceiver)
				writerIsReceiver = ok
				if !ok {
					return errors.New("the writer is not a receiver")
				}
				if err := raw.OnChunk(&pluginv2.QueryChunkedDataResponse{RefId: "A", FrameId: "0", Format: pluginv2.DataFrameFormat_JSON, Frame: []byte(`{"schema":{"fields":[]},"data":{"values":[]}}`)}); err != nil {
					return err
				}
				// A middleware can reject a query with an error.
				return w.WriteError(t.Context(), "B", backend.StatusBadRequest, errors.New("bad query"))
			},
		})
		require.NoError(t, err)
		ctx, client := newChunkedTestClient(t, ds, pluginsClient, true, true)
		sink := &sinkRecorder{}

		rsp, err := client.QueryChunkedData(ctx, chunkedTestRequest(t), sink)
		require.NoError(t, err)
		require.Nil(t, rsp, "a streamed query has no response to collect")

		require.True(t, writerIsReceiver)
		require.NotNil(t, got)
		require.Equal(t, backend.DataFrameFormat_JSON, got.Format, "the plugin encodes JSON, as for the data source API server")
		require.Len(t, got.Queries, 1)
		require.Equal(t, "A", got.Queries[0].RefID)
		require.Equal(t, "ds1", got.PluginContext.DataSourceInstanceSettings.UID)
		require.Len(t, sink.chunks, 2)
		require.Equal(t, "A", sink.chunks[0].RefId)
		require.Equal(t, "B", sink.chunks[1].RefId)
		require.Equal(t, "bad query", sink.chunks[1].Error)
		require.EqualValues(t, backend.StatusBadRequest, sink.chunks[1].Status)
	})

	t.Run("the error of the plugin is returned", func(t *testing.T) {
		boom := errors.New("plugin failed")
		pluginsClient, err := backend.HandlerFromMiddlewares(handlertest.Handler{
			QueryChunkedDataFunc: func(context.Context, *backend.QueryChunkedDataRequest, backend.ChunkedDataWriter) error { return boom },
		})
		require.NoError(t, err)
		ctx, client := newChunkedTestClient(t, ds, pluginsClient, true, true)

		_, err = client.QueryChunkedData(ctx, chunkedTestRequest(t), &sinkRecorder{})
		require.ErrorIs(t, err, boom)
	})

	t.Run("a user that cannot query the data source gets no query", func(t *testing.T) {
		called := false
		pluginsClient, err := backend.HandlerFromMiddlewares(handlertest.Handler{
			QueryChunkedDataFunc: func(context.Context, *backend.QueryChunkedDataRequest, backend.ChunkedDataWriter) error {
				called = true
				return nil
			},
		})
		require.NoError(t, err)
		ctx, client := newChunkedTestClient(t, ds, pluginsClient, false, true)

		_, err = client.QueryChunkedData(ctx, chunkedTestRequest(t), &sinkRecorder{})

		require.ErrorIs(t, err, k8sForbiddenError)
		require.False(t, called, "the plugin must not be queried")
	})

	t.Run("returns the response of a regular query when chunked query streaming is disabled", func(t *testing.T) {
		chunkedCalled := false
		pluginsClient, err := backend.HandlerFromMiddlewares(handlertest.Handler{
			QueryDataFunc: func(context.Context, *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
				return &backend.QueryDataResponse{Responses: backend.Responses{
					"A": {Frames: data.Frames{data.NewFrame("f", data.NewField("v", nil, []float64{1}))}},
				}}, nil
			},
			QueryChunkedDataFunc: func(context.Context, *backend.QueryChunkedDataRequest, backend.ChunkedDataWriter) error {
				chunkedCalled = true
				return nil
			},
		})
		require.NoError(t, err)
		ctx, client := newChunkedTestClient(t, ds, pluginsClient, true, false)
		sink := &sinkRecorder{}

		rsp, err := client.QueryChunkedData(ctx, chunkedTestRequest(t), sink)

		require.NoError(t, err)
		require.False(t, chunkedCalled, "the plugin must not be asked to stream")
		require.Empty(t, sink.chunks, "nothing is streamed")
		require.NotNil(t, rsp)
		require.Contains(t, rsp.Responses, "A")
	})
}
