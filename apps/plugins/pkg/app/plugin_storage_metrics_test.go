package app

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"

	"github.com/grafana/grafana/apps/plugins/pkg/app/metrics"
)

var allHookSteps = []hookStep{
	hookStepChildGet,
	hookStepChildCreate,
	hookStepChildUpdate,
	hookStepChildDelete,
	hookStepOwnedChildrenList,
	hookStepDependencyGet,
	hookStepDependencyCreate,
	hookStepDependencyUpdate,
	hookStepDependencyDelete,
	hookStepOwnedDependenciesList,
}

func TestPluginStorage_UpdateRecordsHookStepDurations(t *testing.T) {
	ctx := request.WithNamespace(t.Context(), "default")
	parentStorage := newFakePluginRESTStorage()
	parentStorage.set(childPlugin("default", "child-a", "1.0.0", "parent-app"))
	parentStorage.set(childPlugin("default", "child-b", "1.0.0", "parent-app"))
	parentStorage.set(parentPluginWithApplied("default", "parent-app", "1.0.0", "child-a", "child-b"))
	storage := newTestPluginStorageWithProvider(t, parentStorage, &fakeMetaProvider{
		children:     map[string][]string{"parent-app:2.0.0": {"child-a", "child-c"}},
		dependencies: map[string][]string{"parent-app:2.0.0": {"dep-x"}},
	})

	before := hookStepCounts(t)
	_, _, err := storage.(rest.Updater).Update(ctx, "parent-app", rest.DefaultUpdatedObjectInfo(plugin("default", "parent-app", "2.0.0", "")), nil, nil, false, &metav1.UpdateOptions{})
	require.NoError(t, err)
	after := hookStepCounts(t)

	delta := map[hookStep]uint64{}
	for _, step := range allHookSteps {
		if d := after[step] - before[step]; d > 0 {
			delta[step] = d
		}
	}
	require.Equal(t, map[hookStep]uint64{
		hookStepChildGet:              2, // child-a exists, child-c does not
		hookStepChildUpdate:           1, // child-a moves to 2.0.0
		hookStepChildCreate:           1, // child-c
		hookStepOwnedChildrenList:     1,
		hookStepChildDelete:           1, // child-b is no longer desired
		hookStepDependencyGet:         1,
		hookStepDependencyCreate:      1, // dep-x
		hookStepOwnedDependenciesList: 1,
	}, delta)
}

func hookStepCounts(t *testing.T) map[hookStep]uint64 {
	t.Helper()
	counts := make(map[hookStep]uint64, len(allHookSteps))
	for _, step := range allHookSteps {
		var m dto.Metric
		require.NoError(t, metrics.StorageHookStepDurationSeconds.WithLabelValues(string(step)).(prometheus.Metric).Write(&m))
		counts[step] = m.GetHistogram().GetSampleCount()
	}
	return counts
}
