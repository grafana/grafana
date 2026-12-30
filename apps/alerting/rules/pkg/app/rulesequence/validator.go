package rulesequence

import (
	"context"
	"fmt"
	"reflect"
	"slices"

	model "github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v1beta1"
	"github.com/grafana/grafana/apps/alerting/rules/pkg/app/config"
	"github.com/grafana/grafana/apps/alerting/rules/pkg/app/util"
	"github.com/grafana/grafana/apps/alerting/rules/pkg/app/validation"
)

func ValidateWrite(cfg config.RuntimeConfig) validation.ValidateFunc[*model.RuleSequence] {
	return func(ctx context.Context, req validation.Request[*model.RuleSequence]) error {
		r := req.Object

		// Once deletion has started, finalizers are removed with a write that keeps the spec. By then
		// the referenced rules or the folder may already be gone, and rejecting that write would keep
		// the sequence from ever being deleted.
		if r.GetDeletionTimestamp() != nil && req.OldObject != nil && reflect.DeepEqual(r.Spec, req.OldObject.Spec) {
			return nil
		}

		sourceProv := r.GetProvenanceStatus()
		if !slices.Contains(model.AcceptedProvenanceStatuses, sourceProv) {
			return fmt.Errorf("invalid provenance status: %s", sourceProv)
		}
		// Note: validateGroupLabels is not called here because RuleSequences
		// are not grouped: they are the grouping mechanism themselves. Group
		// labels (grafana.com/group, grafana.com/group-index) are not applicable.
		if err := util.ValidateInterval(cfg.BaseEvaluationInterval, &r.Spec.Trigger.Interval); err != nil {
			return err
		}

		if len(r.Spec.RecordingRules) == 0 {
			return fmt.Errorf("rule sequence requires at least one recording rule")
		}

		folderUID, err := validateFolder(ctx, cfg, r)
		if err != nil {
			return err
		}
		return validateMembers(ctx, cfg, r, folderUID)
	}
}

// validateFolder checks that the sequence is placed in an existing folder and
// returns that folder's UID.
func validateFolder(ctx context.Context, cfg config.RuntimeConfig, r *model.RuleSequence) (string, error) {
	folderUID := r.Annotations[model.FolderAnnotationKey]
	if folderUID == "" {
		return "", fmt.Errorf("rule sequence must be placed in a folder (set annotation %q)", model.FolderAnnotationKey)
	}
	if cfg.FolderValidator != nil {
		ok, err := cfg.FolderValidator(ctx, folderUID)
		if err != nil {
			return "", fmt.Errorf("failed to validate folder %q: %w", folderUID, err)
		}
		if !ok {
			return "", fmt.Errorf("folder %q does not exist or is not accessible", folderUID)
		}
	}
	return folderUID, nil
}

// validateMembers checks every rule the sequence references: each is listed
// once, matches the list it appears in, lives in the sequence's folder, and is
// not already a member of another sequence.
func validateMembers(ctx context.Context, cfg config.RuntimeConfig, r *model.RuleSequence, folderUID string) error {
	// Without a resolver every rule is treated as unowned; a nil map reads as not found.
	var recordingMemberships, alertMemberships map[string]string
	if cfg.ResolveSequenceMemberships != nil {
		var err error
		recordingMemberships, alertMemberships, err = cfg.ResolveSequenceMemberships(ctx, r.Namespace, refUIDs(r.Spec.RecordingRules), refUIDs(r.Spec.AlertRules))
		if err != nil {
			return fmt.Errorf("failed to resolve sequence memberships: %w", err)
		}
	}

	// A recording rule and an alert rule can share a name, so duplicates are per kind.
	type memberKey struct {
		uid       string
		recording bool
	}
	seen := make(map[memberKey]struct{}, len(r.Spec.RecordingRules)+len(r.Spec.AlertRules))
	validateMember := func(ref model.RuleSequenceRuleRef, wantRecording bool) error {
		ruleUID := string(ref.Name)
		if ruleUID == "" {
			return fmt.Errorf("rule ref name must not be empty")
		}
		key := memberKey{uid: ruleUID, recording: wantRecording}
		if _, exists := seen[key]; exists {
			return fmt.Errorf("rule %q appears multiple times in rule sequence", ruleUID)
		}
		seen[key] = struct{}{}

		if err := validateRuleRef(ctx, cfg, ruleUID, folderUID, wantRecording); err != nil {
			return err
		}
		memberships := alertMemberships
		if wantRecording {
			memberships = recordingMemberships
		}
		if seq, ok := memberships[ruleUID]; ok && seq != r.Name {
			return fmt.Errorf("rule %q already belongs to rule sequence %q", ruleUID, seq)
		}
		return nil
	}

	for _, ref := range r.Spec.RecordingRules {
		if err := validateMember(ref, true); err != nil {
			return err
		}
	}
	for _, ref := range r.Spec.AlertRules {
		if err := validateMember(ref, false); err != nil {
			return err
		}
	}
	return nil
}

// validateRuleRef checks that the referenced rule exists, is in the sequence's
// folder, and is of the kind its list expects.
func validateRuleRef(ctx context.Context, cfg config.RuntimeConfig, ruleUID, folderUID string, wantRecording bool) error {
	if cfg.ResolveRuleRef == nil {
		return nil
	}
	ruleRef, found, err := cfg.ResolveRuleRef(ctx, ruleUID)
	if err != nil {
		return fmt.Errorf("failed to resolve rule %q: %w", ruleUID, err)
	}
	if !found {
		return fmt.Errorf("rule %q does not exist", ruleUID)
	}
	if ruleRef.FolderUID != folderUID {
		return fmt.Errorf("rule %q is in folder %q but rule sequence is in folder %q: all rules must be in the same folder as the sequence", ruleUID, ruleRef.FolderUID, folderUID)
	}
	if wantRecording && !ruleRef.IsRecording {
		return fmt.Errorf("rule %q is an alert rule but is listed in recordingRules", ruleUID)
	}
	if !wantRecording && ruleRef.IsRecording {
		return fmt.Errorf("rule %q is a recording rule but is listed in alertRules", ruleUID)
	}
	return nil
}

func refUIDs(refs []model.RuleSequenceRuleRef) []string {
	uids := make([]string, 0, len(refs))
	for _, ref := range refs {
		if uid := string(ref.Name); uid != "" {
			uids = append(uids, uid)
		}
	}
	return uids
}
