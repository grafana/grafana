package chunked

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"

	"github.com/grafana/grafana/pkg/apimachinery/errutil"
)

func TestIsRequestingChunkedResponse(t *testing.T) {
	tests := []struct {
		name     string
		accept   string
		expected bool
	}{
		{"exact match", "text/jsonl", true},
		{"with parameters", "text/jsonl; charset=utf-8", true},
		{"multiple types", "application/json, text/jsonl", true},
		{"multiple with params", "application/json, text/jsonl; q=0.9", true},
		{"not matching", "application/json", false},
		{"empty", "", false},
		{"partial match", "text/json", false},
		{"case sensitive", "TEXT/JSONL", false}, // slices.Contains is case-sensitive
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := IsRequestingChunkedResponse(tt.accept)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestNewChunkedHTTPWriter(t *testing.T) {
	w := httptest.NewRecorder()
	writer := NewChunkedHTTPWriter(w)
	assert.NotNil(t, writer)
	assert.Equal(t, CONTENT_TYPE, w.Header().Get("Content-Type"))
}

func TestRawChunkWriter_OnChunk(t *testing.T) {
	w := httptest.NewRecorder()
	writer := NewChunkedHTTPWriter(w)

	t.Run("basic chunk", func(t *testing.T) {
		chunk := &pluginv2.QueryChunkedDataResponse{
			RefId: "test-ref",
		}
		err := writer.OnChunk(chunk)
		require.NoError(t, err)
		body := w.Body.String()
		assert.Contains(t, body, `{"refId":"test-ref"}`+"\n")
	})

	t.Run("chunk with frameId", func(t *testing.T) {
		w := httptest.NewRecorder()
		writer := NewChunkedHTTPWriter(w)
		chunk := &pluginv2.QueryChunkedDataResponse{
			RefId:   "test-ref",
			FrameId: "frame-1",
		}
		err := writer.OnChunk(chunk)
		require.NoError(t, err)
		body := w.Body.String()
		assert.Contains(t, body, `{"refId":"test-ref","frameId":"frame-1"}`+"\n")
	})

	t.Run("chunk with frame", func(t *testing.T) {
		w := httptest.NewRecorder()
		writer := NewChunkedHTTPWriter(w)
		frame := data.NewFrame("test", data.NewField("value", nil, []int64{1}))
		frameJSON, _ := frame.MarshalJSON()
		chunk := &pluginv2.QueryChunkedDataResponse{
			RefId:  "test-ref",
			Frame:  frameJSON,
			Format: pluginv2.DataFrameFormat_JSON,
		}
		err := writer.OnChunk(chunk)
		require.NoError(t, err)
		body := w.Body.String()
		assert.Contains(t, body, `{"refId":"test-ref","frame":`)
		assert.True(t, strings.HasSuffix(body, "}\n"))
	})

	t.Run("chunk with error", func(t *testing.T) {
		w := httptest.NewRecorder()
		writer := NewChunkedHTTPWriter(w)
		chunk := &pluginv2.QueryChunkedDataResponse{
			RefId:       "test-ref",
			Error:       "test error",
			ErrorSource: "source",
		}
		err := writer.OnChunk(chunk)
		require.NoError(t, err)
		body := w.Body.String()
		assert.Contains(t, body, `{"refId":"test-ref","error":"test error","errorSource":"source"}`+"\n")
	})

	t.Run("errorSource without error is omitted", func(t *testing.T) {
		w := httptest.NewRecorder()
		writer := NewChunkedHTTPWriter(w)
		chunk := &pluginv2.QueryChunkedDataResponse{
			RefId:       "test-ref",
			Status:      http.StatusUnauthorized,
			ErrorSource: string(backend.ErrorSourceDownstream),
		}
		require.NoError(t, writer.OnChunk(chunk))
		assert.Equal(t, `{"refId":"test-ref","status":401}`+"\n", w.Body.String())
	})

	t.Run("escapes quotes and newlines into a single JSONL line", func(t *testing.T) {
		w := httptest.NewRecorder()
		writer := NewChunkedHTTPWriter(w)
		chunk := &pluginv2.QueryChunkedDataResponse{
			RefId:       "A\"1",
			FrameId:     "f\n1",
			Error:       "line1\n\"line2\"",
			ErrorSource: string(backend.ErrorSourceDownstream),
			Status:      http.StatusBadRequest,
		}
		require.NoError(t, writer.OnChunk(chunk))
		body := w.Body.String()
		require.True(t, strings.HasSuffix(body, "\n"))
		lines := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
		require.Len(t, lines, 1)

		var got struct {
			RefID       string `json:"refId"`
			FrameID     string `json:"frameId"`
			Error       string `json:"error"`
			ErrorSource string `json:"errorSource"`
			Status      int32  `json:"status"`
		}
		require.NoError(t, json.Unmarshal([]byte(lines[0]), &got))
		assert.Equal(t, chunk.RefId, got.RefID)
		assert.Equal(t, chunk.FrameId, got.FrameID)
		assert.Equal(t, chunk.Error, got.Error)
		assert.Equal(t, chunk.ErrorSource, got.ErrorSource)
		assert.Equal(t, chunk.Status, got.Status)
	})

	t.Run("chunk with arrow frame", func(t *testing.T) {
		w := httptest.NewRecorder()
		writer := NewChunkedHTTPWriter(w)
		frame := data.NewFrame("test", data.NewField("value", nil, []int64{1}))
		arrowBytes, _ := frame.MarshalArrow()
		chunk := &pluginv2.QueryChunkedDataResponse{
			RefId:  "test-ref",
			Frame:  arrowBytes,
			Format: pluginv2.DataFrameFormat_ARROW,
		}
		err := writer.OnChunk(chunk)
		require.NoError(t, err)
		body := w.Body.String()
		assert.Contains(t, body, `{"refId":"test-ref","frame":`)
	})
}

// TestRawChunkWriter_WriteError writes the error of one blocked query and then the frame of another query, in
// the order of a guardrail that rejects one query of a chunked request.
func TestRawChunkWriter_WriteError(t *testing.T) {
	for _, tc := range []struct {
		name       string
		err        error
		wantSource backend.ErrorSource
	}{
		{name: "downstream error", err: backend.DownstreamError(errors.New("blocked by a rule")), wantSource: backend.ErrorSourceDownstream},
		{name: "error without a source", err: errors.New("blocked by a rule")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			writer := NewChunkedHTTPWriter(recorder)
			require.NoError(t, writer.WriteError(t.Context(), "B", backend.StatusForbidden, tc.err))
			frame, err := data.NewFrame("result", data.NewField("value", nil, []int64{42})).MarshalJSON()
			require.NoError(t, err)
			require.NoError(t, writer.OnChunk(&pluginv2.QueryChunkedDataResponse{
				RefId: "A", FrameId: "1", Frame: frame, Format: pluginv2.DataFrameFormat_JSON, Status: http.StatusOK,
			}))
			require.True(t, recorder.Flushed)

			rsp, err := AccumulateJSONLines(recorder.Body)
			require.NoError(t, err)
			require.Equal(t, backend.StatusForbidden, rsp.Responses["B"].Status)
			require.EqualError(t, rsp.Responses["B"].Error, "blocked by a rule")
			require.Equal(t, tc.wantSource, rsp.Responses["B"].ErrorSource)
			require.Empty(t, rsp.Responses["B"].Frames)
			require.Equal(t, backend.StatusOK, rsp.Responses["A"].Status)
			require.NoError(t, rsp.Responses["A"].Error)
			require.Len(t, rsp.Responses["A"].Frames, 1)
		})
	}

	t.Run("status-only without error", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		writer := NewChunkedHTTPWriter(recorder)
		require.NoError(t, writer.WriteError(t.Context(), "A", backend.StatusUnauthorized, nil))
		require.Equal(t, `{"refId":"A","status":401}`+"\n", recorder.Body.String())
		require.True(t, recorder.Flushed)
	})
}

