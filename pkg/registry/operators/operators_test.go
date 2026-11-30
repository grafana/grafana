package operators

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/registry"
	provisioningapis "github.com/grafana/grafana/pkg/registry/apis/provisioning"
)

func TestProvideOperatorsRunsEveryProvisioningService(t *testing.T) {
	connectionController := &provisioningapis.ConnectionControllerService{}
	historyJobCleanup := &provisioningapis.HistoryJobCleanupService{}
	bootstrap := &provisioningapis.BootstrapService{}
	repositoryController := &provisioningapis.RepositoryControllerService{}
	jobQueue := &provisioningapis.JobQueueService{}
	jobCleanup := &provisioningapis.JobCleanupService{}
	usageStats := &provisioningapis.UsageStatsService{}

	got := ProvideOperators(connectionController, historyJobCleanup, bootstrap, repositoryController, jobQueue, jobCleanup, usageStats)

	require.Equal(t, Operators{
		connectionController,
		historyJobCleanup,
		bootstrap,
		repositoryController,
		jobQueue,
		jobCleanup,
		usageStats,
	}, got)
	for _, op := range got {
		_, ok := op.(registry.CanBeDisabled)
		require.True(t, ok, "%T must report whether it is disabled", op)
	}
}
