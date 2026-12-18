package schedule

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
	enginerule "github.com/grafana/grafana/pkg/services/ngalert/engine/rule"
	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/setting"
)

func TestJitter(t *testing.T) {
	gen := ngmodels.RuleGen
	genWithInterval10to600 := gen.With(gen.WithIntervalBetween(10, 600))
	baseInterval := 10 * time.Second
	decode := func(rules []*ngmodels.AlertRule, seqs ...ngmodels.SchedulableRuleSequence) []*enginerule.Rule {
		return enginerule.Decode(rules, nil, seqs, enginerule.DecodeOptions{})
	}
	offset := func(r *enginerule.Rule, strategy JitterStrategy) int64 {
		return jitterOffsetInTicks(r.EvalUnit(), r.Interval(), baseInterval, strategy)
	}

	t.Run("when strategy is JitterNever offset is always zero", func(t *testing.T) {
		for _, r := range decode(genWithInterval10to600.GenerateManyRef(100)) {
			require.Zero(t, offset(r, JitterNever))
		}
	})

	for _, strategy := range []JitterStrategy{JitterByGroup, JitterByRule} {
		t.Run("when strategy is "+strategy.String(), func(t *testing.T) {
			t.Run("offset is stable for the same unit", func(t *testing.T) {
				r := decode([]*ngmodels.AlertRule{genWithInterval10to600.GenerateRef()})[0]
				original := offset(r, strategy)
				for range 100 {
					require.Equal(t, original, offset(r, strategy))
				}
			})

			t.Run("offset is on the interval [0, interval/baseInterval)", func(t *testing.T) {
				for _, r := range decode(genWithInterval10to600.GenerateManyRef(1000)) {
					o := offset(r, strategy)
					require.GreaterOrEqual(t, o, int64(0))
					require.Less(t, o, int64(r.Interval()/baseInterval))
				}
			})

			t.Run("members of a sequence share one offset", func(t *testing.T) {
				rules := gen.With(gen.WithOrgID(1), gen.WithInterval(time.Hour)).GenerateManyRef(100)
				uids := make([]string, 0, len(rules))
				for _, r := range rules {
					uids = append(uids, r.UID)
				}
				decoded := decode(rules, ngmodels.SchedulableRuleSequence{UID: "seq", IntervalSeconds: 3600, AlertRuleRefs: uids})
				want := offset(decoded[0], strategy)
				for _, r := range decoded {
					require.Equal(t, want, offset(r, strategy))
				}
			})

			t.Run("rules of a plain group get their own offsets", func(t *testing.T) {
				group := ngmodels.AlertRuleGroupKey{OrgID: 1, NamespaceUID: "ns", RuleGroup: "group"}
				rules := gen.With(gen.WithInterval(time.Hour), gen.WithGroupKey(group)).GenerateManyRef(100)
				seen := map[int64]struct{}{}
				for _, r := range decode(rules) {
					seen[offset(r, strategy)] = struct{}{}
				}
				require.Greater(t, len(seen), 1)
			})
		})
	}

	t.Run("JitterByGroup and JitterByRule give the same offset", func(t *testing.T) {
		for _, r := range decode(genWithInterval10to600.GenerateManyRef(100)) {
			require.Equal(t, offset(r, JitterByGroup), offset(r, JitterByRule))
		}
	})
}

func TestJitterStrategyFrom(t *testing.T) {
	require.Equal(t, JitterByGroup, JitterStrategyFrom(setting.UnifiedAlertingSettings{}, featuremgmt.WithFeatures()))
	require.Equal(t, JitterByGroup, JitterStrategyFrom(setting.UnifiedAlertingSettings{}, nil))
	require.Equal(t, JitterNever, JitterStrategyFrom(setting.UnifiedAlertingSettings{DisableJitter: true}, featuremgmt.WithFeatures()))
}