func TestRawChunkWriter_WriteFrame(t *testing.T) {
	w := httptest.NewRecorder()
	writer := NewChunkedHTTPWriter(w)
	frame := data.NewFrame("test")
	err := writer.WriteFrame(t.Context(), "ref", "frame-id", frame)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "rawChunkWriter does not support: WriteFrame")
}

func TestRawChunkWriter_ArrowChunksOfOneFrame(t *testing.T) {
	arrowChunk := func(t *testing.T, refID, frameID, name string, values ...int64) *pluginv2.QueryChunkedDataResponse {
		t.Helper()
		frame := data.NewFrame(name, data.NewField("value", nil, values))
		frame.RefID = refID
		b, err := frame.MarshalArrow()
		require.NoError(t, err)
		return &pluginv2.QueryChunkedDataResponse{
			RefId:   refID,
			FrameId: frameID,
			Frame:   b,
			Format:  pluginv2.DataFrameFormat_ARROW,
			Status:  http.StatusOK,
		}
	}
	wantFrame := func(refID, name string, values ...int64) *data.Frame {
		frame := data.NewFrame(name, data.NewField("value", nil, values))
		frame.RefID = refID
		return frame
	}

	tests := []struct {
		name   string
		chunks func(t *testing.T) []*pluginv2.QueryChunkedDataResponse
		// withSchema tells for each line whether it has the schema.
		withSchema []bool
		// want is the result of AccumulateJSONLines. It is nil when that function cannot read the lines.
		want map[string]data.Frames
	}{
		{
			name: "one frame in many chunks",
			chunks: func(t *testing.T) []*pluginv2.QueryChunkedDataResponse {
				return []*pluginv2.QueryChunkedDataResponse{
					arrowChunk(t, "A", "1", "table", 1, 2),
					arrowChunk(t, "A", "1", "table", 3),
					arrowChunk(t, "A", "1", "table", 4),
				}
			},
			withSchema: []bool{true, false, false},
			want:       map[string]data.Frames{"A": {wantFrame("A", "table", 1, 2, 3, 4)}},
		},
		{
			name: "first chunk without rows",
			chunks: func(t *testing.T) []*pluginv2.QueryChunkedDataResponse {
				return []*pluginv2.QueryChunkedDataResponse{
					arrowChunk(t, "A", "1", "table"),
					arrowChunk(t, "A", "1", "table", 1, 2),
					arrowChunk(t, "A", "1", "table", 3),
				}
			},
			withSchema: []bool{true, false, false},
			want:       map[string]data.Frames{"A": {wantFrame("A", "table", 1, 2, 3)}},
		},
		{
			name: "alternating frame IDs",
			chunks: func(t *testing.T) []*pluginv2.QueryChunkedDataResponse {
				return []*pluginv2.QueryChunkedDataResponse{
					arrowChunk(t, "A", "x", "x", 1),
					arrowChunk(t, "A", "y", "y", 10),
					arrowChunk(t, "A", "x", "x", 2),
				}
			},
			withSchema: []bool{true, true, false},
			want:       map[string]data.Frames{"A": {wantFrame("A", "x", 1, 2), wantFrame("A", "y", 10)}},
		},
		{
			name: "same frame ID for two refIDs",
			chunks: func(t *testing.T) []*pluginv2.QueryChunkedDataResponse {
				return []*pluginv2.QueryChunkedDataResponse{
					arrowChunk(t, "A", "1", "a", 1),
					arrowChunk(t, "B", "1", "b", 2),
					arrowChunk(t, "A", "1", "a", 3),
				}
			},
			withSchema: []bool{true, true, false},
			want: map[string]data.Frames{
				"A": {wantFrame("A", "a", 1, 3)},
				"B": {wantFrame("B", "b", 2)},
			},
		},
		{
			// A chunk without a frame ID is a separate frame. AccumulateJSONLines puts these chunks into
			// one frame, so this case checks only the lines.
			name: "chunks without a frame ID",
			chunks: func(t *testing.T) []*pluginv2.QueryChunkedDataResponse {
				return []*pluginv2.QueryChunkedDataResponse{
					arrowChunk(t, "A", "", "first", 1),
					arrowChunk(t, "A", "", "second", 2),
				}
			},
			withSchema: []bool{true, true},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			writer := NewChunkedHTTPWriter(w)
			for _, chunk := range tt.chunks(t) {
				require.NoError(t, writer.OnChunk(chunk))
			}

			lines := strings.Split(strings.TrimSuffix(w.Body.String(), "\n"), "\n")
			require.Len(t, lines, len(tt.withSchema))
			for i, line := range lines {
				var record struct {
					Frame map[string]json.RawMessage `json:"frame"`
				}
				require.NoError(t, json.Unmarshal([]byte(line), &record))
				_, hasSchema := record.Frame["schema"]
				require.Equal(t, tt.withSchema[i], hasSchema, "schema in line %d: %s", i, line)
			}

			if tt.want == nil {
				return
			}
			rsp, err := AccumulateJSONLines(strings.NewReader(w.Body.String()))
			require.NoError(t, err)
			require.Len(t, rsp.Responses, len(tt.want))
			for refID, want := range tt.want {
				if diff := cmp.Diff(want, rsp.Responses[refID].Frames, data.FrameTestCompareOptions()...); diff != "" {
					t.Errorf("frames of refID %s mismatch (-want +got):\n%s", refID, diff)
				}
			}
		})
	}
}

