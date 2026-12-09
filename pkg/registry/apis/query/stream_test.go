package query

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	errorsK8s "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	"github.com/grafana/grafana/pkg/apimachinery/errutil"
)

func canceledContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func expiredContext() context.Context {
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	cancel() // the deadline already passed, so Err() stays DeadlineExceeded
	return ctx
}

func readLines(t *testing.T, body string) []map[string]any {
	t.Helper()
	var lines []map[string]any
	scanner := bufio.NewScanner(strings.NewReader(body))
	for scanner.Scan() {
		var line map[string]any
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &line), "every line must be a JSON object: %q", scanner.Text())
		lines = append(lines, line)
	}
	require.NoError(t, scanner.Err())
	return lines
}

func frameChunk(refID, frameID string) *pluginv2.QueryChunkedDataResponse {
	return &pluginv2.QueryChunkedDataResponse{
		RefId: refID, FrameId: frameID, Format: pluginv2.DataFrameFormat_JSON,
		Frame: []byte(`{"schema":{"fields":[]},"data":{"values":[]}}`),
	}
}

func TestStreamSink(t *testing.T) {
	t.Run("writes nothing until the first record", func(t *testing.T) {
		rec := httptest.NewRecorder()
		sink := newStreamSink(rec)

		assert.False(t, sink.committed())
		assert.Empty(t, rec.Body.String())
		assert.Empty(t, rec.Header().Get("Content-Type"))
	})

	t.Run("a first record that cannot be written leaves the response uncommitted", func(t *testing.T) {
		rec := httptest.NewRecorder()
		sink := newStreamSink(rec)
		// not an Arrow frame, so converting it fails before anything is written
		bad := &pluginv2.QueryChunkedDataResponse{RefId: "A", FrameId: "0", Format: pluginv2.DataFrameFormat_ARROW, Frame: []byte("not arrow")}

		require.Error(t, sink.OnChunk(bad))

		assert.False(t, sink.committed(), "nothing was written, so the caller can still send a regular error response")
		assert.Empty(t, rec.Body.String())
		sink.abort()
		assert.Empty(t, rec.Header().Get("Content-Type"), "the stream headers are removed for the error response")
	})

	t.Run("commits with the first record and writes one flushed JSONL line per record", func(t *testing.T) {
		rec := httptest.NewRecorder()
		sink := newStreamSink(rec)

		require.NoError(t, sink.OnChunk(frameChunk("A", "0")))
		require.True(t, sink.committed())
		flushedAfterFirst := rec.Flushed
		require.NoError(t, sink.OnChunk(frameChunk("B", "0")))

		assert.True(t, flushedAfterFirst, "the first record must reach the client without waiting for the next one")
		assert.Equal(t, "text/jsonl", rec.Header().Get("Content-Type"))
		assert.Equal(t, "no", rec.Header().Get("X-Accel-Buffering"))
		assert.Equal(t, http.StatusOK, rec.Code)
		lines := readLines(t, rec.Body.String())
		require.Len(t, lines, 2)
		assert.Equal(t, "A", lines[0]["refId"])
		assert.Equal(t, "B", lines[1]["refId"])
		assert.Equal(t, http.StatusOK, sink.finish())
	})

	t.Run("a stream without records is a valid empty JSONL response", func(t *testing.T) {
		rec := httptest.NewRecorder()
		sink := newStreamSink(rec)

		assert.Equal(t, http.StatusOK, sink.finish())

		assert.Equal(t, "text/jsonl", rec.Header().Get("Content-Type"))
		assert.Empty(t, rec.Body.String())
	})

	t.Run("reports the highest status of the records with an error", func(t *testing.T) {
		rec := httptest.NewRecorder()
		sink := newStreamSink(rec)

		require.NoError(t, sink.OnChunk(&pluginv2.QueryChunkedDataResponse{RefId: "A", Error: "bad", Status: 400}))
		require.NoError(t, sink.OnChunk(&pluginv2.QueryChunkedDataResponse{RefId: "B", Error: "no status given"}))
		require.NoError(t, sink.OnChunk(&pluginv2.QueryChunkedDataResponse{RefId: "C", Error: "worse", Status: 502}))
		require.NoError(t, sink.OnChunk(frameChunk("D", "0")))

		assert.Equal(t, 502, sink.finish())
		assert.Equal(t, http.StatusOK, rec.Code, "the HTTP status is committed with the first record")
	})

	t.Run("a record without an error does not fail the stream", func(t *testing.T) {
		sink := newStreamSink(httptest.NewRecorder())

		// A record can carry a status without an error, for example the 200 of a frame.
		require.NoError(t, sink.OnChunk(&pluginv2.QueryChunkedDataResponse{RefId: "A", Status: 200}))

		assert.Equal(t, http.StatusOK, sink.finish())
	})
}

func TestStreamSinkFail(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		ctx        context.Context
		wantCode   int
		wantReason string
		wantMsg    string // the whole message, when it is not the one of err
	}{
		{"unknown error", fmt.Errorf("stream broke"), nil, 500, "InternalError", ""},
		{"deadline", fmt.Errorf("wrapped: %w", context.DeadlineExceeded), nil, 504, "Timeout", ""},
		{"client went away", fmt.Errorf("wrapped: %w", context.Canceled), nil, 499, "", ""},
		{"a transport error after the client went away", fmt.Errorf("read tcp: connection reset"), canceledContext(), 499, "", "read tcp: connection reset"},
		{"a transport error after the deadline passed", fmt.Errorf("read tcp: i/o timeout"), expiredContext(), 504, "Timeout", "read tcp: i/o timeout"},
		{"a Grafana error shows its public message and status", errutil.Forbidden("test.denied", errutil.WithPublicMessage("you cannot do that")).Errorf("internal detail"), nil, 403, "InternalError", "you cannot do that"},
		{"kubernetes status error keeps its status", errorsK8s.NewForbidden(schema.GroupResource{Resource: "x"}, "y", fmt.Errorf("denied")), nil, 403, "Forbidden", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			sink := newStreamSink(rec)
			require.NoError(t, sink.OnChunk(frameChunk("A", "0")))

			ctx := tt.ctx
			if ctx == nil {
				ctx = t.Context()
			}
			code := sink.fail(ctx, tt.err)

			assert.Equal(t, tt.wantCode, code)
			assert.Equal(t, http.StatusOK, rec.Code, "the status was committed with the first record")
			lines := readLines(t, rec.Body.String())
			require.Len(t, lines, 2, "the failure is a line after the records that were already sent")
			assert.Equal(t, "A", lines[0]["refId"])
			status := lines[1]
			assert.Equal(t, "Status", status["kind"])
			assert.Equal(t, "Failure", status["status"])
			assert.EqualValues(t, tt.wantCode, status["code"])
			if tt.wantMsg != "" {
				assert.Equal(t, tt.wantMsg, status["message"])
				assert.NotContains(t, status["message"], "internal detail")
			} else {
				assert.Contains(t, status["message"], tt.err.Error()[:min(8, len(tt.err.Error()))])
			}
			if tt.wantReason != "" {
				assert.Equal(t, tt.wantReason, status["reason"])
			}
			assert.True(t, rec.Flushed)
		})
	}
}
