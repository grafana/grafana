package operators

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/dskit/services"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientrest "k8s.io/client-go/rest"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/connection"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/operators/inprocess"
	provisioningoperators "github.com/grafana/grafana/pkg/operators/provisioning"
	provisioningapis "github.com/grafana/grafana/pkg/registry/apis/provisioning"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/informer"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
	"github.com/grafana/grafana/pkg/setting"
)

const testTimeout = 10 * time.Second

func TestProvisioningServices(t *testing.T) {
	type service interface {
		IsDisabled() bool
		ServiceName() string
	}
	provide := map[string]func(cfg *setting.Cfg, builder *provisioningapis.APIBuilder) service{
		provisioningapis.RepositoryControllerServiceName: func(cfg *setting.Cfg, builder *provisioningapis.APIBuilder) service {
			reg := prometheus.NewRegistry()
			return ProvideRepositoryControllerService(cfg, builder, nil, nil, reg, tracing.NewNoopTracerService(), nil, provisioningapis.ProvideInformerMetrics(reg))
		},
		provisioningapis.ConnectionControllerServiceName: func(cfg *setting.Cfg, builder *provisioningapis.APIBuilder) service {
			reg := prometheus.NewRegistry()
			return ProvideConnectionControllerService(cfg, builder, nil, reg, tracing.NewNoopTracerService(), nil, provisioningapis.ProvideInformerMetrics(reg))
		},
		provisioningapis.JobQueueServiceName: func(cfg *setting.Cfg, builder *provisioningapis.APIBuilder) service {
			reg := prometheus.NewRegistry()
			return ProvideJobQueueService(cfg, builder, nil, reg, tracing.NewNoopTracerService(), nil, provisioningapis.ProvideInformerMetrics(reg), nil)
		},
		provisioningapis.JobsServiceName: func(cfg *setting.Cfg, builder *provisioningapis.APIBuilder) service {
			reg := prometheus.NewRegistry()
			return ProvideJobsService(cfg, builder, reg, tracing.NewNoopTracerService(), nil, provisioningapis.ProvideInformerMetrics(reg))
		},
	}

	for name, provide := range provide {
		t.Run(name, func(t *testing.T) {
			// The background service manager orders services by module name;
			// any other name would start the operator after Core.
			svc := provide(setting.NewCfg(), &provisioningapis.APIBuilder{})
			require.Equal(t, name, svc.ServiceName())
			require.False(t, svc.IsDisabled())

			require.True(t, provide(setting.NewCfg(), nil).IsDisabled(), "must be disabled without the provisioning API")
			require.True(t, provide(&setting.Cfg{DisableControllers: true}, &provisioningapis.APIBuilder{}).IsDisabled(), "must be disabled with the controllers")
		})
	}
}

func TestProvisioningSettingsComeFromTheServerConfig(t *testing.T) {
	t.Run("repository settings keep the server defaults", func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.ProvisioningMinSyncInterval = 10 * time.Second
		cfg.ProvisioningAllowImageRendering = true
		cfg.ProvisioningMaxIncrementalChanges = 15

		require.Equal(t, provisioningoperators.RepositorySettings{
			AllowImageRendering:           true,
			MaxIncrementalChanges:         15,
			ParallelOperations:            10,
			MinSyncInterval:               10 * time.Second,
			WebhookSecretRotationInterval: defaultWebhookSecretRotationInterval,
		}, repositorySettings(cfg))

		cfg.ProvisioningWebhookSecretRotationInterval = time.Hour
		require.Equal(t, time.Hour, repositorySettings(cfg).WebhookSecretRotationInterval)
	})

	t.Run("job queue polls on job_poll_interval", func(t *testing.T) {
		cfg := setting.NewCfg()
		require.Equal(t, setting.ProvisioningJobPollIntervalDefault, jobQueueConfig(cfg).JobInterval)

		cfg.ProvisioningJobPollInterval = time.Minute
		cfg.ProvisioningAllowImageRendering = true
		got := jobQueueConfig(cfg)
		require.Equal(t, time.Minute, got.JobInterval)
		require.True(t, got.AllowImageRendering)
		require.Equal(t, jobs.ClaimExpiry/3, got.LeaseRenewalInterval)
	})

	t.Run("jobs clean history only when it is recorded through the API", func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.ProvisioningHistoryExpiration = time.Hour
		api := newFakeProvisioningAPI(t, nil)
		api.history = nil
		h := newTestProvisioningHost(api)
		h.cfg = cfg
		require.Equal(t, provisioningoperators.JobsSettings{ClaimExpiry: jobs.ClaimExpiry, HistoryExpiration: time.Hour}, h.jobsSettings())

		h.api = newFakeProvisioningAPI(t, nil)
		require.Equal(t, provisioningoperators.JobsSettings{ClaimExpiry: jobs.ClaimExpiry}, h.jobsSettings(), "Loki-backed history stores no HistoricJobs to clean")
	})

	t.Run("history expiration", func(t *testing.T) {
		cfg := setting.NewCfg()
		require.Equal(t, setting.ProvisioningHistoryExpirationDefault, historyExpiration(cfg))

		cfg.ProvisioningHistoryExpiration = time.Hour
		require.Equal(t, time.Hour, historyExpiration(cfg))
	})

	t.Run("controller resync", func(t *testing.T) {
		cfg := setting.NewCfg()
		require.Equal(t, setting.ProvisioningControllerResyncIntervalDefault, provisioningControllerSettings(cfg).Resync)

		cfg.ProvisioningControllerResyncInterval = 5 * time.Minute
		require.Equal(t, 5*time.Minute, provisioningControllerSettings(cfg).Resync)
	})
}

