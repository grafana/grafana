package cascadedelete

import (
	"context"
	"errors"

	claims "github.com/grafana/authlib/types"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/storage/dbproxy/sqldriver"
	"github.com/grafana/grafana/pkg/storage/legacysql"
)

// RuleUIDLister lists the alert rules in a folder; satisfied by *rules.RuleStore.
type RuleUIDLister interface {
	ListAlertRuleUIDsInFolder(ctx context.Context, orgID int64, folderUID string) ([]string, error)
}

// FolderContentsDeleter deletes everything a folder holds in one call; satisfied by *cleaner.ContentsCleaner.
type FolderContentsDeleter interface {
	DeleteInFolder(ctx context.Context, namespace, folderUID string, user identity.Requester) error
}

// NewAlertRuleHandler deletes a folder's alert rules through contents, as one child named after the
// folder while any rule is left, so alert deletion behaves as it does outside the cascade.
//
// contents must delete nothing the rule lister does not count: a folder holding only resources this
// kind cannot see would report no children, and the cascade would release it and leave them behind.
// Another kind of content belongs in its own handler, not in this one's contents.
func NewAlertRuleHandler(rules RuleUIDLister, contents FolderContentsDeleter) KindHandler {
	h := alertRules{rules, contents}
	return KindHandler{Kind: ChildAlertRule, Lister: h, Deleter: h}
}

type alertRules struct {
	rules    RuleUIDLister
	contents FolderContentsDeleter
}

func (h alertRules) ListChildren(ctx context.Context, namespace, folderUID string, _ ChildKind, _, _ int64) ([]Child, int64, error) {
	ctx, _, orgID, err := tenantContext(ctx, namespace)
	if err != nil {
		return nil, 0, err
	}
	ctx = sqldriver.WithQueryName(ctx, "folder.cascade.alert_rules.list")
	uids, err := h.rules.ListAlertRuleUIDsInFolder(ctx, orgID, folderUID)
	if errors.Is(err, legacysql.ErrNamespaceDeleted) {
		// The stack and its database are gone, so no rule can be left behind; reporting a failure
		// would keep the folder Terminating forever. A stack that is merely unavailable (archived,
		// suspended, migrating) still fails here, because its rows can come back.
		return nil, 0, nil
	}
	if err != nil || len(uids) == 0 {
		return nil, 0, err
	}
	return []Child{{Kind: ChildAlertRule, Name: folderUID}}, 1, nil
}

// Delete writes the database as the service and does not check alert.rules:delete itself: the folders
// API verifies the requester holds it on the folder before marking the folder terminating, so a folder
// that reaches the controller is already authorized. The delete is credited to the requester when the
// pass has one, and fails like the other kinds when the requester cannot be acted as.
func (h alertRules) Delete(ctx context.Context, namespace, parentUID string, _ Child) (DeleteOutcome, error) {
	if _, err := asRequester(ctx); err != nil {
		return DeleteOutcomeDeleted, err
	}
	ctx, user, orgID, err := tenantContext(ctx, namespace)
	if err != nil {
		return DeleteOutcomeDeleted, err
	}
	ctx = sqldriver.WithQueryName(ctx, "folder.cascade.alert_rules.delete")
	user = attributedUser(ctx, orgID, namespace, user)
	ctx = folder.WithUncheckedDeleteAuthorized(ctx, orgID, user, []string{parentUID}, true)
	return DeleteOutcomeDeleted, h.contents.DeleteInFolder(ctx, namespace, parentUID, user)
}

// tenantContext targets the stack's database and acts as the service identity of its org.
func tenantContext(ctx context.Context, namespace string) (context.Context, identity.Requester, int64, error) {
	ns, err := claims.ParseNamespace(namespace)
	if err != nil {
		return ctx, nil, 0, err
	}
	ctx, user := identity.WithServiceIdentity(request.WithNamespace(ctx, namespace), ns.OrgID)
	return ctx, user, ns.OrgID, nil
}
