package provisioning

// Background-service module names of the provisioning operators that
// pkg/operators/provisioning hosts in-process. The background service manager
// orders services by these names, so they stay here, below both packages.
const (
	RepositoryControllerServiceName = "provisioning-repository-controller"
	ConnectionControllerServiceName = "provisioning-connection-controller"
	JobQueueServiceName             = "provisioning-job-queue"
	JobsServiceName                 = "provisioning-jobs"
)
