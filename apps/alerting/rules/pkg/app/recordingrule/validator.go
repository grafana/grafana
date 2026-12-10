package recordingrule

import (
	"context"
	"fmt"
	"slices"

	"github.com/grafana/grafana-app-sdk/resource"
	model "github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v1beta1"
	"github.com/grafana/grafana/apps/alerting/rules/pkg/app/config"
	"github.com/grafana/grafana/apps/alerting/rules/pkg/app/util"
	"github.com/grafana/grafana/apps/alerting/rules/pkg/app/validation"
	prom_model "github.com/prometheus/common/model"
)

// validateGroupLabels now delegates to util.ValidateGroupLabels for shared logic.
func validateGroupLabels(r, oldRule *model.RecordingRule, action resource.AdmissionAction) error {
	var oldLabels map[string]string
	if oldRule != nil {
		oldLabels = oldRule.Labels
	}
	return util.ValidateGroupLabels(r.Labels, oldLabels, action, util.GroupWritesRequested(r.Annotations))
}

func validateFolderAndSequenceMembership(ctx context.Context, r *model.RecordingRule, oldRule *model.RecordingRule, action resource.AdmissionAction, cfg config.RuntimeConfig) error {
	folderUID := ""
	if r.Annotations != nil {
		folderUID = r.Annotations[model.FolderAnnotationKey]
	}
	if folderUID == "" {
		return fmt.Errorf("folder is required")
	}
	if cfg.FolderValidator != nil {
		ok, verr := cfg.FolderValidator(ctx, folderUID)
		if verr != nil {
			return fmt.Errorf("failed to validate folder: %w", verr)
		}
		if !ok {
			return fmt.Errorf("folder does not exist: %s", folderUID)
		}
	}

	if action == resource.AdmissionActionUpdate && oldRule != nil && cfg.ResolveSequenceMemberships != nil {
		oldFolderUID := ""
		if oldRule.Annotations != nil {
			oldFolderUID = oldRule.Annotations[model.FolderAnnotationKey]
		}
		if oldFolderUID != folderUID {
			memberships, _, err := cfg.ResolveSequenceMemberships(ctx, r.Namespace, []string{r.Name}, nil)
			if err != nil {
				return fmt.Errorf("failed to resolve sequence membership for rule %q: %w", r.Name, err)
			}
			if memberships[r.Name].Found {
				return fmt.Errorf("cannot move rule %q to folder %q because it belongs to rule sequence %q", r.Name, folderUID, memberships[r.Name].SequenceUID)
			}
		}
	}
	return nil
}

func validateMetric(r *model.RecordingRule) error {
	if r.Spec.Metric == "" {
		return fmt.Errorf("metric must be specified")
	}
	metric := prom_model.LabelValue(r.Spec.Metric)
	if !metric.IsValid() {
		return fmt.Errorf("metric contains invalid characters")
	}
	if !prom_model.IsValidMetricName(metric) { // nolint:staticcheck
		return fmt.Errorf("invalid metric name")
	}
	return nil
}

func ValidateDelete(cfg config.RuntimeConfig) validation.ValidateFunc[*model.RecordingRule] {
	return func(ctx context.Context, req validation.Request[*model.RecordingRule]) error {
		if cfg.AllowDeletingSequenceMembers != nil {
			allowed, err := cfg.AllowDeletingSequenceMembers(ctx)
			if err != nil || allowed {
				return err
			}
		}
		oldRule := req.OldObject
		if cfg.ResolveSequenceMemberships != nil {
			memberships, _, err := cfg.ResolveSequenceMemberships(ctx, oldRule.Namespace, []string{oldRule.Name}, nil)
			if err != nil {
				return fmt.Errorf("failed to resolve sequence membership for rule %q: %w", oldRule.Name, err)
			}
			if memberships[oldRule.Name].Found {
				return fmt.Errorf("cannot delete rule %q because it belongs to rule sequence %q", oldRule.Name, memberships[oldRule.Name].SequenceUID)
			}
		}
		return nil
	}
}

func ValidateWrite(cfg config.RuntimeConfig) validation.ValidateFunc[*model.RecordingRule] {
	return func(ctx context.Context, req validation.Request[*model.RecordingRule]) error {
		r := req.Object
		oldRule := req.OldObject

		sourceProv := r.GetProvenanceStatus()
		if !slices.Contains(model.AcceptedProvenanceStatuses, sourceProv) {
			return fmt.Errorf("invalid provenance status: %s", sourceProv)
		}

		if err := validateGroupLabels(r, oldRule, req.Action); err != nil {
			return err
		}

		if err := validateFolderAndSequenceMembership(ctx, r, oldRule, req.Action, cfg); err != nil {
			return err
		}

		// The name can't change, so an existing rule is not re-checked against rules added later.
		if req.Action == resource.AdmissionActionCreate {
			if err := util.ValidateRuleName(r.Name); err != nil {
				return err
			}
		}

		if err := util.ValidateTitle("recording rule", r.Spec.Title); err != nil {
			return err
		}

		if err := util.ValidateInterval(cfg.BaseEvaluationInterval, &r.Spec.Trigger.Interval); err != nil {
			return err
		}

		if r.Spec.Labels != nil {
			for key := range r.Spec.Labels {
				if _, bad := cfg.ReservedLabelKeys[key]; bad {
					return fmt.Errorf("label key is reserved and cannot be specified: %s", key)
				}
			}
		}

		expressions := make([]util.Expression, 0, len(r.Spec.Expressions))
		for _, expression := range r.Spec.Expressions {
			expressions = append(expressions, &expression)
		}
		if err := util.ValidateExpressions(expressions); err != nil {
			return err
		}

		return validateMetric(r)
	}
}
