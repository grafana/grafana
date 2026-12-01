package authz

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

var libraryPanels = schema.GroupResource{Group: "dashboard.grafana.app", Resource: "librarypanels"}

// Each case restates when the dashboard API's validateUpdate in
// pkg/registry/apis/dashboard/register.go checks the destination folder: on an
// update whose folder changes, to a folder that folder.IsRootFolderUID does not
// call the root, with create on dashboards without a name in that folder
// (checkDashboardCreateInFolder). A change there needs a matching change here.
func TestDashboardMoveRule(t *testing.T) {
	tests := []struct {
		name   string
		change Change
		want   []authlib.BatchCheckItem
	}{
		{
			name:   "move between folders",
			change: Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed("team"), To: resolved("other")},
			want:   []authlib.BatchCheckItem{item("destination", utils.VerbCreate, dashboards, "", "other")},
		},
		{
			name:   "move out of the root folder",
			change: Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed(""), To: observed("team")},
			want:   []authlib.BatchCheckItem{item("destination", utils.VerbCreate, dashboards, "", "team")},
		},
		{
			name:   "move out of the general folder",
			change: Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed("general"), To: observed("team")},
			want:   []authlib.BatchCheckItem{item("destination", utils.VerbCreate, dashboards, "", "team")},
		},
		// Not applicable: the destination is the root, in either form.
		{
			name:   "move to the root folder",
			change: Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed("team"), To: observed("")},
		},
		{
			name:   "move to the general folder",
			change: Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed("team"), To: observed("general")},
		},
		{
			name:   "general to empty root",
			change: Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed("general"), To: observed("")},
		},
		{
			name:   "empty root to general",
			change: Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed(""), To: observed("general")},
		},
		// Not applicable: the folder does not change.
		{
			name:   "update in place",
			change: Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed("team"), To: resolved("team")},
		},
		// Not applicable: only updates are checked here; storage checks
		// creates and deletes.
		{
			name:   "create",
			change: Change{Action: ActionCreate, Resource: dashboards, Name: "dash", To: observed("team")},
		},
		{
			name:   "delete",
			change: Change{Action: ActionDelete, Resource: dashboards, Name: "dash", From: observed("team")},
		},
		// Not applicable: other kinds.
		{
			name:   "folder move",
			change: Change{Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed("old"), To: observed("new")},
		},
		{
			name:   "library panel move",
			change: Change{Action: ActionUpdate, Resource: libraryPanels, Name: "panel", From: observed("team"), To: observed("other")},
		},
		{
			name:   "playlist update",
			change: Change{Action: ActionUpdate, Resource: playlists, Name: "list", From: observed(""), To: observed("team")},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checks, applies, err := DashboardMoveRule{}.Checks(t.Context(), alice, tt.change)
			require.NoError(t, err)
			require.Equal(t, tt.want != nil, applies)
			require.Equal(t, tt.want, checks)

			if !applies {
				allowed, err := DashboardMoveRule{}.Allowed(alice, tt.change, map[string]bool{"destination": true})
				require.ErrorIs(t, err, ErrInvalidChange)
				require.False(t, allowed)
				return
			}

			for _, destination := range []bool{true, false} {
				allowed, err := DashboardMoveRule{}.Allowed(alice, tt.change, map[string]bool{"destination": destination})
				require.NoError(t, err)
				require.Equal(t, destination, allowed)
			}

			_, err = DashboardMoveRule{}.Allowed(alice, tt.change, map[string]bool{})
			require.Error(t, err, "destination result missing")
		})
	}
}

func TestDashboardMoveRuleInvalidChange(t *testing.T) {
	for _, tt := range invalidChanges {
		t.Run(tt.name, func(t *testing.T) {
			checks, applies, err := DashboardMoveRule{}.Checks(t.Context(), alice, tt.change)
			require.ErrorIs(t, err, ErrInvalidChange)
			require.False(t, applies)
			require.Empty(t, checks)

			allowed, err := DashboardMoveRule{}.Allowed(alice, tt.change, map[string]bool{"destination": true})
			require.ErrorIs(t, err, ErrInvalidChange)
			require.False(t, allowed)
		})
	}
}

// A grant of create on the dashboard's own UID allows storage's named create
// in the destination, but not the dashboard API's create without a name.
func TestDashboardMoveRuleWithCreateOnlyOnDashboardUID(t *testing.T) {
	move := Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed("team"), To: observed("other")}
	grantedOnUID := func(check authlib.BatchCheckItem) bool {
		return check.Verb == utils.VerbUpdate || (check.Verb == utils.VerbCreate && check.Name == "dash")
	}
	results := func(checks []authlib.BatchCheckItem) map[string]authlib.BatchCheckResult {
		out := make(map[string]authlib.BatchCheckResult, len(checks))
		for _, check := range checks {
			out[check.CorrelationID] = authlib.BatchCheckResult{Allowed: grantedOnUID(check)}
		}
		return out
	}

	e, err := RuleSet{StorageWriteRule{}}.Evaluate(t.Context(), alice, move)
	require.NoError(t, err)
	allowed, err := e.Allowed(results(e.Checks()))
	require.NoError(t, err)
	require.True(t, allowed, "the storage rule alone allows the move")

	e, err = DefaultRules().Evaluate(t.Context(), alice, move)
	require.NoError(t, err)
	allowed, err = e.Allowed(results(e.Checks()))
	require.NoError(t, err)
	require.False(t, allowed, "the default rules deny it")
}
