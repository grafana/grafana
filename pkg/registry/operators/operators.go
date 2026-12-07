// Package operators collects the operators Grafana hosts in-process, each run
// as a background service through pkg/operators/inprocess.
package operators

import (
	provisioningoperators "github.com/grafana/grafana/pkg/operators/provisioning"
	"github.com/grafana/grafana/pkg/registry"
	"github.com/grafana/grafana/pkg/registry/apis/folders/foldercontroller"
)

// Operators are the in-process operators the background service registry runs.
type Operators []registry.BackgroundService

// ProvideOperators returns every operator Grafana hosts in-process. A new
// in-process operator is added here rather than to the background service
// registry; a background service that is not an operator is not.
func ProvideOperators(
	folderController *foldercontroller.Service,
	connectionController *provisioningoperators.ConnectionControllerService,
	repositoryController *provisioningoperators.RepositoryControllerService,
	jobQueue *provisioningoperators.JobQueueService,
	jobs *provisioningoperators.JobsService,
) Operators {
	return Operators{
		folderController,
		connectionController,
		repositoryController,
		jobQueue,
		jobs,
	}
}
