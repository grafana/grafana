package authz

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

var (
	dashboards = schema.GroupResource{Group: "dashboard.grafana.app", Resource: "dashboards"}
	playlists  = schema.GroupResource{Group: "playlist.grafana.app", Resource: "playlists"}
)

func observed(folder string) *Location {
	return &Location{Folder: folder, Provenance: ProvenanceObserved}
}

func resolved(folder string) *Location {
	return &Location{Folder: folder, Provenance: ProvenanceResolved}
}

func ancestor(folder string) *Location {
	return &Location{Folder: folder, Provenance: ProvenanceResolved, Ancestor: true}
}

func item(id, verb string, gr schema.GroupResource, name, folder string) authlib.BatchCheckItem {
	return authlib.BatchCheckItem{CorrelationID: id, Verb: verb, Group: gr.Group, Resource: gr.Resource, Name: name, Folder: folder}
}

func allAllowed(checks []authlib.BatchCheckItem) map[string]bool {
	results := make(map[string]bool, len(checks))
	for _, check := range checks {
		results[check.CorrelationID] = true
	}
	return results
}

// Each case restates what unified storage checks for the same direct write:
// server.newEvent, server.checkFolderMovePermissions and server.delete in
// pkg/storage/unified/resource/server.go. A change there needs a matching
// change here.
var storageWriteCases = []struct {
	name   string
	change Change
	want   []authlib.BatchCheckItem
}{
	// server.newEvent: a create checks the kind without a name, in the new
	// object's folder.
	{
		name:   "create in a folder",
		change: Change{Action: ActionCreate, Resource: dashboards, Name: "dash", To: resolved("team")},
		want:   []authlib.BatchCheckItem{item("create", utils.VerbCreate, dashboards, "", "team")},
	},
	{
		name:   "create in the root folder",
		change: Change{Action: ActionCreate, Resource: dashboards, Name: "dash", To: observed("")},
		want:   []authlib.BatchCheckItem{item("create", utils.VerbCreate, dashboards, "", "")},
	},
	// server.newEvent: an update that keeps the folder checks update on the
	// resource, in its folder.
	{
		name:   "update in place",
		change: Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed("team"), To: observed("team")},
		want:   []authlib.BatchCheckItem{item("update", utils.VerbUpdate, dashboards, "dash", "team")},
	},
	{
		name:   "update in place with locations of different provenance",
		change: Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed("team"), To: resolved("team")},
		want:   []authlib.BatchCheckItem{item("update", utils.VerbUpdate, dashboards, "dash", "team")},
	},
	// server.checkFolderMovePermissions: update on the resource in the old
	// folder, then create in the new folder. Storage passes the name to the
	// create; the rule keeps it for folders and leaves it out for other kinds,
	// as the dashboard API does on moves.
	{
		name:   "move between folders",
		change: Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed("team"), To: resolved("other")},
		want: []authlib.BatchCheckItem{
			item("update", utils.VerbUpdate, dashboards, "dash", "team"),
			item("create", utils.VerbCreate, dashboards, "", "other"),
		},
	},
	// A folder the same set creates under the current folder is checked in
	// the current folder, and the change stays a move.
	{
		name:   "move into a folder the same set creates",
		change: Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed("team"), To: ancestor("team")},
		want: []authlib.BatchCheckItem{
			item("update", utils.VerbUpdate, dashboards, "dash", "team"),
			item("create", utils.VerbCreate, dashboards, "", "team"),
		},
	},
	{
		name:   "move to the root folder",
		change: Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed("team"), To: observed("")},
		want: []authlib.BatchCheckItem{
			item("update", utils.VerbUpdate, dashboards, "dash", "team"),
			item("create", utils.VerbCreate, dashboards, "", ""),
		},
	},
	{
		name:   "library panel move between folders",
		change: Change{Action: ActionUpdate, Resource: libraryPanels, Name: "panel", From: observed("team"), To: observed("other")},
		want: []authlib.BatchCheckItem{
			item("update", utils.VerbUpdate, libraryPanels, "panel", "team"),
			item("create", utils.VerbCreate, libraryPanels, "", "other"),
		},
	},
	{
		name:   "move out of the root folder",
		change: Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed(""), To: observed("team")},
		want: []authlib.BatchCheckItem{
			item("update", utils.VerbUpdate, dashboards, "dash", ""),
			item("create", utils.VerbCreate, dashboards, "", "team"),
		},
	},
	// server.delete: delete on the resource, in its stored folder.
	{
		name:   "delete",
		change: Change{Action: ActionDelete, Resource: dashboards, Name: "dash", From: observed("team")},
		want:   []authlib.BatchCheckItem{item("delete", utils.VerbDelete, dashboards, "dash", "team")},
	},
	{
		name:   "delete in the root folder",
		change: Change{Action: ActionDelete, Resource: dashboards, Name: "dash", From: observed("")},
		want:   []authlib.BatchCheckItem{item("delete", utils.VerbDelete, dashboards, "dash", "")},
	},
	// Folders are stored like any other kind: their folder is their parent.
	{
		name:   "folder create",
		change: Change{Action: ActionCreate, Resource: folderResource, Name: "child", To: resolved("parent")},
		want:   []authlib.BatchCheckItem{item("create", utils.VerbCreate, folderResource, "", "parent")},
	},
	{
		name:   "folder create in the root folder",
		change: Change{Action: ActionCreate, Resource: folderResource, Name: "child", To: observed("")},
		want:   []authlib.BatchCheckItem{item("create", utils.VerbCreate, folderResource, "", "")},
	},
	{
		name:   "folder update in place",
		change: Change{Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed("parent"), To: observed("parent")},
		want:   []authlib.BatchCheckItem{item("update", utils.VerbUpdate, folderResource, "child", "parent")},
	},
	{
		name:   "folder move",
		change: Change{Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed("old"), To: observed("new")},
		want: []authlib.BatchCheckItem{
			item("update", utils.VerbUpdate, folderResource, "child", "old"),
			item("create", utils.VerbCreate, folderResource, "child", "new"),
		},
	},
	{
		name:   "folder move into a folder the same set creates",
		change: Change{Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed("old"), To: ancestor("old")},
		want: []authlib.BatchCheckItem{
			item("update", utils.VerbUpdate, folderResource, "child", "old"),
			item("create", utils.VerbCreate, folderResource, "child", "old"),
		},
	},
	{
		name:   "folder move to the root folder",
		change: Change{Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed("old"), To: observed("")},
		want: []authlib.BatchCheckItem{
			item("update", utils.VerbUpdate, folderResource, "child", "old"),
			item("create", utils.VerbCreate, folderResource, "child", ""),
		},
	},
	// server.isFolderMove compares folders as written, so the two root forms
	// are different folders to storage.
	{
		name:   "folder update from the empty root to general",
		change: Change{Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed(""), To: observed("general")},
		want: []authlib.BatchCheckItem{
			item("update", utils.VerbUpdate, folderResource, "child", ""),
			item("create", utils.VerbCreate, folderResource, "child", "general"),
		},
	},
	{
		name:   "folder update from general to the empty root",
		change: Change{Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed("general"), To: observed("")},
		want: []authlib.BatchCheckItem{
			item("update", utils.VerbUpdate, folderResource, "child", "general"),
			item("create", utils.VerbCreate, folderResource, "child", ""),
		},
	},
	{
		name:   "folder move out of the root folder",
		change: Change{Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed(""), To: resolved("new")},
		want: []authlib.BatchCheckItem{
			item("update", utils.VerbUpdate, folderResource, "child", ""),
			item("create", utils.VerbCreate, folderResource, "child", "new"),
		},
	},
	// The folder API's delete validation checks nothing beyond storage's
	// delete on the folder itself.
	{
		name:   "folder delete",
		change: Change{Action: ActionDelete, Resource: folderResource, Name: "child", From: observed("parent")},
		want:   []authlib.BatchCheckItem{item("delete", utils.VerbDelete, folderResource, "child", "parent")},
	},
	// A kind that is not folder-scoped has the same verbs, with no folder.
	{
		name:   "create of a kind that is not folder-scoped",
		change: Change{Action: ActionCreate, Resource: playlists, Name: "list", To: observed("")},
		want:   []authlib.BatchCheckItem{item("create", utils.VerbCreate, playlists, "", "")},
	},
	{
		name:   "update of a kind that is not folder-scoped",
		change: Change{Action: ActionUpdate, Resource: playlists, Name: "list", From: observed(""), To: observed("")},
		want:   []authlib.BatchCheckItem{item("update", utils.VerbUpdate, playlists, "list", "")},
	},
	{
		name:   "delete of a kind that is not folder-scoped",
		change: Change{Action: ActionDelete, Resource: playlists, Name: "list", From: observed("")},
		want:   []authlib.BatchCheckItem{item("delete", utils.VerbDelete, playlists, "list", "")},
	},
}

