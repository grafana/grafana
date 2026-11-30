package provisioning

// Background-service module names of the provisioning operators that
// pkg/registry/operators hosts in-process. The background service manager
// orders services by these names, so they stay here, below both packages.
const (
	RepositoryControllerServiceName = "provisioning-repository-controller"
	ConnectionControllerServiceName = "provisioning-connection-controller"
	JobQueueServiceName             = "provisioning-job-queue"
	JobCleanupServiceName           = "provisioning-job-cleanup"
	HistoryJobCleanupServiceName    = "provisioning-history-job-cleanup"
)
