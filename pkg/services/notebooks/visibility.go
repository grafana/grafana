package notebooks

import (
	"context"
	"strings"

	"github.com/open-feature/go-sdk/openfeature"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
)

// FolderSupport is set once by the dashboard registry at package initialization.
// The standalone frontend service may have no local notebook storage.
var FolderSupport *bool

// Visibility distinguishes storage support from the separately deployed folder picker.
type Visibility struct {
	FolderSupport bool
	FolderPicker  bool
}

func UIVisibility(ctx context.Context) Visibility {
	if FolderSupport == nil || !*FolderSupport {
		return Visibility{}
	}
	return Visibility{FolderSupport: true, FolderPicker: openfeature.NewDefaultClient().Boolean(
		ctx, featuremgmt.FlagDashboardNotebookFolders, false, openfeature.TransactionContext(ctx),
	)}
}

// ExcludesGrant is only for UI action summaries. General can hold existing notebooks
// during the root migration. Named folder creation needs a way to select the target.
func (v Visibility) ExcludesGrant(action, scope string) bool {
	uid, ok := strings.CutPrefix(scope, "folders:uid:")
	if !ok || uid == "*" || uid == "general" {
		return false
	}
	switch action {
	case ActionNotebooksCreate:
		return !v.FolderSupport || !v.FolderPicker
	case ActionNotebooksRead, ActionNotebooksWrite, ActionNotebooksDelete:
		return !v.FolderSupport
	}
	return false
}
