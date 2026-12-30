package resource

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/protoadapt"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/grafana/grafana/pkg/storage/unified/resourceclient/resourceutil"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/embed/embedder"
)

// Reasons that mark an embedding-provider failure. Every replica shares the
// provider, so retry layers return these at once instead of retrying early.
const (
	embeddingThrottledReason   = "EmbeddingProviderThrottled"
	embeddingUnavailableReason = "EmbeddingProviderUnavailable"
)

// retryableEmbedError gives a transient embedding-provider failure a retryable
// code and the provider's delay hint so clients can back off; nil otherwise.
func retryableEmbedError(err error, msg string) error {
	var retryErr *embedder.RetryableError
	if !errors.As(err, &retryErr) {
		return nil
	}
	code, httpCode, reason := codes.Unavailable, int32(http.StatusServiceUnavailable), embeddingUnavailableReason
	if retryErr.Throttled {
		code, httpCode, reason = codes.ResourceExhausted, http.StatusTooManyRequests, embeddingThrottledReason
	}
	st := status.New(code, msg)
	details := []protoadapt.MessageV1{&resourcepb.ErrorResult{Code: httpCode, Reason: reason, Message: msg}}
	if retryErr.RetryAfter > 0 {
		details = append(details, &errdetails.RetryInfo{RetryDelay: durationpb.New(retryErr.RetryAfter)})
	}
	if withDetails, detailErr := st.WithDetails(details...); detailErr == nil {
		st = withDetails
	}
	return st.Err()
}

func isEmbeddingProviderReason(reason string) bool {
	return reason == embeddingThrottledReason || reason == embeddingUnavailableReason
}

// SkipEmbeddingProviderRetries keeps a retry interceptor from replaying an
// embedding-provider failure: the retry would reach the same provider before
// its requested delay and could charge search quota again.
func SkipEmbeddingProviderRetries(retry grpc.UnaryClientInterceptor) grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		err := retry(ctx, method, req, reply, cc, func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, opts ...grpc.CallOption) error {
			err := invoker(ctx, method, req, reply, cc, opts...)
			if err != nil && isEmbeddingProviderReason(resourceutil.ErrorResultFromGRPCDetails(err).GetReason()) {
				return finalError{err: err}
			}
			return err
		}, opts...)
		if final, ok := errors.AsType[finalError](err); ok {
			return final.err
		}
		return err
	}
}

// finalError hides its gRPC status, so retry interceptors see codes.Unknown and stop.
type finalError struct{ err error }

func (e finalError) Error() string { return e.err.Error() }

// SetRetryAfter sets Retry-After from the RetryInfo on a storage error, in
// whole seconds rounded up. Errors without one leave the header unset.
func SetRetryAfter(h http.Header, err error) {
	st, ok := status.FromError(err)
	if !ok {
		return
	}
	for _, detail := range st.Details() {
		if info, ok := detail.(*errdetails.RetryInfo); ok {
			if delay := info.GetRetryDelay().AsDuration(); delay > 0 {
				h.Set("Retry-After", strconv.FormatInt(int64((delay+time.Second-1)/time.Second), 10))
			}
			return
		}
	}
}
