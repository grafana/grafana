package chunked

import (
	"fmt"
	"slices"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
)

// SendResponse gives a complete response to receiver as the records a chunked response would have had:
// a record per frame, in the order of the sorted refIDs, and one more per query that failed.
// It lets a client that cannot stream answer a chunked request from a regular query.
func SendResponse(rsp *backend.QueryDataResponse, receiver RawChunkReceiver) error {
	if rsp == nil {
		return nil
	}
	refIDs := make([]string, 0, len(rsp.Responses))
	for refID := range rsp.Responses {
		refIDs = append(refIDs, refID)
	}
	slices.Sort(refIDs)

	for _, refID := range refIDs {
		response := rsp.Responses[refID]
		for i, frame := range response.Frames {
			if frame == nil {
				return fmt.Errorf("query %s: frame %d is nil", refID, i)
			}
			encoded, err := frame.MarshalJSON()
			if err != nil {
				return fmt.Errorf("encoding frame %d of query %s: %w", i, refID, err)
			}
			if err := receiver.OnChunk(&pluginv2.QueryChunkedDataResponse{
				RefId:   refID,
				FrameId: fmt.Sprintf("%d", i),
				Frame:   encoded,
				Format:  pluginv2.DataFrameFormat_JSON,
				Status:  int32(response.Status), //nolint:gosec // HTTP status codes fit in int32
			}); err != nil {
				return err
			}
		}
		if response.Error != nil {
			if err := receiver.OnChunk(&pluginv2.QueryChunkedDataResponse{
				RefId:       refID,
				Error:       response.Error.Error(),
				ErrorSource: string(response.ErrorSource),
				Format:      pluginv2.DataFrameFormat_JSON,
				Status:      int32(response.Status), //nolint:gosec // HTTP status codes fit in int32
			}); err != nil {
				return err
			}
		}
	}
	return nil
}
