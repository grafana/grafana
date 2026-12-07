package authz

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

// fakeAccessClient answers BatchCheck with allow, unless result overrides an
// item, and records every request. onBatch runs at the start of every
// BatchCheck.
type fakeAccessClient struct {
	allow   func(authlib.BatchCheckItem) bool
	result  func(authlib.BatchCheckItem) (authlib.BatchCheckResult, bool)
	err     error
	onBatch func()
	batches []authlib.BatchCheckRequest
}

func (f *fakeAccessClient) Check(context.Context, authlib.AuthInfo, authlib.CheckRequest, string) (authlib.CheckResponse, error) {
	return authlib.CheckResponse{}, errors.New("not expected")
}

func (f *fakeAccessClient) Compile(context.Context, authlib.AuthInfo, authlib.ListRequest) (authlib.ItemChecker, authlib.Zookie, error) {
	return nil, nil, errors.New("not expected")
}

func (f *fakeAccessClient) BatchCheck(_ context.Context, _ authlib.AuthInfo, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
	f.batches = append(f.batches, req)
	if f.onBatch != nil {
		f.onBatch()
	}
	if err := req.Validate(); err != nil {
		return authlib.BatchCheckResponse{}, err
	}
	if f.err != nil {
		return authlib.BatchCheckResponse{}, f.err
	}
	results := make(map[string]authlib.BatchCheckResult, len(req.Checks))
	for _, check := range req.Checks {
		if f.result != nil {
			if result, ok := f.result(check); ok {
				results[check.CorrelationID] = result
			}
			continue
		}
		results[check.CorrelationID] = authlib.BatchCheckResult{Allowed: f.allow == nil || f.allow(check)}
	}
	return authlib.BatchCheckResponse{Results: results}, nil
}

// judgeErrorRule applies with no checks and fails when it judges.
type judgeErrorRule struct {
	err error
}

func (judgeErrorRule) Checks(context.Context, authlib.AuthInfo, Change) ([]authlib.BatchCheckItem, bool, error) {
	return nil, true, nil
}

func (r judgeErrorRule) Allowed(authlib.AuthInfo, Change, map[string]bool) (bool, error) {
	return false, r.err
}

// batchCheckerFunc is a BatchChecker that is not an access client.
type batchCheckerFunc func(authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error)

func (f batchCheckerFunc) BatchCheck(_ context.Context, _ authlib.AuthInfo, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
	return f(req)
}

var _ BatchChecker = authlib.AccessClient(nil)

func dashboardCreate(id, folder string) Change {
	return Change{ID: id, Action: ActionCreate, Resource: dashboards, Name: id, To: observed(folder)}
}

// allowedByID returns whether d allows each change, by change ID.
func allowedByID(d Decision) map[string]bool {
	allowed := make(map[string]bool, len(d.Results))
	for id, result := range d.Results {
		allowed[id] = result.Allowed
	}
	return allowed
}

func TestAuthorizerWithBatchChecker(t *testing.T) {
	var requests int
	client := batchCheckerFunc(func(req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
		requests++
		results := make(map[string]authlib.BatchCheckResult, len(req.Checks))
		for _, check := range req.Checks {
			results[check.CorrelationID] = authlib.BatchCheckResult{Allowed: check.Folder == "team"}
		}
		return authlib.BatchCheckResponse{Results: results}, nil
	})
	cs := ChangeSet{Namespace: "default", Changes: []Change{dashboardCreate("in-team", "team"), dashboardCreate("elsewhere", "other")}}

	decision, err := NewAuthorizer(client, nil).Decide(t.Context(), alice, cs)
	require.NoError(t, err)
	require.Equal(t, map[string]bool{"in-team": true, "elsewhere": false}, allowedByID(decision))
	require.Equal(t, 1, requests)
}

