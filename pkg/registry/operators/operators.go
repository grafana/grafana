// Package operators collects the operators Grafana hosts in-process, each run
// as a background service through pkg/operators/inprocess.
package operators

import (
	"github.com/grafana/grafana/pkg/registry"
	"github.com/grafana/grafana/pkg/registry/apis/folders"
	provisioningapis "github.com/grafana/grafana/pkg/registry/apis/provisioning"
)

// Operators are the in-process operators the background service registry runs.
type Operators []registry.BackgroundService

// ProvideOperators returns every operator Grafana hosts in-process. A new
// in-process operator is added here rather than to the background service
// registry; a background service that is not an operator is not.
func ProvideOperators(
	folderController *folders.FolderControllerService,
	connectionController *provisioningapis.ConnectionControllerService,
	historyJobCleanup *provisioningapis.HistoryJobCleanupService,
	repositoryController *provisioningapis.RepositoryControllerService,
	jobQueue *provisioningapis.JobQueueService,
	jobCleanup *provisioningapis.JobCleanupService,
) Operators {
	return Operators{
		folderController,
		connectionController,
		historyJobCleanup,
		repositoryController,
		jobQueue,
		jobCleanup,
	}
}
