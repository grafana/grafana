package query

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	errorsK8s "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/registry/rest"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	"github.com/grafana/grafana/pkg/apimachinery/errutil"
	query "github.com/grafana/grafana/pkg/apis/datasource/v0alpha1"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/chunked"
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

	// status is the highest status of the records that carried an error. 0 means no record failed.
	status int
}

var _ chunked.RawChunkReceiver = (*streamSink)(nil)

func newStreamSink(w http.ResponseWriter) *streamSink {
	flusher, _ := w.(http.Flusher)
	return &streamSink{w: &writeTracker{ResponseWriter: w}, flusher: flusher}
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
		status := int(chunk.Status)
		if status == 0 {
			status = http.StatusInternalServerError
		}
		s.status = max(s.status, status)
	}
	return s.writer.OnChunk(chunk)
}

// finish completes a successful stream. A stream without any record is still a valid, empty JSONL response.
func (s *streamSink) finish() int {
	s.commit()
	if s.status == 0 {
		return http.StatusOK
	}
	return s.status
}

// fail reports err in the stream, after part of the response was already written, and returns the status that was reported.
//
// ctx is the context of the request: when it is done, the failure is the client going away or the deadline passing,
// whatever error the transport returned for it.
func (s *streamSink) fail(ctx context.Context, err error) int {
	status := statusForStreamError(ctx, err)
	if line, mErr := json.Marshal(status); mErr == nil {
		_, _ = s.w.Write(append(line, '\n'))
		if s.flusher != nil {
			s.flusher.Flush()
		}
	}
	return int(status.Code)
}

func statusForStreamError(ctx context.Context, err error) *metav1.Status {
	var k8sErr *errorsK8s.StatusError
	if errors.As(err, &k8sErr) {
		status := k8sErr.Status()
		status.Kind, status.APIVersion = "Status", "v1"
		return &status
	}

	status := &metav1.Status{
		TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
		Status:   metav1.StatusFailure,
		Message:  err.Error(),
		Reason:   metav1.StatusReasonInternalError,
		Code:     http.StatusInternalServerError,
	}

	// A Grafana error carries a message and a status that are meant for the caller. Its Error() text is for the logs.
	var grafanaErr errutil.Error
	if errors.As(err, &grafanaErr) {
		public := grafanaErr.Public()
		status.Message, status.Code = public.Message, int32(public.StatusCode) //nolint:gosec // HTTP status codes fit in int32
	}

	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded):
		status.Reason, status.Code = metav1.StatusReasonTimeout, http.StatusGatewayTimeout
	case errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled):
		// 499 follows the widely used "client closed request" convention, as in the unary path.
		status.Reason, status.Code = metav1.StatusReasonUnknown, 499
	}
	return status
}

// handleQueryOrStream runs the request. When the caller asked for a JSONL response and the request can be streamed
// (see [service.QueryDataStream]), the response is written to w as it arrives and streamed is true. Otherwise it
// behaves like [handleQuery]: the full response is returned for the caller to write.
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
		case err != nil && !sink.committed():
			// Nothing was written yet, so this is a regular query error.
			sink.abort()
			pq.reportMetrics()
			return nil, false, err
		case err != nil:
			connectLogger.Error("streamed query failed after part of the response was sent", "err", err, "client", getClient(ctx))
			b.reportStatus(ctx, sink.fail(ctx, err))
			pq.reportMetrics()
			return nil, true, nil
		case handled:
			b.reportStatus(ctx, sink.finish())
			pq.reportMetrics()
			return nil, true, nil
		}
		if rsp != nil {
			// The client did not stream and already ran the query: answer with its response, the regular way.
			pq.reportMetrics()
			return rsp, false, nil
		}
		// Not streamable: nothing was written and nothing ran, so run the query the regular way.
	}

	qdr, err = handlePreparedQuery(ctx, pq, b.concurrentQueryLimit)
	return qdr, false, err
}
