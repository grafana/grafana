package provisioning

import (
	"context"
	"fmt"

	"github.com/open-feature/go-sdk/openfeature"

	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs/jobqueue"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/webhooks/pullrequest"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
)

// buildJobQueue resolves the job queue dependencies from the operator config and
// hands them to jobqueue.ProvideJobQueue, which the API server uses as well.
func buildJobQueue(r *ProvisioningRunner) (*jobqueue.Queue, error) {
	common, err := r.ControllerDeps()
	if err != nil {
		return nil, err
	}

	clients, err := r.ResourceClients()
	if err != nil {
		return nil, fmt.Errorf("failed to get clients: %w", err)
	}
	parsers := resources.NewParserFactory(clients)

	resourceLister, err := r.ResourceLister()
	if err != nil {
		return nil, err
	}

	repoFactory, err := r.RepositoryFactory()
	if err != nil {
		return nil, fmt.Errorf("failed to get repository factory: %w", err)
	}

	pullRequestURLs, err := r.PullRequestURLs()
	if err != nil {
		return nil, err
	}

	screenshotRenderer := r.screenshotRenderer
	if screenshotRenderer == nil {
		screenshotRenderer = pullrequest.NewNoOpRenderer()
	}

	queueConfig := r.JobQueueConfig()
	return jobqueue.ProvideJobQueue(
		queueConfig,
		jobqueue.Dependencies{
			Deps:                common,
			Clients:             clients,
			RepositoryResources: resources.NewRepositoryResourcesFactory(parsers, clients, resourceLister, queueConfig.FolderCountsEnabled),
			ResourceLister:      resourceLister,
			RepoFactory:         repoFactory,
			HistoryWriter:       r.historyWriter,
			PerformanceEnabled:  performanceEnabled,
			ScreenshotRenderer:  screenshotRenderer,
			PullRequestURLs:     pullRequestURLs,
		},
	)
}

// PullRequestURLs returns the supplied URLs or links every pull request
// comment to [ProvisioningRunner.URLProvider].
func (c *ProvisioningRunner) PullRequestURLs() (pullrequest.URLProvider, error) {
	if c.pullRequestURLs != nil {
		return *c.pullRequestURLs, nil
	}
	urlProvider, err := c.URLProvider()
	if err != nil {
		return pullrequest.URLProvider{}, fmt.Errorf("failed to get URL provider: %w", err)
	}
	return pullrequest.URLProvider{Internal: urlProvider, Public: urlProvider}, nil
}

// performanceEnabled is evaluated per job via OpenFeature so the flag behaves
// consistently with the API server.
func performanceEnabled(ctx context.Context) bool {
	return openfeature.NewDefaultClient().Boolean(ctx, featuremgmt.FlagProvisioningPerformance, false, openfeature.TransactionContext(ctx))
}
