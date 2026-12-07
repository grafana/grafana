package authz

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

var libraryPanels = schema.GroupResource{Group: "dashboard.grafana.app", Resource: "librarypanels"}

var (
	alice = &identity.StaticRequester{Type: authlib.TypeUser, UserUID: "alice"}
	bob   = &identity.StaticRequester{Type: authlib.TypeUser, UserUID: "bob"}
)

var invalidChanges = []struct {
	name   string
	change Change
}{
	{
		name:   "missing group",
		change: Change{Action: ActionCreate, Resource: schema.GroupResource{Resource: "dashboards"}, Name: "dash", To: observed("team")},
	},
	{
		name:   "missing resource",
		change: Change{Action: ActionCreate, Resource: schema.GroupResource{Group: "dashboard.grafana.app"}, Name: "dash", To: observed("team")},
	},
	{
		name:   "create without a name",
		change: Change{Action: ActionCreate, Resource: dashboards, To: observed("team")},
	},
	{
		name:   "update without a name",
		change: Change{Action: ActionUpdate, Resource: dashboards, From: observed(""), To: observed("")},
	},
	{
		name:   "delete without a name",
		change: Change{Action: ActionDelete, Resource: dashboards, From: observed("")},
	},
	{
		name:   "create without a destination",
		change: Change{Action: ActionCreate, Resource: dashboards, Name: "dash"},
	},
	{
		name:   "create with a current location",
		change: Change{Action: ActionCreate, Resource: dashboards, Name: "dash", From: observed("team"), To: observed("team")},
	},
	{
		name:   "update without a current location",
		change: Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", To: observed("team")},
	},
	{
		name:   "update without a destination",
		change: Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed("team")},
	},
	{
		name:   "folder update without a current location",
		change: Change{Action: ActionUpdate, Resource: folderResource, Name: "child", To: observed("new")},
	},
	{
		name:   "delete without a current location",
		change: Change{Action: ActionDelete, Resource: dashboards, Name: "dash"},
	},
	{
		name:   "current location marked as an ancestor",
		change: Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: &Location{Folder: "team", Provenance: ProvenanceObserved, Ancestor: true}, To: observed("other")},
	},
	{
		name:   "observed destination marked as an ancestor",
		change: Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed("team"), To: &Location{Folder: "team", Provenance: ProvenanceObserved, Ancestor: true}},
	},
	{
		name:   "delete with a destination",
		change: Change{Action: ActionDelete, Resource: dashboards, Name: "dash", From: observed("team"), To: observed("team")},
	},
	{
		name:   "missing action",
		change: Change{Resource: dashboards, Name: "dash", From: observed("team"), To: observed("team")},
	},
	{
		name:   "unknown action",
		change: Change{Action: "move", Resource: dashboards, Name: "dash", From: observed("team"), To: observed("other")},
	},
	{
		name:   "destination without provenance",
		change: Change{Action: ActionCreate, Resource: dashboards, Name: "dash", To: &Location{Folder: "team"}},
	},
	{
		name:   "current location without provenance",
		change: Change{Action: ActionDelete, Resource: dashboards, Name: "dash", From: &Location{Folder: "team"}},
	},
	{
		name:   "delete from a resolved location",
		change: Change{Action: ActionDelete, Resource: dashboards, Name: "dash", From: resolved("team")},
	},
	{
		name:   "update in place from a resolved location",
		change: Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: resolved("team"), To: resolved("team")},
	},
	{
		name:   "move from a resolved location",
		change: Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: resolved("team"), To: observed("other")},
	},
	{
		name:   "folder move from a resolved location",
		change: Change{Action: ActionUpdate, Resource: folderResource, Name: "child", From: resolved("old"), To: observed("new")},
	},
	{
		name: "move with an untrusted destination",
		change: Change{
			Action: ActionUpdate, Resource: dashboards, Name: "dash",
			From: observed("team"), To: &Location{Folder: "other", Provenance: "asserted"},
		},
	},
	{
		name: "folder move with an untrusted current location",
		change: Change{
			Action: ActionUpdate, Resource: folderResource, Name: "child",
			From: &Location{Folder: "old", Provenance: "asserted"}, To: observed("new"),
		},
	},
}

func withoutIDs(checks []authlib.BatchCheckItem) []authlib.BatchCheckItem {
	out := make([]authlib.BatchCheckItem, 0, len(checks))
	for _, check := range checks {
		check.CorrelationID = ""
		out = append(out, check)
	}
	return out
}

