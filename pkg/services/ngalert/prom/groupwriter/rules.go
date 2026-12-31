package groupwriter

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/grafana/grafana-app-sdk/resource"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	k8svalidation "k8s.io/apimachinery/pkg/util/validation"

	"github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/errutil"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	folders "github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/prom"
	"github.com/grafana/grafana/pkg/services/ngalert/provisioning/validation"
	"github.com/grafana/grafana/pkg/services/ngalert/rules/legacy"
)

var ruleKinds = []resource.Kind{v1beta1.AlertRuleKind(), v1beta1.RecordingRuleKind()}

var errProvenanceMismatch = errutil.NewBase(errutil.StatusConflict, "alerting.provenanceMismatch").MustTemplate(
	"cannot {{ .Public.Operation }} with provided provenance '{{ .Public.ProvidedProvenance }}', needs '{{ .Public.StoredProvenance }}'",
	errutil.WithPublic("cannot {{ .Public.Operation }} with provided provenance '{{ .Public.ProvidedProvenance }}', needs '{{ .Public.StoredProvenance }}'"),
)

// The labels and annotations that a converted rule's writer sets. Two rules that agree on these and
// on the spec are the same, and the rule isn't written again.
var (
	ownedLabels      = []string{v1beta1.GroupLabelKey, v1beta1.GroupIndexLabelKey, v1beta1.FolderLabelKey}
	ownedAnnotations = []string{
		v1beta1.FolderAnnotationKey,
		v1beta1.ProvenanceStatusAnnotationKey,
		v1beta1.PrometheusRuleDefinitionAnnotationKey,
		utils.AnnoKeyManagerKind,
		utils.AnnoKeyManagerIdentity,
	}
)

// rule is an AlertRule or a RecordingRule.
type rule struct {
	kind resource.Kind
	obj  resource.Object
}

func (r rule) id(namespace string) resource.Identifier {
	return resource.Identifier{Namespace: namespace, Name: r.obj.GetName()}
}

// listRules returns the rules of both kinds in the folder.
func (w *Writer) listRules(ctx context.Context, c *clients, folderUID string) ([]rule, error) {
	opts := resource.ListOptions{}
	// A folder UID isn't always a valid label value, and then the rules are filtered here instead.
	if len(k8svalidation.IsValidLabelValue(folderUID)) == 0 {
		opts.LabelFilters = []string{v1beta1.FolderLabelKey + "=" + folderUID}
	}
	var result []rule
	for _, kind := range ruleKinds {
		client := c.rules[kind.Kind()]
		for {
			list, err := client.List(ctx, c.namespace, opts)
			if err != nil {
				return nil, fmt.Errorf("list %s objects: %w", kind.Kind(), err)
			}
			for _, obj := range list.GetItems() {
				if obj.GetAnnotations()[v1beta1.FolderAnnotationKey] == folderUID {
					result = append(result, rule{kind: kind, obj: obj})
				}
			}
			if list.GetContinue() == "" {
				break
			}
			opts.Continue = list.GetContinue()
		}
		opts.Continue = ""
	}
	return result, nil
}

// inGroup filters by the group label rather than a label selector, because a group name isn't
// always a valid label value.
func inGroup(rules []rule, title string) []rule {
	var result []rule
	for _, r := range rules {
		if r.obj.GetLabels()[v1beta1.GroupLabelKey] == title {
			result = append(result, r)
		}
	}
	return result
}

// converted returns the rules that carry their Prometheus definition.
func converted(rules []rule) []rule {
	var result []rule
	for _, r := range rules {
		if r.obj.GetAnnotations()[v1beta1.PrometheusRuleDefinitionAnnotationKey] != "" {
			result = append(result, r)
		}
	}
	return result
}

// changes are the rule writes that make a group's rules match an import.
type changes struct {
	deletes []rule
	updates []ruleUpdate
	creates []rule
}

type ruleUpdate struct {
	existing resource.Object
	desired  rule
}

