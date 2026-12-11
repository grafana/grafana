package cascadedelete

import (
	"context"
	"errors"
	"fmt"
	"testing"

	authnlib "github.com/grafana/authlib/authn"
	claims "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/storage/dbproxy/sqldriver"
	"github.com/grafana/grafana/pkg/storage/legacysql"
)

type fakeRules struct {
	uids      []string
	err       error
	ns        string
	orgID     int64
	queryName string
}

func (f *fakeRules) ListAlertRuleUIDsInFolder(ctx context.Context, orgID int64, _ string) ([]string, error) {
	f.ns, _ = request.NamespaceFrom(ctx)
	f.orgID = orgID
	f.queryName = sqldriver.QueryName(ctx)
	return f.uids, f.err
}

type fakeContents struct {
	ns, folder, queryName string
	authorized            error
	user                  identity.Requester
}

func (f *fakeContents) DeleteInFolder(ctx context.Context, namespace, folderUID string, user identity.Requester) error {
	f.ns, f.folder = namespace, folderUID
	f.queryName = sqldriver.QueryName(ctx)
	f.user = user
	f.authorized = folder.RequireUncheckedDeleteAuthorized(ctx, 1, user, []string{folderUID})
	return nil
}

func TestAlertRuleHandler_ListsOneChildWhileTheFolderHasRules(t *testing.T) {
	rules := &fakeRules{uids: []string{"r1", "r2"}}
	h := NewAlertRuleHandler(rules, &fakeContents{})
	require.Equal(t, ChildAlertRule, h.Kind)

	got, total, err := h.Lister.ListChildren(t.Context(), "stacks-7", "a", ChildAlertRule, 0, 10)
	require.NoError(t, err)
	require.Equal(t, []Child{{Kind: ChildAlertRule, Name: "a"}}, got)
	require.Equal(t, int64(1), total)
	require.Equal(t, "stacks-7", rules.ns, "the stack's namespace selects the database")
	require.Equal(t, int64(1), rules.orgID)
	require.Equal(t, "folder.cascade.alert_rules.list", rules.queryName)

	rules.uids = nil
	got, total, err = h.Lister.ListChildren(t.Context(), "stacks-7", "a", ChildAlertRule, 0, 10)
	require.NoError(t, err)
	require.Empty(t, got)
	require.Zero(t, total)
}

func TestAlertRuleHandler_DeletesThroughTheUncheckedCleaner(t *testing.T) {
	contents := &fakeContents{}
	h := NewAlertRuleHandler(&fakeRules{}, contents)

	out, err := h.Deleter.Delete(t.Context(), "stacks-7", "a", Child{Kind: ChildAlertRule, Name: "a"})
	require.NoError(t, err)
	require.Equal(t, DeleteOutcomeDeleted, out)
	require.Equal(t, "stacks-7", contents.ns)
	require.Equal(t, "a", contents.folder)
	require.Equal(t, "folder.cascade.alert_rules.delete", contents.queryName)
	require.NoError(t, contents.authorized, "the delete is marked as authorized for this folder")
}

func TestAlertRuleHandler_CreditsTheRequesterWhenTheReconcileHasOne(t *testing.T) {
	t.Run("the requester", func(t *testing.T) {
		contents := &fakeContents{}
		h := NewAlertRuleHandler(&fakeRules{}, contents)
		subject := &authnlib.TokenExchangeSubject{Sub: "user:42", Identifier: "user-uid", Type: "user", Namespace: "stacks-1"}
		ctx := withRequester(t.Context(), subject, (&taggingActAs{}).actAs)

		_, err := h.Deleter.Delete(ctx, "stacks-1", "a", Child{Kind: ChildAlertRule, Name: "a"})
		require.NoError(t, err)
		require.Equal(t, "user-uid", contents.user.GetIdentifier())
		id, err := contents.user.GetInternalID()
		require.NoError(t, err)
		require.Equal(t, int64(42), id)
		require.Equal(t, "stacks-1", contents.user.GetNamespace())
		require.NoError(t, contents.authorized, "the authorization marker names the same identity")
	})

	t.Run("nothing when the requester cannot be acted as", func(t *testing.T) {
		contents := &fakeContents{}
		h := NewAlertRuleHandler(&fakeRules{}, contents)
		subject := &authnlib.TokenExchangeSubject{Sub: "user:42", Identifier: "user-uid", Type: "user", Namespace: "stacks-1"}
		boom := errors.New("user not found")
		ctx := withRequester(t.Context(), subject, (&taggingActAs{err: boom}).actAs)

		_, err := h.Deleter.Delete(ctx, "stacks-1", "a", Child{Kind: ChildAlertRule, Name: "a"})
		require.ErrorIs(t, err, boom)
		require.Nil(t, contents.user, "the rules are kept, as the other kinds are")
	})

	t.Run("the service without one", func(t *testing.T) {
		contents := &fakeContents{}
		h := NewAlertRuleHandler(&fakeRules{}, contents)

		_, err := h.Deleter.Delete(t.Context(), "stacks-1", "a", Child{Kind: ChildAlertRule, Name: "a"})
		require.NoError(t, err)
		require.True(t, contents.user.IsIdentityType(claims.TypeAccessPolicy))
	})
}

func TestAlertRuleHandler_RejectsAnInvalidNamespace(t *testing.T) {
	h := NewAlertRuleHandler(&fakeRules{}, &fakeContents{})
	_, _, err := h.Lister.ListChildren(t.Context(), "stacks-x", "a", ChildAlertRule, 0, 10)
	require.Error(t, err)
}

// A deleted stack has no database left to hold rules, so the folder must still be released. A stack
// that is only unavailable must keep failing: the two arrive as sentinels that wrap each other, and
// the enterprise provider returns them wrapped, so both halves are asserted together.
func TestAlertRuleHandler_SeparatesADeletedStackFromAnUnavailableOne(t *testing.T) {
	t.Run("deleted reports no children", func(t *testing.T) {
		rules := &fakeRules{err: fmt.Errorf("resolve stack: %w", legacysql.ErrNamespaceDeleted)}
		h := NewAlertRuleHandler(rules, &fakeContents{})

		got, total, err := h.Lister.ListChildren(t.Context(), "stacks-7", "a", ChildAlertRule, 0, 10)
		require.NoError(t, err, "a failure here would strand the folder in Terminating")
		require.Empty(t, got)
		require.Zero(t, total)
	})

	t.Run("unavailable keeps failing", func(t *testing.T) {
		rules := &fakeRules{err: fmt.Errorf("resolve stack: %w", legacysql.ErrNamespaceNotFound)}
		h := NewAlertRuleHandler(rules, &fakeContents{})

		_, _, err := h.Lister.ListChildren(t.Context(), "stacks-7", "a", ChildAlertRule, 0, 10)
		require.ErrorIs(t, err, legacysql.ErrNamespaceNotFound, "its rules can come back, so it must be retried")
	})
}
