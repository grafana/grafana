package grpcplugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
	"time"

	"github.com/hashicorp/go-plugin"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/grpcplugin"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	errstatus "github.com/grafana/grafana-plugin-sdk-go/experimental/status"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/chunked"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/responsesize"
	"github.com/grafana/grafana/pkg/plugins/log"
)

var (
	logger = log.New("plugins.clientv2")
)

// QueryDataFormat is the data frame encoding a ClientV2 requests on the unary QueryData path.
type QueryDataFormat int

const (
	// QueryDataFormatArrow is the zero value, so a ClientV2 built without setting QueryDataFormat requests one Arrow IPC file per frame.
	QueryDataFormatArrow QueryDataFormat = iota
	// QueryDataFormatJSON requests JSON-encoded frames.
	QueryDataFormatJSON
)

type queryDataFormatKey struct{}

// WithQueryDataFormat returns a context whose format takes precedence over ClientV2.QueryDataFormat for that request.
func WithQueryDataFormat(ctx context.Context, format QueryDataFormat) context.Context {
	return context.WithValue(ctx, queryDataFormatKey{}, format)
}

// QueryDataFormatFromContext returns the format set with WithQueryDataFormat, if any.
func QueryDataFormatFromContext(ctx context.Context) (QueryDataFormat, bool) {
	format, ok := ctx.Value(queryDataFormatKey{}).(QueryDataFormat)
	return format, ok
}

type ClientV2 struct {
	grpcplugin.DiagnosticsClient
	grpcplugin.ResourceClient
	grpcplugin.DataClient
	grpcplugin.StreamClient

	QueryDataFormat QueryDataFormat

	// Chunking will fallback to DataQuery
	chunkUnimplemented atomic.Bool
}

func newClientV2(rpcClient plugin.ClientProtocol) (*ClientV2, error) {
	rawDiagnostics, err := rpcClient.Dispense("diagnostics")
	if err != nil {
		return nil, err
	}

	rawResource, err := rpcClient.Dispense("resource")
	if err != nil {
		return nil, err
	}

	rawData, err := rpcClient.Dispense("data")
	if err != nil {
		return nil, err
	}

	rawStream, err := rpcClient.Dispense("stream")
	if err != nil {
		return nil, err
	}

	c := &ClientV2{}
	if rawDiagnostics != nil {
		if diagnosticsClient, ok := rawDiagnostics.(grpcplugin.DiagnosticsClient); ok {
			c.DiagnosticsClient = diagnosticsClient
		}
	}

	if rawResource != nil {
		if resourceClient, ok := rawResource.(grpcplugin.ResourceClient); ok {
			c.ResourceClient = resourceClient
		}
	}

	if rawData != nil {
		if dataClient, ok := rawData.(grpcplugin.DataClient); ok {
			c.DataClient = dataClient
		}
	}

	if rawStream != nil {
		if streamClient, ok := rawStream.(grpcplugin.StreamClient); ok {
			c.StreamClient = streamClient
		}
	}

	return c, nil
}

func (c *ClientV2) CollectMetrics(ctx context.Context, req *backend.CollectMetricsRequest) (*backend.CollectMetricsResult, error) {
	if c.DiagnosticsClient == nil {
		return &backend.CollectMetricsResult{}, nil
	}

	protoResp, err := c.DiagnosticsClient.CollectMetrics(ctx, backend.ToProto().CollectMetricsRequest(req))
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return &backend.CollectMetricsResult{}, nil
		}

		return nil, err
	}

	return backend.FromProto().CollectMetricsResponse(protoResp), nil
}

func (c *ClientV2) CheckHealth(ctx context.Context, req *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
	if c.DiagnosticsClient == nil {
		return nil, plugins.ErrMethodNotImplemented
	}

	protoContext := backend.ToProto().PluginContext(req.PluginContext)
	protoResp, err := c.DiagnosticsClient.CheckHealth(ctx, &pluginv2.CheckHealthRequest{PluginContext: protoContext, Headers: req.Headers})

	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return &backend.CheckHealthResult{
				Status:  backend.HealthStatusUnknown,
				Message: "Health check not implemented",
			}, nil
		}
		if _, isStatus := status.FromError(err); isStatus && status.Code(err) == codes.Unknown {
			return nil, withPublicPluginMessage(plugins.ErrPluginHealthCheck.Errorf("%w", err), err)
		}
		return nil, err
	}

	return backend.FromProto().CheckHealthResponse(protoResp), nil
}