// changesFor works out the rule writes that make the group's rules match g.
func (w *Writer) changesFor(ctx context.Context, c *clients, orgID int64, g *models.AlertRuleGroup, manager utils.ManagerProperties, message string) (*changes, error) {
	existing, err := w.listRules(ctx, c, g.FolderUID)
	if err != nil {
		return nil, err
	}
	existing = inGroup(existing, g.Title)
	desired, err := w.desiredRules(orgID, g, manager, message)
	if err != nil {
		return nil, err
	}

	wanted := make(map[string]rule, len(desired))
	for _, d := range desired {
		wanted[d.obj.GetName()] = d
	}
	result := &changes{}
	current := make(map[string]rule, len(existing))
	for _, e := range existing {
		// A rule whose kind changed is deleted and created again as the other kind.
		if d, ok := wanted[e.obj.GetName()]; ok && d.kind.Kind() == e.kind.Kind() {
			current[e.obj.GetName()] = e
			continue
		}
		result.deletes = append(result.deletes, e)
	}
	for _, d := range desired {
		e, ok := current[d.obj.GetName()]
		switch {
		case !ok:
			result.creates = append(result.creates, d)
		case !same(e.obj, d.obj):
			result.updates = append(result.updates, ruleUpdate{existing: e.obj, desired: d})
		}
	}
	return result, nil
}

// dryRun checks the group's rule writes without making them, so that an import that would fail
// part-way writes nothing. Admission and storage validate each write, as they will for the real one.
func (w *Writer) dryRun(ctx context.Context, c *clients, orgID int64, g *models.AlertRuleGroup, manager utils.ManagerProperties, message string) error {
	ch, err := w.changesFor(ctx, c, orgID, g, manager, message)
	if err != nil {
		return err
	}
	deleted := make(map[string]bool, len(ch.deletes))
	for _, e := range ch.deletes {
		if err := canDelete(e, manager); err != nil {
			return fmt.Errorf("delete rule %q of group %q: %w", e.obj.GetName(), g.Title, err)
		}
		deleted[e.obj.GetName()] = true
	}
	if len(ch.deletes) > 0 {
		if err := w.authorizeDelete(ctx, g.FolderUID); err != nil {
			return fmt.Errorf("delete rules of group %q: %w", g.Title, err)
		}
	}
	for _, u := range ch.updates {
		if err := update(ctx, c, u.existing, u.desired, true); err != nil {
			return fmt.Errorf("update rule %q of group %q: %w", u.desired.obj.GetName(), g.Title, err)
		}
	}
	for _, d := range ch.creates {
		// A rule that changes kind keeps its UID, which the other kind holds until the rule is deleted.
		// Both kinds share UIDs, so the create is checked under a stand-in UID.
		if deleted[d.obj.GetName()] {
			d = standIn(d)
		}
		err := w.create(ctx, c, orgID, d, true)
		if apierrors.IsForbidden(err) {
			err = w.dryRunFolderMove(ctx, c, orgID, d, manager, err)
		}
		if err != nil {
			return fmt.Errorf("create rule %q of group %q: %w", d.obj.GetName(), g.Title, err)
		}
	}
	return nil
}

// standIn returns a copy of the rule with a UID that isn't in use.
func standIn(r rule) rule {
	r.obj = r.obj.Copy()
	r.obj.SetName(prom.StableUUID("dry-run|" + r.obj.GetName()).String())
	return r
}

// dryRunFolderMove checks a rule that moves here from another folder. Admission rejects moving it while
// it belongs to a sequence, but the real write first releases it from its old group's sequence. The rule
// is then checked as a delete from the old folder and a create in the new one. For any other rule it
// returns rejected, the error from the plain dry run.
func (w *Writer) dryRunFolderMove(ctx context.Context, c *clients, orgID int64, d rule, manager utils.ManagerProperties, rejected error) error {
	existing, err := c.rules[d.kind.Kind()].Get(ctx, d.id(c.namespace))
	if err != nil {
		return rejected
	}
	oldGroup := groupOf(existing)
	if oldGroup.FolderUID == groupOf(d.obj).FolderUID {
		return rejected
	}
	if seq, err := getSequence(ctx, c, orgID, oldGroup); err != nil || !hasMember(seq, d.obj.GetName()) {
		return rejected
	}
	if err := canDelete(rule{kind: d.kind, obj: existing}, manager); err != nil {
		return err
	}
	if err := w.authorizeDelete(ctx, oldGroup.FolderUID); err != nil {
		return err
	}
	return w.create(ctx, c, orgID, standIn(d), true)
}