func TestRawChunkWriter_ArrowChunksKeepMetadataOfFirstChunk(t *testing.T) {
	newFrame := func(meta *data.FrameMeta, values ...int64) *data.Frame {
		field := data.NewField("value", data.Labels{"host": "a"}, values).SetConfig(&data.FieldConfig{Unit: "ms"})
		frame := data.NewFrame("table", field).SetMeta(meta)
		frame.RefID = "A"
		return frame
	}
	first := &data.FrameMeta{
		ExecutedQueryString: "SELECT value FROM metrics",
		Notices:             []data.Notice{{Severity: data.NoticeSeverityInfo, Text: "first"}},
	}
	later := &data.FrameMeta{Notices: []data.Notice{{Severity: data.NoticeSeverityWarning, Text: "later"}}}

	w := httptest.NewRecorder()
	writer := NewChunkedHTTPWriter(w)
	for _, frame := range []*data.Frame{newFrame(first, 1), newFrame(later, 2)} {
		b, err := frame.MarshalArrow()
		require.NoError(t, err)
		require.NoError(t, writer.OnChunk(&pluginv2.QueryChunkedDataResponse{
			RefId:   "A",
			FrameId: "1",
			Frame:   b,
			Format:  pluginv2.DataFrameFormat_ARROW,
		}))
	}

	rsp, err := AccumulateJSONLines(strings.NewReader(w.Body.String()))
	require.NoError(t, err)
	// A line without the schema has no meta, so the meta of the later chunk is dropped.
	want := data.Frames{newFrame(first, 1, 2)}
	if diff := cmp.Diff(want, rsp.Responses["A"].Frames, data.FrameTestCompareOptions()...); diff != "" {
		t.Errorf("frames mismatch (-want +got):\n%s", diff)
	}
}

