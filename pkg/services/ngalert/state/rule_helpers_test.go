package state

import (
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	enginerule "github.com/grafana/grafana/pkg/services/ngalert/engine/rule"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

// ruleFrom decodes r on its own, without folders or sequences. features decides its routing labels; nil means
// no features.
func ruleFrom(r *models.AlertRule, features featuremgmt.FeatureToggles) *enginerule.Rule {
	if features == nil {
		features = featuremgmt.WithFeatures()
	}
	return enginerule.Decode([]*models.AlertRule{r}, nil, nil, enginerule.DecodeOptions{Features: features})[0]
}

// RuleFromForTest is ruleFrom with no features, for the package's external tests.
func RuleFromForTest(r *models.AlertRule) *enginerule.Rule {
	return ruleFrom(r, nil)
}

// testStateRule is what ProcessEvalResults reads from r.
func testStateRule(r *models.AlertRule) *stateRule {
	return newStateRule(ruleFrom(r, nil))
}
