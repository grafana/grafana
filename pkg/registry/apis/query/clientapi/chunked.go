package clientapi

import (
	"context"

	data "github.com/grafana/grafana-plugin-sdk-go/experimental/apis/datasource/v0alpha1"

	"github.com/grafana/grafana/pkg/plugins/backendplugin/chunked"
)

// ChunkedQueryDataClient is implemented by a QueryDataClient that can hand the
// records of a chunked datasource response to a receiver as they arrive,
// instead of collecting them into one QueryDataResponse. An implementation that cannot stream a
// particular request runs it as a regular query and hands over the response as records.
type ChunkedQueryDataClient interface {
	QueryDataClient

	// QueryChunkedData runs the query and calls sink.OnChunk once per record, in order.
	// When it returns an error after sink.OnChunk was called, the receiver has already
	// been given part of the result.
	QueryChunkedData(ctx context.Context, req data.QueryDataRequest, sink chunked.RawChunkReceiver) error
}
