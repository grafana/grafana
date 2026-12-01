package operators

import (
	"testing"

	"github.com/stretchr/testify/require"

	provisioningoperators "github.com/grafana/grafana/pkg/operators/provisioning"
	"github.com/grafana/grafana/pkg/registry"
)

func TestProvideOperatorsRunsEveryProvisioningOperator(t *testing.T) {
	connectionController := &provisioningoperators.ConnectionControllerService{}
	repositoryController := &provisioningoperators.RepositoryControllerService{}
	jobQueue := &provisioningoperators.JobQueueService{}
	jobs := &provisioningoperators.JobsService{}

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
