package query

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	grpccodes "google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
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

	t.Run("reports the status that GetResponseCode gives for the errors of the records", func(t *testing.T) {
		record := func(refID string, status int32, source string) *pluginv2.QueryChunkedDataResponse {
			return &pluginv2.QueryChunkedDataResponse{RefId: refID, Error: "failed", Status: status, ErrorSource: source}
		}
		tests := []struct {
			name    string
			records []*pluginv2.QueryChunkedDataResponse
			want    int
		}{
			{"an error without a status is a 400", []*pluginv2.QueryChunkedDataResponse{record("A", 0, "")}, http.StatusBadRequest},
			{"a plugin error keeps its status", []*pluginv2.QueryChunkedDataResponse{record("A", 502, "plugin")}, http.StatusBadGateway},
			{"a downstream 5xx is a 400", []*pluginv2.QueryChunkedDataResponse{record("A", 500, "downstream")}, http.StatusBadRequest},
			{"a downstream 4xx keeps its status", []*pluginv2.QueryChunkedDataResponse{record("A", 404, "downstream")}, http.StatusNotFound},
			{"a plugin error outranks a downstream one", []*pluginv2.QueryChunkedDataResponse{record("A", 500, "downstream"), record("B", 503, "plugin")}, http.StatusServiceUnavailable},
			{"the last error of a query counts", []*pluginv2.QueryChunkedDataResponse{record("A", 503, "plugin"), record("A", 404, "downstream")}, http.StatusNotFound},
			{"records without an error are a 200", []*pluginv2.QueryChunkedDataResponse{frameChunk("A", "0")}, http.StatusOK},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				rec := httptest.NewRecorder()
				sink := newStreamSink(rec)
				for _, r := range tt.records {
					require.NoError(t, sink.OnChunk(r))
				}

				assert.Equal(t, tt.want, sink.finish())
				assert.Equal(t, http.StatusOK, rec.Code, "the HTTP status is committed with the first record")
			})
		}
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
		wantReason string // empty when the Status has no reason
		wantMsg    string
	}{
		{"unknown error", fmt.Errorf("stream broke"), nil, 500, "", "stream broke"},
		{"deadline", fmt.Errorf("wrapped: %w", context.DeadlineExceeded), nil, 504, "Timeout", "request timed out"},
		{"a gRPC deadline from a plugin", grpcstatus.Error(grpccodes.DeadlineExceeded, "plugin deadline"), nil, 504, "Timeout", "request timed out"},
		{"client went away", fmt.Errorf("wrapped: %w", context.Canceled), nil, 499, "", "request canceled"},
		{"a transport error after the client went away", fmt.Errorf("read tcp: connection reset"), canceledContext(), 499, "", "request canceled"},
		{"a transport error after the deadline passed", fmt.Errorf("read tcp: i/o timeout"), expiredContext(), 504, "Timeout", "request timed out"},
		{"a Grafana error keeps its public message, status and reason", errutil.Forbidden("test.denied", errutil.WithPublicMessage("you cannot do that")).Errorf("internal detail"), nil, 403, "Forbidden", "you cannot do that"},
		{"kubernetes status error keeps its status", errorsK8s.NewForbidden(schema.GroupResource{Resource: "x"}, "y", fmt.Errorf("denied")), nil, 403, "Forbidden", `x "y" is forbidden: denied`},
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
			assert.Equal(t, tt.wantMsg, status["message"])
			if tt.wantReason == "" {
				assert.Empty(t, status["reason"])
			} else {
				assert.Equal(t, tt.wantReason, status["reason"])
			}
			assert.True(t, rec.Flushed)
		})
	}
}

func gunzip(t *testing.T, body []byte) string {
	t.Helper()
	r, err := gzip.NewReader(bytes.NewReader(body))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, r.Close()) })
	out, err := io.ReadAll(r)
	require.NoError(t, err, "the compressed stream must be complete")
	return string(out)
}

func assertFirstRecordFlushed(t *testing.T, body []byte) {
	t.Helper()
	r, err := gzip.NewReader(bytes.NewReader(body))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, r.Close()) })
	// The stream has no trailer yet, but the first line must already be readable.
	line, err := bufio.NewReader(r).ReadString('\n')
	require.NoError(t, err)
	assert.Contains(t, line, `"refId":"A"`)
}

