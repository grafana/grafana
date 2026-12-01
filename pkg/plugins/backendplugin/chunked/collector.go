package chunked

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"sync"
	"syscall"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
)

var _ backend.ChunkedDataWriter = (*ResponseCollector)(nil)

// ResponseCollector implements backend.ChunkedDataWriter and buffers streamed chunks
// into a single backend.QueryDataResponse according to the QueryChunkedDataResponse
// frame ID and continuation rules.
//
// It deliberately does not implement RawChunkReceiver so that gRPC plugin clients
// negotiate Arrow frames and core plugins deliver typed *data.Frame values directly.
// ResponseCollector retains ownership of the *data.Frame pointers passed to
// WriteFrame and appends subsequent chunks into them in place; callers that reuse a
// frame across WriteFrame calls (such as in-process native handlers) must clone it
// before passing it to WriteFrame.
//
// All methods are safe for concurrent use (for example when SDK QueryTypeMux
// dispatches multiple queries concurrently).
type ResponseCollector struct {
	mu        sync.Mutex
	responses backend.Responses
	frames    map[frameKey]*data.Frame
	// continued maps a frame key to the frame ID that continued it. A continued frame
	// accepts no further chunks.
	continued map[frameKey]string
}

// NewResponseCollector returns a ResponseCollector ready to collect chunks into
// a backend.QueryDataResponse. Requested queries are pre-seeded with StatusOK and
// an empty frame slice so queries that emit no frames or errors still appear in
// the assembled response.
func NewResponseCollector(queries ...backend.DataQuery) *ResponseCollector {
	responses := make(backend.Responses, len(queries))
	for _, q := range queries {
		responses[q.RefID] = backend.DataResponse{
			Status: backend.StatusOK,
			Frames: data.Frames{},
		}
	}
	return &ResponseCollector{
		responses: responses,
		frames:    make(map[frameKey]*data.Frame),
		continued: make(map[frameKey]string),
	}
}

// WriteFrame adds a frame chunk to the response for refID following the frame ID
// rule: repeated chunks with the same non-empty frameID within a refID append their
// rows to the existing frame, while a new frameID whose Meta.Continues references an
// earlier frameID joins into that earlier frame via data.JoinContinuation.
//
// WriteFrame retains the *data.Frame pointer for initial and standalone frames
// without copying.
func (c *ResponseCollector) WriteFrame(ctx context.Context, refID string, frameID string, frame *data.Frame) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if frame == nil {
		return errors.New("chunked frame cannot be nil")
	}
	if _, err := frame.RowLen(); err != nil {
		return fmt.Errorf("frame %q of refID %q: %w", frameID, refID, err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	rsp, ok := c.responses[refID]
	if !ok {
		rsp.Status = backend.StatusOK
		rsp.Frames = data.Frames{}
	}

	if frame.RefID == "" {
		frame.RefID = refID
	}

	key := frameKey{refID: refID, frameID: frameID}
	if frameID != "" {
		if by, isContinued := c.continued[key]; isContinued {
			return fmt.Errorf("frame %q of refID %q was continued by frame %q, so it takes no more chunks", frameID, refID, by)
		}
		if existing, exists := c.frames[key]; exists {
			if err := appendFrameRows(existing, frame); err != nil {
				return fmt.Errorf("appending rows to frame %q of refID %q: %w", frameID, refID, err)
			}
			c.responses[refID] = rsp
			return nil
		}
	}

	// A chunk without a frame ID is a separate standalone frame, so it cannot continue
	// an earlier frame and later chunks cannot reference it.
	if frameID != "" && frame.Meta != nil && frame.Meta.Continues != nil {
		earlierID := frame.Meta.Continues.FrameID
		earlierKey := frameKey{refID: refID, frameID: earlierID}
		if by, isContinued := c.continued[earlierKey]; isContinued {
			return fmt.Errorf("frame %q of refID %q continues frame %q, which frame %q already continued", frameID, refID, earlierID, by)
		}
		earlier, exists := c.frames[earlierKey]
		if !exists {
			return fmt.Errorf("frame %q of refID %q continues the unknown frame %q", frameID, refID, earlierID)
		}
		if err := data.JoinContinuation(earlier, frame); err != nil {
			return fmt.Errorf("joining frame %q of refID %q to frame %q: %w", frameID, refID, earlierID, err)
		}
		c.continued[earlierKey] = frameID
		c.frames[key] = earlier
	} else {
		rsp.Frames = append(rsp.Frames, frame)
		if frameID != "" {
			c.frames[key] = frame
		}
	}

	c.responses[refID] = rsp
	return nil
}

// WriteError records a per-refID error and/or status on the assembled response.
func (c *ResponseCollector) WriteError(ctx context.Context, refID string, status backend.Status, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	rsp, ok := c.responses[refID]
	if !ok {
		rsp.Status = backend.StatusOK
		if err == nil {
			rsp.Frames = data.Frames{}
		}
	}

	if err != nil {
		var errorSource backend.ErrorSource
		var srcErr backend.ErrorWithSource
		if errors.As(err, &srcErr) {
			errorSource = srcErr.ErrorSource()
		}
		if !errorSource.IsValid() {
			if backend.IsDownstreamError(err) {
				errorSource = backend.ErrorSourceDownstream
			} else {
				errorSource = backend.ErrorSourcePlugin
			}
		}

		rsp.Error = err
		rsp.ErrorSource = errorSource
		rsp.Status = status
		if !status.IsValid() {
			rsp.Status = statusFromError(err)
		}
		if len(rsp.Frames) == 0 {
			rsp.Frames = nil
		}
	} else if status.IsValid() && (rsp.Status == 0 || (rsp.Status >= 200 && rsp.Status < 300)) {
		rsp.Status = status
	}

	c.responses[refID] = rsp
	return nil
}

// Response returns the assembled QueryDataResponse. It should be called after
// QueryChunkedData returns.
func (c *ResponseCollector) Response() *backend.QueryDataResponse {
	c.mu.Lock()
	defer c.mu.Unlock()

	return &backend.QueryDataResponse{
		Responses: c.responses,
	}
}

// statusFromError derives a backend.Status for errors that arrive without an explicit
// status code, mirroring the SDK's ErrorSourceMiddleware classification and falling
// back to StatusInternal.
func statusFromError(err error) backend.Status {
	if os.IsTimeout(err) || errors.Is(err, context.DeadlineExceeded) {
		return backend.StatusTimeout
	}
	if os.IsPermission(err) {
		return backend.StatusUnauthorized
	}
	var (
		urlErr *url.Error
		netErr *net.OpError
	)
	if errors.As(err, &urlErr) || errors.As(err, &netErr) || errors.Is(err, syscall.ECONNREFUSED) {
		return backend.StatusBadGateway
	}
	return backend.StatusInternal
}

// appendFrameRows appends the rows of chunk to target. Name and Meta of subsequent
// chunks are ignored per the chunked frame protocol.
func appendFrameRows(target, chunk *data.Frame) error {
	if len(chunk.Fields) != len(target.Fields) {
		return fmt.Errorf("chunk has %d fields, frame has %d", len(chunk.Fields), len(target.Fields))
	}
	for i, field := range chunk.Fields {
		if field.Type() != target.Fields[i].Type() {
			return fmt.Errorf("field %d has type %s in the chunk and %s in the frame", i, field.Type(), target.Fields[i].Type())
		}
	}
	for i, field := range chunk.Fields {
		target.Fields[i].AppendAll(field)
	}
	return nil
}