func TestRawChunkWriter_JSONChunksPassThrough(t *testing.T) {
	frame := data.NewFrame("table", data.NewField("value", nil, []int64{1}))
	first, err := data.FrameToJSON(frame, data.IncludeAll)
	require.NoError(t, err)
	later, err := data.FrameToJSON(frame, data.IncludeDataOnly)
	require.NoError(t, err)

	w := httptest.NewRecorder()
	writer := NewChunkedHTTPWriter(w)
	chunks := [][]byte{first, later}
	for _, b := range chunks {
		require.NoError(t, writer.OnChunk(&pluginv2.QueryChunkedDataResponse{
			RefId:   "A",
			FrameId: "1",
			Frame:   b,
			Format:  pluginv2.DataFrameFormat_JSON,
		}))
	}

	lines := strings.Split(strings.TrimSuffix(w.Body.String(), "\n"), "\n")
	require.Len(t, lines, len(chunks))
	for i, want := range chunks {
		var record struct {
			Frame json.RawMessage `json:"frame"`
		}
		require.NoError(t, json.Unmarshal([]byte(lines[i]), &record))
		require.Equal(t, string(want), string(record.Frame), "line %d", i)
	}
}

// TestRawChunkWriter_ForwardsContinuationsWithoutJoining verifies that rawChunkWriter forwards
// continuation chunks without joining them, preserves meta.continues on the first line of the
// continuing frame ID, and strips the schema on later chunks of that frame ID when converting Arrow.
func TestRawChunkWriter_ForwardsContinuationsWithoutJoining(t *testing.T) {
	fillValue := 0.5
	series := func(metric string, values ...float64) *data.Field {
		return data.NewField("value", data.Labels{"metric": metric}, values)
	}

	for _, tc := range []struct {
		name   string
		format backend.DataFrameFormat
	}{
		{name: "arrow", format: backend.DataFrameFormat_ARROW},
		{name: "json", format: backend.DataFrameFormat_JSON},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			httpWriter := NewChunkedHTTPWriter(recorder)
			sdkWriter := backend.NewChunkedDataWriter(tc.format, httpWriter.OnChunk)

			f1 := data.NewFrame("series", series("c", 1, 2))
			f2First := data.NewFrame("series", series("a", 40), series("c", 3)).SetMeta(&data.FrameMeta{
				Continues: &data.FrameContinuation{FrameID: "1", Fields: []int{-1, 0}, FillValue: &fillValue},
			})
			f2Next := data.NewFrame("series", series("a", 50), series("c", 4))

			require.NoError(t, sdkWriter.WriteFrame(t.Context(), "A", "1", f1))
			require.NoError(t, sdkWriter.WriteFrame(t.Context(), "A", "2", f2First))
			require.NoError(t, sdkWriter.WriteFrame(t.Context(), "A", "2", f2Next))

			lines := strings.Split(strings.TrimSuffix(recorder.Body.String(), "\n"), "\n")
			require.Len(t, lines, 3)

			type lineRecord struct {
				FrameID string                     `json:"frameId"`
				Frame   map[string]json.RawMessage `json:"frame"`
			}
			var recs [3]lineRecord
			for i, line := range lines {
				require.NoError(t, json.Unmarshal([]byte(line), &recs[i]))
			}
			assert.Equal(t, "1", recs[0].FrameID)
			assert.Contains(t, recs[0].Frame, "schema")
			assert.Equal(t, "2", recs[1].FrameID)
			assert.Contains(t, recs[1].Frame, "schema")
			assert.Contains(t, string(recs[1].Frame["schema"]), `"continues"`)
			assert.Equal(t, "2", recs[2].FrameID)
			assert.NotContains(t, recs[2].Frame, "schema")

			rsp, err := AccumulateJSONLines(strings.NewReader(recorder.Body.String()))
			require.NoError(t, err)
			want := data.NewFrame("series",
				series("a", 0.5, 0.5, 40, 50),
				series("c", 1, 2, 3, 4),
			)
			want.RefID = "A"
			if diff := cmp.Diff(data.Frames{want}, rsp.Responses["A"].Frames, data.FrameTestCompareOptions()...); diff != "" {
				t.Errorf("joined frame mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRawChunkWriterPreservesStatus(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int32
		message string
		source  string
	}{
		{name: "unset status"},
		{name: "successful frame", status: http.StatusOK},
		{name: "downstream bad request", status: http.StatusBadRequest, message: "invalid query", source: "downstream"},
		{name: "unauthorized", status: http.StatusUnauthorized, message: "unauthorized", source: "plugin"},
		{name: "plugin failure", status: http.StatusInternalServerError, message: "plugin failed", source: "plugin"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			writer := NewChunkedHTTPWriter(recorder)
			chunk := &pluginv2.QueryChunkedDataResponse{RefId: "A", Status: tc.status, Error: tc.message, ErrorSource: tc.source}
			if tc.status == http.StatusOK {
				frame, err := data.NewFrame("result", data.NewField("value", nil, []int64{42})).MarshalJSON()
				require.NoError(t, err)
				chunk.Frame = frame
				chunk.Format = pluginv2.DataFrameFormat_JSON
			}
			require.NoError(t, writer.OnChunk(chunk))
			require.Equal(t, http.StatusOK, recorder.Code, "the JSONL transport remains HTTP 200")
			var record map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &record))
			status, present := record["status"]
			if tc.status == 0 {
				require.False(t, present)
			} else {
				require.True(t, present)
				var actual int32
				require.NoError(t, json.Unmarshal(status, &actual), "status must be a JSON number")
				require.Equal(t, tc.status, actual)
			}
			if tc.message != "" {
				require.JSONEq(t, `"`+tc.message+`"`, string(record["error"]))
				require.JSONEq(t, `"`+tc.source+`"`, string(record["errorSource"]))
			}
			require.True(t, recorder.Flushed)
		})
	}
}

