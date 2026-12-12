package provisioning

import (
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/apps/provisioning/pkg/connection"
	"github.com/grafana/grafana/apps/provisioning/pkg/quotas"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/informer"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs/jobqueue"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/webhooks/pullrequest"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
)

// Option hands a provisioning operator a service or setting its host already
// has, in place of the one the operator would build from its [operator]
// config. The standalone operators take none; the Grafana server passes the
// services it shares with the provisioning API, which the loopback clients
// cannot build, and the settings it reads from [provisioning].
type Option func(*ProvisioningRunner)

// withRegisteredRunnerOptions applies the hooks of [RegisterRunnerOptions].
// Only the standalone definitions take it: the hooks build services from the
// [operator] config and remote clients, which a host passing its own lacks.
func withRegisteredRunnerOptions() Option {
	return func(r *ProvisioningRunner) { r.applyRegisteredOptions = true }
}

// WithConnectionFactory supplies the connection factory, so the operator does
// not dial the secrets service over gRPC to decrypt connection secrets.
func WithConnectionFactory(factory connection.Factory) Option {
	return func(r *ProvisioningRunner) { r.connectionFactory = factory }
}

// WithRepositoryFactory supplies the repository factory, so the operator does
// not dial the secrets service over gRPC to decrypt repository secrets.
func WithRepositoryFactory(factory repository.Factory) Option {
	return func(r *ProvisioningRunner) { r.repositoryFactory = factory }
}

// WithResourceClients supplies the clients for the resources repositories
// manage. A host that serves every API group through one config, such as one
// that routes kinds the router alone serves, passes its factory; the operator
// then neither builds per-group clients nor watches manifests, which is the
// host's job.
func WithResourceClients(clients resources.ClientFactory) Option {
	return func(r *ProvisioningRunner) { r.clients = clients }
}

// WithResourceLister supplies what reads the resources a repository manages,
// such as a lister searching unified storage instead of the provisioning API.
func WithResourceLister(lister resources.ResourceLister) Option {
	return func(r *ProvisioningRunner) { r.resourceLister = lister }
}

// WithRepositoryValidator supplies the repository validator, such as one that
// also checks repository URLs against an allowlist.
func WithRepositoryValidator(validator repository.Validator) Option {
	return func(r *ProvisioningRunner) { r.repositoryValidator = validator }
}

// WithQuotaGetter supplies the repository quotas.
func WithQuotaGetter(getter quotas.QuotaGetter) Option {
	return func(r *ProvisioningRunner) { r.quotaGetter = getter }
}

// WithHistoryWriter supplies where finished jobs are recorded. Without it they
// are recorded through the provisioning API.
func WithHistoryWriter(writer jobs.HistoryWriter) Option {
	return func(r *ProvisioningRunner) { r.historyWriter = writer }
}

// WithScreenshotRenderer supplies the renderer of the dashboard screenshots in
// pull request comments. Without it comments carry none.
func WithScreenshotRenderer(renderer pullrequest.ScreenshotRenderer) Option {
	return func(r *ProvisioningRunner) { r.screenshotRenderer = renderer }
}

// WithPullRequestURLs supplies the Grafana URLs linked from pull request
// comments.
func WithPullRequestURLs(urls pullrequest.URLProvider) Option {
	return func(r *ProvisioningRunner) { r.pullRequestURLs = &urls }
}

// WithKeysLister supplies the informer re-list source of each kind, such as a
// lister reading unified storage directly instead of the provisioning API.
func WithKeysLister(keys func(gvr schema.GroupVersionResource) keysapi.Lister) Option {
	return func(r *ProvisioningRunner) { r.keysLister = keys }
}

// WithInformerMetrics supplies the informer metrics, which register once per
// registerer: a host whose registerer already carries them must share them.
func WithInformerMetrics(metrics *informer.ControllerMetrics) Option {
	return func(r *ProvisioningRunner) { r.informerMetrics = metrics }
}

// WithRepositorySettings replaces the repository controller settings read
// from the [operator] and [provisioning] sections.
func WithRepositorySettings(settings RepositorySettings) Option {
	return func(r *ProvisioningRunner) { r.repositorySettings = &settings }
}

// WithJobQueueConfig replaces the job queue settings read from [operator].
func WithJobQueueConfig(cfg jobqueue.Config) Option {
	return func(r *ProvisioningRunner) { r.jobQueueConfig = &cfg }
}

// WithJobsSettings replaces the job and history cleanup settings read from
// [operator].
func WithJobsSettings(settings JobsSettings) Option {
	return func(r *ProvisioningRunner) { r.jobsSettings = &settings }
}
