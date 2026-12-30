package rulesequence

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v0alpha1"
	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/tests/apis/alerting/rules/common"
	"github.com/grafana/grafana/pkg/tests/apiserver"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestMain(m *testing.M) {
	apiserver.Run(m)
}

// TestIntegrationRuleSequenceUnifiedStorageOnly verifies that RuleSequence
// resources work correctly with unified storage only (nil legacy storage).
// This exercises the code path in appinstaller/server.go where
// GetLegacyStorage returns nil and the dual-writer is skipped.
func TestIntegrationRuleSequenceUnifiedStorageOnly(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	ctx := t.Context()
	helper := common.NewEnvironment(t, apiserver.Options{})

	helper.CreateTestFolder(t, "test-folder")

	// Create a recording rule so the sequence validator's ResolveRuleRef check passes.
	recClient := helper.RecordingRuleClient(t, helper.Org1.Admin)
	rule := ngmodels.RuleGen.With(
		ngmodels.RuleMuts.WithUniqueUID(),
		ngmodels.RuleMuts.WithUniqueTitle(),
		ngmodels.RuleMuts.WithNamespaceUID("test-folder"),
		ngmodels.RuleMuts.WithGroupName("test-group"),
		ngmodels.RuleMuts.WithAllRecordingRules(),
		ngmodels.RuleMuts.WithIntervalMatching(time.Duration(10)*time.Second),
	).Generate()

	recRule, err := recClient.Create(ctx, &v0alpha1.RecordingRule{
		ObjectMeta: v1.ObjectMeta{
			Namespace: "default",
			Annotations: map[string]string{
				"grafana.app/folder": "test-folder",
			},
		},
		Spec: v0alpha1.RecordingRuleSpec{
			Title:               rule.Title,
			Metric:              v0alpha1.RecordingRuleMetricName(rule.Record.Metric),
			TargetDatasourceUID: v0alpha1.RecordingRuleDatasourceUID(rule.Record.TargetDatasourceUID),
			Expressions: v0alpha1.RecordingRuleExpressionMap{
				"A": {
					QueryType:     new(rule.Data[0].QueryType),
					DatasourceUID: new(v0alpha1.RecordingRuleDatasourceUID(rule.Data[0].DatasourceUID)),
					Model:         rule.Data[0].Model,
					Source:        new(true),
					RelativeTimeRange: &v0alpha1.RecordingRuleRelativeTimeRange{
						From: v0alpha1.RecordingRulePromDurationWMillis("5m"),
						To:   v0alpha1.RecordingRulePromDurationWMillis("0s"),
					},
				},
			},
			Trigger: v0alpha1.RecordingRuleIntervalTrigger{
				Interval: v0alpha1.RecordingRulePromDuration(fmt.Sprintf("%ds", rule.IntervalSeconds)),
			},
		},
	}, v1.CreateOptions{})
	require.NoError(t, err, "recording rule must exist for sequence validation")

	seqClient := helper.RuleSequenceClient(t, helper.Org1.Admin)

	t.Run("create, get, list, and delete", func(t *testing.T) {
		seq := &v0alpha1.RuleSequence{
			ObjectMeta: v1.ObjectMeta{
				Namespace:    "default",
				GenerateName: "test-seq-",
				Annotations: map[string]string{
					"grafana.app/folder": "test-folder",
				},
			},
			Spec: v0alpha1.RuleSequenceSpec{
				Trigger: v0alpha1.RuleSequenceIntervalTrigger{
					Interval: v0alpha1.RuleSequencePromDuration("1m"),
				},
				RecordingRules: []v0alpha1.RuleSequenceRuleRef{
					{Name: v0alpha1.RuleSequenceRuleUID(recRule.Name)},
				},
			},
		}

		created, err := seqClient.Create(ctx, seq, v1.CreateOptions{})
		require.NoError(t, err, "RuleSequence should be creatable with unified storage only")
		require.NotEmpty(t, created.Name)

		got, err := seqClient.Get(ctx, created.Name, v1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, created.Name, got.Name)
		require.Equal(t, seq.Spec.Trigger.Interval, got.Spec.Trigger.Interval)
		require.Len(t, got.Spec.RecordingRules, 1)
		require.Empty(t, got.Finalizers, "nothing should add a finalizer to a new sequence")

		list, err := seqClient.List(ctx, v1.ListOptions{})
		require.NoError(t, err)
		require.NotEmpty(t, list.Items)

		err = seqClient.Delete(ctx, created.Name, v1.DeleteOptions{})
		require.NoError(t, err, "RuleSequence should be deletable with unified storage only")
	})
	t.Run("a sequence left with a legacy finalizer is cleaned up and can be deleted", func(t *testing.T) {
		created, err := seqClient.Create(ctx, &v0alpha1.RuleSequence{
			ObjectMeta: v1.ObjectMeta{
				Namespace:    "default",
				GenerateName: "legacy-seq-",
				Annotations:  map[string]string{"grafana.app/folder": "test-folder"},
				// Stored on sequences by the watcher that once maintained an
				// in-memory membership index.
				Finalizers: []string{"alerting.rules-rulesequences-finalizer", "alerting.rules-wip"},
			},
			Spec: v0alpha1.RuleSequenceSpec{
				Trigger:        v0alpha1.RuleSequenceIntervalTrigger{Interval: "1m"},
				RecordingRules: []v0alpha1.RuleSequenceRuleRef{{Name: v0alpha1.RuleSequenceRuleUID(recRule.Name)}},
			},
		}, v1.CreateOptions{})
		require.NoError(t, err)

		require.Eventually(t, func() bool {
			got, err := seqClient.Get(ctx, created.Name, v1.GetOptions{})
			require.NoError(t, err)
			return len(got.Finalizers) == 0
		}, 10*time.Second, 100*time.Millisecond, "legacy finalizers were not removed")

		require.NoError(t, seqClient.Delete(ctx, created.Name, v1.DeleteOptions{}))
		_, err = seqClient.Get(ctx, created.Name, v1.GetOptions{})
		require.True(t, apierrors.IsNotFound(err), "sequence should be gone after delete: %v", err)
	})
}