func TestAuthorizerDecide(t *testing.T) {
	client := &fakeAccessClient{allow: func(c authlib.BatchCheckItem) bool { return c.Verb != utils.VerbDelete }}
	cs := ChangeSet{Namespace: "default", Changes: []Change{
		dashboardCreate("create", "team"),
		{ID: "delete", Action: ActionDelete, Resource: dashboards, Name: "old", From: observed("other")},
		{ID: "move", Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed("a"), To: observed("b")},
	}}

	decision, err := NewAuthorizer(client, nil).Decide(t.Context(), alice, cs)
	require.NoError(t, err)
	require.Equal(t, map[string]ChangeResult{
		"create": {Allowed: true},
		"delete": {Reason: "not allowed to delete dashboards.dashboard.grafana.app"},
		"move":   {Allowed: true},
	}, decision.Results, "a deny does not stop the other decisions")
	require.NotContains(t, decision.Results["delete"].Reason, "other", "reasons do not name the folder")
}

func TestAuthorizerBatches(t *testing.T) {
	t.Run("one kind per request, in order of first appearance", func(t *testing.T) {
		client := &fakeAccessClient{}
		cs := ChangeSet{Namespace: "stacks-1", Changes: []Change{
			dashboardCreate("d1", "team"),
			{ID: "f1", Action: ActionCreate, Resource: folderResource, Name: "f1", To: observed("team")},
			dashboardCreate("d2", "team"),
		}}

		_, err := NewAuthorizer(client, nil).Decide(t.Context(), alice, cs)
		require.NoError(t, err)
		require.Len(t, client.batches, 2)
		for i, kind := range []string{"dashboards", "folders"} {
			batch := client.batches[i]
			require.Equal(t, "stacks-1", batch.Namespace)
			for _, check := range batch.Checks {
				require.Equal(t, kind, check.Resource)
				require.Empty(t, check.Subresource)
			}
		}
		require.Len(t, client.batches[0].Checks, 2)
	})

	t.Run("chunks of at most MaxBatchCheckItems", func(t *testing.T) {
		client := &fakeAccessClient{}
		changes := make([]Change, 0, authlib.MaxBatchCheckItems+1)
		for i := range authlib.MaxBatchCheckItems + 1 {
			changes = append(changes, dashboardCreate(fmt.Sprintf("d%d", i), "team"))
		}

		decision, err := NewAuthorizer(client, nil).Decide(t.Context(), alice, ChangeSet{Namespace: "default", Changes: changes})
		require.NoError(t, err)
		require.Len(t, decision.Results, authlib.MaxBatchCheckItems+1)
		require.Len(t, client.batches, 2)
		require.Len(t, client.batches[0].Checks, authlib.MaxBatchCheckItems)
		require.Len(t, client.batches[1].Checks, 1)
	})

	t.Run("correlation IDs stay short whatever the change IDs", func(t *testing.T) {
		client := &fakeAccessClient{}
		change := dashboardCreate(strings.Repeat("x", 64), "team")

		_, err := NewAuthorizer(client, nil).Decide(t.Context(), alice, ChangeSet{Namespace: "default", Changes: []Change{change}})
		require.NoError(t, err)
		for _, check := range client.batches[0].Checks {
			require.LessOrEqual(t, len(check.CorrelationID), 33, "room for a backend's own marker within 36 characters")
		}
	})
}

func TestAuthorizerCheckFailures(t *testing.T) {
	lookupErr := errors.New("permission lookup failed")
	cs := ChangeSet{Namespace: "default", Changes: []Change{
		dashboardCreate("d1", "team"),
		{ID: "f1", Action: ActionCreate, Resource: folderResource, Name: "f1", To: observed("team")},
	}}

	for _, tt := range []struct {
		name   string
		client *fakeAccessClient
	}{
		{name: "call error", client: &fakeAccessClient{err: lookupErr}},
		{name: "item error reported as denied", client: &fakeAccessClient{result: func(authlib.BatchCheckItem) (authlib.BatchCheckResult, bool) {
			return authlib.BatchCheckResult{Error: lookupErr}, true
		}}},
		{name: "item error reported as allowed", client: &fakeAccessClient{result: func(authlib.BatchCheckItem) (authlib.BatchCheckResult, bool) {
			return authlib.BatchCheckResult{Allowed: true, Error: lookupErr}, true
		}}},
		{name: "missing result", client: &fakeAccessClient{result: func(authlib.BatchCheckItem) (authlib.BatchCheckResult, bool) {
			return authlib.BatchCheckResult{}, false
		}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			decision, err := NewAuthorizer(tt.client, nil).Decide(t.Context(), alice, cs)
			require.ErrorIs(t, err, ErrCheckFailed)
			require.Nil(t, decision.Results)
			require.Len(t, tt.client.batches, 1, "later requests are not sent")

			authorized, err := NewAuthorizer(tt.client, nil).Authorize(t.Context(), alice, cs)
			require.ErrorIs(t, err, ErrCheckFailed)
			require.False(t, apierrors.IsForbidden(err))
			require.Nil(t, authorized)
		})
	}
}

