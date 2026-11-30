package controller

import (
	"fmt"
	"time"

	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
)

// ProvideJobCleanup builds the expired-job reaper. A nil historyWriter records
// reaped jobs through the provisioning API.
func ProvideJobCleanup(common Common, historyWriter jobs.HistoryWriter, expiry time.Duration) (*jobs.JobCleanupController, error) {
	client := common.Client.ProvisioningV0alpha1()
	store, err := jobs.NewJobStore(client, jobs.ClaimExpiry, common.Registry)
	if err != nil {
		return nil, fmt.Errorf("create API client job store: %w", err)
	}
	if historyWriter == nil {
		historyWriter = jobs.NewAPIClientHistoryWriter(client)
	}
	return jobs.NewJobCleanupController(store, historyWriter, expiry), nil
}