func (c *ClientV2) QueryData(ctx context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
	protoResp, err := c.queryData(ctx, req, c.protoQueryDataFormat(ctx))
	if err != nil {
		return nil, err
	}
	resp, err := backend.FromProto().ConsumeQueryDataResponse(protoResp)
	if err != nil {
		return nil, err
	}
	for refID, protoRes := range protoResp.Responses {
		if protoRes.GetFormat() == pluginv2.DataFrameFormat_JSON {
			setLocalTimes(resp.Responses[refID].Frames)
		}
	}
	return resp, nil
}

// setLocalTimes moves every time value in frames to time.Local, the location the Arrow decoder sets.
func setLocalTimes(frames data.Frames) {
	for _, frame := range frames {
		for _, field := range frame.Fields {
			switch field.Type() {
			case data.FieldTypeTime:
				for i := range field.Len() {
					t := field.PointerAt(i).(*time.Time)
					*t = t.Local()
				}
			case data.FieldTypeNullableTime:
				for i := range field.Len() {
					if t := *field.PointerAt(i).(**time.Time); t != nil {
						*t = t.Local()
					}
				}
			default:
			}
		}
	}
}

func (c *ClientV2) protoQueryDataFormat(ctx context.Context) pluginv2.DataFrameFormat {
	format := c.QueryDataFormat
	if ctxFormat, ok := QueryDataFormatFromContext(ctx); ok {
		format = ctxFormat
	}
	if format == QueryDataFormatJSON {
		return pluginv2.DataFrameFormat_JSON
	}
	return pluginv2.DataFrameFormat_ARROW
}

func (c *ClientV2) queryData(ctx context.Context, req *backend.QueryDataRequest, format pluginv2.DataFrameFormat) (*pluginv2.QueryDataResponse, error) {
	if c.DataClient == nil {
		return nil, plugins.ErrMethodNotImplemented
	}

	protoReq := backend.ToProto().QueryDataRequest(req)
	protoReq.Format = format
	protoResp, err := c.DataClient.QueryData(ctx, protoReq)

	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return nil, plugins.ErrMethodNotImplemented
		}
		if classified, ok := classifyGrpcQueryError(ctx, err); ok {
			return nil, classified
		}
		return nil, pluginRequestError(ctx, "Failed to query data", err)
	}

	responsesize.FromContext(ctx).AddQueryDataResponse(protoResp)
	return protoResp, nil
}

