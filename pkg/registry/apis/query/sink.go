package query

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"

	"github.com/klauspost/compress/gzip"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"k8s.io/apiserver/pkg/endpoints/handlers/responsewriters"
	"k8s.io/apiserver/pkg/features"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	query "github.com/grafana/grafana/pkg/apis/datasource/v0alpha1"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/chunked"
	"github.com/grafana/grafana/pkg/registry/apis/datasource/querystatus"
)

// streamSink writes the records of a streamed query response to the HTTP response as JSONL, one flushed line per record.
//
// The response is committed with the first record that is written: from then on its status is 200, so a later
// failure can only be reported in the stream, as a Kubernetes Status line. Before that, nothing has been written
// and the caller can still answer with a regular error response, even when the first record could not be written.
type streamSink struct {
	w      *writeTracker
	writer chunked.RawChunkReceiver // created with the first record

	// gzip asks for the stream to be gzip-compressed, as the apiserver compresses its other responses.
	// gz is the compressor, created with the first record.
	gzip bool
	gz   *gzip.Writer

	// failures has, for each query whose records carried an error, the last of those errors, as the response of a
	// regular query would have it. finish reports the status that query.GetResponseCode gives for them, so a streamed
	// response counts like the same buffered one.
	failures backend.Responses
}

var _ chunked.RawChunkReceiver = (*streamSink)(nil)

func newStreamSink(w http.ResponseWriter) *streamSink {
	return &streamSink{w: &writeTracker{ResponseWriter: w}, failures: backend.Responses{}}
}

// gzipLevel is higher than the apiserver's level 1 for its own responses. A stream is flushed after every record,
// and at level 1 that costs a lot: on Prometheus series of about 7 KB it sends about twice the bytes of level 6, and
// klauspost's level 6 takes about the CPU of the standard library's level 1.
const gzipLevel = 6

// gzipPool holds the compressors of streamed responses.
var gzipPool = sync.Pool{New: func() any {
	gz, err := gzip.NewWriterLevel(nil, gzipLevel)
	if err != nil {
		panic(err)
	}
	return gz
}}

// useGzip reports whether the response to req is gzip-compressed, as the apiserver decides for its other responses:
// the client accepts gzip and the APIResponseCompression feature gate is enabled.
func useGzip(req *http.Request) bool {
	return responsewriters.ContentEncodingSupported(req, features.APIResponseCompression) == "gzip"
}

// writeTracker remembers whether anything was written to the response, which is what commits its status.
type writeTracker struct {
	http.ResponseWriter
	wrote   bool
	gzipErr error // Flush cannot return an error to the chunk writer.
}

func (t *writeTracker) WriteHeader(code int) {
	t.wrote = true
	t.ResponseWriter.WriteHeader(code)
}

func (t *writeTracker) Write(b []byte) (int, error) {
	t.wrote = true
	return t.ResponseWriter.Write(b)
}

