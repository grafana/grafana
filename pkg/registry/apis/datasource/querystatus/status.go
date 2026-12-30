// Package querystatus builds the Kubernetes Status that ends a text/jsonl query response that failed after it
// started. The datasource API server and the query API both write text/jsonl, and both use this package, so a failed
// stream ends with the same Status line on either server.
package querystatus

import (
	"context"
	"errors"
	"net/http"

	grpccodes "google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/endpoints/handlers/responsewriters"
)

// IsDeadlineExceeded matches any deadline error, including a gRPC DeadlineExceeded on a
// plugin connection, which does not wrap context.DeadlineExceeded.
func IsDeadlineExceeded(ctx context.Context, err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return true
	}
	if s, ok := grpcstatus.FromError(err); ok && s.Code() == grpccodes.DeadlineExceeded {
		return true
	}
	return false
}

// apiStatusError is an error that carries its own HTTP status, such as apierrors.StatusError.
type apiStatusError interface {
	error
	Status() metav1.Status
}

// ErrorStatus returns the Status for err, the failure of a request with context ctx.
func ErrorStatus(ctx context.Context, err error) *metav1.Status {
	failure := func(code int32, reason metav1.StatusReason, msg string) *metav1.Status {
		return &metav1.Status{
			TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
			Status:   metav1.StatusFailure,
			Code:     code,
			Reason:   reason,
			Message:  msg,
		}
	}
	// Check context cancellation/deadlines before APIStatus unwrapping because the plugin manager
	// client wraps timeouts in ErrPluginRequestFailureErrorBase (500) and gRPC deadline errors
	// do not wrap context.DeadlineExceeded (and may arrive slightly before ctx.Err() updates).
	switch {
	// A canceled request context wins over the plugin error. This accepts the same narrow race as
	// the deadline case in IsDeadlineExceeded.
	case errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled):
		return failure(499, "", "request canceled")
	case IsDeadlineExceeded(ctx, err):
		return failure(http.StatusGatewayTimeout, metav1.StatusReasonTimeout, "request timed out")
	}
	// ErrorToAPIStatus uses a non-unwrapping type switch, so unwrap any APIStatus error first
	// to preserve its HTTP code, reason, details, and public message.
	if statusErr, ok := errors.AsType[apiStatusError](err); ok {
		return responsewriters.ErrorToAPIStatus(statusErr)
	}
	return responsewriters.ErrorToAPIStatus(err)
}
