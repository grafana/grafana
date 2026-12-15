package chunked

import (
	"context"
	"fmt"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
)

type RawChunkReceiver interface {
	OnChunk(chunk *pluginv2.QueryChunkedDataResponse) error
}

func ProcessTypedResponse(ctx context.Context, rsp *backend.QueryDataResponse, w backend.ChunkedDataWriter) (err error) {
	for refID, res := range rsp.Responses {
		for idx, frame := range res.Frames {
			if err = w.WriteFrame(ctx, refID, fmt.Sprintf("%d", idx), frame); err != nil {
				return err
			}
		}
		if res.Error != nil {
			queryErr := res.Error
			if res.ErrorSource.IsValid() {
				queryErr = backend.NewErrorWithSource(queryErr, res.ErrorSource)
			}
			if err = w.WriteError(ctx, refID, res.Status, queryErr); err != nil {
				return err
			}
		} else if res.Status.IsValid() && res.Status != backend.StatusOK {
			if err = w.WriteError(ctx, refID, res.Status, nil); err != nil {
				return err
			}
		} else if len(res.Frames) == 0 {
			status := res.Status
			if !status.IsValid() {
				status = backend.StatusOK
			}
			if err = w.WriteError(ctx, refID, status, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func ProcessRawResponse(ctx context.Context, format backend.DataFrameFormat, rsp *pluginv2.QueryDataResponse, w RawChunkReceiver) (err error) {
	for refId, res := range rsp.Responses {
		emittedFrame := false
		for idx, frame := range res.Frames {
			if len(frame) == 0 {
				continue
			}
			// Requesting JSON, but it arrived as arrow
			if format == backend.DataFrameFormat_JSON && frame[0] != '{' {
				f, err := data.UnmarshalArrowFrame(frame)
				if err != nil {
					return ErrFrameConversion.Errorf("failed to unmarshal frame: %w", err)
				}
				frame, err = f.MarshalJSON()
				if err != nil {
					return ErrFrameConversion.Errorf("failed to marshal frame to JSON: %w", err)
				}
			}

			if err = w.OnChunk(&pluginv2.QueryChunkedDataResponse{
				RefId:   refId,
				FrameId: fmt.Sprintf("%d", idx),
				Frame:   frame,
				Format:  pluginv2.DataFrameFormat(format),
				Status:  res.Status,
			}); err != nil {
				return err
			}
			emittedFrame = true
		}
		if res.Error != "" {
			if err = w.OnChunk(&pluginv2.QueryChunkedDataResponse{
				RefId:       refId,
				Error:       res.Error,
				ErrorSource: res.ErrorSource,
				Status:      res.Status,
			}); err != nil {
				return err
			}
		} else if status := backend.Status(res.Status); status.IsValid() && status != backend.StatusOK && !emittedFrame {
			if err = w.OnChunk(&pluginv2.QueryChunkedDataResponse{
				RefId:  refId,
				Status: res.Status,
			}); err != nil {
				return err
			}
		}
	}
	return nil
}
