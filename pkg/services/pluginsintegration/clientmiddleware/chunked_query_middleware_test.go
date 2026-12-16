package clientmiddleware

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/handlertest"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/backendplugin"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/coreplugin"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/grpcplugin"
	"github.com/grafana/grafana/pkg/plugins/log"
	"github.com/grafana/grafana/pkg/plugins/manager/client"
	"github.com/grafana/grafana/pkg/plugins/manager/pluginfakes"
	"github.com/grafana/grafana/pkg/services/caching"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/user"
	testdatasource "github.com/grafana/grafana/pkg/tsdb/grafana-testdata-datasource"
)

func TestChunkedQueryMiddleware(t *testing.T) {
	t.Run("toggle off calls QueryData and does not call QueryChunkedData", func(t *testing.T) {
		var qdCalls, qcCalls atomic.Int32
		featuremgmt.WithFlags(t, nil, featuremgmt.Disabled(featuremgmt.FlagDatasourcesChunkedQueries))

		cdt := handlertest.NewHandlerMiddlewareTest(t,
			handlertest.WithMiddlewares(NewChunkedQueryMiddleware()),
		)
		cdt.TestHandler.QueryDataFunc = func(ctx context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
			qdCalls.Add(1)
			assert.Equal(t, backend.EndpointQueryData, backend.EndpointFromContext(ctx))
			return &backend.QueryDataResponse{
				Responses: backend.Responses{
					"A": {Frames: data.Frames{data.NewFrame("unary")}},
				},
			}, nil
		}
		cdt.TestHandler.QueryChunkedDataFunc = func(ctx context.Context, req *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error {
			qcCalls.Add(1)
			return nil
		}

		resp, err := cdt.MiddlewareHandler.QueryData(t.Context(), &backend.QueryDataRequest{
			Queries: []backend.DataQuery{{RefID: "A"}},
		})
		require.NoError(t, err)
		assert.Equal(t, int32(1), qdCalls.Load())
		assert.Zero(t, qcCalls.Load())
		require.Len(t, resp.Responses["A"].Frames, 1)
		assert.Equal(t, "unary", resp.Responses["A"].Frames[0].Name)
	})

	t.Run("toggle on routes through QueryChunkedData and merges chunks across multiple refIDs", func(t *testing.T) {
		var qdCalls, qcCalls atomic.Int32
		featuremgmt.WithFlags(t, featuremgmt.Enabled(featuremgmt.FlagDatasourcesChunkedQueries), nil)

		cdt := handlertest.NewHandlerMiddlewareTest(t,
			handlertest.WithMiddlewares(NewChunkedQueryMiddleware()),
		)
		cdt.TestHandler.QueryDataFunc = func(ctx context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
			qdCalls.Add(1)
			return backend.NewQueryDataResponse(), nil
		}
		cdt.TestHandler.QueryChunkedDataFunc = func(ctx context.Context, req *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error {
			qcCalls.Add(1)
			assert.Equal(t, backend.EndpointQueryChunkedData, backend.EndpointFromContext(ctx))
			assert.Equal(t, backend.DataFrameFormat_ARROW, req.Format)

			if err := w.WriteFrame(ctx, "A", "0", data.NewFrame("a", data.NewField("v", nil, []int64{1, 2}))); err != nil {
				return err
			}
			if err := w.WriteFrame(ctx, "B", "0", data.NewFrame("b", data.NewField("s", nil, []string{"ok"}))); err != nil {
				return err
			}
			if err := w.WriteFrame(ctx, "A", "0", data.NewFrame("a", data.NewField("v", nil, []int64{3}))); err != nil {
				return err
			}
			return w.WriteError(ctx, "C", backend.StatusBadRequest, backend.DownstreamError(errors.New("bad sql")))
		}

		resp, err := cdt.MiddlewareHandler.QueryData(t.Context(), &backend.QueryDataRequest{
			Queries: []backend.DataQuery{{RefID: "A"}, {RefID: "B"}, {RefID: "C"}},
		})
		require.NoError(t, err)
		assert.Zero(t, qdCalls.Load())
		assert.Equal(t, int32(1), qcCalls.Load())

		require.Len(t, resp.Responses["A"].Frames, 1)
		assert.Equal(t, 3, resp.Responses["A"].Frames[0].Rows())
		require.Len(t, resp.Responses["B"].Frames, 1)
		assert.Equal(t, "ok", resp.Responses["B"].Frames[0].Fields[0].At(0))
		require.Error(t, resp.Responses["C"].Error)
		assert.Equal(t, backend.StatusBadRequest, resp.Responses["C"].Status)
		assert.Equal(t, backend.ErrorSourceDownstream, resp.Responses["C"].ErrorSource)
	})

	t.Run("empty result preserves StatusOK responses for requested refIDs", func(t *testing.T) {
		featuremgmt.WithFlags(t, featuremgmt.Enabled(featuremgmt.FlagDatasourcesChunkedQueries), nil)
		cdt := handlertest.NewHandlerMiddlewareTest(t,
			handlertest.WithMiddlewares(NewChunkedQueryMiddleware()),
		)
		cdt.TestHandler.QueryChunkedDataFunc = func(ctx context.Context, req *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error {
			return nil
		}

		resp, err := cdt.MiddlewareHandler.QueryData(t.Context(), &backend.QueryDataRequest{
			Queries: []backend.DataQuery{{RefID: "A"}, {RefID: "B"}},
		})
		require.NoError(t, err)
		require.Len(t, resp.Responses, 2)
		for _, refID := range []string{"A", "B"} {
			assert.Equal(t, backend.StatusOK, resp.Responses[refID].Status)
			require.NotNil(t, resp.Responses[refID].Frames)
			assert.Empty(t, resp.Responses[refID].Frames)
		}
	})

	t.Run("error after partial data returns error without retrying", func(t *testing.T) {
		var qdCalls, qcCalls atomic.Int32
		featuremgmt.WithFlags(t, featuremgmt.Enabled(featuremgmt.FlagDatasourcesChunkedQueries), nil)
		cdt := handlertest.NewHandlerMiddlewareTest(t,
			handlertest.WithMiddlewares(NewChunkedQueryMiddleware()),
		)
		cdt.TestHandler.QueryDataFunc = func(ctx context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
			qdCalls.Add(1)
			return backend.NewQueryDataResponse(), nil
		}
		cdt.TestHandler.QueryChunkedDataFunc = func(ctx context.Context, req *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error {
			qcCalls.Add(1)
			require.NoError(t, w.WriteFrame(ctx, "A", "0", data.NewFrame("partial", data.NewField("v", nil, []int64{1}))))
			return errors.New("stream broke mid-flight")
		}

		resp, err := cdt.MiddlewareHandler.QueryData(t.Context(), &backend.QueryDataRequest{
			Queries: []backend.DataQuery{{RefID: "A"}},
		})
		require.Error(t, err)
		assert.Nil(t, resp)
		assert.Contains(t, err.Error(), "stream broke mid-flight")
		assert.Equal(t, int32(1), qcCalls.Load())
		assert.Zero(t, qdCalls.Load())
	})

	t.Run("canceled request stops and classifies cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		featuremgmt.WithFlags(t, featuremgmt.Enabled(featuremgmt.FlagDatasourcesChunkedQueries), nil)

		reg := pluginfakes.NewFakePluginRegistry()
		p := &plugins.Plugin{JSONData: plugins.JSONData{ID: "test-plugin"}}
		var qcCalls atomic.Int32
		p.RegisterClient(&fakeChunkedPluginBackend{
			qcd: func(ctx context.Context, req *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error {
				qcCalls.Add(1)
				require.NoError(t, w.WriteFrame(ctx, "A", "0", data.NewFrame("first", data.NewField("v", nil, []int64{1}))))
				cancel()
				return w.WriteFrame(ctx, "A", "0", data.NewFrame("second", data.NewField("v", nil, []int64{2})))
			},
		})
		require.NoError(t, reg.Add(t.Context(), p))

		mw, err := backend.HandlerFromMiddlewares(
			client.ProvideService(reg),
			NewChunkedQueryMiddleware(),
			backend.NewErrorSourceMiddleware(),
		)
		require.NoError(t, err)

		resp, err := mw.QueryData(ctx, &backend.QueryDataRequest{
			PluginContext: backend.PluginContext{PluginID: "test-plugin"},
			Queries:       []backend.DataQuery{{RefID: "A"}},
		})
		require.Error(t, err)
		assert.Nil(t, resp)
		assert.ErrorIs(t, err, plugins.ErrPluginRequestCanceledErrorBase)
		assert.Equal(t, int32(1), qcCalls.Load())
	})

	t.Run("query cache acts as pass-through when toggle is on", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, "/api/ds/query", nil)
		require.NoError(t, err)

		cs := caching.NewFakeOSSCachingService()
		cachingServiceClient := caching.ProvideCachingServiceClient(cs, nil)
		featuremgmt.WithFlags(t, featuremgmt.Enabled(featuremgmt.FlagDatasourcesChunkedQueries), nil)

		cdt := handlertest.NewHandlerMiddlewareTest(t,
			WithReqContext(req, &user.SignedInUser{}),
			handlertest.WithMiddlewares(
				NewChunkedQueryMiddleware(),
				NewCachingMiddleware(cachingServiceClient),
			),
		)

		var qcCalls atomic.Int32
		cs.ReturnHit = true
		cs.ReturnQueryResponse = caching.CachedQueryDataResponse{
			Response: &backend.QueryDataResponse{
				Responses: backend.Responses{"A": {Frames: data.Frames{data.NewFrame("cached")}}},
			},
		}
		cdt.TestHandler.QueryChunkedDataFunc = func(ctx context.Context, req *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error {
			qcCalls.Add(1)
			return w.WriteFrame(ctx, "A", "0", data.NewFrame("fresh", data.NewField("n", nil, []int64{42})))
		}

		qdr := &backend.QueryDataRequest{
			PluginContext: backend.PluginContext{
				DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{JSONData: []byte(`{}`)},
			},
			Queries: []backend.DataQuery{{RefID: "A"}},
		}

		for range 2 {
			resp, err := cdt.MiddlewareHandler.QueryData(req.Context(), qdr)
			require.NoError(t, err)
			require.Len(t, resp.Responses["A"].Frames, 1)
			assert.Equal(t, int64(42), resp.Responses["A"].Frames[0].Fields[0].At(0))
		}
		assert.Equal(t, int32(2), qcCalls.Load())
		cs.AssertCalls(t, "HandleQueryRequest", 0)
	})
}

func TestChunkedQueryMiddleware_GRPCUnimplementedFallback(t *testing.T) {
	t.Run("falls back to QueryData when plugin returns Unimplemented", func(t *testing.T) {
		featuremgmt.WithFlags(t, featuremgmt.Enabled(featuremgmt.FlagDatasourcesChunkedQueries), nil)

		var chunkedCalls, queryDataCalls atomic.Int32
		srv := &testGRPCDataServer{
			queryData: func(ctx context.Context, req *pluginv2.QueryDataRequest) (*pluginv2.QueryDataResponse, error) {
				queryDataCalls.Add(1)
				return backend.ToProto().QueryDataResponse(backend.DataFrameFormat_ARROW, &backend.QueryDataResponse{
					Responses: backend.Responses{
						"A": {Frames: data.Frames{data.NewFrame("from-query-data", data.NewField("v", nil, []int64{7}))}},
					},
				})
			},
			queryChunked: func(req *pluginv2.QueryChunkedDataRequest, stream grpc.ServerStreamingServer[pluginv2.QueryChunkedDataResponse]) error {
				chunkedCalls.Add(1)
				return status.Error(codes.Unimplemented, "not implemented")
			},
		}

		mw := newGRPCMiddlewareHandler(t, srv)
		req := &backend.QueryDataRequest{
			PluginContext: backend.PluginContext{PluginID: "grpc-plugin"},
			Queries:       []backend.DataQuery{{RefID: "A"}},
		}

		for range 2 {
			resp, err := mw.QueryData(t.Context(), req)
			require.NoError(t, err)
			require.Len(t, resp.Responses["A"].Frames, 1)
			assert.Equal(t, "from-query-data", resp.Responses["A"].Frames[0].Name)
		}
		assert.Equal(t, int32(1), chunkedCalls.Load(), "Unimplemented should be cached after first call")
		assert.Equal(t, int32(2), queryDataCalls.Load())
	})

	t.Run("empty QueryData fallback response preserves refID JSON parity", func(t *testing.T) {
		srv := &testGRPCDataServer{
			queryData: func(ctx context.Context, req *pluginv2.QueryDataRequest) (*pluginv2.QueryDataResponse, error) {
				return backend.ToProto().QueryDataResponse(backend.DataFrameFormat_ARROW, &backend.QueryDataResponse{
					Responses: backend.Responses{
						"A": {Status: backend.StatusOK, Frames: data.Frames{}},
					},
				})
			},
			queryChunked: func(req *pluginv2.QueryChunkedDataRequest, stream grpc.ServerStreamingServer[pluginv2.QueryChunkedDataResponse]) error {
				return status.Error(codes.Unimplemented, "not implemented")
			},
		}

		mw := newGRPCMiddlewareHandler(t, srv)
		req := &backend.QueryDataRequest{
			PluginContext: backend.PluginContext{PluginID: "grpc-plugin"},
			Queries:       []backend.DataQuery{{RefID: "A"}},
		}

		featuremgmt.WithFlags(t, nil, featuremgmt.Disabled(featuremgmt.FlagDatasourcesChunkedQueries))
		respOff, err := mw.QueryData(t.Context(), req)
		require.NoError(t, err)

		featuremgmt.WithFlags(t, featuremgmt.Enabled(featuremgmt.FlagDatasourcesChunkedQueries), nil)
		respOn, err := mw.QueryData(t.Context(), req)
		require.NoError(t, err)

		jsonOff, err := json.Marshal(respOff)
		require.NoError(t, err)
		jsonOn, err := json.Marshal(respOn)
		require.NoError(t, err)
		assert.JSONEq(t, string(jsonOff), string(jsonOn))
		assert.JSONEq(t, `{"results":{"A":{"status":200,"frames":[]}}}`, string(jsonOn))
	})

	t.Run("does not retry when error arrives after first chunk", func(t *testing.T) {
		featuremgmt.WithFlags(t, featuremgmt.Enabled(featuremgmt.FlagDatasourcesChunkedQueries), nil)

		var chunkedCalls, queryDataCalls atomic.Int32
		srv := &testGRPCDataServer{
			queryData: func(ctx context.Context, req *pluginv2.QueryDataRequest) (*pluginv2.QueryDataResponse, error) {
				queryDataCalls.Add(1)
				return backend.ToProto().QueryDataResponse(backend.DataFrameFormat_ARROW, backend.NewQueryDataResponse())
			},
			queryChunked: func(req *pluginv2.QueryChunkedDataRequest, stream grpc.ServerStreamingServer[pluginv2.QueryChunkedDataResponse]) error {
				chunkedCalls.Add(1)
				arrowBytes, err := data.NewFrame("partial", data.NewField("v", nil, []int64{1})).MarshalArrow()
				if err != nil {
					return err
				}
				if err := stream.Send(&pluginv2.QueryChunkedDataResponse{
					RefId:   "A",
					FrameId: "0",
					Frame:   arrowBytes,
					Format:  pluginv2.DataFrameFormat_ARROW,
				}); err != nil {
					return err
				}
				return status.Error(codes.Internal, "mid-stream failure")
			},
		}

		mw := newGRPCMiddlewareHandler(t, srv)
		resp, err := mw.QueryData(t.Context(), &backend.QueryDataRequest{
			PluginContext: backend.PluginContext{PluginID: "grpc-plugin"},
			Queries:       []backend.DataQuery{{RefID: "A"}},
		})
		require.Error(t, err)
		assert.Nil(t, resp)
		assert.Contains(t, err.Error(), "mid-stream failure")
		assert.Equal(t, int32(1), chunkedCalls.Load())
		assert.Zero(t, queryDataCalls.Load())
	})
}

func TestChunkedQueryMiddleware_TestDataParity(t *testing.T) {
	td := testdatasource.ProvideService()
	factory := coreplugin.New(backend.ServeOpts{
		QueryDataHandler:        td,
		QueryChunkedDataHandler: td,
		CheckHealthHandler:      td,
		CallResourceHandler:     td,
	})
	bp, err := factory("grafana-testdata-datasource", log.New("test"), noop.NewTracerProvider().Tracer("test"), nil)
	require.NoError(t, err)

	reg := pluginfakes.NewFakePluginRegistry()
	p := &plugins.Plugin{JSONData: plugins.JSONData{ID: "grafana-testdata-datasource"}}
	p.RegisterClient(bp)
	require.NoError(t, reg.Add(t.Context(), p))

	mw, err := backend.HandlerFromMiddlewares(
		client.ProvideService(reg),
		NewChunkedQueryMiddleware(),
		backend.NewErrorSourceMiddleware(),
	)
	require.NoError(t, err)

	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := from.Add(time.Hour)
	pluginCtx := backend.PluginContext{
		PluginID: "grafana-testdata-datasource",
		DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{
			UID:  "testdata",
			Name: "TestData",
			Type: "grafana-testdata-datasource",
		},
	}

	cases := []struct {
		name    string
		queries []backend.DataQuery
	}{
		{
			name: "csv_content single refID",
			queries: []backend.DataQuery{{
				RefID:     "A",
				QueryType: "csv_content",
				TimeRange: backend.TimeRange{From: from, To: to},
				JSON:      []byte(`{"scenarioId":"csv_content","csvContent":"a,b\n1,hello\n2,world"}`),
			}},
		},
		{
			name: "multiple refIDs",
			queries: []backend.DataQuery{
				{
					RefID:     "A",
					QueryType: "csv_content",
					TimeRange: backend.TimeRange{From: from, To: to},
					JSON:      []byte(`{"scenarioId":"csv_content","csvContent":"x,y\n10,20\n30,40"}`),
				},
				{
					RefID:     "B",
					QueryType: "csv_content",
					TimeRange: backend.TimeRange{From: from, To: to},
					JSON:      []byte(`{"scenarioId":"csv_content","csvContent":"k,v\nalpha,1\nbeta,2"}`),
				},
			},
		},
		{
			name: "csv_content header-only empty rows",
			queries: []backend.DataQuery{{
				RefID:     "A",
				QueryType: "csv_content",
				TimeRange: backend.TimeRange{From: from, To: to},
				JSON:      []byte(`{"scenarioId":"csv_content","csvContent":"a,b\n"}`),
			}},
		},
		{
			name: "error_with_source downstream",
			queries: []backend.DataQuery{{
				RefID:     "A",
				QueryType: "error_with_source",
				TimeRange: backend.TimeRange{From: from, To: to},
				JSON:      []byte(`{"scenarioId":"error_with_source","errorSource":"downstream","errorType":"frontend_exception"}`),
			}},
		},
		{
			name: "mixed ok and error refIDs",
			queries: []backend.DataQuery{
				{
					RefID:     "A",
					QueryType: "csv_content",
					TimeRange: backend.TimeRange{From: from, To: to},
					JSON:      []byte(`{"scenarioId":"csv_content","csvContent":"a\n1"}`),
				},
				{
					RefID:     "B",
					QueryType: "error_with_source",
					TimeRange: backend.TimeRange{From: from, To: to},
					JSON:      []byte(`{"scenarioId":"error_with_source","errorSource":"plugin","errorType":"frontend_exception"}`),
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := &backend.QueryDataRequest{
				PluginContext: pluginCtx,
				Queries:       tc.queries,
			}

			featuremgmt.WithFlags(t, nil, featuremgmt.Disabled(featuremgmt.FlagDatasourcesChunkedQueries))
			respOff, errOff := mw.QueryData(t.Context(), req)

			featuremgmt.WithFlags(t, featuremgmt.Enabled(featuremgmt.FlagDatasourcesChunkedQueries), nil)
			respOn, errOn := mw.QueryData(t.Context(), req)

			require.Equal(t, errOff, errOn)
			require.NoError(t, errOff)

			jsonOff, err := json.Marshal(respOff)
			require.NoError(t, err)
			jsonOn, err := json.Marshal(respOn)
			require.NoError(t, err)
			assert.JSONEq(t, string(jsonOff), string(jsonOn))
		})
	}

	// Client-side testdata scenarios (such as no_data_points) omit refID entries in
	// QueryData, whereas the chunked path intentionally seeds an OK entry for every
	// requested refID so downstream callers (expressions, recording rules) do not
	// treat empty results as missing refIDs.
	t.Run("no_data_points seeds empty refID entry on chunked path", func(t *testing.T) {
		req := &backend.QueryDataRequest{
			PluginContext: pluginCtx,
			Queries: []backend.DataQuery{{
				RefID:     "A",
				QueryType: "no_data_points",
				TimeRange: backend.TimeRange{From: from, To: to},
				JSON:      []byte(`{"scenarioId":"no_data_points"}`),
			}},
		}

		featuremgmt.WithFlags(t, nil, featuremgmt.Disabled(featuremgmt.FlagDatasourcesChunkedQueries))
		respOff, err := mw.QueryData(t.Context(), req)
		require.NoError(t, err)
		jsonOff, err := json.Marshal(respOff)
		require.NoError(t, err)
		assert.JSONEq(t, `{"results":{}}`, string(jsonOff))

		featuremgmt.WithFlags(t, featuremgmt.Enabled(featuremgmt.FlagDatasourcesChunkedQueries), nil)
		respOn, err := mw.QueryData(t.Context(), req)
		require.NoError(t, err)
		jsonOn, err := json.Marshal(respOn)
		require.NoError(t, err)
		assert.JSONEq(t, `{"results":{"A":{"status":200,"frames":[]}}}`, string(jsonOn))
	})
}

type fakeChunkedPluginBackend struct {
	backendplugin.Plugin
	qcd backend.QueryChunkedDataHandlerFunc
}

func (f *fakeChunkedPluginBackend) IsDecommissioned() bool { return false }

func (f *fakeChunkedPluginBackend) QueryChunkedData(ctx context.Context, req *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error {
	return f.qcd(ctx, req, w)
}

type grpcClientV2Plugin struct {
	backendplugin.Plugin
	client *grpcplugin.ClientV2
}

func (g *grpcClientV2Plugin) IsDecommissioned() bool { return false }

func (g *grpcClientV2Plugin) QueryData(ctx context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
	return g.client.QueryData(ctx, req)
}

func (g *grpcClientV2Plugin) QueryChunkedData(ctx context.Context, req *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error {
	return g.client.QueryChunkedData(ctx, req, w)
}

type testGRPCDataServer struct {
	pluginv2.UnimplementedDataServer
	queryData    func(context.Context, *pluginv2.QueryDataRequest) (*pluginv2.QueryDataResponse, error)
	queryChunked func(*pluginv2.QueryChunkedDataRequest, grpc.ServerStreamingServer[pluginv2.QueryChunkedDataResponse]) error
}

func (s *testGRPCDataServer) QueryData(ctx context.Context, req *pluginv2.QueryDataRequest) (*pluginv2.QueryDataResponse, error) {
	return s.queryData(ctx, req)
}

func (s *testGRPCDataServer) QueryChunkedData(req *pluginv2.QueryChunkedDataRequest, stream grpc.ServerStreamingServer[pluginv2.QueryChunkedDataResponse]) error {
	return s.queryChunked(req, stream)
}

func newGRPCMiddlewareHandler(t *testing.T, srv pluginv2.DataServer) *backend.MiddlewareHandler {
	t.Helper()

	lis := bufconn.Listen(1024 * 1024)
	grpcServer := grpc.NewServer()
	pluginv2.RegisterDataServer(grpcServer, srv)
	go func() { _ = grpcServer.Serve(lis) }()
	t.Cleanup(func() {
		grpcServer.Stop()
		_ = lis.Close()
	})

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	clientV2 := &grpcplugin.ClientV2{
		DataClient: pluginv2.NewDataClient(conn),
	}

	reg := pluginfakes.NewFakePluginRegistry()
	p := &plugins.Plugin{JSONData: plugins.JSONData{ID: "grpc-plugin"}}
	p.RegisterClient(&grpcClientV2Plugin{client: clientV2})
	require.NoError(t, reg.Add(t.Context(), p))

	mw, err := backend.HandlerFromMiddlewares(
		client.ProvideService(reg),
		NewChunkedQueryMiddleware(),
		backend.NewErrorSourceMiddleware(),
	)
	require.NoError(t, err)
	return mw
}