// authorizeDelete checks that the user may delete rules in the folder. Storage checks it again for each
// delete, but by then the rules have left the group's sequence. A user who can write all rules doesn't
// need access to the folder, as in storage.
func (w *Writer) authorizeDelete(ctx context.Context, folderUID string) error {
	user, err := identity.GetRequester(ctx)
	if err != nil {
		return err
	}
	return w.authz.HasAccessOrError(ctx, user, accesscontrol.EvalAny(
		accesscontrol.EvalPermission(accesscontrol.ActionAlertingProvisioningWrite),
		accesscontrol.EvalPermission(accesscontrol.ActionAlertingRulesProvisioningWrite),
		accesscontrol.EvalPermission(accesscontrol.ActionAlertingRuleDelete, folders.ScopeFoldersProvider.GetResourceScopeUID(folderUID)),
	), func() string {
		return fmt.Sprintf("delete alert rules that belong to folder %s", folderUID)
	})
}

// writeRules makes the group's rules match g. Deletes go first, then updates, then creates.
func (w *Writer) writeRules(ctx context.Context, c *clients, orgID int64, g *models.AlertRuleGroup, manager utils.ManagerProperties, message string) error {
	ch, err := w.changesFor(ctx, c, orgID, g, manager, message)
	if err != nil {
		return err
	}
	for _, e := range ch.deletes {
		if err := w.deleteRule(ctx, c, e, manager); err != nil {
			return fmt.Errorf("delete rule %q of group %q: %w", e.obj.GetName(), g.Title, err)
		}
	}
	for _, u := range ch.updates {
		if err := update(ctx, c, u.existing, u.desired, false); err != nil {
			return fmt.Errorf("update rule %q of group %q: %w", u.desired.obj.GetName(), g.Title, err)
		}
	}
	for _, d := range ch.creates {
		if err := w.create(ctx, c, orgID, d, false); err != nil {
			return fmt.Errorf("create rule %q of group %q: %w", d.obj.GetName(), g.Title, err)
		}
	}
	return nil
}

// desiredRules returns the group's rules as objects that carry the group, and the message for the
// rule versions that writing them creates. The message isn't compared, so it doesn't make an unchanged
// rule be written.
func (w *Writer) desiredRules(orgID int64, g *models.AlertRuleGroup, manager utils.ManagerProperties, message string) ([]rule, error) {
	result := make([]rule, 0, len(g.Rules))
	for i := range g.Rules {
		r := g.Rules[i]
		r.OrgID = orgID
		r.NamespaceUID = g.FolderUID
		r.RuleGroup = g.Title
		r.RuleGroupIndex = i
		r.IntervalSeconds = g.Interval

		var (
			obj  resource.Object
			kind resource.Kind
			err  error
		)
		if r.Type() == models.RuleTypeRecording {
			kind = v1beta1.RecordingRuleKind()
			obj, err = legacy.RecordingRuleToK8s(orgID, &r, manager, w.namespace)
		} else {
			kind = v1beta1.AlertRuleKind()
			obj, err = legacy.AlertRuleToK8s(orgID, &r, manager, w.namespace)
		}
		if err != nil {
			return nil, fmt.Errorf("convert rule %q: %w", r.UID, err)
		}
		obj.SetResourceVersion("")
		obj.SetUID("")
		obj.SetGeneration(0)
		annotations := obj.GetAnnotations()
		if annotations == nil {
			annotations = map[string]string{}
		}
		annotations[v1beta1.AllowGroupWritesAnnotationKey] = "true"
		if message != "" {
			annotations[utils.AnnoKeyMessage] = message
		}
		obj.SetAnnotations(annotations)
		result = append(result, rule{kind: kind, obj: obj})
	}
	return result, nil
}

