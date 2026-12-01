package operators

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/registry"
	"github.com/grafana/grafana/pkg/registry/apis/folders"
	provisioningapis "github.com/grafana/grafana/pkg/registry/apis/provisioning"
)

func TestProvideOperatorsRunsEveryInProcessOperator(t *testing.T) {
	folderController := &folders.FolderControllerService{}
	connectionController := &provisioningapis.ConnectionControllerService{}
	historyJobCleanup := &provisioningapis.HistoryJobCleanupService{}
	repositoryController := &provisioningapis.RepositoryControllerService{}
	jobQueue := &provisioningapis.JobQueueService{}
	jobCleanup := &provisioningapis.JobCleanupService{}

	got := ProvideOperators(folderController, connectionController, historyJobCleanup, repositoryController, jobQueue, jobCleanup)

	require.Equal(t, Operators{
		folderController,
		connectionController,
		historyJobCleanup,
		repositoryController,
		jobQueue,
		jobCleanup,
	}, got)
	for _, op := range got {
		_, ok := op.(registry.CanBeDisabled)
		require.True(t, ok, "%T must report whether it is disabled", op)
	}
}