func TestStreamSinkGzip(t *testing.T) {
	t.Run("compresses the stream and sends every record as it is written", func(t *testing.T) {
		rec := httptest.NewRecorder()
		sink := newStreamSink(rec)
		sink.gzip = true

		require.NoError(t, sink.OnChunk(frameChunk("A", "0")))
		assertFirstRecordFlushed(t, rec.Body.Bytes())
		require.NoError(t, sink.OnChunk(frameChunk("B", "0")))
		assert.Equal(t, http.StatusOK, sink.finish())

		assert.Equal(t, "gzip", rec.Header().Get("Content-Encoding"))
		assert.Equal(t, "Accept-Encoding", rec.Header().Get("Vary"))
		assert.Equal(t, "text/jsonl", rec.Header().Get("Content-Type"))
		lines := readLines(t, gunzip(t, rec.Body.Bytes()))
		require.Len(t, lines, 2)
		assert.Equal(t, "A", lines[0]["refId"])
		assert.Equal(t, "B", lines[1]["refId"])
	})

	t.Run("a failure is the last line of the compressed stream", func(t *testing.T) {
		rec := httptest.NewRecorder()
		sink := newStreamSink(rec)
		sink.gzip = true

		require.NoError(t, sink.OnChunk(frameChunk("A", "0")))
		sink.fail(canceledContext(), context.Canceled)

		lines := readLines(t, gunzip(t, rec.Body.Bytes()))
		require.Len(t, lines, 2)
		assert.Equal(t, "Status", lines[1]["kind"])
	})

	t.Run("an empty stream is a valid compressed response", func(t *testing.T) {
		rec := httptest.NewRecorder()
		sink := newStreamSink(rec)
		sink.gzip = true

		assert.Equal(t, http.StatusOK, sink.finish())

		assert.Equal(t, "gzip", rec.Header().Get("Content-Encoding"))
		assert.Empty(t, gunzip(t, rec.Body.Bytes()))
	})

	t.Run("a stream that wrote nothing answers with a regular, uncompressed error", func(t *testing.T) {
		rec := httptest.NewRecorder()
		sink := newStreamSink(rec)
		sink.gzip = true
		bad := &pluginv2.QueryChunkedDataResponse{RefId: "A", FrameId: "0", Format: pluginv2.DataFrameFormat_ARROW, Frame: []byte("not arrow")}

		require.Error(t, sink.OnChunk(bad))
		require.False(t, sink.committed())
		sink.abort()

		assert.Empty(t, rec.Body.Bytes())
		assert.Empty(t, rec.Header().Get("Content-Encoding"))
		assert.Empty(t, rec.Header().Get("Vary"))
	})

	t.Run("compresses only when the client accepts gzip", func(t *testing.T) {
		req := func(acceptEncoding string) *http.Request {
			r := httptest.NewRequest(http.MethodPost, "/query", nil)
			if acceptEncoding != "" {
				r.Header.Set("Accept-Encoding", acceptEncoding)
			}
			return r
		}
		assert.True(t, useGzip(req("gzip, deflate, br, zstd")))
		assert.False(t, useGzip(req("br, zstd")))
		assert.False(t, useGzip(req("")))
	})
}

// Fail the next write after the first record has been flushed.
type failingGzipWriter struct {
	*httptest.ResponseRecorder
	err error
}

func (w failingGzipWriter) Write(b []byte) (int, error) {
	if w.Flushed {
		return 0, w.err
	}
	return w.ResponseRecorder.Write(b)
}

func TestStreamSinkGzipErrors(t *testing.T) {
	for _, stage := range []string{"flush", "close"} {
		t.Run(stage, func(t *testing.T) {
			sink := newStreamSink(failingGzipWriter{httptest.NewRecorder(), io.ErrClosedPipe})
			sink.gzip = true
			require.NoError(t, sink.OnChunk(frameChunk("A", "0")))
			if stage == "flush" {
				require.ErrorIs(t, sink.OnChunk(frameChunk("B", "0")), io.ErrClosedPipe)
			}
			sink.finish()
			require.ErrorIs(t, sink.w.gzipErr, io.ErrClosedPipe)
			require.ErrorContains(t, sink.w.gzipErr, stage+" gzip stream")
			require.Nil(t, sink.gz)
		})
	}
}