func allowedResults(checks []authlib.BatchCheckItem) map[string]authlib.BatchCheckResult {
	results := make(map[string]authlib.BatchCheckResult, len(checks))
	for _, check := range checks {
		results[check.CorrelationID] = authlib.BatchCheckResult{Allowed: true}
	}
	return results
}

// idOf returns the CorrelationID the evaluation gave to the check that the rule
// at ruleIndex named localID.
func idOf(t *testing.T, e *Evaluation, ruleIndex int, localID string) string {
	t.Helper()
	for _, part := range e.parts {
		if part.index != ruleIndex {
			continue
		}
		for i, id := range part.ids {
			if id == localID {
				return e.checks[part.start+i].CorrelationID
			}
		}
	}
	t.Fatalf("rule %d has no check %q", ruleIndex, localID)
	return ""
}

// destinationGetRule needs get on the resource in its destination.
type destinationGetRule struct {
	received *map[string]bool
}

func (destinationGetRule) Checks(_ context.Context, _ authlib.AuthInfo, c Change) ([]authlib.BatchCheckItem, bool, error) {
	if c.To == nil {
		return nil, false, nil
	}
	return []authlib.BatchCheckItem{item("get", utils.VerbGet, c.Resource, c.Name, c.To.Folder)}, true, nil
}

func (r destinationGetRule) Allowed(_ authlib.AuthInfo, _ Change, results map[string]bool) (bool, error) {
	if r.received != nil {
		*r.received = results
	}
	return resultOf(results, "get")
}

// requesterRule denies one requester without asking for any check.
type requesterRule struct {
	deniedUID string
}

func (requesterRule) Checks(context.Context, authlib.AuthInfo, Change) ([]authlib.BatchCheckItem, bool, error) {
	return nil, true, nil
}

func (r requesterRule) Allowed(requester authlib.AuthInfo, _ Change, _ map[string]bool) (bool, error) {
	return requester.GetUID() != r.deniedUID, nil
}

// recordingRule records its calls and has no say on any change.
type recordingRule struct {
	checksCalls  *int
	allowedCalls *int
}

func (r recordingRule) Checks(context.Context, authlib.AuthInfo, Change) ([]authlib.BatchCheckItem, bool, error) {
	*r.checksCalls++
	return nil, false, nil
}

func (r recordingRule) Allowed(authlib.AuthInfo, Change, map[string]bool) (bool, error) {
	*r.allowedCalls++
	return false, nil
}

// staticChecksRule asks for the given checks and allows any result.
type staticChecksRule struct {
	checks []authlib.BatchCheckItem
}

func (r staticChecksRule) Checks(context.Context, authlib.AuthInfo, Change) ([]authlib.BatchCheckItem, bool, error) {
	return r.checks, true, nil
}

func (staticChecksRule) Allowed(authlib.AuthInfo, Change, map[string]bool) (bool, error) {
	return true, nil
}

type failingRule struct {
	err error
}

func (r failingRule) Checks(context.Context, authlib.AuthInfo, Change) ([]authlib.BatchCheckItem, bool, error) {
	return nil, false, r.err
}

func (failingRule) Allowed(authlib.AuthInfo, Change, map[string]bool) (bool, error) {
	return true, nil
}

func TestDefaultRules(t *testing.T) {
	for _, tt := range storageWriteCases {
		t.Run(tt.name, func(t *testing.T) {
			e, err := DefaultRules().Evaluate(t.Context(), alice, tt.change)
			require.NoError(t, err)

			want := tt.want
			folderMoveChecks, isFolderMove, err := FolderMoveRule{}.Checks(t.Context(), alice, tt.change)
			require.NoError(t, err)
			want = append(want, folderMoveChecks...)
			checks := e.Checks()
			require.Equal(t, withoutIDs(want), withoutIDs(checks))
			for i, check := range checks {
				require.Equal(t, fmt.Sprintf("c%d", i), check.CorrelationID)
			}

			allowed, err := e.Allowed(allowedResults(checks))
			require.NoError(t, err)
			require.True(t, allowed, "every check allowed")

			var required []string
			for _, check := range tt.want {
				required = append(required, idOf(t, e, 0, check.CorrelationID))
			}
			if isFolderMove {
				required = append(required, idOf(t, e, 1, "destination"))
			}
			for _, id := range required {
				results := allowedResults(checks)
				results[id] = authlib.BatchCheckResult{Allowed: false}
				allowed, err := e.Allowed(results)
				require.NoError(t, err)
				require.False(t, allowed, "%s check denied", id)
			}
		})
	}
}

