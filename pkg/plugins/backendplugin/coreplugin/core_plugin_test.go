package coreplugin

import (
	"context"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/chunked"
	"github.com/grafana/grafana/pkg/plugins/log"
	"github.com/grafana/grafana/pkg/plugins/manager/pluginfakes"
)

func TestCorePlugin(t *testing.T) {
	t.Run("New core plugin with empty opts should return expected values", func(t *testing.T) {
		factory := New(backend.ServeOpts{})
		p, err := factory("plugin", log.New("test"), pluginfakes.InitializeNoopTracerForTest(), nil)
		require.NoError(t, err)
		require.NotNil(t, p)
		require.NoError(t, p.Start(t.Context()))
		require.NoError(t, p.Stop(t.Context()))
		require.True(t, p.IsManaged())
		require.False(t, p.Exited())

		_, err = p.CollectMetrics(t.Context(), &backend.CollectMetricsRequest{})
		require.Equal(t, plugins.ErrMethodNotImplemented, err)

		_, err = p.CheckHealth(t.Context(), nil)
		require.Equal(t, plugins.ErrMethodNotImplemented, err)

		err = p.CallResource(t.Context(), nil, nil)
		require.Equal(t, plugins.ErrMethodNotImplemented, err)
	})

	t.Run("New core plugin with handlers set in opts should return expected values", func(t *testing.T) {
		checkHealthCalled := false
		callResourceCalled := false
		factory := New(backend.ServeOpts{
			CheckHealthHandler: backend.CheckHealthHandlerFunc(func(ctx context.Context,
				req *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
				checkHealthCalled = true
				return nil, nil
			}),
			CallResourceHandler: backend.CallResourceHandlerFunc(func(ctx context.Context,
				req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
				callResourceCalled = true
				return nil
			}),
		})
		p, err := factory("plugin", log.New("test"), pluginfakes.InitializeNoopTracerForTest(), nil)
		require.NoError(t, err)
		require.NotNil(t, p)
		require.NoError(t, p.Start(t.Context()))
		require.NoError(t, p.Stop(t.Context()))
		require.True(t, p.IsManaged())
		require.False(t, p.Exited())

		_, err = p.CollectMetrics(t.Context(), &backend.CollectMetricsRequest{})
		require.Equal(t, plugins.ErrMethodNotImplemented, err)

		_, err = p.CheckHealth(t.Context(), &backend.CheckHealthRequest{})
		require.NoError(t, err)
		require.True(t, checkHealthCalled)

		err = p.CallResource(t.Context(), &backend.CallResourceRequest{}, nil)
		require.NoError(t, err)
		require.True(t, callResourceCalled)
	})
}

