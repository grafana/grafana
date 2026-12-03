package authz

import (
	"testing"

	"github.com/stretchr/testify/require"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

func tierProbes(prefix, name, parent string) []authlib.BatchCheckItem {
	return []authlib.BatchCheckItem{
		item(prefix+"get", utils.VerbGet, folderResource, name, parent),
		item(prefix+"create", utils.VerbCreate, folderResource, name, parent),
		item(prefix+"update", utils.VerbUpdate, folderResource, name, parent),
		item(prefix+"delete", utils.VerbDelete, folderResource, name, parent),
		item(prefix+"set_permissions", utils.VerbSetPermissions, folderResource, name, parent),
	}
}

// Each case restates what checkMoveAccess in
// pkg/registry/apis/folders/validate.go checks for the same folder move: create
// on folders in the new parent, and the tier probes on the moved folder under
// both parents. A change there needs a matching change here.
func TestFolderMoveRule(t *testing.T) {
	tests := []struct {
		name   string
		change Change
		want   []authlib.BatchCheckItem
	}{
		{
			name:   "folder move",
			change: Change{Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed("old"), To: observed("new")},
			want: append(append([]authlib.BatchCheckItem{
				item("destination", utils.VerbCreate, folderResource, "", "new"),
			}, tierProbes("from-", "child", "old")...), tierProbes("to-", "child", "new")...),
		},
		{
			name:   "folder move into a folder the same set creates",
			change: Change{Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed("old"), To: ancestor("old")},
			want: append(append([]authlib.BatchCheckItem{
				item("destination", utils.VerbCreate, folderResource, "", "old"),
			}, tierProbes("from-", "child", "old")...), tierProbes("to-", "child", "old")...),
		},
		{
			name:   "folder move to the root folder",
			change: Change{Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed("old"), To: observed("")},
			want: append(append([]authlib.BatchCheckItem{
				item("destination", utils.VerbCreate, folderResource, "", ""),
			}, tierProbes("from-", "child", "old")...), tierProbes("to-", "child", "")...),
		},
		// Root forms are kept as written in the probes.
		{
			name:   "folder move out of the general folder",
			change: Change{Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed("general"), To: observed("new")},
			want: append(append([]authlib.BatchCheckItem{
				item("destination", utils.VerbCreate, folderResource, "", "new"),
			}, tierProbes("from-", "child", "general")...), tierProbes("to-", "child", "new")...),
		},
		{
			name:   "folder move to the general folder",
			change: Change{Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed("old"), To: observed("general")},
			want: append(append([]authlib.BatchCheckItem{
				item("destination", utils.VerbCreate, folderResource, "", "general"),
			}, tierProbes("from-", "child", "old")...), tierProbes("to-", "child", "general")...),
		},
		{
			name:   "folder move out of the root folder",
			change: Change{Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed(""), To: resolved("new")},
			want: append(append([]authlib.BatchCheckItem{
				item("destination", utils.VerbCreate, folderResource, "", "new"),
			}, tierProbes("from-", "child", "")...), tierProbes("to-", "child", "new")...),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checks, applies, err := FolderMoveRule{}.Checks(t.Context(), alice, tt.change)
			require.NoError(t, err)
			require.True(t, applies)
			require.Equal(t, tt.want, checks)

			allowed, err := FolderMoveRule{}.Allowed(alice, tt.change, allAllowed(checks))
			require.NoError(t, err)
			require.True(t, allowed)

			results := allAllowed(checks)
			results["destination"] = false
			allowed, err = FolderMoveRule{}.Allowed(alice, tt.change, results)
			require.NoError(t, err)
			require.False(t, allowed, "create in the new parent denied")

			for _, check := range checks {
				results := allAllowed(checks)
				delete(results, check.CorrelationID)
				_, err := FolderMoveRule{}.Allowed(alice, tt.change, results)
				require.Error(t, err, "%s result missing", check.CorrelationID)
			}
		})
	}
}

