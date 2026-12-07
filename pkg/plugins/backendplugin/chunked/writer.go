package chunked

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"

	"github.com/grafana/grafana/pkg/apimachinery/errutil"
)

const CONTENT_TYPE = "text/jsonl"

// ErrFrameConversion is returned when converting or compacting a plugin frame into JSONL fails.
// Plugin clients pass this error through so encoding bugs are reported as server 500 errors with a
// safe public message rather than downstream user errors.
var ErrFrameConversion = errutil.Internal("plugin.chunkedFrameConversion",
	errutil.WithPublicMessage("Failed to encode query response"))

func IsRequestingChunkedResponse(accept string) bool {
	return slices.Contains(strings.FieldsFunc(accept, func(r rune) bool {
		return r == ';' || r == ',' || r == ' '
	}), CONTENT_TYPE)
}

var (
	_ RawChunkReceiver          = (*rawChunkWriter)(nil)
	_ backend.ChunkedDataWriter = (*rawChunkWriter)(nil)
)

type rawChunkWriter struct {
	w             http.ResponseWriter
	flusher       http.Flusher
	startedStream bool
	// started holds the frames that already have a line with the schema.
	started map[frameKey]bool
}

type frameKey struct {
	refID   string
	frameID string
}

func NewChunkedHTTPWriter(w http.ResponseWriter) *rawChunkWriter {
	w.Header().Set("Content-Type", CONTENT_TYPE)
	flusher, _ := w.(http.Flusher)
	return &rawChunkWriter{
		w:       w,
		flusher: flusher,
		started: make(map[frameKey]bool),
	}
}

// Started reports whether at least one chunk or line has been written to the HTTP response.
func (r *rawChunkWriter) Started() bool {
	return r.startedStream
}

// WriteJSONLine marshals v as a single compact JSON line terminated by '\n' and flushes it.
// Callers use it to emit a terminal error record (such as a Kubernetes Status) after streaming
// has already committed HTTP 200 headers.
func (r *rawChunkWriter) WriteJSONLine(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	// Calling Write commits HTTP 200 headers even if the write returns (0, err) on a reset stream.
	r.startedStream = true
	if _, err := r.w.Write(b); err != nil {
		return err
	}
	if r.flusher != nil {
		r.flusher.Flush()
	}
	return nil
}

// OnChunk implements [RawChunkReceiver].
// Frame conversion and compaction complete before any bytes are written so a conversion error
// never leaves a partial line in the response body. Prefix and suffix are buffered while the
// frame payload is written directly to avoid copying large frames.
func (r *rawChunkWriter) OnChunk(chunk *pluginv2.QueryChunkedDataResponse) error {
	var frameBytes []byte
	var markFrameStarted bool
	if len(chunk.Frame) > 0 {
		frameBytes = chunk.Frame
		// Ensure the frame is compact single-line JSON before writing any bytes.
		if chunk.Format != pluginv2.DataFrameFormat_JSON {
			tmp, err := data.UnmarshalArrowFrame(chunk.Frame)
			if err != nil {
				return ErrFrameConversion.Errorf("failed to unmarshal frame: %w", err)
			}
			// Each Arrow chunk has the schema, but receivers append a later JSON chunk of the
			// same frame with data.AppendJSONData, which rejects a schema. A chunk without a
			// frame ID is a separate frame, so it keeps the schema.
			include := data.IncludeAll
			if chunk.FrameId != "" {
				key := frameKey{refID: chunk.RefId, frameID: chunk.FrameId}
				if r.started[key] {
					include = data.IncludeDataOnly
				} else {
					markFrameStarted = true
				}
			}
			frameBytes, err = data.FrameToJSON(tmp, include)
			if err != nil {
				return ErrFrameConversion.Errorf("failed to marshal frame to JSON: %w", err)
			}
		} else if bytes.ContainsAny(frameBytes, "\r\n") {
			var compact bytes.Buffer
			compact.Grow(len(frameBytes))
			if err := json.Compact(&compact, frameBytes); err != nil {
				return ErrFrameConversion.Errorf("invalid JSON frame: %w", err)
			}
			frameBytes = compact.Bytes()
		}
	}

	var prefix bytes.Buffer
	b, _ := json.Marshal(chunk.RefId)
	prefix.WriteString(`{"refId":`)
	prefix.Write(b) // escaped RefID

	if chunk.FrameId != "" {
		writeJSONField(&prefix, "frameId", chunk.FrameId)
	}

	var suffix bytes.Buffer
	if len(frameBytes) > 0 {
		prefix.WriteString(`,"frame":`)
	}

	if chunk.Status != 0 {
		_, _ = fmt.Fprintf(&suffix, `,"status":%d`, chunk.Status)
	}

	if chunk.Error != "" {
		writeJSONField(&suffix, "error", chunk.Error)

		if chunk.ErrorSource != "" {
			writeJSONField(&suffix, "errorSource", chunk.ErrorSource)
		}
	}

	suffix.WriteString("}\n")

	// Calling Write commits HTTP 200 headers even if the write returns (0, err) on a reset stream.
	r.startedStream = true
	if len(frameBytes) == 0 {
		prefix.Write(suffix.Bytes())
		if _, err := r.w.Write(prefix.Bytes()); err != nil {
			return err
		}
	} else {
		if _, err := r.w.Write(prefix.Bytes()); err != nil {
			return err
		}
		if _, err := r.w.Write(frameBytes); err != nil {
			return err
		}
		if _, err := r.w.Write(suffix.Bytes()); err != nil {
			return err
		}
	}
	if markFrameStarted {
		r.started[frameKey{refID: chunk.RefId, frameID: chunk.FrameId}] = true
	}

	if r.flusher != nil {
		r.flusher.Flush()
	}
	return nil
}

func writeJSONField(buf *bytes.Buffer, f string, v string) {
	b, _ := json.Marshal(v)
	buf.WriteString(`,"`)
	buf.WriteString(f)
	buf.WriteString(`":`)
	buf.Write(b)
}

// WriteError implements [backend.ChunkedDataWriter]. It writes the line of an error chunk, so that a
// middleware can reject one query of a chunked request and let the other queries run.
func (r *rawChunkWriter) WriteError(_ context.Context, refID string, status backend.Status, err error) error {
	chunk := &pluginv2.QueryChunkedDataResponse{
		RefId:  refID,
		Status: int32(status), //nolint:gosec // HTTP status codes fit in int32
	}
	if err != nil {
		chunk.Error = err.Error()
		chunk.ErrorSource = string(backend.ErrorSourceFromError(err))
	}
	return r.OnChunk(chunk)
}

// WriteFrame implements [backend.ChunkedDataWriter].
func (r *rawChunkWriter) WriteFrame(ctx context.Context, refID string, frameID string, f *data.Frame) error {
	return fmt.Errorf("rawChunkWriter does not support: WriteFrame")
}