func TestAuthorizerInvalidChangeSet(t *testing.T) {
	valid := dashboardCreate("d1", "team")

	for _, tt := range []struct {
		name string
		cs   ChangeSet
	}{
		{name: "missing namespace", cs: ChangeSet{Changes: []Change{valid}}},
		{name: "missing change ID", cs: ChangeSet{Namespace: "default", Changes: []Change{dashboardCreate("", "team")}}},
		{name: "duplicate change ID", cs: ChangeSet{Namespace: "default", Changes: []Change{valid, valid}}},
		{name: "invalid change", cs: ChangeSet{Namespace: "default", Changes: []Change{valid, {ID: "bad", Action: ActionCreate, Resource: dashboards, Name: "bad"}}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := &fakeAccessClient{}
			decision, err := NewAuthorizer(client, nil).Decide(t.Context(), alice, tt.cs)
			require.ErrorIs(t, err, ErrInvalidChange)
			require.Nil(t, decision.Results)
			require.Empty(t, client.batches, "nothing is checked")
		})
	}

	t.Run("rule error while judging", func(t *testing.T) {
		judgeErr := errors.New("judge failed")
		rules := append(DefaultRules(), judgeErrorRule{err: judgeErr})
		decision, err := NewAuthorizer(&fakeAccessClient{}, rules).Decide(t.Context(), alice, ChangeSet{Namespace: "default", Changes: []Change{valid}})
		require.ErrorIs(t, err, judgeErr)
		require.Nil(t, decision.Results)
	})

	t.Run("missing access client", func(t *testing.T) {
		_, err := NewAuthorizer(nil, nil).Decide(t.Context(), alice, ChangeSet{Namespace: "default", Changes: []Change{valid}})
		require.Error(t, err)
	})

	t.Run("missing requester", func(t *testing.T) {
		authorized, err := NewAuthorizer(&fakeAccessClient{}, nil).Authorize(t.Context(), nil, ChangeSet{Namespace: "default"})
		require.Error(t, err)
		require.Nil(t, authorized)
	})
}

