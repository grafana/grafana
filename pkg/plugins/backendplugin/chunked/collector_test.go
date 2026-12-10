package chunked

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
)

func TestResponseCollector_MultiChunkAndMultipleRefIDs(t *testing.T) {
	c := NewResponseCollector()
	ctx := t.Context()

	// Interleave chunks across A and B, with two distinct frame IDs in A.
	fA1 := data.NewFrame("first",
		data.NewField("id", nil, []int64{1, 2}),
		data.NewField("name", nil, []string{"a", "b"}),
	)
	fA1.Meta = &data.FrameMeta{ExecutedQueryString: "SELECT 1"}

	fB1 := data.NewFrame("b-frame",
		data.NewField("val", nil, []float64{10.5}),
	)

	fA1Next := data.NewFrame("ignored-name",
		data.NewField("id", nil, []int64{3}),
		data.NewField("name", nil, []string{"c"}),
	)
	fA1Next.Meta = &data.FrameMeta{ExecutedQueryString: "ignored-meta"}

	fA2 := data.NewFrame("second",
		data.NewField("flag", nil, []bool{true}),
	)

	require.NoError(t, c.WriteFrame(ctx, "A", "f1", fA1))
	require.NoError(t, c.WriteFrame(ctx, "B", "f1", fB1))
	require.NoError(t, c.WriteFrame(ctx, "A", "f1", fA1Next))
	require.NoError(t, c.WriteFrame(ctx, "A", "f2", fA2))

	rsp := c.Response()
	require.Len(t, rsp.Responses, 2)

	resA := rsp.Responses["A"]
	assert.Equal(t, backend.StatusOK, resA.Status)
	require.Len(t, resA.Frames, 2)
	assert.Equal(t, "A", resA.Frames[0].RefID)
	assert.Equal(t, "first", resA.Frames[0].Name)
	assert.Equal(t, "SELECT 1", resA.Frames[0].Meta.ExecutedQueryString)
	assert.Equal(t, 3, resA.Frames[0].Rows())
	assert.Equal(t, int64(3), resA.Frames[0].Fields[0].At(2))
	assert.Equal(t, "c", resA.Frames[0].Fields[1].At(2))
	assert.Equal(t, "A", resA.Frames[1].RefID)
	assert.Equal(t, "second", resA.Frames[1].Name)

	resB := rsp.Responses["B"]
	assert.Equal(t, backend.StatusOK, resB.Status)
	require.Len(t, resB.Frames, 1)
	assert.Equal(t, "B", resB.Frames[0].RefID)
	assert.Equal(t, 10.5, resB.Frames[0].Fields[0].At(0))
}

func TestResponseCollector_EmptyAndStandaloneFrames(t *testing.T) {
	t.Run("empty stream with no pre-seeded queries returns non-nil empty responses map", func(t *testing.T) {
		c := NewResponseCollector()
		rsp := c.Response()
		require.NotNil(t, rsp)
		require.NotNil(t, rsp.Responses)
		assert.Empty(t, rsp.Responses)
	})

	t.Run("pre-seeded refIDs remain present with StatusOK and empty frames slice when no chunks arrive", func(t *testing.T) {
		c := NewResponseCollector(backend.DataQuery{RefID: "A"}, backend.DataQuery{RefID: "B"})
		rsp := c.Response()
		require.Len(t, rsp.Responses, 2)
		for _, refID := range []string{"A", "B"} {
			assert.Equal(t, backend.StatusOK, rsp.Responses[refID].Status)
			require.NotNil(t, rsp.Responses[refID].Frames)
			assert.Empty(t, rsp.Responses[refID].Frames)
		}
	})

	t.Run("empty frameID creates separate standalone frames", func(t *testing.T) {
		c := NewResponseCollector()
		ctx := t.Context()
		require.NoError(t, c.WriteFrame(ctx, "A", "", data.NewFrame("one", data.NewField("x", nil, []int64{1}))))
		require.NoError(t, c.WriteFrame(ctx, "A", "", data.NewFrame("two", data.NewField("x", nil, []int64{2}))))

		rsp := c.Response()
		require.Len(t, rsp.Responses["A"].Frames, 2)
		assert.Equal(t, "one", rsp.Responses["A"].Frames[0].Name)
		assert.Equal(t, "two", rsp.Responses["A"].Frames[1].Name)
	})
}

