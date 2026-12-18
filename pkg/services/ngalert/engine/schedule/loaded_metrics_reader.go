package schedule

import (
	"context"

	"github.com/grafana/grafana-plugin-sdk-go/data"

	"github.com/grafana/grafana/pkg/services/ngalert/engine/eval"
	"github.com/grafana/grafana/pkg/services/ngalert/engine/state"
	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
)

var _ eval.AlertingResultsReader = AlertingResultsFromRuleState{}

func (a *alertRule) newLoadedMetricsReader(key ngmodels.AlertRuleKey) eval.AlertingResultsReader {
	return &AlertingResultsFromRuleState{
		Manager: a.stateManager,
		Key:     key,
	}
}

type RuleStateProvider interface {
	GetStatesForRuleUID(ctx context.Context, orgID int64, alertRuleUID string) []*state.State
}

// AlertingResultsFromRuleState implements eval.AlertingResultsReader that gets the data from state manager.
// It returns results fingerprints only for Alerting and Pending states that have empty StateReason.
type AlertingResultsFromRuleState struct {
	Manager RuleStateProvider
	// Key is the alert rule whose states are read.
	Key ngmodels.AlertRuleKey
}

func (n AlertingResultsFromRuleState) Read(ctx context.Context) map[data.Fingerprint]struct{} {
	states := n.Manager.GetStatesForRuleUID(ctx, n.Key.OrgID, n.Key.UID)

	active := map[data.Fingerprint]struct{}{}
	for _, st := range states {
		if st.StateReason != "" {
			continue
		}
		if st.State == eval.Alerting || st.State == eval.Pending {
			active[st.ResultFingerprint] = struct{}{}
		}
	}
	return active
}
