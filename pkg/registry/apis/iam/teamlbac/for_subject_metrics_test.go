package teamlbac

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestForSubjectDurationHistogramsUseDefaultBuckets(t *testing.T) {
	metrics := newForSubjectMetrics(prometheus.NewRegistry())
	for name, histogram := range map[string]prometheus.Observer{
		"request":         metrics.durationSeconds.WithLabelValues("filters_returned", "none", "prometheus"),
		"team evaluation": metrics.teamEvaluationDurationSeconds.WithLabelValues("prometheus"),
	} {
		t.Run(name, func(t *testing.T) {
			histogram.Observe(0.2)
			metric := &dto.Metric{}
			require.NoError(t, histogram.(prometheus.Metric).Write(metric))
			buckets := metric.GetHistogram().GetBucket()
			bounds := make([]float64, 0, len(buckets))
			for _, bucket := range buckets {
				bounds = append(bounds, bucket.GetUpperBound())
				if bucket.GetUpperBound() < 0.2 {
					require.Zero(t, bucket.GetCumulativeCount())
				} else {
					require.Equal(t, uint64(1), bucket.GetCumulativeCount())
				}
			}
			require.Equal(t, prometheus.DefBuckets, bounds, "keep default bucket boundaries for both histograms")
			require.Equal(t, uint64(1), metric.GetHistogram().GetSampleCount())
			require.Equal(t, 0.2, metric.GetHistogram().GetSampleSum())
		})
	}
}

func TestForSubjectTeamEvaluationDurationExcludesNoRuleRequests(t *testing.T) {
	reg := prometheus.NewRegistry()
	metrics := newForSubjectMetrics(reg)
	for range 10000 {
		metrics.observe(forSubjectOutcomeNoRules, forSubjectErrorNone, "prometheus.ds", time.Now())
	}
	metrics.observeTeamEvaluation("prometheus.ds", time.Now().Add(-2*time.Second))
	metric := &dto.Metric{}
	observer := metrics.teamEvaluationDurationSeconds.WithLabelValues("prometheus")
	require.NoError(t, observer.(prometheus.Metric).Write(metric))
	require.Equal(t, uint64(1), metric.GetHistogram().GetSampleCount(), "fast no-rule requests must not dilute Team evaluation latency")
	require.GreaterOrEqual(t, metric.GetHistogram().GetSampleSum(), float64(2))
	families, err := reg.Gather()
	require.NoError(t, err)
	for _, family := range families {
		if family.GetName() == "grafana_team_lbac_for_subject_team_evaluation_duration_seconds" {
			require.Len(t, family.Metric, 1)
			labels := family.Metric[0].GetLabel()
			require.Len(t, labels, 1)
			require.Equal(t, "datasource_type", labels[0].GetName())
			require.Equal(t, "prometheus", labels[0].GetValue())
			return
		}
	}
	t.Fatal("Team evaluation duration histogram was not registered")
}

func TestForSubjectMetricsExportsRequestTelemetryOnly(t *testing.T) {
	reg := prometheus.NewRegistry()
	metrics := newForSubjectMetrics(reg)
	metrics.observe(forSubjectOutcomeFiltersReturned, forSubjectErrorNone, "prometheus.ds", time.Now())
	metrics.observeTeamEvaluation("prometheus.ds", time.Now())
	families, err := reg.Gather()
	require.NoError(t, err)
	names := make([]string, 0, len(families))
	for _, family := range families {
		names = append(names, family.GetName())
	}
	require.ElementsMatch(t, []string{
		"grafana_team_lbac_for_subject_requests_total",
		"grafana_team_lbac_for_subject_duration_seconds",
		"grafana_team_lbac_for_subject_team_evaluation_duration_seconds",
	}, names)
}

func TestForSubjectErrorClass(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"canceled", fmt.Errorf("read: %w", context.Canceled), "canceled"},
		{"deadline", context.DeadlineExceeded, "timeout"},
		{"unavailable", apierrors.NewServiceUnavailable("unavailable"), "unavailable"},
		{"forbidden", apierrors.NewForbidden(schema.GroupResource{Resource: "teamlbacrules"}, "rule", errors.New("denied")), "authorization"},
		{"other", errors.New("database failed"), "internal"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, string(classifyForSubjectError(tt.err)))
		})
	}
}

func TestForSubjectDatasourceTypeIsBounded(t *testing.T) {
	require.Equal(t, "prometheus", forSubjectDatasourceType("prometheus.datasource-a"))
	require.Equal(t, "other", forSubjectDatasourceType("custom-plugin.datasource-a"))
	require.Equal(t, "other", forSubjectDatasourceType("malformed"))
}