func same(existing, desired resource.Object) bool {
	for _, key := range ownedLabels {
		if existing.GetLabels()[key] != desired.GetLabels()[key] {
			return false
		}
	}
	for _, key := range ownedAnnotations {
		if existing.GetAnnotations()[key] != desired.GetAnnotations()[key] {
			return false
		}
	}
	return sameJSON(existing.GetSpec(), desired.GetSpec())
}

// sameJSON compares a and b as decoded JSON, because storage doesn't keep a query model's formatting.
func sameJSON(a, b any) bool {
	var decoded [2]any
	for i, v := range []any{a, b} {
		data, err := json.Marshal(v)
		if err != nil || json.Unmarshal(data, &decoded[i]) != nil {
			return false
		}
	}
	return reflect.DeepEqual(decoded[0], decoded[1])
}

func update(ctx context.Context, c *clients, existing resource.Object, d rule, dryRun bool) error {
	d.obj.SetResourceVersion(existing.GetResourceVersion())
	d.obj.SetUID(existing.GetUID())
	_, err := c.rules[d.kind.Kind()].Update(ctx, d.id(c.namespace), d.obj, resource.UpdateOptions{ResourceVersion: existing.GetResourceVersion(), DryRun: dryRun})
	return err
}

// create creates the rule. A rule with the same UID can already exist in another group, when its UID
// is set explicitly rather than derived from its position, and is then moved into this group. Its old
// group may not be in the import, so the rule is released from that group's sequence here.
func (w *Writer) create(ctx context.Context, c *clients, orgID int64, d rule, dryRun bool) error {
	client := c.rules[d.kind.Kind()]
	_, err := client.Create(ctx, d.id(c.namespace), d.obj, resource.CreateOptions{DryRun: dryRun})
	if !apierrors.IsAlreadyExists(err) && !apierrors.IsConflict(err) {
		return err
	}
	existing, getErr := client.Get(ctx, d.id(c.namespace))
	if getErr != nil {
		if !apierrors.IsNotFound(getErr) {
			w.log.FromContext(ctx).Warn("Failed to look up the rule that already has the UID", "rule_uid", d.obj.GetName(), "kind", d.kind.Kind(), "error", getErr)
		}
		return err
	}
	if !dryRun {
		oldGroup := groupOf(existing)
		if err := releaseRule(ctx, c, orgID, oldGroup, d.obj.GetName()); err != nil {
			return fmt.Errorf("remove the rule from the rule sequence of group %q: %w", oldGroup.Title, err)
		}
	}
	return update(ctx, c, existing, d, dryRun)
}

// deleteRule deletes the rule if the manager may delete it. Deleting through the rules API checks
// the rule against its own stored manager, so the check against the converting manager is made here.
func (w *Writer) deleteRule(ctx context.Context, c *clients, r rule, manager utils.ManagerProperties) error {
	if err := canDelete(r, manager); err != nil {
		return err
	}
	err := c.rules[r.kind.Kind()].Delete(ctx, r.id(c.namespace), resource.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

// canDelete reports whether manager may delete the rule.
func canDelete(r rule, manager utils.ManagerProperties) error {
	stored, err := storedManager(r.obj)
	if err != nil {
		return err
	}
	if !validation.CanUpdateManagerInRuleGroup(stored, manager) {
		return errProvenanceMismatch.Build(errutil.TemplateData{
			Public: map[string]any{
				"ProvidedProvenance": manager.Kind,
				"StoredProvenance":   stored.Kind,
				"Operation":          "delete",
			},
		})
	}
	return nil
}

// storedManager reads the manager the rule was written by, the way the rules API reads it on write.
func storedManager(obj resource.Object) (utils.ManagerProperties, error) {
	meta, err := utils.MetaAccessor(obj)
	if err != nil {
		return utils.ManagerProperties{}, err
	}
	if mp, ok := meta.GetManagerProperties(); ok {
		return mp, nil
	}
	return models.ProvenanceToManagerProperties(models.Provenance(obj.GetAnnotations()[v1beta1.ProvenanceStatusAnnotationKey])), nil
}