func TestDefaultRulesFolderMoveTier(t *testing.T) {
	move := Change{Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed("old"), To: observed("new")}
	e, err := DefaultRules().Evaluate(t.Context(), alice, move)
	require.NoError(t, err)

	results := allowedResults(e.Checks())
	results[idOf(t, e, 1, "from-"+utils.VerbSetPermissions)] = authlib.BatchCheckResult{Allowed: false}
	allowed, err := e.Allowed(results)
	require.NoError(t, err)
	require.False(t, allowed, "admin under the new parent, editor under the old one")
}

func TestRuleSetResultErrors(t *testing.T) {
	move := Change{Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed("old"), To: observed("new")}
	e, err := DefaultRules().Evaluate(t.Context(), alice, move)
	require.NoError(t, err)
	lookupErr := errors.New("permission lookup failed")

	for _, tt := range []struct {
		name   string
		result authlib.BatchCheckResult
	}{
		{name: "failed check reported as denied", result: authlib.BatchCheckResult{Allowed: false, Error: lookupErr}},
		{name: "failed check reported as allowed", result: authlib.BatchCheckResult{Allowed: true, Error: lookupErr}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			results := allowedResults(e.Checks())
			results[idOf(t, e, 1, "to-"+utils.VerbSetPermissions)] = tt.result
			allowed, err := e.Allowed(results)
			require.ErrorIs(t, err, lookupErr)
			require.False(t, allowed)
		})
	}

	t.Run("a failed check is reported even after a deny", func(t *testing.T) {
		results := allowedResults(e.Checks())
		results[idOf(t, e, 0, "update")] = authlib.BatchCheckResult{Allowed: false}
		results[idOf(t, e, 1, "to-get")] = authlib.BatchCheckResult{Error: lookupErr}
		allowed, err := e.Allowed(results)
		require.ErrorIs(t, err, lookupErr)
		require.False(t, allowed)
	})
}

func TestRuleSetWithCustomRule(t *testing.T) {
	var received map[string]bool
	rules := append(DefaultRules(), destinationGetRule{received: &received})
	create := Change{Action: ActionCreate, Resource: dashboards, Name: "dash", To: resolved("team")}

	e, err := rules.Evaluate(t.Context(), alice, create)
	require.NoError(t, err)
	require.Equal(t, []authlib.BatchCheckItem{
		item("c0", utils.VerbCreate, dashboards, "", "team"),
		item("c1", utils.VerbGet, dashboards, "dash", "team"),
	}, e.Checks())
	result := func(storage, custom bool) map[string]authlib.BatchCheckResult {
		return map[string]authlib.BatchCheckResult{"c0": {Allowed: storage}, "c1": {Allowed: custom}}
	}

	t.Run("allowed when every rule allows", func(t *testing.T) {
		allowed, err := e.Allowed(result(true, true))
		require.NoError(t, err)
		require.True(t, allowed)
		require.Equal(t, map[string]bool{"get": true}, received, "the rule gets only its own results, by its own IDs")
	})

	t.Run("a custom deny wins over the default rules", func(t *testing.T) {
		allowed, err := e.Allowed(result(true, false))
		require.NoError(t, err)
		require.False(t, allowed)
	})

	t.Run("a default deny wins over a custom allow", func(t *testing.T) {
		allowed, err := e.Allowed(result(false, true))
		require.NoError(t, err)
		require.False(t, allowed)
	})

	t.Run("a rule that does not apply adds no checks", func(t *testing.T) {
		remove := Change{Action: ActionDelete, Resource: dashboards, Name: "dash", From: observed("team")}
		e, err := rules.Evaluate(t.Context(), alice, remove)
		require.NoError(t, err)
		require.Equal(t, []authlib.BatchCheckItem{item("c0", utils.VerbDelete, dashboards, "dash", "team")}, e.Checks())

		allowed, err := e.Allowed(map[string]authlib.BatchCheckResult{"c0": {Allowed: true}})
		require.NoError(t, err)
		require.True(t, allowed)
	})
}