type typedResponseErrorWriter struct {
	refID  string
	status backend.Status
	err    error
}

func (*typedResponseErrorWriter) WriteFrame(context.Context, string, string, *data.Frame) error {
	return nil
}

func (w *typedResponseErrorWriter) WriteError(_ context.Context, refID string, status backend.Status, err error) error {
	w.refID, w.status, w.err = refID, status, err
	return nil
}

func TestProcessTypedResponsePreservesErrorSource(t *testing.T) {
	for _, tc := range []struct {
		name                                   string
		source, embeddedSource, expectedSource backend.ErrorSource
		status                                 backend.Status
	}{
		{name: "explicit downstream", source: backend.ErrorSourceDownstream, expectedSource: backend.ErrorSourceDownstream, status: backend.StatusBadRequest},
		{name: "explicit plugin", source: backend.ErrorSourcePlugin, expectedSource: backend.ErrorSourcePlugin, status: backend.StatusInternal},
		{name: "unset source", status: backend.StatusUnauthorized},
		{name: "existing error source", embeddedSource: backend.ErrorSourceDownstream, expectedSource: backend.ErrorSourceDownstream, status: backend.StatusBadRequest},
		{name: "explicit source takes precedence", source: backend.ErrorSourcePlugin, embeddedSource: backend.ErrorSourceDownstream, expectedSource: backend.ErrorSourcePlugin, status: backend.StatusInternal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cause := errors.New("query failed")
			queryErr := cause
			if tc.embeddedSource != "" {
				queryErr = backend.NewErrorWithSource(queryErr, tc.embeddedSource)
			}
			response := &backend.QueryDataResponse{Responses: backend.Responses{
				"A": {Status: tc.status, Error: queryErr, ErrorSource: tc.source},
			}}
			writer := &typedResponseErrorWriter{}
			require.NoError(t, ProcessTypedResponse(t.Context(), response, writer))
			require.Equal(t, "A", writer.refID)
			require.Equal(t, tc.status, writer.status)
			require.ErrorIs(t, writer.err, cause)
			require.EqualError(t, writer.err, cause.Error())
			require.Equal(t, tc.expectedSource, backend.ErrorResponseWithErrorSource(writer.err).ErrorSource)
		})
	}
}

