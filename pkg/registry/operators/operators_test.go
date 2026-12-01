package operators

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/registry"
)

func TestProvideOperatorsRunsEveryProvisioningOperator(t *testing.T) {
	connectionController := &ConnectionControllerService{}
	repositoryController := &RepositoryControllerService{}
	jobQueue := &JobQueueService{}
	jobs := &JobsService{}

	got := ProvideOperators(connectionController, repositoryController, jobQueue, jobs)

	require.Equal(t, Operators{
		connectionController,
		repositoryController,
		jobQueue,
		jobs,
	}, got)
	for _, op := range got {
		_, ok := op.(registry.CanBeDisabled)
		require.True(t, ok, "%T must report whether it is disabled", op)
	}
}
