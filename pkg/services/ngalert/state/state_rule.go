package state

import (
	"time"

	"github.com/grafana/grafana/pkg/services/ngalert/engine/rule"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

// stateRule holds what state reads from a rule. It is built once per call because the engine rule's
// accessors return copies, and state reads labels, annotations and queries for every result.
type stateRule struct {
	engine *rule.Rule

	key     models.AlertRuleKey
	ruleKey models.RuleKey
	OrgID   int64
	UID     string
	Version int64
	Title   string

	Condition   string
	Data        []models.AlertQuery
	Labels      map[string]string
	Annotations map[string]string

	IntervalSeconds             int64
	For                         time.Duration
	KeepFiringFor               time.Duration
	NoDataState                 models.NoDataState
	ExecErrState                models.ExecutionErrorState
	MissingSeriesEvalsToResolve int64

	DashboardUID string
	PanelID      int64
}

func newStateRule(r *rule.Rule) *stateRule {
	s := &stateRule{
		engine:                      r,
		key:                         r.Key(),
		ruleKey:                     r.RuleKey(),
		OrgID:                       r.OrgID(),
		UID:                         r.UID(),
		Version:                     r.Version(),
		Title:                       r.Title(),
		Condition:                   r.Condition(),
		Data:                        r.Queries(),
		Labels:                      r.Labels(),
		Annotations:                 r.Annotations(),
		IntervalSeconds:             int64(r.Interval() / time.Second),
		MissingSeriesEvalsToResolve: models.DefaultMissingSeriesEvalsToResolve,
		PanelID:                     -1,
	}
	if a := r.Alerting(); a != nil {
		s.For = a.For
		s.KeepFiringFor = a.KeepFiringFor
		s.NoDataState = models.NoDataState(a.NoDataState)
		s.ExecErrState = models.ExecutionErrorState(a.ExecErrState)
		if a.MissingSeriesEvalsToResolve != nil {
			s.MissingSeriesEvalsToResolve = *a.MissingSeriesEvalsToResolve
		}
	}
	d := r.Display()
	if d.DashboardUID != nil {
		s.DashboardUID = *d.DashboardUID
	}
	if d.PanelID != nil {
		s.PanelID = *d.PanelID
	}
	return s
}
