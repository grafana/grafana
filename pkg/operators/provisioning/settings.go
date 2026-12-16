package provisioning

import (
	"time"

	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs/jobqueue"
)

// RepositorySettings tune the repository controller.
type RepositorySettings struct {
	// AllowImageRendering is read by the default validator only.
	AllowImageRendering           bool
	MaxIncrementalChanges         int
	ParallelOperations            int
	MinSyncInterval               time.Duration
	WebhookSecretRotationInterval time.Duration
}

// JobsSettings tune the expired-job and historic-job cleanup.
type JobsSettings struct {
	// ClaimExpiry is how long a job claim lasts without renewal before the
	// job is requeued or failed.
	ClaimExpiry time.Duration
	// HistoryExpiration is how long historic jobs are kept; non-positive keeps
	// them forever.
	HistoryExpiration time.Duration
}

// RepositorySettings returns the supplied settings or reads them from:
//
// [operator]
// parallel_operations =
// [provisioning]
// allow_image_rendering =
// max_incremental_changes =
// min_sync_interval =
// webhook_secret_rotation_interval =
func (c *ProvisioningRunner) RepositorySettings() RepositorySettings {
	if c.repositorySettings != nil {
		return *c.repositorySettings
	}
	provisioningSec := c.Cfg.SectionWithEnvOverrides("provisioning")
	return RepositorySettings{
		AllowImageRendering:           provisioningSec.Key("allow_image_rendering").MustBool(false),
		MaxIncrementalChanges:         provisioningSec.Key("max_incremental_changes").MustInt(100),
		ParallelOperations:            c.Cfg.SectionWithEnvOverrides("operator").Key("parallel_operations").MustInt(10),
		MinSyncInterval:               provisioningSec.Key("min_sync_interval").MustDuration(time.Minute),
		WebhookSecretRotationInterval: provisioningSec.Key("webhook_secret_rotation_interval").MustDuration(30 * 24 * time.Hour),
	}
}

// JobQueueConfig returns the supplied settings or reads them from:
//
// [operator]
// concurrent_drivers =
// max_sync_workers =
// max_job_timeout =
// job_interval =
// lease_renewal_interval =
// [provisioning]
// max_file_size =
// sync_resource_timeout =
func (c *ProvisioningRunner) JobQueueConfig() jobqueue.Config {
	if c.jobQueueConfig != nil {
		return *c.jobQueueConfig
	}
	operatorSec := c.Cfg.SectionWithEnvOverrides("operator")

	// The jobs informer resyncs on jobInterval and that resync is the driver's
	// only recovery path for unclaimed jobs. A non-positive value would disable
	// the apiserver informer's resync entirely (and fall back to an unrelated
	// default under NATS), so clamp it to the default instead.
	jobInterval := operatorSec.Key("job_interval").MustDuration(30 * time.Second)
	if jobInterval <= 0 {
		jobInterval = 30 * time.Second
	}

	return jobqueue.Config{
		ConcurrentDrivers:    operatorSec.Key("concurrent_drivers").MustInt(3),
		MaxJobTimeout:        operatorSec.Key("max_job_timeout").MustDuration(20 * time.Minute),
		JobInterval:          jobInterval,
		LeaseRenewalInterval: operatorSec.Key("lease_renewal_interval").MustDuration(jobs.ClaimExpiry / 3),
		MaxSyncWorkers:       operatorSec.Key("max_sync_workers").MustInt(10),
		MaxFileSize:          c.Cfg.ProvisioningMaxFileSize,
		SyncResourceTimeout:  c.Cfg.ProvisioningSyncResourceTimeout,
		FolderCountsEnabled:  c.Cfg.ProvisioningFolderCountsEnabled,
	}
}

// JobsSettings returns the supplied settings or reads them from:
//
// [operator]
// cleanup_interval =
// history_expiration =
func (c *ProvisioningRunner) JobsSettings() JobsSettings {
	if c.jobsSettings != nil {
		return *c.jobsSettings
	}
	operatorSec := c.Cfg.SectionWithEnvOverrides("operator")
	return JobsSettings{
		ClaimExpiry:       operatorSec.Key("cleanup_interval").MustDuration(jobs.ClaimExpiry),
		HistoryExpiration: operatorSec.Key("history_expiration").MustDuration(0),
	}
}