func TestAuthorizerAuthorize(t *testing.T) {
	t.Run("every change allowed", func(t *testing.T) {
		change := dashboardCreate("d1", "team")
		change.Refs = []string{"op-1", "op-2"}
		change.To.PathFolders = []PathFolder{{Dir: "team/", ManagerIdentity: "repo"}}
		cs := ChangeSet{Namespace: "default", Changes: []Change{change}}

		authorized, err := NewAuthorizer(&fakeAccessClient{}, nil).Authorize(t.Context(), alice, cs)
		require.NoError(t, err)
		require.Equal(t, "default", authorized.Namespace())
		require.Equal(t, alice.GetUID(), authorized.RequesterUID())
		require.Equal(t, cs.Changes, authorized.Changes())

		cs.Changes[0].To.Folder = "elsewhere"
		cs.Changes[0].Refs[0] = "changed"
		cs.Changes[0].To.PathFolders[0].ManagerIdentity = "changed"
		got := authorized.Changes()
		require.Equal(t, "team", got[0].To.Folder, "the sealed set keeps its own copy")
		require.Equal(t, []string{"op-1", "op-2"}, got[0].Refs)
		require.Equal(t, []PathFolder{{Dir: "team/", ManagerIdentity: "repo"}}, got[0].To.PathFolders)

		got[0].To.Folder = "elsewhere"
		got[0].To.PathFolders[0].ManagerIdentity = "changed"
		require.Equal(t, "team", authorized.Changes()[0].To.Folder)
		require.Equal(t, "repo", authorized.Changes()[0].To.PathFolders[0].ManagerIdentity)
	})

	t.Run("the sealed set is the checked set", func(t *testing.T) {
		cs := ChangeSet{Namespace: "default", Changes: []Change{dashboardCreate("d1", "team")}}
		client := &fakeAccessClient{onBatch: func() { cs.Changes[0].To.Folder = "elsewhere" }}

		authorized, err := NewAuthorizer(client, nil).Authorize(t.Context(), alice, cs)
		require.NoError(t, err)
		require.Len(t, client.batches, 1)
		for _, check := range client.batches[0].Checks {
			require.Equal(t, "team", check.Folder)
		}
		require.Equal(t, "elsewhere", cs.Changes[0].To.Folder, "the caller changed its set during the check")
		require.Equal(t, "team", authorized.Changes()[0].To.Folder)
	})

	t.Run("one denied change rejects the set", func(t *testing.T) {
		client := &fakeAccessClient{allow: func(c authlib.BatchCheckItem) bool { return c.Resource != "folders" }}
		cs := ChangeSet{Namespace: "default", Changes: []Change{
			dashboardCreate("d1", "team"),
			{ID: "f1", Action: ActionCreate, Resource: folderResource, Name: "f1", To: observed("secret-parent")},
		}}

		authorized, err := NewAuthorizer(client, nil).Authorize(t.Context(), alice, cs)
		require.Nil(t, authorized)
		require.True(t, apierrors.IsForbidden(err))
		require.Contains(t, err.Error(), "not allowed to create folders.folder.grafana.app")
		require.NotContains(t, err.Error(), "secret-parent", "the error does not name the folder")
	})

	t.Run("empty change set", func(t *testing.T) {
		client := &fakeAccessClient{}
		authorized, err := NewAuthorizer(client, nil).Authorize(t.Context(), alice, ChangeSet{Namespace: "default"})
		require.NoError(t, err)
		require.Empty(t, authorized.Changes())
		require.Empty(t, client.batches)
	})

	t.Run("custom rules", func(t *testing.T) {
		rules := append(DefaultRules(), requesterRule{deniedUID: bob.GetUID()})
		cs := ChangeSet{Namespace: "default", Changes: []Change{dashboardCreate("d1", "team")}}

		_, err := NewAuthorizer(&fakeAccessClient{}, rules).Authorize(t.Context(), alice, cs)
		require.NoError(t, err)
		_, err = NewAuthorizer(&fakeAccessClient{}, rules).Authorize(t.Context(), bob, cs)
		require.True(t, apierrors.IsForbidden(err))
	})
}

func TestAuthorizerCreatesInAFolderOfTheSameSet(t *testing.T) {
	client := &fakeAccessClient{allow: func(c authlib.BatchCheckItem) bool {
		return c.Verb == utils.VerbCreate && c.Folder == "team"
	}}
	cs := ChangeSet{Namespace: "default", Changes: []Change{
		{ID: "folder", Action: ActionCreate, Resource: folderResource, Name: "new", To: observed("team")},
		{ID: "dashboard", Action: ActionCreate, Resource: dashboards, Name: "dash", To: ancestor("team")},
	}}

	authorized, err := NewAuthorizer(client, nil).Authorize(t.Context(), alice, cs)
	require.NoError(t, err)
	require.Len(t, authorized.Changes(), 2)
	for _, batch := range client.batches {
		for _, check := range batch.Checks {
			require.Equal(t, "team", check.Folder)
		}
	}
}