func TestCorePlugin_QueryChunkedData_FrameReuse(t *testing.T) {
	t.Run("reusing frame via Clear preserves earlier chunks without duplicating later chunks", func(t *testing.T) {
		factory := New(backend.ServeOpts{
			QueryChunkedDataHandler: backend.QueryChunkedDataHandlerFunc(func(ctx context.Context, _ *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error {
				frame := data.NewFrame("paged",
					data.NewField("id", nil, []int64{1, 2}),
					data.NewField("label", nil, []string{"a", "b"}),
				)
				frame.Meta = &data.FrameMeta{ExecutedQueryString: "SELECT 1"}
				frame.Fields[0].Config = &data.FieldConfig{DisplayName: "ID"}
				if err := w.WriteFrame(ctx, "A", "0", frame); err != nil {
					return err
				}

				frame.Clear()
				frame.AppendRow(int64(3), "c")
				frame.AppendRow(int64(4), "d")
				frame.Meta.ExecutedQueryString = "mutated"
				frame.Fields[0].Config.DisplayName = "mutated"
				return w.WriteFrame(ctx, "A", "0", frame)
			}),
		})
		p, err := factory("plugin", log.New("test"), pluginfakes.InitializeNoopTracerForTest(), nil)
		require.NoError(t, err)

		collector := chunked.NewResponseCollector(backend.DataQuery{RefID: "A"})
		require.NoError(t, p.QueryChunkedData(t.Context(), &backend.QueryChunkedDataRequest{
			Queries: []backend.DataQuery{{RefID: "A"}},
		}, collector))

		got := collector.Response().Responses["A"].Frames[0]
		assert.Equal(t, 4, got.Rows())
		assert.Equal(t, []int64{1, 2, 3, 4}, []int64{
			got.Fields[0].At(0).(int64),
			got.Fields[0].At(1).(int64),
			got.Fields[0].At(2).(int64),
			got.Fields[0].At(3).(int64),
		})
		assert.Equal(t, []string{"a", "b", "c", "d"}, []string{
			got.Fields[1].At(0).(string),
			got.Fields[1].At(1).(string),
			got.Fields[1].At(2).(string),
			got.Fields[1].At(3).(string),
		})
		assert.Equal(t, "SELECT 1", got.Meta.ExecutedQueryString)
		assert.Equal(t, "ID", got.Fields[0].Config.DisplayName)
	})

	t.Run("empty schema write followed by AppendRow on same pointer does not double rows", func(t *testing.T) {
		factory := New(backend.ServeOpts{
			QueryChunkedDataHandler: backend.QueryChunkedDataHandlerFunc(func(ctx context.Context, _ *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error {
				frame := data.NewFrame("streamed", data.NewField("n", nil, []int64{}))
				if err := w.WriteFrame(ctx, "A", "0", frame); err != nil {
					return err
				}
				frame.AppendRow(int64(10))
				frame.AppendRow(int64(20))
				return w.WriteFrame(ctx, "A", "0", frame)
			}),
		})
		p, err := factory("plugin", log.New("test"), pluginfakes.InitializeNoopTracerForTest(), nil)
		require.NoError(t, err)

		collector := chunked.NewResponseCollector(backend.DataQuery{RefID: "A"})
		require.NoError(t, p.QueryChunkedData(t.Context(), &backend.QueryChunkedDataRequest{
			Queries: []backend.DataQuery{{RefID: "A"}},
		}, collector))

		got := collector.Response().Responses["A"].Frames[0]
		assert.Equal(t, 2, got.Rows())
		assert.Equal(t, int64(10), got.Fields[0].At(0))
		assert.Equal(t, int64(20), got.Fields[0].At(1))
	})

	t.Run("continuation frame labels and config are detached from caller mutations", func(t *testing.T) {
		t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		t1 := t0.Add(time.Second)
		v1, v2, v3 := 1.0, 2.0, 3.0

		factory := New(backend.ServeOpts{
			QueryChunkedDataHandler: backend.QueryChunkedDataHandlerFunc(func(ctx context.Context, _ *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error {
				f1 := data.NewFrame("ts",
					data.NewField("time", nil, []time.Time{t0}),
					data.NewField("value", data.Labels{"metric": "c"}, []*float64{&v1}),
				)
				if err := w.WriteFrame(ctx, "A", "0", f1); err != nil {
					return err
				}

				labelsA := data.Labels{"metric": "a"}
				cfgA := &data.FieldConfig{DisplayName: "Series A"}
				fA := data.NewField("value", labelsA, []*float64{&v2})
				fA.Config = cfgA
				f2 := data.NewFrame("ts",
					data.NewField("time", nil, []time.Time{t1}),
					fA,
					data.NewField("value", data.Labels{"metric": "c"}, []*float64{&v3}),
				)
				f2.Meta = &data.FrameMeta{Continues: &data.FrameContinuation{FrameID: "0", Fields: []int{0, -1, 1}}}
				if err := w.WriteFrame(ctx, "A", "1", f2); err != nil {
					return err
				}

				// Mutate caller's continuation frame after WriteFrame returns.
				labelsA["metric"] = "mutated"
				cfgA.DisplayName = "mutated"
				return nil
			}),
		})
		p, err := factory("plugin", log.New("test"), pluginfakes.InitializeNoopTracerForTest(), nil)
		require.NoError(t, err)

		collector := chunked.NewResponseCollector(backend.DataQuery{RefID: "A"})
		require.NoError(t, p.QueryChunkedData(t.Context(), &backend.QueryChunkedDataRequest{
			Queries: []backend.DataQuery{{RefID: "A"}},
		}, collector))

		got := collector.Response().Responses["A"].Frames[0]
		require.Len(t, got.Fields, 3)
		assert.Equal(t, data.Labels{"metric": "a"}, got.Fields[1].Labels)
		assert.Equal(t, "Series A", got.Fields[1].Config.DisplayName)
	})
}

func BenchmarkCorePluginFallback100kRows(b *testing.B) {
	const rows = 100_000
	times := make([]time.Time, rows)
	vals := make([]*float64, rows)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range rows {
		times[i] = base.Add(time.Duration(i) * time.Second)
		v := float64(i)
		vals[i] = &v
	}
	frame := data.NewFrame("series",
		data.NewField("time", nil, times),
		data.NewField("value", data.Labels{"host": "a"}, vals),
	)

	factory := New(backend.ServeOpts{
		QueryDataHandler: backend.QueryDataHandlerFunc(func(_ context.Context, _ *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
			return &backend.QueryDataResponse{
				Responses: backend.Responses{
					"A": {Status: backend.StatusOK, Frames: data.Frames{frame}},
				},
			}, nil
		}),
	})
	p, err := factory("fallback-plugin", log.New("bench"), pluginfakes.InitializeNoopTracerForTest(), nil)
	require.NoError(b, err)

	ctx := b.Context()
	qdReq := &backend.QueryDataRequest{Queries: []backend.DataQuery{{RefID: "A"}}}
	qcReq := &backend.QueryChunkedDataRequest{Queries: []backend.DataQuery{{RefID: "A"}}}

	b.Run("QueryData", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			resp, err := p.QueryData(ctx, qdReq)
			if err != nil || len(resp.Responses["A"].Frames) != 1 {
				b.Fatalf("unexpected result: err=%v", err)
			}
		}
	})

	b.Run("QueryChunkedData_Fallback", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			collector := chunked.NewResponseCollector(qcReq.Queries...)
			if err := p.QueryChunkedData(ctx, qcReq, collector); err != nil {
				b.Fatalf("unexpected err: %v", err)
			}
			if len(collector.Response().Responses["A"].Frames) != 1 {
				b.Fatalf("expected 1 frame")
			}
		}
	})
}
