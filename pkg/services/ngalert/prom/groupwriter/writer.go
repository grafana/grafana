// Package groupwriter writes rule groups converted from Prometheus through the rules API. It writes
// each group's rules with their group, and a rule sequence for each group with a recording rule,
// so that the group's recording rules are evaluated before its alert rules, in one chain at the
// group's interval.
package groupwriter

import (
	"context"
	"errors"
	"fmt"

	"github.com/grafana/grafana-app-sdk/resource"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	enginerule "github.com/grafana/grafana/pkg/services/ngalert/engine/rule"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

var errRulesAPIUnavailable = errors.New("the rules API is not available")

// GroupKey identifies a converted rule group.
type GroupKey struct {
	FolderUID string
	Title     string
}

// AccessControl checks the user's permissions.
type AccessControl interface {
	HasAccessOrError(ctx context.Context, user identity.Requester, evaluator accesscontrol.Evaluator, action func() string) error
}

// Writer writes converted rule groups and their rule sequences. Everything is written with the
// identity in the context, so the caller's permissions apply.
type Writer struct {
	clients   resource.ClientGenerator
	namespace request.NamespaceMapper
	authz     AccessControl
	log       log.Logger
}

func NewWriter(clients resource.ClientGenerator, namespace request.NamespaceMapper, authz AccessControl) *Writer {
	return &Writer{
		clients:   clients,
		namespace: namespace,
		authz:     authz,
		log:       log.New("ngalert.groupwriter"),
	}
}

// SequenceUID is the name of the rule sequence of a converted group. It is stable across re-imports.
func SequenceUID(orgID int64, folderUID, group string) string {
	return enginerule.ImportedGroupSequenceUID(orgID, folderUID, group)
}

type clients struct {
	namespace string
	sequences *v1beta1.RuleSequenceClient
	rules     map[string]resource.Client
}

func (w *Writer) clientsFor(orgID int64) (*clients, error) {
	if w.clients == nil {
		return nil, errRulesAPIUnavailable
	}
	sequences, err := v1beta1.NewRuleSequenceClientFromGenerator(w.clients)
	if err != nil {
		return nil, fmt.Errorf("create rule sequence client: %w", err)
	}
	c := &clients{namespace: w.namespace(orgID), sequences: sequences, rules: make(map[string]resource.Client, len(ruleKinds))}
	for _, kind := range ruleKinds {
		client, err := w.clients.ClientFor(kind)
		if err != nil {
			return nil, fmt.Errorf("create %s client: %w", kind.Kind(), err)
		}
		c.rules[kind.Kind()] = client
	}
	return c, nil
}

// ReplaceGroups replaces each group's rules with the given ones and keeps the group's rule sequence
// in step. Every rule write is first made as a dry run, so an import that fails validation writes
// nothing. The groups are then written one after the other, and the writes are not atomic: a write
// that fails anyway leaves the groups partly written, and writing the same groups again completes them.
//
// Rule admission rejects deleting a rule that still belongs to a sequence, so rules that a group no
// longer contains are first removed from its sequence. Rules have to exist before a sequence can
// reference them, so the sequence is completed last.
func (w *Writer) ReplaceGroups(ctx context.Context, orgID int64, groups []*models.AlertRuleGroup, manager utils.ManagerProperties, message string) error {
	c, err := w.clientsFor(orgID)
	if err != nil {
		return err
	}
	for _, g := range groups {
		if err := validateUniqueUIDs(g); err != nil {
			return err
		}
	}
	for _, g := range groups {
		if err := w.dryRun(ctx, c, orgID, g, manager, message); err != nil {
			return err
		}
	}
	for _, g := range groups {
		if err := w.trimSequence(ctx, c, orgID, g); err != nil {
			return fmt.Errorf("remove dropped rules from the rule sequence of group %q: %w", g.Title, err)
		}
		if err := w.writeRules(ctx, c, orgID, g, manager, message); err != nil {
			return err
		}
		if err := w.reconcileSequence(ctx, c, orgID, g, models.ManagerPropertiesToProvenance(manager)); err != nil {
			return fmt.Errorf("write the rule sequence of group %q: %w", g.Title, err)
		}
	}
	return nil
}

// validateUniqueUIDs rejects a group that uses a UID more than once. The dry run can't catch it: each
// rule is valid on its own, and the second write would then replace the first rule.
func validateUniqueUIDs(g *models.AlertRuleGroup) error {
	seen := make(map[string]struct{}, len(g.Rules))
	for i := range g.Rules {
		uid := g.Rules[i].UID
		if _, ok := seen[uid]; ok {
			return apierrors.NewBadRequest(fmt.Sprintf("rule UID %q is used more than once in group %q", uid, g.Title))
		}
		seen[uid] = struct{}{}
	}
	return nil
}

// DeleteGroups deletes the converted rules of the groups, and the groups' rule sequences. It returns
// models.ErrAlertRuleGroupNotFound when none of the groups has a converted rule.
func (w *Writer) DeleteGroups(ctx context.Context, orgID int64, groups []GroupKey, manager utils.ManagerProperties) error {
	c, err := w.clientsFor(orgID)
	if err != nil {
		return err
	}
	found := false
	for _, g := range groups {
		rules, err := w.listRules(ctx, c, g.FolderUID)
		if err != nil {
			return err
		}
		rules = inGroup(rules, g.Title)
		toDelete := converted(rules)
		if len(rules) > 0 && len(toDelete) == 0 {
			// None of the group's rules will be deleted, so they still need their sequence.
			continue
		}
		found = found || len(toDelete) > 0
		if err := w.deleteGroup(ctx, c, orgID, g, toDelete, manager); err != nil {
			return err
		}
	}
	if !found {
		return models.ErrAlertRuleGroupNotFound
	}
	return nil
}

// DeleteFolder deletes the converted rules in the folder, and the rule sequences of their groups. It
// returns models.ErrAlertRuleGroupNotFound when the folder has no converted rule.
func (w *Writer) DeleteFolder(ctx context.Context, orgID int64, folderUID string, manager utils.ManagerProperties) error {
	c, err := w.clientsFor(orgID)
	if err != nil {
		return err
	}
	rules, err := w.listRules(ctx, c, folderUID)
	if err != nil {
		return err
	}
	rules = converted(rules)
	if len(rules) == 0 {
		return models.ErrAlertRuleGroupNotFound
	}
	var titles []string
	byGroup := map[string][]rule{}
	for _, r := range rules {
		title := r.obj.GetLabels()[v1beta1.GroupLabelKey]
		if _, ok := byGroup[title]; !ok {
			titles = append(titles, title)
		}
		byGroup[title] = append(byGroup[title], r)
	}
	for _, title := range titles {
		if err := w.deleteGroup(ctx, c, orgID, GroupKey{FolderUID: folderUID, Title: title}, byGroup[title], manager); err != nil {
			return err
		}
	}
	return nil
}

// deleteGroup deletes the group's sequence before its rules, because rule admission rejects deleting
// a rule that belongs to a sequence.
func (w *Writer) deleteGroup(ctx context.Context, c *clients, orgID int64, g GroupKey, rules []rule, manager utils.ManagerProperties) error {
	// Check every rule before deleting anything, so that a group with a rule the manager may not
	// delete keeps its sequence and all its rules.
	for _, r := range rules {
		if err := canDelete(r, manager); err != nil {
			return fmt.Errorf("delete rule %q of group %q: %w", r.obj.GetName(), g.Title, err)
		}
	}
	if len(rules) > 0 {
		if err := w.authorizeDelete(ctx, g.FolderUID); err != nil {
			return fmt.Errorf("delete rules of group %q: %w", g.Title, err)
		}
	}
	if err := deleteSequence(ctx, c, SequenceUID(orgID, g.FolderUID, g.Title)); err != nil {
		return fmt.Errorf("delete the rule sequence of group %q: %w", g.Title, err)
	}
	for _, r := range rules {
		if err := w.deleteRule(ctx, c, r, manager); err != nil {
			return fmt.Errorf("delete rule %q of group %q: %w", r.obj.GetName(), g.Title, err)
		}
	}
	return nil
}