func TestRuleSetWithRuleWithoutChecks(t *testing.T) {
	rules := append(DefaultRules(), requesterRule{deniedUID: bob.GetUID()})
	update := Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed("team"), To: observed("team")}

	for _, tt := range []struct {
		name      string
		requester authlib.AuthInfo
		allowed   bool
	}{
		{name: "allowed requester", requester: alice, allowed: true},
		{name: "denied requester", requester: bob, allowed: false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e, err := rules.Evaluate(t.Context(), tt.requester, update)
			require.NoError(t, err)
			require.Equal(t, []authlib.BatchCheckItem{item("c0", utils.VerbUpdate, dashboards, "dash", "team")}, e.Checks())

			allowed, err := e.Allowed(map[string]authlib.BatchCheckResult{"c0": {Allowed: true}})
			require.NoError(t, err)
			require.Equal(t, tt.allowed, allowed)
		})
	}
}

func TestRuleSetWithoutApplicableRules(t *testing.T) {
	var checksCalls, allowedCalls int
	rules := RuleSet{recordingRule{checksCalls: &checksCalls, allowedCalls: &allowedCalls}}
	create := Change{Action: ActionCreate, Resource: dashboards, Name: "dash", To: resolved("team")}

	e, err := rules.Evaluate(t.Context(), alice, create)
	require.NoError(t, err)
	require.Empty(t, e.Checks())

	allowed, err := e.Allowed(map[string]authlib.BatchCheckResult{})
	require.NoError(t, err)
	require.False(t, allowed)
	require.Equal(t, 1, checksCalls)
	require.Zero(t, allowedCalls)
}

func TestRuleSetCheckIDs(t *testing.T) {
	create := Change{Action: ActionCreate, Resource: dashboards, Name: "dash", To: resolved("team")}
	get := func(id string) authlib.BatchCheckItem {
		return item(id, utils.VerbGet, dashboards, "dash", "team")
	}

	t.Run("the same ID in two rules gets two IDs", func(t *testing.T) {
		rules := RuleSet{staticChecksRule{checks: []authlib.BatchCheckItem{get("a")}}, staticChecksRule{checks: []authlib.BatchCheckItem{get("a")}}}
		e, err := rules.Evaluate(t.Context(), alice, create)
		require.NoError(t, err)
		require.Equal(t, []authlib.BatchCheckItem{get("c0"), get("c1")}, e.Checks())
	})

	t.Run("rule IDs of any length or form stay out of the check IDs", func(t *testing.T) {
		long := strings.Repeat("x", 64) + ":/ ."
		e, err := RuleSet{staticChecksRule{checks: []authlib.BatchCheckItem{get(long)}}}.Evaluate(t.Context(), alice, create)
		require.NoError(t, err)
		require.Equal(t, []authlib.BatchCheckItem{get("c0")}, e.Checks())
		require.Equal(t, "c0", idOf(t, e, 0, long))
	})

	for _, tt := range []struct {
		name   string
		checks []authlib.BatchCheckItem
	}{
		{name: "missing ID", checks: []authlib.BatchCheckItem{get("")}},
		{name: "duplicate ID within a rule", checks: []authlib.BatchCheckItem{get("a"), get("a")}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e, err := RuleSet{staticChecksRule{checks: tt.checks}}.Evaluate(t.Context(), alice, create)
			require.Error(t, err)
			require.Nil(t, e)
		})
	}
}

func TestRuleSetResultsMustMatchChecks(t *testing.T) {
	create := Change{Action: ActionCreate, Resource: dashboards, Name: "dash", To: resolved("team")}
	e, err := DefaultRules().Evaluate(t.Context(), alice, create)
	require.NoError(t, err)

	for name, results := range map[string]map[string]authlib.BatchCheckResult{
		"no results":     {},
		"unknown result": {"c1": {Allowed: true}},
		"extra result":   {"c0": {Allowed: true}, "c1": {Allowed: true}},
	} {
		t.Run(name, func(t *testing.T) {
			allowed, err := e.Allowed(results)
			require.Error(t, err)
			require.False(t, allowed)
		})
	}
}

func TestRuleSetCheckWithoutNameOrFolder(t *testing.T) {
	create := Change{Action: ActionCreate, Resource: dashboards, Name: "dash", To: resolved("team")}
	evaluate := func(verb, folder string) (*Evaluation, error) {
		rule := staticChecksRule{checks: []authlib.BatchCheckItem{item("kind", verb, dashboards, "", folder)}}
		return append(DefaultRules(), rule).Evaluate(t.Context(), alice, create)
	}

	t.Run("rejected for verbs other than create at the root", func(t *testing.T) {
		for _, verb := range []string{utils.VerbGet, utils.VerbUpdate, utils.VerbDelete} {
			for _, root := range []string{"", "general"} {
				e, err := evaluate(verb, root)
				require.Error(t, err, "%s in %q", verb, root)
				require.Nil(t, e)
			}
		}
	})

	t.Run("accepted in a folder that is not the root", func(t *testing.T) {
		e, err := evaluate(utils.VerbGet, "team")
		require.NoError(t, err)
		require.Len(t, e.Checks(), 2)
	})

	t.Run("accepted for create", func(t *testing.T) {
		for _, root := range []string{"", "general"} {
			e, err := evaluate(utils.VerbCreate, root)
			require.NoError(t, err, root)
			require.Len(t, e.Checks(), 2)
		}
	})
}