func TestConnectionControllerService_Run(t *testing.T) {
	t.Run("runs the standalone connection operator on the loopback config", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			api := &fakeConnectionsAPI{listed: make(chan string, 1)}
			loopbackReady := make(chan struct{})
			svc := newTestConnectionControllerService(t, func(ctx context.Context) (*clientrest.Config, error) {
				select {
				case <-loopbackReady:
					return &clientrest.Config{Host: "https://loopback", Transport: api}, nil
				case <-ctx.Done():
					return nil, context.Cause(ctx)
				}
			})

			runErr := make(chan error, 1)
			go func() { runErr <- svc.Run(t.Context()) }()
			synctest.Wait()
			require.Empty(t, api.listed, "operator started before the provisioning API was served")

			close(loopbackReady)
			synctest.Wait()
			require.Equal(t, "loopback", <-api.listed, "the controller must read connections through the loopback config")

			svc.StopAsync()
			require.NoError(t, <-runErr)
			require.Equal(t, services.Terminated, svc.State())
		})
	})

	t.Run("stops cleanly before the provisioning API is served", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			svc := newTestConnectionControllerService(t, func(ctx context.Context) (*clientrest.Config, error) {
				<-ctx.Done()
				return nil, context.Cause(ctx)
			})

			runErr := make(chan error, 1)
			go func() { runErr <- svc.Run(t.Context()) }()
			synctest.Wait()

			svc.StopAsync()
			require.NoError(t, <-runErr)
			require.Equal(t, services.Terminated, svc.State())
		})
	})
}

func newTestConnectionControllerService(t *testing.T, awaitStart func(context.Context) (*clientrest.Config, error)) *inprocess.Service {
	t.Helper()
	reg := prometheus.NewRegistry()
	op := provisioningoperators.NewConnectionOperator(
		provisioningoperators.WithConnectionFactory(connection.NewMockFactory(t)),
		provisioningoperators.WithKeysLister(func(gvr schema.GroupVersionResource) keysapi.Lister {
			return keysapi.NewHTTPLister(nil, gvr)
		}),
		provisioningoperators.WithInformerMetrics(informer.NewControllerMetrics(reg)),
	)
	return runInProcess(setting.NewCfg(), reg, provisioningapis.ConnectionControllerServiceName, op, awaitStart, inprocess.Options{Tracer: tracing.NewNoopTracerService()})
}

// fakeConnectionsAPI records the host of the first request, serves an empty
// connection list and holds watches open until the request is cancelled.
type fakeConnectionsAPI struct {
	listed chan string
}

func (f *fakeConnectionsAPI) RoundTrip(req *http.Request) (*http.Response, error) {
	select {
	case f.listed <- req.URL.Host:
	default:
	}
	if req.URL.Query().Get("watch") == "true" {
		<-req.Context().Done()
		return nil, req.Context().Err()
	}
	body := `{"apiVersion":"provisioning.grafana.app/v0alpha1","kind":"ConnectionList","metadata":{"resourceVersion":"1"},"items":[]}`
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}, nil
}

func TestJobsService_Run(t *testing.T) {
	t.Run("cleans expired jobs and historic jobs once the provisioning API is served", func(t *testing.T) {
		deleted := make(chan string, 1)
		api := startFakeJobsAPI(t, func(w http.ResponseWriter, r *http.Request) {
			deleted <- r.PathValue("name")
			writeJSON(t, w, metav1.Status{Status: metav1.StatusSuccess})
		})

		awaitStart, publish := loopbackGate()
		done := runService(t, newTestJobsService(awaitStart))

		publish(&clientrest.Config{Host: api.URL, BearerToken: "loopback-token"})
		assert.Contains(t, receive(t, api.selectors, done), jobs.LabelJobClaim+"<")
		assert.Equal(t, "expired", receive(t, deleted, done))
	})

	t.Run("shutdown cancels an in-flight delete", func(t *testing.T) {
		inFlight := make(chan struct{})
		aborted := make(chan struct{})
		api := startFakeJobsAPI(t, func(w http.ResponseWriter, r *http.Request) {
			// The server only notices the client going away once the body is consumed.
			_, err := io.Copy(io.Discard, r.Body)
			assert.NoError(t, err)
			close(inFlight)
			select {
			case <-r.Context().Done():
				close(aborted)
			case <-t.Context().Done():
			}
		})

		awaitStart, publish := loopbackGate()
		svc := newTestJobsService(awaitStart)
		done := runService(t, svc)
		publish(&clientrest.Config{Host: api.URL, BearerToken: "loopback-token"})

		receive(t, inFlight, done)
		svc.StopAsync()
		require.NoError(t, waitForRun(t, done))
		receive(t, aborted, nil)
	})

	t.Run("stops cleanly before the provisioning API is served", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			awaitStart, _ := loopbackGate()
			svc := newTestJobsService(awaitStart)
			runErr := make(chan error, 1)
			go func() { runErr <- svc.Run(t.Context()) }()
			synctest.Wait()

			svc.StopAsync()
			require.NoError(t, <-runErr)
			require.Equal(t, services.Terminated, svc.State())
		})
	})
}