func TestAuthorizerDestinationsInAFolderThatDoesNotExistYet(t *testing.T) {
	cs := ChangeSet{Namespace: "default", Changes: []Change{
		{ID: "create", Action: ActionCreate, Resource: dashboards, Name: "new", To: ancestor("team")},
		{ID: "update", Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed("team"), To: ancestor("team")},
	}}

	for _, canCreate := range []bool{true, false} {
		client := &fakeAccessClient{allow: func(c authlib.BatchCheckItem) bool {
			return c.Verb != utils.VerbCreate || canCreate
		}}
		decision, err := NewAuthorizer(client, nil).Decide(t.Context(), alice, cs)
		require.NoError(t, err)
		require.Equal(t, map[string]bool{"create": canCreate, "update": canCreate}, allowedByID(decision), "the update is a move with no folder create in the set")

		var checks []authlib.BatchCheckItem
		for _, batch := range client.batches {
			checks = append(checks, batch.Checks...)
		}
		require.Len(t, checks, 3, "create; update and create of the move")
		for _, check := range checks {
			require.Equal(t, "team", check.Folder)
		}
	}
}

func TestAuthorizerCreatesInARootFolderOfTheSameSet(t *testing.T) {
	cs := ChangeSet{Namespace: "default", Changes: []Change{
		{ID: "folder", Action: ActionCreate, Resource: folderResource, Name: "new", To: observed("")},
		{ID: "subfolder", Action: ActionCreate, Resource: folderResource, Name: "child", To: ancestor("")},
		{ID: "dashboard", Action: ActionCreate, Resource: dashboards, Name: "dash", To: ancestor("")},
	}}

	for _, canCreateDashboards := range []bool{true, false} {
		client := &fakeAccessClient{allow: func(c authlib.BatchCheckItem) bool {
			return c.Verb == utils.VerbCreate && c.Folder == "" && (c.Resource == folderResource.Resource || canCreateDashboards)
		}}
		decision, err := NewAuthorizer(client, nil).Decide(t.Context(), alice, cs)
		require.NoError(t, err)
		require.Equal(t, map[string]bool{"folder": true, "subfolder": true, "dashboard": canCreateDashboards}, allowedByID(decision))
		for _, batch := range client.batches {
			for _, check := range batch.Checks {
				require.Equal(t, utils.VerbCreate, check.Verb)
				require.Empty(t, check.Folder)
				require.Empty(t, check.Name)
			}
		}
	}
}

func TestAuthorizerMovesIntoAFolderOfTheSameSet(t *testing.T) {
	cs := ChangeSet{Namespace: "default", Changes: []Change{
		{ID: "folder", Action: ActionCreate, Resource: folderResource, Name: "new", To: observed("team")},
		{ID: "dashboard", Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed("team"), To: ancestor("team")},
	}}

	for _, canCreate := range []bool{true, false} {
		client := &fakeAccessClient{allow: func(c authlib.BatchCheckItem) bool {
			return c.Resource == folderResource.Resource || c.Verb == utils.VerbUpdate || canCreate
		}}
		decision, err := NewAuthorizer(client, nil).Decide(t.Context(), alice, cs)
		require.NoError(t, err)
		require.Equal(t, map[string]bool{"folder": true, "dashboard": canCreate}, allowedByID(decision))
	}
}

func TestAuthorizerMovesAFolderIntoAFolderOfTheSameSet(t *testing.T) {
	cs := ChangeSet{Namespace: "default", Changes: []Change{
		{ID: "new", Action: ActionCreate, Resource: folderResource, Name: "new", To: observed("team")},
		{ID: "child", Action: ActionUpdate, Resource: folderResource, Name: "child", From: observed("team"), To: ancestor("team")},
	}}

	for _, canCreateChild := range []bool{true, false} {
		client := &fakeAccessClient{allow: func(c authlib.BatchCheckItem) bool {
			return c.Verb != utils.VerbCreate || c.Name != "child" || canCreateChild
		}}
		decision, err := NewAuthorizer(client, nil).Decide(t.Context(), alice, cs)
		require.NoError(t, err)
		require.Equal(t, map[string]bool{"new": true, "child": canCreateChild}, allowedByID(decision))

		require.Len(t, client.batches, 1)
		checks := client.batches[0].Checks
		require.Len(t, checks, 1+2+1+2*len(tierVerbs), "create of new, storage move checks, folder move checks")
		for _, check := range checks {
			require.Equal(t, "team", check.Folder)
		}
	}
}