// TestProcessTypedResponseErrorSourceOverHTTP sends a typed response through the
// SDK chunked writer and the HTTP writer, then reads the JSONL output back.
func TestProcessTypedResponseErrorSourceOverHTTP(t *testing.T) {
	response := &backend.QueryDataResponse{Responses: backend.Responses{
		"A": {Status: backend.StatusUnauthorized, Error: errors.New("unauthorized"), ErrorSource: backend.ErrorSourceDownstream},
	}}

	recorder := httptest.NewRecorder()
	httpWriter := NewChunkedHTTPWriter(recorder)
	sdkWriter := backend.NewChunkedDataWriter(backend.DataFrameFormat_JSON, httpWriter.OnChunk)
	require.NoError(t, ProcessTypedResponse(t.Context(), response, sdkWriter))

	rsp, err := AccumulateJSONLines(recorder.Body)
	require.NoError(t, err)
	require.Equal(t, backend.StatusUnauthorized, rsp.Responses["A"].Status)
	require.EqualError(t, rsp.Responses["A"].Error, "unauthorized")
	require.Equal(t, backend.ErrorSourceDownstream, rsp.Responses["A"].ErrorSource)
}

func TestRawChunkWriter_CorruptArrowWritesNothing(t *testing.T) {
	recorder := httptest.NewRecorder()
	writer := NewChunkedHTTPWriter(recorder)

	err := writer.OnChunk(&pluginv2.QueryChunkedDataResponse{
		RefId:   "A",
		FrameId: "1",
		Frame:   []byte("not valid arrow"),
		Format:  pluginv2.DataFrameFormat_ARROW,
		Status:  http.StatusOK,
	})
	require.ErrorIs(t, err, ErrFrameConversion)
	require.False(t, writer.Started())
	require.Empty(t, recorder.Body.String())
	require.False(t, recorder.Flushed)

	// A failed conversion must not mark (A, 1) as started, so a later valid chunk keeps its schema.
	frame := data.NewFrame("result", data.NewField("value", nil, []int64{7}))
	arrowBytes, err := frame.MarshalArrow()
	require.NoError(t, err)
	require.NoError(t, writer.OnChunk(&pluginv2.QueryChunkedDataResponse{
		RefId:   "A",
		FrameId: "1",
		Frame:   arrowBytes,
		Format:  pluginv2.DataFrameFormat_ARROW,
		Status:  http.StatusOK,
	}))
	require.True(t, writer.Started())
	require.True(t, recorder.Flushed)

	rsp, err := AccumulateJSONLines(recorder.Body)
	require.NoError(t, err)
	require.Len(t, rsp.Responses["A"].Frames, 1)
	require.Equal(t, int64(7), rsp.Responses["A"].Frames[0].Fields[0].At(0))
}

