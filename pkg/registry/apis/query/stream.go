package query

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"k8s.io/apiserver/pkg/registry/rest"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	query "github.com/grafana/grafana/pkg/apis/datasource/v0alpha1"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/chunked"
	"github.com/grafana/grafana/pkg/registry/apis/datasource/chunkedstatus"
	service "github.com/grafana/grafana/pkg/services/query"
)

// streamSink writes the records of a streamed query response to the HTTP response as JSONL, one flushed line per record.
//
// The response is committed with the first record that is written: from then on its status is 200, so a later
// failure can only be reported in the stream, as a Kubernetes Status line. Before that, nothing has been written
// and the caller can still answer with a regular error response, even when the first record could not be written.
type streamSink struct {
	w       *writeTracker
	writer  chunked.RawChunkReceiver // created with the first record
	flusher http.Flusher

	// failures has, for each query whose records carried an error, the last of those errors, as the response of a
	// regular query would have it. finish reports the status that query.GetResponseCode gives for them, so a streamed
	// response counts like the same buffered one.
	failures backend.Responses
}

var _ chunked.RawChunkReceiver = (*streamSink)(nil)

func newStreamSink(w http.ResponseWriter) *streamSink {
	flusher, _ := w.(http.Flusher)
	return &streamSink{w: &writeTracker{ResponseWriter: w}, flusher: flusher, failures: backend.Responses{}}
}

// writeTracker remembers whether anything was written to the response, which is what commits its status.
type writeTracker struct {
	http.ResponseWriter
	wrote bool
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
}

func (s *streamSink) commit() {
	if s.writer != nil {
		return
	}
	// Ask proxies in front of the querier not to hold the response back.
	s.w.Header().Set("X-Accel-Buffering", "no")
	s.w.Header().Set("Cache-Control", "no-store")
	s.writer = chunked.NewChunkedHTTPWriter(s.w)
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
	return s.writer.OnChunk(chunk)
}

// finish completes a successful stream, and returns the status of the response for the metrics: the one that
// query.GetResponseCode gives for the errors of the records. A stream without any record is still a valid, empty
// JSONL response.
func (s *streamSink) finish() int {
	s.commit()
	return query.GetResponseCode(&backend.QueryDataResponse{Responses: s.failures})
}

// fail reports err in the stream, after part of the response was already written, and returns the status that was reported.
// It writes the same Status line as the datasource API server does for its own text/jsonl responses.
//
// ctx is the context of the request: when it is done, the failure is the client going away or the deadline passing,
// whatever error the transport returned for it.
func (s *streamSink) fail(ctx context.Context, err error) int {
	status := chunkedstatus.ErrorStatus(ctx, err)
	if line, mErr := json.Marshal(status); mErr == nil {
		_, _ = s.w.Write(append(line, '\n'))
		if s.flusher != nil {
			s.flusher.Flush()
		}
	}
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

// handleQueryOrStream runs the request. When the caller asked for a JSONL response and the request can be streamed
// (see [service.QueryDataStream]), the response is written to w as it arrives and streamed is true. Otherwise it
// behaves like [handlePreparedQuery]: the full response is returned for the caller to write.
func handleQueryOrStream(
	ctx context.Context,
	raw query.QueryDataRequest,
	b QueryAPIBuilder,
	httpreq *http.Request,
	w http.ResponseWriter,
	responder rest.Responder,
	connectLogger log.Logger,
) (qdr *backend.QueryDataResponse, streamed bool, err error) {
	pq, err := prepareQuery(ctx, raw, b, httpreq, connectLogger)
	if err != nil {
		responder.Error(err)
		return nil, false, err
	}

	if chunked.IsRequestingChunkedResponse(httpreq.Header.Get("Accept")) {
		sink := newStreamSink(w)
		rsp, handled, err := service.QueryDataStream(ctx, pq.logger, pq.cache, pq.exprSvc, pq.mReq, pq.builder, pq.headers, b.concurrentQueryLimit, sink)
		switch {
		case rsp != nil && !sink.committed():
			// The client did not stream and already ran the query: answer with its response, the regular way,
			// together with its error if it has one, as the buffered path does.
			sink.abort()
			pq.reportMetrics()
			return rsp, false, err
		case err != nil && !sink.committed():
			// Nothing was written yet, so this is a regular query error.
			sink.abort()
			pq.reportMetrics()
			return nil, false, err
		case err != nil:
			connectLogger.Error("streamed query failed after part of the response was sent", "err", err, "client", getClient(ctx))
			code := sink.fail(ctx, err)
			setStreamSpanStatus(ctx, code, err)
			b.reportStatus(ctx, code)
			pq.reportMetrics()
			return nil, true, nil
		case handled:
			code := sink.finish()
			setStreamSpanStatus(ctx, code, nil)
			b.reportStatus(ctx, code)
			pq.reportMetrics()
			return nil, true, nil
		}
		// Not streamable: nothing was written and nothing ran, so run the query the regular way.
	}

	qdr, err = handlePreparedQuery(ctx, pq, b.concurrentQueryLimit)
	return qdr, false, err
}