func TestAuthorizerK6Folder(t *testing.T) {
	cs := ChangeSet{Namespace: "default", Changes: []Change{
		{ID: "k6", Action: ActionUpdate, Resource: folderResource, Name: k6FolderUID, From: observed(""), To: observed("")},
		{ID: "inside", Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed(k6FolderUID), To: observed(k6FolderUID)},
		{ID: "elsewhere", Action: ActionUpdate, Resource: dashboards, Name: "dash", From: observed("team"), To: observed("team")},
	}}
	sentK6 := func(client *fakeAccessClient) bool {
		for _, batch := range client.batches {
			for _, check := range batch.Checks {
				if check.Name == k6FolderUID || check.Folder == k6FolderUID {
					return true
				}
			}
		}
		return false
	}

	t.Run("user", func(t *testing.T) {
		client := &fakeAccessClient{allow: func(authlib.BatchCheckItem) bool { return true }}
		decision, err := NewAuthorizer(client, nil).Decide(t.Context(), alice, cs)
		require.NoError(t, err)
		require.Equal(t, map[string]bool{"k6": false, "inside": false, "elsewhere": true}, allowedByID(decision))
		require.False(t, sentK6(client), "checks on the k6 folder are not sent")
	})

	for name, typ := range map[string]authlib.IdentityType{
		"service account": authlib.TypeServiceAccount,
		"access policy":   authlib.TypeAccessPolicy,
	} {
		t.Run(name, func(t *testing.T) {
			client := &fakeAccessClient{allow: func(authlib.BatchCheckItem) bool { return true }}
			requester := &identity.StaticRequester{Type: typ, UserUID: "caller"}
			decision, err := NewAuthorizer(client, nil).Decide(t.Context(), requester, cs)
			require.NoError(t, err)
			require.Equal(t, map[string]bool{"k6": true, "inside": true, "elsewhere": true}, allowedByID(decision))
			require.True(t, sentK6(client), "checks on the k6 folder are sent")
		})
	}
}

func TestAuthorizerK6FolderCreate(t *testing.T) {
	cs := ChangeSet{Namespace: "default", Changes: []Change{
		{ID: "k6", Action: ActionCreate, Resource: folderResource, Name: k6FolderUID, To: observed("")},
		{ID: "subfolder", Action: ActionCreate, Resource: folderResource, Name: "child", To: ancestor("")},
		{ID: "dashboard", Action: ActionCreate, Resource: dashboards, Name: "dash", To: ancestor("")},
	}}
	sentChecks := func(client *fakeAccessClient) int {
		n := 0
		for _, batch := range client.batches {
			n += len(batch.Checks)
		}
		return n
	}

	t.Run("user", func(t *testing.T) {
		client := &fakeAccessClient{allow: func(authlib.BatchCheckItem) bool { return true }}
		decision, err := NewAuthorizer(client, nil).Decide(t.Context(), alice, cs)
		require.NoError(t, err)
		require.Equal(t, map[string]bool{"k6": false, "subfolder": true, "dashboard": true}, allowedByID(decision))
		require.Equal(t, 2, sentChecks(client), "the create of the k6 folder is not sent")

		_, err = NewAuthorizer(client, nil).Authorize(t.Context(), alice, cs)
		require.True(t, apierrors.IsForbidden(err))
	})

	for name, typ := range map[string]authlib.IdentityType{
		"service account": authlib.TypeServiceAccount,
		"access policy":   authlib.TypeAccessPolicy,
	} {
		t.Run(name, func(t *testing.T) {
			client := &fakeAccessClient{allow: func(authlib.BatchCheckItem) bool { return true }}
			requester := &identity.StaticRequester{Type: typ, UserUID: "caller"}
			decision, err := NewAuthorizer(client, nil).Decide(t.Context(), requester, cs)
			require.NoError(t, err)
			require.Equal(t, map[string]bool{"k6": true, "subfolder": true, "dashboard": true}, allowedByID(decision))
			require.Equal(t, 3, sentChecks(client))
		})
	}
}
