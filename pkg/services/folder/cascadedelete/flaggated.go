package cascadedelete

import (
	"context"
	"fmt"

	"github.com/open-feature/go-sdk/openfeature"
)

// flagGatedLister lists nothing while enabled reports the kind off for the folder's namespace, so the
// folder is released and its children stay.
type flagGatedLister struct {
	search  ChildLister
	enabled func(ctx context.Context, namespace string) (bool, error)
}

func (h flagGatedLister) ListChildren(ctx context.Context, namespace, folderUID string, kind ChildKind, offset, limit int64) ([]Child, int64, error) {
	on, err := h.enabled(ctx, namespace)
	if err != nil {
		return nil, 0, err
	}
	if !on {
		return nil, 0, nil
	}
	return h.search.ListChildren(ctx, namespace, folderUID, kind, offset, limit)
}

// flagEnabled evaluates flag for namespace, targeting the namespace as request handling does. An
// unknown flag reads as off, as it does in the folders and dashboard APIs. Any other failure is an
// error, so the folder is retried rather than released with its children left behind. That includes
// a parse error or a type mismatch, which a remote provider also returns for a malformed or empty
// response, a rejected evaluation context, and a provider that is not ready, which the client
// reports without an error code.
func flagEnabled(ctx context.Context, client *openfeature.Client, flag, namespace string) (bool, error) {
	evalCtx := openfeature.NewEvaluationContext(namespace, map[string]any{"namespace": namespace})
	details, err := client.BooleanValueDetails(ctx, flag, false, evalCtx)
	if err == nil {
		return details.Value, nil
	}
	if details.ErrorCode == openfeature.FlagNotFoundCode {
		return false, nil
	}
	return false, fmt.Errorf("evaluate %s: %w", flag, err)
}
