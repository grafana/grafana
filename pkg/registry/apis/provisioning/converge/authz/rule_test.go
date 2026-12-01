package authz

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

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

func withPrefix(prefix string, checks []authlib.BatchCheckItem) []authlib.BatchCheckItem {
	out := make([]authlib.BatchCheckItem, 0, len(checks))
	for _, check := range checks {
		check.CorrelationID = prefix + check.CorrelationID
		out = append(out, check)
	}
	return out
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

			want := withPrefix("r0-", tt.want)
			folderMoveChecks, isFolderMove, err := FolderMoveRule{}.Checks(t.Context(), alice, tt.change)
			require.NoError(t, err)
			want = append(want, withPrefix("r1-", folderMoveChecks)...)
			dashboardMoveChecks, isDashboardMove, err := DashboardMoveRule{}.Checks(t.Context(), alice, tt.change)
			require.NoError(t, err)
			want = append(want, withPrefix("r2-", dashboardMoveChecks)...)
			checks := e.Checks()
			require.Equal(t, want, checks)

			allowed, err := e.Allowed(allAllowed(checks))
			require.NoError(t, err)
			require.True(t, allowed, "every check allowed")

			var required []string
			for _, check := range tt.want {
				required = append(required, "r0-"+check.CorrelationID)
			}
			if isFolderMove {
				required = append(required, "r1-destination")
			}
			if isDashboardMove {
				required = append(required, "r2-destination")
			}
			for _, id := range required {
				results := allAllowed(checks)
				results[id] = false
				allowed, err := e.Allowed(results)
				require.NoError(t, err)
				require.False(t, allowed, "%s check denied", id)
			}
		})
	}
}

func TestDefaultRulesFolderMoveEscalation(t *testing.T) {
	move := Change{Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed("old"), To: observed("new")}
	e, err := DefaultRules().Evaluate(t.Context(), alice, move)
	require.NoError(t, err)

	results := allAllowed(e.Checks())
	results["r1-from-"+utils.VerbSetPermissions] = false
	allowed, err := e.Allowed(results)
	require.NoError(t, err)
	require.False(t, allowed, "admin under the new parent, editor under the old one")
}

func TestRuleSetWithCustomRule(t *testing.T) {
	var received map[string]bool
	rules := append(DefaultRules(), destinationGetRule{received: &received})
	create := Change{Action: ActionCreate, Resource: dashboards, Name: "dash", To: resolved("team")}

	e, err := rules.Evaluate(t.Context(), alice, create)
	require.NoError(t, err)
	require.Equal(t, []authlib.BatchCheckItem{
		item("r0-create", utils.VerbCreate, dashboards, "", "team"),
		item("r3-get", utils.VerbGet, dashboards, "dash", "team"),
	}, e.Checks())

	t.Run("allowed when every rule allows", func(t *testing.T) {
		allowed, err := e.Allowed(map[string]bool{"r0-create": true, "r3-get": true})
		require.NoError(t, err)
		require.True(t, allowed)
		require.Equal(t, map[string]bool{"get": true}, received, "the rule gets only its own results, by its own IDs")
	})

	t.Run("a custom deny wins over the default rules", func(t *testing.T) {
		allowed, err := e.Allowed(map[string]bool{"r0-create": true, "r3-get": false})
		require.NoError(t, err)
		require.False(t, allowed)
	})

	t.Run("a default deny wins over a custom allow", func(t *testing.T) {
		allowed, err := e.Allowed(map[string]bool{"r0-create": false, "r3-get": true})
		require.NoError(t, err)
		require.False(t, allowed)
	})

	t.Run("a rule that does not apply adds no checks", func(t *testing.T) {
		remove := Change{Action: ActionDelete, Resource: dashboards, Name: "dash", From: observed("team")}
		e, err := rules.Evaluate(t.Context(), alice, remove)
		require.NoError(t, err)
		require.Equal(t, []authlib.BatchCheckItem{item("r0-delete", utils.VerbDelete, dashboards, "dash", "team")}, e.Checks())

		allowed, err := e.Allowed(map[string]bool{"r0-delete": true})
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
			require.Equal(t, []authlib.BatchCheckItem{item("r0-update", utils.VerbUpdate, dashboards, "dash", "team")}, e.Checks())

			allowed, err := e.Allowed(map[string]bool{"r0-update": true})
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

	allowed, err := e.Allowed(map[string]bool{})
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

	t.Run("the same ID in two rules stays unique", func(t *testing.T) {
		rules := RuleSet{staticChecksRule{checks: []authlib.BatchCheckItem{get("a")}}, staticChecksRule{checks: []authlib.BatchCheckItem{get("a")}}}
		e, err := rules.Evaluate(t.Context(), alice, create)
		require.NoError(t, err)
		require.Equal(t, []authlib.BatchCheckItem{get("r0-a"), get("r1-a")}, e.Checks())
	})

	for _, tt := range []struct {
		name   string
		checks []authlib.BatchCheckItem
	}{
		{name: "missing ID", checks: []authlib.BatchCheckItem{get("")}},
		{name: "duplicate ID within a rule", checks: []authlib.BatchCheckItem{get("a"), get("a")}},
		{name: "ID with characters OpenFGA rejects", checks: []authlib.BatchCheckItem{get("a:b")}},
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

	for name, results := range map[string]map[string]bool{
		"no results":     {},
		"unknown result": {"r0-update": true},
		"extra result":   {"r0-create": true, "r0-update": true},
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

	t.Run("rejected for verbs other than create", func(t *testing.T) {
		for _, verb := range []string{utils.VerbGet, utils.VerbUpdate, utils.VerbDelete} {
			rule := staticChecksRule{checks: []authlib.BatchCheckItem{item("kind", verb, dashboards, "", "")}}
			e, err := append(DefaultRules(), rule).Evaluate(t.Context(), alice, create)
			require.Error(t, err, verb)
			require.Nil(t, e)
		}
	})

	t.Run("accepted for create", func(t *testing.T) {
		rule := staticChecksRule{checks: []authlib.BatchCheckItem{item("kind", utils.VerbCreate, dashboards, "", "")}}
		e, err := append(DefaultRules(), rule).Evaluate(t.Context(), alice, create)
		require.NoError(t, err)
		require.Len(t, e.Checks(), 2)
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