func TestResponseCollector_Continuations(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Second)
	t2 := t0.Add(2 * time.Second)

	c := NewResponseCollector()
	ctx := t.Context()

	// Initial frame with series c only.
	f1 := data.NewFrame("ts",
		data.NewField("time", nil, []time.Time{t0}),
		data.NewField("value", data.Labels{"metric": "c"}, []*float64{ptrFloat(1)}),
	)
	require.NoError(t, c.WriteFrame(ctx, "A", "0", f1))

	// Continuation frame adding series a before c.
	f2 := data.NewFrame("ts",
		data.NewField("time", nil, []time.Time{t1}),
		data.NewField("value", data.Labels{"metric": "a"}, []*float64{ptrFloat(2)}),
		data.NewField("value", data.Labels{"metric": "c"}, []*float64{ptrFloat(3)}),
	)
	f2.Meta = &data.FrameMeta{Continues: &data.FrameContinuation{FrameID: "0", Fields: []int{0, -1, 1}}}
	require.NoError(t, c.WriteFrame(ctx, "A", "1", f2))

	// Subsequent chunk using the new frame ID appends to the joined frame.
	f3 := data.NewFrame("ts",
		data.NewField("time", nil, []time.Time{t2}),
		data.NewField("value", data.Labels{"metric": "a"}, []*float64{ptrFloat(4)}),
		data.NewField("value", data.Labels{"metric": "c"}, []*float64{ptrFloat(5)}),
	)
	require.NoError(t, c.WriteFrame(ctx, "A", "1", f3))

	// Writing again to the superseded frame ID is rejected.
	err := c.WriteFrame(ctx, "A", "0", f1)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "was continued by frame")

	// Continuing an already-continued frame a second time is rejected.
	err = c.WriteFrame(ctx, "A", "2", f2)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already continued")

	// Continuing an unknown earlier frame is rejected.
	unknown := data.NewFrame("ts",
		data.NewField("time", nil, []time.Time{t2}),
		data.NewField("value", data.Labels{"metric": "a"}, []*float64{ptrFloat(6)}),
	)
	unknown.Meta = &data.FrameMeta{Continues: &data.FrameContinuation{FrameID: "missing", Fields: []int{0, 1}}}
	err = c.WriteFrame(ctx, "A", "3", unknown)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `continues the unknown frame "missing"`)

	// A standalone chunk (empty frameID) carrying Meta.Continues is kept separate and does not retire frame "1".
	standalone := data.NewFrame("standalone",
		data.NewField("time", nil, []time.Time{t2}),
		data.NewField("value", data.Labels{"metric": "x"}, []*float64{ptrFloat(9)}),
	)
	standalone.Meta = &data.FrameMeta{Continues: &data.FrameContinuation{FrameID: "1", Fields: []int{0, -1}}}
	require.NoError(t, c.WriteFrame(ctx, "A", "", standalone))

	rsp := c.Response()
	require.Len(t, rsp.Responses["A"].Frames, 2)
	joined := rsp.Responses["A"].Frames[0]
	require.Len(t, joined.Fields, 3)
	assert.Equal(t, 3, joined.Rows())
	assert.Nil(t, joined.Fields[1].At(0))
	assert.Equal(t, ptrFloat(2), joined.Fields[1].At(1))
	assert.Equal(t, ptrFloat(4), joined.Fields[1].At(2))
	assert.Equal(t, ptrFloat(1), joined.Fields[2].At(0))
	assert.Equal(t, ptrFloat(3), joined.Fields[2].At(1))
	assert.Equal(t, ptrFloat(5), joined.Fields[2].At(2))
	assert.Equal(t, "standalone", rsp.Responses["A"].Frames[1].Name)
}

