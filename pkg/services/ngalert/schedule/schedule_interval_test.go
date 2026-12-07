package schedule

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"

	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

func TestProcessTick_MinRuleIntervalClamp(t *testing.T) {
	const minInterval = 3 * time.Second

	newScheduler := func(t *testing.T) (*schedule, *models.AlertRule) {
		t.Helper()
		ruleStore := newFakeRulesStore()
		gen := models.RuleGen
		rule := gen.With(
			gen.WithOrgID(1),
			gen.WithNamespaceUID("ns"),
			gen.WithInterval(time.Second),
		).GenerateRef()
		ruleStore.PutRule(t.Context(), rule)

		sch := setupScheduler(t, ruleStore, nil, nil, nil, nil, nil)
		sch.schedulableAlertRules.minRuleInterval = minInterval
		return sch, rule
	}

	t.Run("schedules the rule at the minimum interval", func(t *testing.T) {
		sch, rule := newScheduler(t)

		ctx, cancel := context.WithCancel(t.Context())
		dispatcherGroup, ctx := errgroup.WithContext(ctx)
		t.Cleanup(func() {
			cancel()
			require.NoError(t, dispatcherGroup.Wait())
		})

		// Tick 3 is on the clamped 3s frequency, but not on the stored 1s one alone.
		scheduled, _, _ := sch.processTick(ctx, dispatcherGroup, time.Time{}.Add(3*sch.baseInterval))
		require.Len(t, scheduled, 1)
		require.Equal(t, rule.UID, scheduled[0].rule.UID)

		scheduled, _, _ = sch.processTick(ctx, dispatcherGroup, time.Time{}.Add(4*sch.baseInterval))
		require.Empty(t, scheduled)
	})

	t.Run("concurrent readers of the registry rules do not race with processTick", func(t *testing.T) {
		sch, _ := newScheduler(t)

		ctx, cancel := context.WithCancel(t.Context())
		dispatcherGroup, ctx := errgroup.WithContext(ctx)
		t.Cleanup(func() {
			cancel()
			require.NoError(t, dispatcherGroup.Wait())
		})

		stop := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				rules, _ := sch.Rules()
				for _, r := range rules {
					_ = r.IntervalSeconds
				}
			}
		})

		sch.processTick(ctx, dispatcherGroup, time.Time{}.Add(3*sch.baseInterval))
		close(stop)
		wg.Wait()
	})
}