// Flush implements [http.Flusher]. It does nothing when the response cannot be flushed.
func (t *writeTracker) Flush() {
	if f, ok := t.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets [http.ResponseController] reach the response.
func (t *writeTracker) Unwrap() http.ResponseWriter { return t.ResponseWriter }

// gzipResponseWriter compresses what is written to the response. Flush sends what was compressed so far, so every
// record still reaches the client as soon as it is written.
type gzipResponseWriter struct {
	*writeTracker
	gz *gzip.Writer
}

func (g *gzipResponseWriter) Write(b []byte) (int, error) { return g.gz.Write(b) }

func (g *gzipResponseWriter) Flush() {
	if err := g.gz.Flush(); err != nil {
		g.gzipErr = fmt.Errorf("flush gzip stream: %w", err)
		return
	}
	g.writeTracker.Flush()
}

// committed reports whether part of the response was written, so its status can no longer change.
// A record that failed before anything was written, for example because its frame could not be converted,
// leaves the response uncommitted.
func (s *streamSink) committed() bool { return s.w.wrote }

// abort removes the headers of a stream that did not write anything, before a regular error response.
func (s *streamSink) abort() {
	h := s.w.Header()
	h.Del("Content-Type")
	h.Del("X-Accel-Buffering")
	h.Del("Cache-Control")
	if s.gz != nil {
		h.Del("Content-Encoding")
		h.Del("Vary")
		s.release()
	}
}

// out is where the records are written: the response, through the compressor when the stream is compressed.
func (s *streamSink) out() http.ResponseWriter {
	if s.gz != nil {
		return &gzipResponseWriter{writeTracker: s.w, gz: s.gz}
	}
	return s.w
}

// end completes the compressed stream, and returns the compressor to the pool.
func (s *streamSink) end() {
	if s.gz == nil {
		return
	}
	defer s.release()
	if s.w.gzipErr != nil {
		return
	}
	if err := s.gz.Close(); err != nil {
		s.w.gzipErr = fmt.Errorf("close gzip stream: %w", err)
		return
	}
	s.w.Flush()
}

func (s *streamSink) release() {
	if s.gz != nil {
		s.gz.Reset(nil)
		gzipPool.Put(s.gz)
		s.gz = nil
	}
}

func (s *streamSink) commit() {
	if s.writer != nil {
		return
	}
	// Ask proxies in front of the querier not to hold the response back.
	s.w.Header().Set("X-Accel-Buffering", "no")
	s.w.Header().Set("Cache-Control", "no-store")
	if s.gzip {
		s.w.Header().Set("Content-Encoding", "gzip")
		s.w.Header().Set("Vary", "Accept-Encoding")
		s.gz = gzipPool.Get().(*gzip.Writer)
		s.gz.Reset(s.w)
	}
	s.writer = chunked.NewChunkedHTTPWriter(s.out())
}

// OnChunk implements [chunked.RawChunkReceiver].
func (s *streamSink) OnChunk(chunk *pluginv2.QueryChunkedDataResponse) error {
	s.commit()
	if chunk.Error != "" {
		s.failures[chunk.RefId] = backend.DataResponse{
			Error:       errors.New(chunk.Error),
			Status:      backend.Status(chunk.Status),
			ErrorSource: backend.ErrorSource(chunk.ErrorSource),
		}
	}
	if err := s.writer.OnChunk(chunk); err != nil {
		return err
	}
	return s.w.gzipErr
}

// finish completes a successful stream, and returns the status of the response for the metrics: the one that
// query.GetResponseCode gives for the errors of the records. A stream without any record is still a valid, empty
// JSONL response.
func (s *streamSink) finish() int {
	defer s.end()
	s.commit()
	return query.GetResponseCode(&backend.QueryDataResponse{Responses: s.failures})
}

// fail reports err in the stream, after part of the response was already written, and returns the status that was reported.
// It writes the same Status line as the datasource API server does for its own text/jsonl responses.
//
// ctx is the context of the request: when it is done, the failure is the client going away or the deadline passing,
// whatever error the transport returned for it.
func (s *streamSink) fail(ctx context.Context, err error) int {
	status := querystatus.ErrorStatus(ctx, err)
	if line, mErr := json.Marshal(status); mErr == nil {
		out := s.out()
		_, _ = out.Write(append(line, '\n'))
		if f, ok := out.(http.Flusher); ok {
			f.Flush()
		}
	}
	s.end()
	return int(status.Code)
}

// setStreamSpanStatus marks the span of a streamed request as failed when its status is an error, as the responder
// of a buffered response does.
func setStreamSpanStatus(ctx context.Context, code int, err error) {
	span := trace.SpanFromContext(ctx)
	if err != nil {
		span.RecordError(err)
	}
	if code >= http.StatusBadRequest {
		span.SetStatus(codes.Error, strconv.Itoa(code))
	}
}