// mutatingRule changes the locations of the change it gets and has no say on
// any change.
type mutatingRule struct{}

func (mutatingRule) Checks(_ context.Context, _ authlib.AuthInfo, c Change) ([]authlib.BatchCheckItem, bool, error) {
	if c.From != nil {
		c.From.Folder = "elsewhere"
		for i := range c.From.PathFolders {
			c.From.PathFolders[i].ManagerIdentity = "elsewhere"
		}
	}
	if c.To != nil {
		c.To.Folder = "elsewhere"
		for i := range c.To.PathFolders {
			c.To.PathFolders[i].ManagerIdentity = "elsewhere"
		}
	}
	return nil, false, nil
}

func (mutatingRule) Allowed(authlib.AuthInfo, Change, map[string]bool) (bool, error) {
	return true, nil
}

func TestRuleSetKeepsItsOwnChange(t *testing.T) {
	t.Run("changes to the caller's locations after Evaluate", func(t *testing.T) {
		move := Change{Action: ActionUpdate, Resource: libraryPanels, Name: "panel", From: observed("a"), To: observed("b")}
		e, err := DefaultRules().Evaluate(t.Context(), alice, move)
		require.NoError(t, err)

		move.From.Folder = "b"
		results := allowedResults(e.Checks())
		results[idOf(t, e, 0, "create")] = authlib.BatchCheckResult{Allowed: false}
		allowed, err := e.Allowed(results)
		require.NoError(t, err)
		require.False(t, allowed, "the evaluated move still needs create in the destination")
	})

	t.Run("changes a rule makes to its copy", func(t *testing.T) {
		move := Change{Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed("team"), To: observed("other")}
		move.From.PathFolders = []PathFolder{{Dir: "team/", ManagerIdentity: "repo"}}
		move.To.PathFolders = []PathFolder{{Dir: "other/", ManagerIdentity: "repo"}}
		e, err := append(RuleSet{mutatingRule{}}, DefaultRules()...).Evaluate(t.Context(), alice, move)
		require.NoError(t, err)
		require.Equal(t, []authlib.BatchCheckItem{
			item("", utils.VerbUpdate, dashboards, "dash", "team"),
			item("", utils.VerbCreate, dashboards, "", "other"),
		}, withoutIDs(e.Checks()))
		require.Equal(t, "team", move.From.Folder)
		require.Equal(t, "other", move.To.Folder)
		require.Equal(t, "repo", move.From.PathFolders[0].ManagerIdentity)
		require.Equal(t, "repo", move.To.PathFolders[0].ManagerIdentity)
	})
}

func TestRuleSetRuleError(t *testing.T) {
	lookupErr := errors.New("lookup failed")
	rules := append(DefaultRules(), failingRule{err: lookupErr})
	create := Change{Action: ActionCreate, Resource: dashboards, Name: "dash", To: resolved("team")}

	e, err := rules.Evaluate(t.Context(), alice, create)
	require.ErrorIs(t, err, lookupErr)
	require.Nil(t, e)
}

func TestRuleSetMissingRequester(t *testing.T) {
	create := Change{Action: ActionCreate, Resource: dashboards, Name: "dash", To: resolved("team")}
	e, err := DefaultRules().Evaluate(t.Context(), nil, create)
	require.Error(t, err)
	require.Nil(t, e)
}

func TestRuleSetInvalidChange(t *testing.T) {
	for _, tt := range invalidChanges {
		t.Run(tt.name, func(t *testing.T) {
			var checksCalls, allowedCalls int
			rules := append(DefaultRules(), recordingRule{checksCalls: &checksCalls, allowedCalls: &allowedCalls})

			e, err := rules.Evaluate(t.Context(), alice, tt.change)
			require.ErrorIs(t, err, ErrInvalidChange)
			require.Nil(t, e)
			require.Zero(t, checksCalls, "custom rules run only after validation")
		})
	}
}
