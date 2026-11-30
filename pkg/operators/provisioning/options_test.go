package provisioning

import (
	"context"
	"iter"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"

	apisprovisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/connection"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/informer"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs/jobqueue"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/webhooks/pullrequest"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
	"github.com/grafana/grafana/pkg/setting"
)

func loopbackRuntime() *runner.Runtime {
	return &runner.Runtime{
		Cfg:        setting.NewCfg(),
		Registerer: prometheus.NewRegistry(),
		Tracer:     tracing.NewNoopTracerService(),
		Clients:    runner.NewLoopbackClients(&rest.Config{Host: "https://loopback"}),
	}
}

func TestOptionsSupplyWhatLoopbackClientsCannotBuild(t *testing.T) {
	connectionGVR := apisprovisioning.ConnectionResourceInfo.GroupVersionResource()

	t.Run("without options the connection factory needs remote clients", func(t *testing.T) {
		r, err := newProvisioningRunner(loopbackRuntime())
		require.NoError(t, err)

		_, err = r.ConnectionFactory()
		require.ErrorIs(t, err, runner.ErrNotRemote)
	})

	t.Run("the supplied connection factory is used as is", func(t *testing.T) {
		factory := connection.NewMockFactory(t)
		r, err := newProvisioningRunner(loopbackRuntime(), WithConnectionFactory(factory))
		require.NoError(t, err)

		got, err := r.ConnectionFactory()
		require.NoError(t, err)
		require.Same(t, factory, got)
	})

	t.Run("the informer re-lists through the supplied keys lister and metrics", func(t *testing.T) {
		lister := &stubKeysLister{}
		var listedFor schema.GroupVersionResource
		metrics := informer.NewControllerMetrics(prometheus.NewRegistry())
		r, err := newProvisioningRunner(loopbackRuntime(),
			WithKeysLister(func(gvr schema.GroupVersionResource) keysapi.Lister {
				listedFor = gvr
				return lister
			}),
			WithInformerMetrics(metrics),
		)
		require.NoError(t, err)

		got, err := r.ControllerInformer(connectionGVR)
		require.NoError(t, err)
		require.Equal(t, connectionGVR, listedFor)
		require.Same(t, lister, got.Keys)
		relist, freshness := metrics.Get()
		require.Same(t, relist, got.RelistMetrics)
		require.Same(t, freshness, got.FreshnessMetrics)
	})

	t.Run("supplied informer metrics are not registered again", func(t *testing.T) {
		rt := loopbackRuntime()
		metrics := informer.NewControllerMetrics(rt.Registerer)
		metrics.Get()

		r, err := newProvisioningRunner(rt, WithInformerMetrics(metrics), WithKeysLister(func(gvr schema.GroupVersionResource) keysapi.Lister {
			return keysapi.NewHTTPLister(nil, gvr)
		}))
		require.NoError(t, err)
		require.NotPanics(t, func() {
			_, err = r.ControllerInformer(connectionGVR)
		})
		require.NoError(t, err)
	})
}

func TestRegisteredRunnerOptionsApplyToStandaloneDefinitionsOnly(t *testing.T) {
	originalOptions := registeredRunnerOptions
	t.Cleanup(func() { registeredRunnerOptions = originalOptions })
	applied := 0
	registeredRunnerOptions = []RunnerOption{func(context.Context, *ProvisioningRunner) error {
		applied++
		return nil
	}}

	_, err := newProvisioningRunner(loopbackRuntime(), WithConnectionFactory(connection.NewMockFactory(t)))
	require.NoError(t, err)
	require.Zero(t, applied, "a host passing its own services must not get the standalone hooks")

	_, err = newProvisioningRunner(loopbackRuntime(), withRegisteredRunnerOptions())
	require.NoError(t, err)
	require.Equal(t, 1, applied)
}

func TestSuppliedResourceClientsSkipTheManifestWatcher(t *testing.T) {
	clients := resources.NewMockClientFactory(t)
	r, err := newProvisioningRunner(loopbackRuntime(), WithResourceClients(clients))
	require.NoError(t, err)

	got, err := r.ResourceClients()
	require.NoError(t, err)
	require.Same(t, clients, got)

	manifestServices, err := r.manifestServices()
	require.NoError(t, err)
	require.Empty(t, manifestServices, "the host keeps the clients current")
}

func TestSuppliedServicesAreUsedAsIs(t *testing.T) {
	validator := repository.NewValidator(false, nil)
	urls := pullrequest.URLProvider{Public: func(context.Context, string) string { return "https://grafana" }}
	r, err := newProvisioningRunner(loopbackRuntime(), WithRepositoryValidator(validator), WithPullRequestURLs(urls))
	require.NoError(t, err)

	gotValidator, err := r.RepositoryValidator()
	require.NoError(t, err)
	require.Equal(t, validator, gotValidator)

	gotURLs, err := r.PullRequestURLs()
	require.NoError(t, err)
	require.Equal(t, "https://grafana", gotURLs.Public(t.Context(), "default"))
}

func TestSettings(t *testing.T) {
	t.Run("standalone defaults", func(t *testing.T) {
		r, err := newProvisioningRunner(loopbackRuntime())
		require.NoError(t, err)

		require.Equal(t, RepositorySettings{
			MaxIncrementalChanges:         100,
			ParallelOperations:            10,
			MinSyncInterval:               time.Minute,
			WebhookSecretRotationInterval: 30 * 24 * time.Hour,
		}, r.RepositorySettings())
		require.Equal(t, JobsSettings{ClaimExpiry: jobs.ClaimExpiry}, r.JobsSettings())
		require.Equal(t, 30*time.Second, r.JobQueueConfig().JobInterval)
	})

	t.Run("supplied settings replace the config", func(t *testing.T) {
		repoSettings := RepositorySettings{AllowImageRendering: true, MinSyncInterval: 10 * time.Second}
		queueCfg := jobqueue.Config{JobInterval: time.Minute, ConcurrentDrivers: 3}
		jobsSettings := JobsSettings{HistoryExpiration: time.Hour}
		r, err := newProvisioningRunner(loopbackRuntime(), WithRepositorySettings(repoSettings), WithJobQueueConfig(queueCfg), WithJobsSettings(jobsSettings))
		require.NoError(t, err)

		require.Equal(t, repoSettings, r.RepositorySettings())
		require.Equal(t, queueCfg, r.JobQueueConfig())
		require.Equal(t, jobsSettings, r.JobsSettings())
	})
}

type stubKeysLister struct{}

func (*stubKeysLister) ListKeys(context.Context) (int64, iter.Seq2[keysapi.Key, error]) {
	return 0, func(func(keysapi.Key, error) bool) {}
}
