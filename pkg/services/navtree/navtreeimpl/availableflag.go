package navtreeimpl

import (
	"context"

	"github.com/open-feature/go-sdk/openfeature"

	"github.com/grafana/grafana/pkg/plugins"
)

// evaluateAvailable resolves an include's availability for this request.
// An omitted value is available.
func evaluateAvailable(ctx context.Context, client openfeature.IClient, expr *plugins.FlagExpr) bool {
	if expr == nil {
		return true
	}
	if expr.Static != nil {
		return *expr.Static
	}
	if expr.Flag == nil {
		return true
	}
	return client.Boolean(ctx, *expr.Flag, expr.Fallback, openfeature.TransactionContext(ctx))
}
