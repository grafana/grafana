package model

import (
	"context"
	"strconv"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/ngalert/engine/rule"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

// RuleMeta is the metadata about a rule that is needed by state history.
type RuleMeta struct {
	ID           int64
	OrgID        int64
	UID          string
	Title        string
	Group        string
	NamespaceUID string
	DashboardUID string
	PanelID      int64
	Condition    string
}

func NewRuleMeta(r *rule.Rule, logger log.Logger) RuleMeta {
	annotations := r.Annotations()
	dashUID, ok := annotations[models.DashboardUIDAnnotation]
	var panelID int64
	if ok {
		panelAnno := annotations[models.PanelIDAnnotation]
		pid, err := strconv.ParseInt(panelAnno, 10, 64)
		if err != nil {
			logger.Error("Error parsing panelUID for alert annotation", "ruleID", r.LegacyID(), "dash", dashUID, "actual", panelAnno, "error", err)
			pid = 0
			dashUID = ""
		}
		panelID = pid
	}
	return RuleMeta{
		ID:           r.LegacyID(),
		OrgID:        r.OrgID(),
		UID:          r.UID(),
		Title:        r.Title(),
		Group:        historyGroup(r),
		NamespaceUID: r.FolderUID(),
		DashboardUID: dashUID,
		PanelID:      panelID,
		Condition:    r.Condition(),
	}
}

// historyGroup keeps the group that state history wrote before it read engine rules: members of a stored
// sequence are written under the sequence's group name, not the group they were saved in.
func historyGroup(r *rule.Rule) string {
	if s := r.Sequence(); s != nil && s.Source == rule.SequenceFromStore {
		if g, err := models.NewRuleSequenceGroup(s.ID); err == nil {
			return g.String()
		}
	}
	return r.Display().Group //nolint:staticcheck // state history still labels entries with the legacy group
}

func WithRuleData(ctx context.Context, rule RuleMeta) context.Context {
	return models.WithRuleKey(ctx, models.AlertRuleKey{OrgID: rule.OrgID, UID: rule.UID})
}