// validateOnUpdate in pkg/registry/apis/folders/validate.go compares parents
// with folder.ToLegacyFolderUID, so changing one root form for the other is not
// a move there.
func TestFolderMoveRuleDoesNotApply(t *testing.T) {
	for _, change := range []Change{
		{Action: ActionCreate, Resource: folderResource, Name: "child", To: observed("parent")},
		{Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed("parent"), To: observed("parent")},
		{Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed(""), To: observed("general")},
		{Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed("general"), To: observed("")},
		{Action: ActionDelete, Resource: folderResource, Name: "child", From: observed("parent")},
		{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed("old"), To: observed("new")},
	} {
		checks, applies, err := FolderMoveRule{}.Checks(t.Context(), alice, change)
		require.NoError(t, err)
		require.False(t, applies)
		require.Empty(t, checks)

		allowed, err := FolderMoveRule{}.Allowed(alice, change, map[string]bool{})
		require.ErrorIs(t, err, ErrInvalidChange)
		require.False(t, allowed)
	}
}

func TestFolderMoveRuleInvalidChange(t *testing.T) {
	for _, tt := range invalidChanges {
		t.Run(tt.name, func(t *testing.T) {
			checks, applies, err := FolderMoveRule{}.Checks(t.Context(), alice, tt.change)
			require.ErrorIs(t, err, ErrInvalidChange)
			require.False(t, applies)
			require.Empty(t, checks)

			allowed, err := FolderMoveRule{}.Allowed(alice, tt.change, map[string]bool{})
			require.ErrorIs(t, err, ErrInvalidChange)
			require.False(t, allowed)
		})
	}
}

// Each case restates the folder API's resolveTier and the comparison in
// checkMoveAccess (pkg/registry/apis/folders/validate.go): a move is refused when
// the tier under the new parent is higher than the tier under the old one.
func TestFolderMoveRuleTier(t *testing.T) {
	var (
		none     = map[string]bool{}
		viewer   = map[string]bool{utils.VerbGet: true}
		creator  = map[string]bool{utils.VerbGet: true, utils.VerbCreate: true}
		updater  = map[string]bool{utils.VerbGet: true, utils.VerbUpdate: true}
		deleter  = map[string]bool{utils.VerbGet: true, utils.VerbDelete: true}
		editor   = map[string]bool{utils.VerbGet: true, utils.VerbCreate: true, utils.VerbUpdate: true, utils.VerbDelete: true}
		admin    = map[string]bool{utils.VerbGet: true, utils.VerbCreate: true, utils.VerbUpdate: true, utils.VerbDelete: true, utils.VerbSetPermissions: true}
		permOnly = map[string]bool{utils.VerbSetPermissions: true}
	)

	tests := []struct {
		name     string
		from, to map[string]bool
		allowed  bool
	}{
		{name: "no access under either parent", from: none, to: none, allowed: true},
		{name: "same viewer tier", from: viewer, to: viewer, allowed: true},
		{name: "same editor tier", from: editor, to: editor, allowed: true},
		{name: "same admin tier", from: admin, to: admin, allowed: true},
		{name: "lower tier under the new parent", from: admin, to: viewer, allowed: true},
		{name: "editor to none", from: editor, to: none, allowed: true},
		{name: "none to viewer", from: none, to: viewer, allowed: false},
		{name: "viewer to editor", from: viewer, to: editor, allowed: false},
		{name: "editor to admin", from: editor, to: admin, allowed: false},
		{name: "viewer to admin", from: viewer, to: admin, allowed: false},
		// Any one of create, update and delete is the Editor tier, so swapping
		// one for another keeps the tier.
		{name: "create alone is editor", from: viewer, to: creator, allowed: false},
		{name: "update alone is editor", from: viewer, to: updater, allowed: false},
		{name: "delete alone is editor", from: viewer, to: deleter, allowed: false},
		{name: "editor verbs swapped", from: creator, to: deleter, allowed: true},
		{name: "partial editor to full editor", from: updater, to: editor, allowed: true},
		// set_permissions is the Admin tier without the other verbs.
		{name: "set_permissions alone is admin", from: permOnly, to: admin, allowed: true},
		{name: "editor to set_permissions alone", from: editor, to: permOnly, allowed: false},
	}

	move := Change{Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed("old"), To: observed("new")}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			results := map[string]bool{"destination": true}
			for _, verb := range tierVerbs {
				results["from-"+verb] = tt.from[verb]
				results["to-"+verb] = tt.to[verb]
			}

			allowed, err := FolderMoveRule{}.Allowed(alice, move, results)
			require.NoError(t, err)
			require.Equal(t, tt.allowed, allowed)
		})
	}
}
