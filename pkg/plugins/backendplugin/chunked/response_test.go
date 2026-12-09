package chunked

import (
	"errors"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	"github.com/stretchr/testify/require"
)

type collect struct {
	chunks []*pluginv2.QueryChunkedDataResponse
	err    error
}

func (c *collect) OnChunk(chunk *pluginv2.QueryChunkedDataResponse) error {
	if c.err != nil {
		return c.err
	}
	c.chunks = append(c.chunks, chunk)
	return nil
}

func TestSendResponse(t *testing.T) {
	frame := func(name string) *data.Frame {
		return data.NewFrame(name, data.NewField("v", nil, []float64{1, 2}))
	}

	t.Run("sends a record per frame and one per failed query, sorted by refId", func(t *testing.T) {
		rsp := &backend.QueryDataResponse{Responses: backend.Responses{
			"B": {Status: backend.StatusBadRequest, Error: errors.New("bad"), ErrorSource: backend.ErrorSourceDownstream},
			"A": {Status: backend.StatusOK, Frames: data.Frames{frame("a0"), frame("a1")}},
		}}
		sink := &collect{}

		require.NoError(t, SendResponse(rsp, sink))

		require.Len(t, sink.chunks, 3)
		require.Equal(t, "A", sink.chunks[0].RefId)
		require.Equal(t, "0", sink.chunks[0].FrameId)
		require.Equal(t, "1", sink.chunks[1].FrameId)
		require.Equal(t, pluginv2.DataFrameFormat_JSON, sink.chunks[0].Format)
		require.Equal(t, "B", sink.chunks[2].RefId)
		require.Equal(t, "bad", sink.chunks[2].Error)
		require.EqualValues(t, backend.StatusBadRequest, sink.chunks[2].Status)
		require.Equal(t, string(backend.ErrorSourceDownstream), sink.chunks[2].ErrorSource)
	})

	t.Run("a nil response sends nothing", func(t *testing.T) {
		sink := &collect{}
		require.NoError(t, SendResponse(nil, sink))
		require.Empty(t, sink.chunks)
	})

	t.Run("a nil frame is an error", func(t *testing.T) {
		rsp := &backend.QueryDataResponse{Responses: backend.Responses{"A": {Frames: data.Frames{nil}}}}
		require.Error(t, SendResponse(rsp, &collect{}))
	})

	t.Run("an error of the receiver stops the response", func(t *testing.T) {
		boom := errors.New("gone")
		rsp := &backend.QueryDataResponse{Responses: backend.Responses{"A": {Frames: data.Frames{frame("a")}}}}
		require.ErrorIs(t, SendResponse(rsp, &collect{err: boom}), boom)
	})
}
