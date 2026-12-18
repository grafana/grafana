package schedule

import (
	"hash/fnv"
	"time"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
	enginerule "github.com/grafana/grafana/pkg/services/ngalert/engine/rule"
	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/setting"
)

// JitterStrategy represents a modifier to alert rule timing that affects how evaluations are distributed.
// Jitter is either off or on; when on, it jitters by evaluation unit: a sequence, or a rule that is not in one.
//
// TODO: replace JitterStrategy with a boolean once grafana-enterprise and grafana-ruler stop mapping
// JitterByGroup and JitterByRule to and from the ruler proto's jitter strategy.
type JitterStrategy int

func (s JitterStrategy) String() string {
	return [...]string{"never", "by group", "by rule"}[s]
}

const (
	JitterNever JitterStrategy = iota
	JitterByGroup
	// Deprecated: JitterByRule behaves like JitterByGroup.
	JitterByRule
)

// JitterStrategyFrom returns the JitterStrategy indicated by the configuration.
//
// TODO: drop the unused toggles parameter together with JitterStrategy.
func JitterStrategyFrom(cfg setting.UnifiedAlertingSettings, _ featuremgmt.FeatureToggles) JitterStrategy {
	if cfg.DisableJitter {
		return JitterNever
	}
	return JitterByGroup
}

// jitterOffsetInTicks gives the jitter offset for an evaluation unit, in terms of a number of ticks relative to
// its interval and a base interval. All rules of a sequence share one unit and one interval, so they share one
// offset. The resulting number of ticks is non-negative. We assume the interval is a multiple of baseInterval
// and greater than or equal to it.
func jitterOffsetInTicks(unit enginerule.EvalUnitKey, interval, baseInterval time.Duration, strategy JitterStrategy) int64 {
	if strategy == JitterNever {
		return 0
	}

	itemFrequency := int64(interval / baseInterval)
	offset := jitterHash(unit) % uint64(itemFrequency)
	// Offset is always nonnegative and less than int64.max, because above we mod by itemFrequency which fits in the positive half of int64.
	// offset <= itemFrequency <= int64.max
	// So, this will not overflow and produce a negative offset.
	res := int64(offset)

	// Regardless, take an absolute value anyway for an extra layer of safety in case the above logic ever changes.
	// Our contract requires that the result is nonnegative and less than int64.max.
	if res < 0 {
		return -res
	}
	return res
}

// JitterOffsetInDuration gives the jitter offset for a rule evaluated on its own, in terms of a duration relative
// to its interval and a base interval. A rule in a stored sequence takes the sequence's offset in the scheduler,
// which this function cannot know.
func JitterOffsetInDuration(r *ngmodels.AlertRule, baseInterval time.Duration, strategy JitterStrategy) time.Duration {
	decoded := enginerule.Decode([]*ngmodels.AlertRule{r}, nil, nil, enginerule.DecodeOptions{})[0]
	return time.Duration(jitterOffsetInTicks(decoded.EvalUnit(), decoded.Interval(), baseInterval, strategy)) * baseInterval
}

func jitterHash(unit enginerule.EvalUnitKey) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(unit.String()))
	return h.Sum64()
}
