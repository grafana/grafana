package dualwrite

import (
	"context"

	"github.com/grafana/grafana-app-sdk/resource"

	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
)

type ctxKey struct{}

type dualWriteContext struct {
	updatedSecureValues resource.InlineSecureValues
}

func addToContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, ctxKey{}, &dualWriteContext{})
}

// Get the Requester from context
func SetUpdatedSecureValues(ctx context.Context, sv resource.InlineSecureValues) {
	u, ok := ctx.Value(ctxKey{}).(*dualWriteContext)
	if !ok || u == nil {
		return // OK, this can happen when things are in mode 0 (legacy only)
	}
	u.updatedSecureValues = sv
}

// Get the Requester from context
func getUpdatedSecureValues(ctx context.Context) resource.InlineSecureValues {
	u, ok := ctx.Value(ctxKey{}).(*dualWriteContext)
	if !ok || u == nil {
		return nil
	}
	return u.updatedSecureValues
}

func withMirroredUpdate(ctx context.Context) context.Context {
	return grafanarest.WithMirroredUpdate(ctx)
}

// IsMirroredUpdate reports whether dualWriter is copying an accepted legacy
// update to Unified Storage.
func IsMirroredUpdate(ctx context.Context) bool {
	return grafanarest.IsMirroredUpdate(ctx)
}