func TestRawChunkWriter_CompactsMultilineJSONFrames(t *testing.T) {
	t.Run("valid multiline JSON is compacted to one line", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		writer := NewChunkedHTTPWriter(recorder)
		prettyJSON := []byte("{\n  \"schema\": {\n    \"fields\": [{\"name\": \"v\", \"type\": \"number\", \"typeInfo\": {\"frame\": \"int64\"}}]\n  },\n  \"data\": {\n    \"values\": [[42]]\n  }\n}")
		require.NoError(t, writer.OnChunk(&pluginv2.QueryChunkedDataResponse{
			RefId:   "A",
			FrameId: "1",
			Frame:   prettyJSON,
			Format:  pluginv2.DataFrameFormat_JSON,
			Status:  http.StatusOK,
		}))

		body := recorder.Body.String()
		require.True(t, strings.HasSuffix(body, "\n"))
		lines := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
		require.Len(t, lines, 1)

		rsp, err := AccumulateJSONLines(strings.NewReader(body))
		require.NoError(t, err)
		require.Len(t, rsp.Responses["A"].Frames, 1)
		require.Equal(t, int64(42), rsp.Responses["A"].Frames[0].Fields[0].At(0))
	})

	t.Run("invalid multiline JSON fails with ErrFrameConversion and writes nothing", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		writer := NewChunkedHTTPWriter(recorder)
		err := writer.OnChunk(&pluginv2.QueryChunkedDataResponse{
			RefId:   "A",
			FrameId: "1",
			Frame:   []byte("{\nnot valid json"),
			Format:  pluginv2.DataFrameFormat_JSON,
			Status:  http.StatusOK,
		})
		require.ErrorIs(t, err, ErrFrameConversion)
		require.False(t, writer.Started())
		require.Empty(t, recorder.Body.String())
	})
}

type failingResponseWriter struct {
	header http.Header
	err    error
}

func (f *failingResponseWriter) Header() http.Header       { return f.header }
func (f *failingResponseWriter) WriteHeader(int)           {}
func (f *failingResponseWriter) Write([]byte) (int, error) { return 0, f.err }

func TestRawChunkWriter_StartedSetEvenWhenFirstWriteReturnsZeroBytes(t *testing.T) {
	fw := &failingResponseWriter{header: make(http.Header), err: errors.New("stream reset")}
	writer := NewChunkedHTTPWriter(fw)
	require.False(t, writer.Started())

	err := writer.OnChunk(&pluginv2.QueryChunkedDataResponse{RefId: "A", Status: http.StatusOK})
	require.EqualError(t, err, "stream reset")
	require.True(t, writer.Started())
}

