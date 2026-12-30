package provisioning_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/grafana/dskit/services"
	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/rest"

	"github.com/grafana/grafana/apps/provisioning/pkg/connection"
	client "github.com/grafana/grafana/apps/provisioning/pkg/generated/clientset/versioned"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	storagev0 "github.com/grafana/grafana/pkg/apis/storage/v0alpha1"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/operators/provisioning"
	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/operators/standalone"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
	"github.com/grafana/grafana/pkg/server"
	"github.com/grafana/grafana/pkg/setting"
)

func TestControllersOwnNATSSubscriber(t *testing.T) {
	for _, controller := range []struct {
		name string
		run  func(context.Context, server.OperatorDependencies) error
		// Controllers that read managed resources keep their kinds current.
		watchesManifests bool
	}{
		{"repository", standalone.ServerOperator(provisioning.RepoOperator).RunFunc, true},
		{"connection", standalone.ServerOperator(provisioning.ConnectionOperator).RunFunc, false},
		{"job queue", standalone.ServerOperator(provisioning.JobQueueOperator).RunFunc, true},
	} {
		t.Run(controller.name, func(t *testing.T) {
			srv, err := natsserver.NewServer(&natsserver.Options{Host: "127.0.0.1", Port: natsserver.RANDOM_PORT, NoLog: true, NoSigs: true})
			require.NoError(t, err)
			go srv.Start()
			t.Cleanup(func() { srv.Shutdown(); srv.WaitForShutdown() })
			require.True(t, srv.ReadyForConnections(5*time.Second))

			cfg := setting.NewCfg()
			cfg.NATS = setting.NATSSettings{Enabled: true, Mode: setting.NATSModeExternal, ClientURLs: []string{srv.ClientURL()}}

			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if strings.HasSuffix(r.URL.Path, "/"+utils.ListKeysPathSegment) {
					_, _ = fmt.Fprintf(w, `{"apiVersion":%q,"kind":%q,"resourceVersion":"1","items":[]}`, storagev0.APIVERSION, storagev0.KindListKeyResponse)
					return
				}
				kinds := map[string]string{"repositories": "RepositoryList", "connections": "ConnectionList", "jobs": "JobList"}
				kind := kinds[r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]]
				if kind == "" {
					t.Errorf("unexpected API request: %s", r.URL)
					http.NotFound(w, r)
					return
				}
				_, _ = fmt.Fprintf(w, `{"apiVersion":"provisioning.grafana.app/v0alpha1","kind":%q,"metadata":{"resourceVersion":"1"},"items":[]}`, kind)
			}))
			t.Cleanup(api.Close)
			restCfg := &rest.Config{Host: api.URL, APIPath: "/apis"}
			provisioningClient, err := client.NewForConfig(restCfg)
			require.NoError(t, err)
			manifestWatcher := services.NewIdleService(nil, nil)
			provisioning.SetRegisteredRunnerOptions(t, func(_ context.Context, r *provisioning.ProvisioningRunner) error {
				r.Tracer = tracing.NewNoopTracerService()
				repositoryFactory, err := repository.ProvideFactory(nil, nil, r.Tracer)
				if err != nil {
					return err
				}
				connectionFactory, err := connection.ProvideFactory(nil, nil, r.Tracer)
				if err != nil {
					return err
				}
				r.SetTestDeps(provisioning.TestDeps{
					ProvisioningClient: provisioningClient,
					ProvisioningREST:   restCfg,
					Clients:            resources.NewMockClientFactory(t),
					ManifestWatcher:    manifestWatcher,
					RepositoryFactory:  repositoryFactory,
					ConnectionFactory:  connectionFactory,
				})
				return nil
			})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			health := server.NewHealthNotifier()
			done := make(chan error, 1)
			go func() {
				done <- controller.run(ctx, server.OperatorDependencies{Config: cfg, Registerer: prometheus.NewRegistry(), HealthNotifier: health})
			}()
			require.NoError(t, wait.PollUntilContextTimeout(ctx, 10*time.Millisecond, 10*time.Second, true, func(context.Context) (bool, error) {
				select {
				case err := <-done:
					return false, fmt.Errorf("controller stopped before becoming ready (error: %v)", err)
				default:
				}
				stats, err := srv.Varz(nil)
				return health.IsReady() && err == nil && stats.TotalConnections == 1 && stats.Connections == 1 && stats.Subscriptions > 0, err
			}), "controller must own an active subscriber before becoming ready")
			cancel()
			select {
			case err := <-done:
				require.NoError(t, err)
			case <-time.After(5 * time.Second):
				t.Fatal("controller did not stop")
			}
			require.Eventually(t, func() bool { return srv.NumClients() == 0 }, time.Second, time.Millisecond, "controller must close its subscriber on shutdown")
			if controller.watchesManifests {
				require.Equal(t, services.Terminated, manifestWatcher.State(), "controller must stop its manifest watcher on shutdown")
			} else {
				require.Equal(t, services.New, manifestWatcher.State())
			}
		})
	}
}

func TestRunPassesSuppliedDependenciesToProvisioningRunner(t *testing.T) {
	tracer := tracing.NewNoopTracerService()
	registerer := prometheus.NewRegistry()
	globalProvider := otel.GetTracerProvider()
	globalPropagator := otel.GetTextMapPropagator()

	var r *provisioning.ProvisioningRunner
	op := runner.Operator{Name: "test", NoNATS: true, Build: func(rt *runner.Runtime) (*runner.Parts, error) {
		var err error
		r, err = provisioning.NewProvisioningRunner(rt)
		require.NoError(t, err)
		return nil, context.Canceled
	}}
	err := standalone.Run(t.Context(), op, server.OperatorDependencies{Config: setting.NewCfg(), Tracer: tracer, Registerer: registerer, HealthNotifier: server.NewHealthNotifier()})
	require.ErrorIs(t, err, context.Canceled)

	require.Same(t, tracer, r.Tracer)
	require.Same(t, registerer, r.Registerer)
	require.Same(t, globalProvider, otel.GetTracerProvider(), "a supplied tracer must leave the global provider alone")
	require.Equal(t, globalPropagator, otel.GetTextMapPropagator(), "a supplied tracer must leave the global propagator alone")
}
