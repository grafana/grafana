package state

import (
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/ngalert/engine/rule"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

// decodeRule decodes r on its own, without folders or sequences. features decides its routing labels; nil means
// no features.
func decodeRule(r *models.AlertRule, features featuremgmt.FeatureToggles) *rule.Rule {
	if features == nil {
		features = featuremgmt.WithFeatures()
	}
	return rule.Decode([]*models.AlertRule{r}, nil, nil, rule.DecodeOptions{Features: features})[0]
}

// EngineRuleForTest is decodeRule with no features, for the package's external tests.
func EngineRuleForTest(r *models.AlertRule) *rule.Rule {
	return decodeRule(r, nil)
}

// testStateRule is what ProcessEvalResults reads from r.
func testStateRule(r *models.AlertRule) *stateRule {
	return newStateRule(decodeRule(r, nil))
}