func (c *ClientV2) QueryChunkedData(ctx context.Context, req *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error {
	if c.DataClient == nil {
		return plugins.ErrMethodNotImplemented
	}
	if c.chunkUnimplemented.Load() {
		return c.queryChunkedDataFacade(ctx, req, w)
	}
	raw, isRaw := w.(chunked.RawChunkReceiver)
	if !isRaw {
		req.Format = backend.DataFrameFormat_ARROW // Require arrow for full frame decoding
	}

	protoReq := backend.ToProto().QueryChunkedDataRequest(req)
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	stream, err := c.DataClient.QueryChunkedData(streamCtx, protoReq)
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			// The first query finds out it is unsupported and then tries DataQuery
			c.chunkUnimplemented.Store(true)
			return c.queryChunkedDataFacade(ctx, req, w)
		}
		if classified, ok := classifyGrpcQueryError(ctx, err); ok {
			return classified
		}
		return pluginRequestError(ctx, "Failed to QueryChunkedData", err)
	}

	sizes := responsesize.FromContext(ctx)
	received := false
	for {
		chunk, err := stream.Recv()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			// A server stream reports the status of the plugin at the first Recv, not when it opens.
			// The fallback is safe only before a chunk reached the writer.
			if !received && status.Code(err) == codes.Unimplemented {
				c.chunkUnimplemented.Store(true)
				return c.queryChunkedDataFacade(ctx, req, w)
			}
			if classified, ok := classifyGrpcQueryError(ctx, err); ok {
				return classified
			}
			if pluginErr, ok := unknownPluginError("error running stream", err); ok {
				return pluginErr
			}
			return err
		}
		received = true
		sizes.AddChunk(chunk)

		if isRaw {
			if err = raw.OnChunk(chunk); err != nil {
				return err
			}
			continue // do not decode the frame
		}

		if chunk.Error != "" {
			chunkStatus := backend.Status(chunk.Status)
			errorSource := backend.ErrorSource(chunk.ErrorSource)
			chunkErr := backend.NewErrorWithSource(errors.New(chunk.Error), errorSource)
			if err = w.WriteError(ctx, chunk.RefId, chunkStatus, chunkErr); err != nil {
				return err
			}
		} else if chunkStatus := backend.Status(chunk.Status); chunkStatus.IsValid() && (chunkStatus != backend.StatusOK || len(chunk.Frame) == 0) {
			if err = w.WriteError(ctx, chunk.RefId, chunkStatus, nil); err != nil {
				return err
			}
		}

		// A chunk from WriteError has no frame.
		if len(chunk.Frame) == 0 {
			continue
		}
		frame, err := data.UnmarshalArrowFrame(chunk.Frame)
		if err != nil {
			return err
		}
		if err = w.WriteFrame(ctx, chunk.RefId, chunk.FrameId, frame); err != nil {
			return err
		}
	}
}

func (c *ClientV2) queryChunkedDataFacade(ctx context.Context, req *backend.QueryChunkedDataRequest, w backend.ChunkedDataWriter) error {
	protoResp, err := c.queryData(ctx,
		&backend.QueryDataRequest{
			PluginContext: req.PluginContext,
			Queries:       req.Queries,
			Headers:       req.Headers,
		},
		pluginv2.DataFrameFormat(req.Format))
	if err != nil {
		return err
	}

	// The raw handler can skip decode and then re-encode
	raw, isRaw := w.(chunked.RawChunkReceiver)
	if isRaw {
		return chunked.ProcessRawResponse(ctx, req.Format, protoResp, raw)
	}

	// Send the responses as individual chunks
	rsp, err := backend.FromProto().ConsumeQueryDataResponse(protoResp)
	if err != nil {
		return err
	}
	return chunked.ProcessTypedResponse(ctx, rsp, w)
}

func (c *ClientV2) CallResource(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	if c.ResourceClient == nil {
		return plugins.ErrMethodNotImplemented
	}

	protoReq := backend.ToProto().CallResourceRequest(req)
	protoStream, err := c.ResourceClient.CallResource(ctx, protoReq)
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return plugins.ErrMethodNotImplemented
		}

		return pluginRequestError(ctx, "Failed to call resource", err)
	}

	for {
		protoResp, err := protoStream.Recv()
		if err != nil {
			if status.Code(err) == codes.Unimplemented {
				return plugins.ErrMethodNotImplemented
			}

			if errors.Is(err, io.EOF) {
				return nil
			}

			return pluginRequestError(ctx, "failed to receive call resource response", err)
		}

		if err := sender.Send(backend.FromProto().CallResourceResponse(protoResp)); err != nil {
			return err
		}
	}
}

func (c *ClientV2) SubscribeStream(ctx context.Context, req *backend.SubscribeStreamRequest) (*backend.SubscribeStreamResponse, error) {
	if c.StreamClient == nil {
		return nil, plugins.ErrMethodNotImplemented
	}
	protoResp, err := c.StreamClient.SubscribeStream(ctx, backend.ToProto().SubscribeStreamRequest(req))
	if err != nil {
		return nil, err
	}
	return backend.FromProto().SubscribeStreamResponse(protoResp), nil
}