func TestRawChunkWriter_WriteJSONLine(t *testing.T) {
	recorder := httptest.NewRecorder()
	writer := NewChunkedHTTPWriter(recorder)
	require.False(t, writer.Started())

	err := writer.WriteJSONLine(map[string]any{
		"kind":    "Status",
		"status":  "Failure",
		"code":    500,
		"message": "line1\nline2",
	})
	require.NoError(t, err)
	require.True(t, writer.Started())
	require.True(t, recorder.Flushed)

	body := recorder.Body.String()
	require.True(t, strings.HasSuffix(body, "\n"))
	lines := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
	require.Len(t, lines, 1)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &decoded))
	assert.Equal(t, "Status", decoded["kind"])
	assert.Equal(t, "Failure", decoded["status"])
	assert.Equal(t, float64(500), decoded["code"])
	assert.Equal(t, "line1\nline2", decoded["message"])
}

type recordingRawReceiver struct {
	next   RawChunkReceiver
	chunks []*pluginv2.QueryChunkedDataResponse
}

func (r *recordingRawReceiver) OnChunk(chunk *pluginv2.QueryChunkedDataResponse) error {
	r.chunks = append(r.chunks, chunk)
	return r.next.OnChunk(chunk)
}

func TestProcessRawResponse(t *testing.T) {
	arrowBytes, err := data.NewFrame("table", data.NewField("v", nil, []int64{42})).MarshalArrow()
	require.NoError(t, err)

	rsp := &pluginv2.QueryDataResponse{
		Responses: map[string]*pluginv2.DataResponse{
			"A": {Frames: [][]byte{arrowBytes}, Status: http.StatusOK},
			"B": {Status: http.StatusUnauthorized},
			"C": {Frames: [][]byte{{}}, Status: http.StatusOK},
			"D": {Status: http.StatusBadRequest, Error: "bad query", ErrorSource: string(backend.ErrorSourceDownstream)},
		},
	}

	recorder := httptest.NewRecorder()
	capture := &recordingRawReceiver{next: NewChunkedHTTPWriter(recorder)}
	require.NotPanics(t, func() {
		require.NoError(t, ProcessRawResponse(t.Context(), backend.DataFrameFormat_JSON, rsp, capture))
	})

	for _, chunk := range capture.chunks {
		if len(chunk.Frame) == 0 {
			assert.Empty(t, chunk.FrameId, "non-frame chunk for %s must omit frameId", chunk.RefId)
			assert.Equal(t, pluginv2.DataFrameFormat_ARROW, chunk.Format, "non-frame chunk for %s must leave format unset (0)", chunk.RefId)
		}
	}

	got, err := AccumulateJSONLines(recorder.Body)
	require.NoError(t, err)
	require.Len(t, got.Responses["A"].Frames, 1)
	require.Equal(t, int64(42), got.Responses["A"].Frames[0].Fields[0].At(0))
	require.Equal(t, backend.StatusUnauthorized, got.Responses["B"].Status)
	require.NoError(t, got.Responses["B"].Error)
	require.NotContains(t, got.Responses, "C", "empty frame slice must not emit a frame chunk")
	require.Equal(t, backend.StatusBadRequest, got.Responses["D"].Status)
	require.EqualError(t, got.Responses["D"].Error, "bad query")
	require.Equal(t, backend.ErrorSourceDownstream, got.Responses["D"].ErrorSource)

	t.Run("corrupt arrow frame returns ErrFrameConversion with safe public status", func(t *testing.T) {
		corruptRsp := &pluginv2.QueryDataResponse{
			Responses: map[string]*pluginv2.DataResponse{
				"A": {Frames: [][]byte{[]byte("corrupt arrow")}, Status: http.StatusOK},
			},
		}
		errRecorder := httptest.NewRecorder()
		err := ProcessRawResponse(t.Context(), backend.DataFrameFormat_JSON, corruptRsp, NewChunkedHTTPWriter(errRecorder))
		require.ErrorIs(t, err, ErrFrameConversion)
		require.Empty(t, errRecorder.Body.String())

		var grafanaErr errutil.Error
		require.ErrorAs(t, err, &grafanaErr)
		apiStatus := grafanaErr.Status()
		assert.Equal(t, int32(http.StatusInternalServerError), apiStatus.Code)
		assert.Equal(t, "InternalError", string(apiStatus.Reason))
		assert.Equal(t, "Failed to encode query response", apiStatus.Message)
		assert.NotContains(t, apiStatus.Message, "corrupt arrow")
	})
}