func TestStorageWriteRule(t *testing.T) {
	for _, tt := range storageWriteCases {
		t.Run(tt.name, func(t *testing.T) {
			checks, applies, err := StorageWriteRule{}.Checks(t.Context(), alice, tt.change)
			require.NoError(t, err)
			require.True(t, applies)
			require.Equal(t, tt.want, checks)
			if tt.change.isMove() {
				for _, check := range checks {
					if check.Verb != utils.VerbCreate {
						continue
					}
					if tt.change.Resource == folderResource {
						require.Equal(t, tt.change.Name, check.Name, "the destination create of a folder move has the folder's name")
					} else {
						require.Empty(t, check.Name, "the destination create of a move has no name")
					}
				}
			}

			allowed, err := StorageWriteRule{}.Allowed(alice, tt.change, allAllowed(checks))
			require.NoError(t, err)
			require.True(t, allowed, "every check allowed")

			for _, check := range checks {
				results := allAllowed(checks)
				results[check.CorrelationID] = false
				allowed, err := StorageWriteRule{}.Allowed(alice, tt.change, results)
				require.NoError(t, err)
				require.False(t, allowed, "%s check denied", check.CorrelationID)

				delete(results, check.CorrelationID)
				_, err = StorageWriteRule{}.Allowed(alice, tt.change, results)
				require.Error(t, err, "%s result missing", check.CorrelationID)
			}
		})
	}
}

func TestStorageWriteRuleInvalidChange(t *testing.T) {
	for _, tt := range invalidChanges {
		t.Run(tt.name, func(t *testing.T) {
			checks, applies, err := StorageWriteRule{}.Checks(t.Context(), alice, tt.change)
			require.ErrorIs(t, err, ErrInvalidChange)
			require.False(t, applies)
			require.Empty(t, checks)

			allowed, err := StorageWriteRule{}.Allowed(alice, tt.change, map[string]bool{"create": true, "update": true, "delete": true})
			require.ErrorIs(t, err, ErrInvalidChange)
			require.False(t, allowed)
		})
	}
}