func (c *ClientV2) PublishStream(ctx context.Context, req *backend.PublishStreamRequest) (*backend.PublishStreamResponse, error) {
	if c.StreamClient == nil {
		return nil, plugins.ErrMethodNotImplemented
	}
	protoResp, err := c.StreamClient.PublishStream(ctx, backend.ToProto().PublishStreamRequest(req))
	if err != nil {
		return nil, err
	}
	return backend.FromProto().PublishStreamResponse(protoResp), nil
}

func (c *ClientV2) RunStream(ctx context.Context, req *backend.RunStreamRequest, sender *backend.StreamSender) error {
	if c.StreamClient == nil {
		return plugins.ErrMethodNotImplemented
	}

	protoReq := backend.ToProto().RunStreamRequest(req)
	protoStream, err := c.StreamClient.RunStream(ctx, protoReq)
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return plugins.ErrMethodNotImplemented
		}
		return fmt.Errorf("%v: %w", "Failed to call resource", err)
	}

	for {
		p, err := protoStream.Recv()
		if err != nil {
			if status.Code(err) == codes.Unimplemented {
				return plugins.ErrMethodNotImplemented
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("error running stream: %w", err)
		}
		// From GRPC connection we receive already prepared JSON.
		err = sender.SendJSON(p.Data)
		if err != nil {
			return err
		}
	}
}

// classifyGrpcQueryError maps common gRPC query status errors to Grafana plugin errors.
func classifyGrpcQueryError(ctx context.Context, err error) (error, bool) {
	if status.Code(err) == codes.Unavailable {
		return plugins.ErrPluginGrpcConnectionUnavailableBaseFn(ctx).Errorf("%v", err), true
	}

	if status.Code(err) == codes.ResourceExhausted {
		return plugins.ErrPluginGrpcResourceExhaustedBase.Errorf("%v", err), true
	}

	if errorSource, ok := backend.ErrorSourceFromGrpcStatusError(ctx, err); ok {
		return handleGrpcStatusError(ctx, errorSource, err), true
	}

	return nil, false
}

// handleGrpcStatusError sets the error source via context based on the error source provided. Regardless of its value,
// a plugin downstream error is returned as both plugin and downstream errors are treated the same in Grafana.
func handleGrpcStatusError(ctx context.Context, errorSource errstatus.Source, err error) error {
	switch errorSource {
	case backend.ErrorSourceDownstream:
		innerErr := backend.WithErrorSource(ctx, backend.ErrorSourceDownstream)
		if innerErr != nil {
			logger.Error("Could not set downstream error source", "error", innerErr)
		}
		return withPublicPluginMessage(plugins.ErrPluginRequestFailureErrorBase.Errorf("%v", err), err)
	case backend.ErrorSourcePlugin:
		errorSourceErr := backend.WithErrorSource(ctx, backend.ErrorSourcePlugin)
		if errorSourceErr != nil {
			logger.Error("Could not set plugin error source", "error", errorSourceErr)
		}
		// plugin request has failed after being sent from the Grafana server
		return withPublicPluginMessage(plugins.ErrPluginRequestFailureErrorBase.Errorf("%v", err), err)
	}
	return fmt.Errorf("%v: %w", "Failed to query data", err)
}

func pluginRequestError(ctx context.Context, msg string, err error) error {
	if errorSource, ok := backend.ErrorSourceFromGrpcStatusError(ctx, err); ok {
		return handleGrpcStatusError(ctx, errorSource, err)
	}
	if pluginErr, ok := unknownPluginError(msg, err); ok {
		return pluginErr
	}
	return fmt.Errorf("%v: %w", msg, err)
}

// unknownPluginError handles a plain error returned by the plugin, which arrives as a gRPC status
// with code Unknown. Other codes come from the transport and are not exposed.
func unknownPluginError(msg string, err error) (error, bool) {
	if _, isStatus := status.FromError(err); !isStatus || status.Code(err) != codes.Unknown {
		return nil, false
	}
	return withPublicPluginMessage(plugins.ErrPluginRequestFailureErrorBase.Errorf("%v: %w", msg, err), err), true
}