func newTestJobsService(awaitStart func(context.Context) (*clientrest.Config, error)) *inprocess.Service {
	op := provisioningoperators.NewJobsOperator(provisioningoperators.WithJobsSettings(provisioningoperators.JobsSettings{
		ClaimExpiry:       jobs.ClaimExpiry,
		HistoryExpiration: time.Hour,
	}))
	return runInProcess(setting.NewCfg(), prometheus.NewPedanticRegistry(), provisioningapis.JobsServiceName, op, awaitStart, inprocess.Options{})
}

// loopbackGate stands in for the provisioning API's post-start hook: the
// returned awaitStart blocks until publish hands it the loopback config.
func loopbackGate() (func(context.Context) (*clientrest.Config, error), func(*clientrest.Config)) {
	ready := make(chan *clientrest.Config, 1)
	awaitStart := func(ctx context.Context) (*clientrest.Config, error) {
		select {
		case cfg := <-ready:
			return cfg, nil
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		}
	}
	return awaitStart, func(cfg *clientrest.Config) { ready <- cfg }
}

// runService starts Run in the background and returns its result channel.
// Stopping the service is registered as a cleanup, so a failing test still
// stops it before the fake API server is closed.
func runService(t *testing.T, svc *inprocess.Service) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- svc.Run(t.Context()) }()
	t.Cleanup(func() {
		svc.StopAsync()
		_ = svc.AwaitTerminated(context.WithoutCancel(t.Context()))
	})
	return done
}

// startFakeAPI serves mux and fails the test on any request it does not route.
func startFakeAPI(t *testing.T, mux *http.ServeMux) *httptest.Server {
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusNotFound)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

type fakeJobsAPI struct {
	*httptest.Server
	// selectors receives the label selector of the first expired-job list.
	selectors chan string
}

// startFakeJobsAPI serves no jobs and one expired and one fresh HistoricJob,
// holds watches open, and hands historic-job deletes to onDelete. Blocking
// handlers must also return on t.Context() so that closing the server cannot
// hang.
func startFakeJobsAPI(t *testing.T, onDelete http.HandlerFunc) fakeJobsAPI {
	historicJob := func(name string, age time.Duration) provisioning.HistoricJob {
		return provisioning.HistoricJob{ObjectMeta: metav1.ObjectMeta{
			Namespace:         "ns",
			Name:              name,
			CreationTimestamp: metav1.NewTime(time.Now().Add(-age)),
		}}
	}

	api := fakeJobsAPI{selectors: make(chan string, 1)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /apis/provisioning.grafana.app/v0alpha1/jobs", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer loopback-token", r.Header.Get("Authorization"))
		select {
		case api.selectors <- r.URL.Query().Get("labelSelector"):
		default:
		}
		writeJSON(t, w, provisioning.JobList{
			TypeMeta: metav1.TypeMeta{APIVersion: provisioning.SchemeGroupVersion.String(), Kind: "JobList"},
		})
	})
	serveList(t, mux, "historicjobs", provisioning.HistoricJobList{
		TypeMeta: metav1.TypeMeta{APIVersion: provisioning.SchemeGroupVersion.String(), Kind: "HistoricJobList"},
		ListMeta: metav1.ListMeta{ResourceVersion: "1"},
		Items:    []provisioning.HistoricJob{historicJob("expired", 2*time.Hour), historicJob("fresh", time.Minute)},
	})
	mux.HandleFunc("DELETE /apis/provisioning.grafana.app/v0alpha1/namespaces/ns/historicjobs/{name}", onDelete)
	api.Server = startFakeAPI(t, mux)
	return api
}

// receive waits for a value on ch. It fails if Run returns first (when done is
// non-nil) or the deadline passes.
func receive[T any](t *testing.T, ch <-chan T, done <-chan error) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case err := <-done:
		t.Fatalf("Run returned before the expected event: %v", err)
	case <-time.After(testTimeout):
		t.Fatal("timed out waiting for the expected event")
	}
	var zero T
	return zero
}

func waitForRun(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(testTimeout):
		t.Fatal("timed out waiting for Run to return")
		return nil
	}
}