func TestResponseCollector_ErrorsAndValidation(t *testing.T) {
	ctx := t.Context()

	t.Run("WriteError preserves explicit downstream source and status", func(t *testing.T) {
		c := NewResponseCollector()
		err := backend.NewErrorWithSource(errors.New("ORA-00942"), backend.ErrorSourceDownstream)
		require.NoError(t, c.WriteError(ctx, "A", backend.StatusBadRequest, err))

		res := c.Response().Responses["A"]
		require.Error(t, res.Error)
		assert.Equal(t, "ORA-00942", res.Error.Error())
		assert.Equal(t, backend.ErrorSourceDownstream, res.ErrorSource)
		assert.Equal(t, backend.StatusBadRequest, res.Status)
	})

	t.Run("WriteError derives status from unclassified errors", func(t *testing.T) {
		dnsErr := &url.Error{Op: "Get", URL: "https://example.com", Err: errors.New("no such host")}
		for _, tc := range []struct {
			name   string
			err    error
			status backend.Status
			source backend.ErrorSource
		}{
			{name: "generic", err: errors.New("boom"), status: backend.StatusInternal, source: backend.ErrorSourcePlugin},
			{name: "wrapped generic", err: fmt.Errorf("query: %w", errors.New("boom")), status: backend.StatusInternal, source: backend.ErrorSourcePlugin},
			{name: "timeout", err: context.DeadlineExceeded, status: backend.StatusTimeout, source: backend.ErrorSourceDownstream},
			{name: "wrapped timeout", err: fmt.Errorf("query: %w", context.DeadlineExceeded), status: backend.StatusTimeout, source: backend.ErrorSourceDownstream},
			{name: "os timeout", err: os.ErrDeadlineExceeded, status: backend.StatusTimeout, source: backend.ErrorSourceDownstream},
			{name: "wrapped os timeout", err: fmt.Errorf("read: %w", os.ErrDeadlineExceeded), status: backend.StatusTimeout, source: backend.ErrorSourceDownstream},
			{name: "permission", err: os.ErrPermission, status: backend.StatusUnauthorized, source: backend.ErrorSourcePlugin},
			{name: "wrapped permission", err: fmt.Errorf("open: %w", os.ErrPermission), status: backend.StatusUnauthorized, source: backend.ErrorSourcePlugin},
			{name: "connection refused", err: syscall.ECONNREFUSED, status: backend.StatusBadGateway, source: backend.ErrorSourcePlugin},
			{name: "wrapped connection refused", err: fmt.Errorf("dial: %w", syscall.ECONNREFUSED), status: backend.StatusBadGateway, source: backend.ErrorSourcePlugin},
			{name: "url dns error", err: dnsErr, status: backend.StatusInternal, source: backend.ErrorSourcePlugin},
			{name: "wrapped url dns error", err: fmt.Errorf("http: %w", dnsErr), status: backend.StatusInternal, source: backend.ErrorSourcePlugin},
		} {
			t.Run(tc.name, func(t *testing.T) {
				c := NewResponseCollector()
				require.NoError(t, c.WriteError(ctx, "A", 0, tc.err))

				res := c.Response().Responses["A"]
				require.Error(t, res.Error)
				assert.Equal(t, tc.source, res.ErrorSource)
				assert.Equal(t, tc.status, res.Status)
			})
		}
	})

	t.Run("schema mismatch returns error", func(t *testing.T) {
		c := NewResponseCollector()
		require.NoError(t, c.WriteFrame(ctx, "A", "0", data.NewFrame("a", data.NewField("x", nil, []int64{1}))))
		err := c.WriteFrame(ctx, "A", "0", data.NewFrame("a", data.NewField("x", nil, []string{"bad"})))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "has type")
	})

	t.Run("canceled context stops writes", func(t *testing.T) {
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()
		c := NewResponseCollector()
		err := c.WriteFrame(canceledCtx, "A", "0", data.NewFrame("a"))
		require.ErrorIs(t, err, context.Canceled)
	})

	t.Run("ragged frame is rejected on initial and subsequent chunks", func(t *testing.T) {
		ragged := data.NewFrame("bad",
			data.NewField("a", nil, []int64{1, 2}),
			data.NewField("b", nil, []string{"only-one"}),
		)
		c := NewResponseCollector()
		require.Error(t, c.WriteFrame(ctx, "A", "0", ragged))

		valid := data.NewFrame("ok",
			data.NewField("a", nil, []int64{1}),
			data.NewField("b", nil, []string{"one"}),
		)
		require.NoError(t, c.WriteFrame(ctx, "A", "0", valid))
		require.Error(t, c.WriteFrame(ctx, "A", "0", ragged))
		assert.Equal(t, 1, c.Response().Responses["A"].Frames[0].Rows())
	})

	t.Run("status-only WriteError preserves non-2xx status across later 200 chunks", func(t *testing.T) {
		c := NewResponseCollector(backend.DataQuery{RefID: "A"})
		require.NoError(t, c.WriteError(ctx, "A", backend.StatusUnauthorized, nil))
		require.NoError(t, c.WriteError(ctx, "A", backend.StatusOK, nil))

		res := c.Response().Responses["A"]
		assert.NoError(t, res.Error)
		assert.Equal(t, backend.StatusUnauthorized, res.Status)
	})

	t.Run("error after partial frames keeps earlier frames and later error replaces earlier error", func(t *testing.T) {
		c := NewResponseCollector(backend.DataQuery{RefID: "A"}, backend.DataQuery{RefID: "B"})
		require.NoError(t, c.WriteFrame(ctx, "A", "1", data.NewFrame("partial", data.NewField("v", nil, []int64{1, 2}))))
		require.NoError(t, c.WriteError(ctx, "A", backend.StatusBadRequest, backend.DownstreamError(errors.New("first error"))))
		// A frame arriving after an error keeps both the frame and the error/status.
		require.NoError(t, c.WriteFrame(ctx, "A", "1", data.NewFrame("partial", data.NewField("v", nil, []int64{3}))))
		// A later error replaces the earlier error, status, and error source.
		require.NoError(t, c.WriteError(ctx, "A", backend.StatusInternal, errors.New("second error")))

		rsp := c.Response()
		resA := rsp.Responses["A"]
		require.Len(t, resA.Frames, 1)
		assert.Equal(t, 3, resA.Frames[0].Rows())
		require.EqualError(t, resA.Error, "second error")
		assert.Equal(t, backend.StatusInternal, resA.Status)
		assert.Equal(t, backend.ErrorSourcePlugin, resA.ErrorSource)

		// Other refIDs remain unaffected.
		resB := rsp.Responses["B"]
		assert.NoError(t, resB.Error)
		assert.Equal(t, backend.StatusOK, resB.Status)
	})

	t.Run("ProcessTypedResponse preserves empty-frame and status-only responses", func(t *testing.T) {
		c := NewResponseCollector()
		rsp := &backend.QueryDataResponse{
			Responses: backend.Responses{
				"A": {Status: backend.StatusOK, Frames: data.Frames{}},
				"B": {Status: backend.StatusUnauthorized},
			},
		}
		require.NoError(t, ProcessTypedResponse(ctx, rsp, c))

		got := c.Response()
		require.Contains(t, got.Responses, "A")
		assert.Equal(t, backend.StatusOK, got.Responses["A"].Status)
		require.NotNil(t, got.Responses["A"].Frames)
		assert.Empty(t, got.Responses["A"].Frames)

		require.Contains(t, got.Responses, "B")
		assert.Equal(t, backend.StatusUnauthorized, got.Responses["B"].Status)
		assert.NoError(t, got.Responses["B"].Error)
	})
}

func TestResponseCollector_ConcurrentWrites(t *testing.T) {
	queries := make([]backend.DataQuery, 8)
	for i := range queries {
		queries[i] = backend.DataQuery{RefID: fmt.Sprintf("R%d", i)}
	}
	c := NewResponseCollector()
	ctx := t.Context()

	var wg sync.WaitGroup
	for i := range queries {
		refID := queries[i].RefID
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 5 {
				f := data.NewFrame(refID, data.NewField("n", nil, []int64{int64(j)}))
				assert.NoError(t, c.WriteFrame(ctx, refID, "0", f))
			}
		}()
	}
	wg.Wait()

	rsp := c.Response()
	require.Len(t, rsp.Responses, len(queries))
	for _, q := range queries {
		require.Len(t, rsp.Responses[q.RefID].Frames, 1)
		assert.Equal(t, 5, rsp.Responses[q.RefID].Frames[0].Rows())
	}
}

func ptrFloat(v float64) *float64 { return &v }
