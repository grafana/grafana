package resource

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	grpc_retry "github.com/grpc-ecosystem/go-grpc-middleware/retry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/grafana/grafana/pkg/storage/unified/search/embed/embedder"
)

func TestSkipEmbeddingProviderRetries(t *testing.T) {
	throttled := retryableEmbedError(&embedder.RetryableError{Err: errors.New("throttled"), RetryAfter: 30 * time.Second, Throttled: true}, "embed query")
	unavailable := retryableEmbedError(&embedder.RetryableError{Err: errors.New("provider down")}, "embed query")
	for _, tt := range []struct {
		name         string
		err          error
		opts         []grpc.CallOption
		wantAttempts int
	}{
		{name: "throttled provider", err: throttled, wantAttempts: 1},
		{name: "unavailable provider", err: unavailable, wantAttempts: 1},
		{name: "unavailable provider with retries disabled", err: unavailable, opts: []grpc.CallOption{grpc_retry.Disable()}, wantAttempts: 1},
		{name: "unavailable replica", err: status.Error(codes.Unavailable, "connection refused"), wantAttempts: 3},
		{name: "rate-limited replica", err: GRPCStatusError(NewTooManyRequestsError("queue full")), wantAttempts: 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			retry := SkipEmbeddingProviderRetries(grpc_retry.UnaryClientInterceptor(
				grpc_retry.WithMax(3),
				grpc_retry.WithBackoff(func(uint) time.Duration { return 0 }),
				grpc_retry.WithCodes(codes.ResourceExhausted, codes.Unavailable),
			))
			attempts := 0
			err := retry(t.Context(), "/test/VectorSearch", nil, nil, nil,
				func(context.Context, string, any, any, *grpc.ClientConn, ...grpc.CallOption) error {
					attempts++
					return tt.err
				}, tt.opts...)
			assert.Equal(t, tt.wantAttempts, attempts)
			assert.Equal(t, status.Convert(tt.err).Proto(), status.Convert(err).Proto(), "the caller gets the status and its details unchanged")
		})
	}
}

func TestRetryableEmbedErrorReason(t *testing.T) {
	throttled := AsErrorResult(retryableEmbedError(&embedder.RetryableError{Err: errors.New("throttled"), Throttled: true}, "embed query"))
	assert.Equal(t, int32(http.StatusTooManyRequests), throttled.GetCode())
	assert.Equal(t, embeddingThrottledReason, throttled.GetReason())
	assert.Equal(t, "embed query", throttled.GetMessage())

	unavailable := AsErrorResult(retryableEmbedError(&embedder.RetryableError{Err: errors.New("provider down")}, "embed query"))
	assert.Equal(t, int32(http.StatusServiceUnavailable), unavailable.GetCode())
	assert.Equal(t, embeddingUnavailableReason, unavailable.GetReason())
}

func TestSetRetryAfter(t *testing.T) {
	withDelay := func(d time.Duration) error {
		st, err := status.New(codes.ResourceExhausted, "embed query").WithDetails(&errdetails.RetryInfo{RetryDelay: durationpb.New(d)})
		require.NoError(t, err)
		return st.Err()
	}
	for _, tt := range []struct {
		name string
		err  error
		want string
	}{
		{name: "whole seconds", err: withDelay(30 * time.Second), want: "30"},
		{name: "fraction rounds up", err: withDelay(1500 * time.Millisecond), want: "2"},
		{name: "under a second rounds up", err: withDelay(time.Millisecond), want: "1"},
		{name: "zero delay", err: withDelay(0)},
		{name: "no retry info", err: status.Error(codes.Unavailable, "down")},
		{name: "not a gRPC error", err: errors.New("boom")},
		{name: "from the embedding provider", err: retryableEmbedError(&embedder.RetryableError{Err: errors.New("throttled"), RetryAfter: 2 * time.Second, Throttled: true}, "embed query"), want: "2"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := http.Header{}
			SetRetryAfter(h, tt.err)
			assert.Equal(t, tt.want, h.Get("Retry-After"))
		})
	}
}
