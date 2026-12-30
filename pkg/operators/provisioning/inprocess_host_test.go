package provisioning

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"
	clientrest "k8s.io/client-go/rest"

	apisprovisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/connection"
	"github.com/grafana/grafana/apps/provisioning/pkg/quotas"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/operators/inprocess"
	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/informer"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/webhooks/pullrequest"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
	"github.com/grafana/grafana/pkg/setting"
)

func TestProvisioningHostOptions(t *testing.T) {
	api := newFakeProvisioningAPI(t, nil)
	h := newTestServerHost(api)

	r := &ProvisioningRunner{Runtime: &runner.Runtime{Cfg: setting.NewCfg()}}
	for _, opt := range h.options() {
		opt(r)
	}

	repoFactory, err := r.RepositoryFactory()
	require.NoError(t, err)
	require.Same(t, api.repoFactory, repoFactory)
	connFactory, err := r.ConnectionFactory()
	require.NoError(t, err)
	require.Same(t, api.connFactory, connFactory)
	clients, err := r.ResourceClients()
	require.NoError(t, err)
	require.Same(t, api.clients, clients)
	lister, err := r.ResourceLister()
	require.NoError(t, err)
	require.Same(t, api.lister, lister)
	validator, err := r.RepositoryValidator()
	require.NoError(t, err)
	require.Same(t, api.validator, validator)
	quotaGetter, err := r.QuotaGetter()
	require.NoError(t, err)
	require.Same(t, api.quotas, quotaGetter)

	watcher, err := r.ManifestWatcher()
	require.NoError(t, err)
	require.Nil(t, watcher, "the API server keeps the supplied clients in sync")
}

func TestJobQueueHostOptions(t *testing.T) {
	h := newTestServerHost(newFakeProvisioningAPI(t, nil))
	h.cfg.AppURL = "https://grafana.internal/"
	h.cfg.ProvisioningPublicRootURL = "https://grafana.example.com/"
	screenshots := pullrequest.NewNoOpRenderer()

	r := &ProvisioningRunner{Runtime: &runner.Runtime{Cfg: setting.NewCfg()}}
	for _, opt := range h.jobQueueOptions(screenshots) {
		opt(r)
	}

	require.Same(t, screenshots, r.screenshotRenderer)
	urls, err := r.PullRequestURLs()
	require.NoError(t, err)
	assert.Equal(t, "https://grafana.internal/", urls.Internal(t.Context(), "default"), "links keep the app URL")
	assert.Equal(t, "https://grafana.example.com/", urls.Public(t.Context(), "default"), "images use the public root URL")
}

func TestAwaitBootstrap(t *testing.T) {
	t.Run("waits for both the provisioning API and the bootstrap repository", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			awaitLoopback, publish := loopbackGate()
			api := newFakeProvisioningAPI(t, awaitLoopback)
			bootstrap := make(fakeBootstrap)

			got := make(chan *clientrest.Config, 1)
			go func() {
				cfg, err := awaitBootstrap(api, bootstrap)(t.Context())
				assert.NoError(t, err)
				got <- cfg
			}()

			want := &clientrest.Config{Host: "https://loopback"}
			publish(want)
			synctest.Wait()
			require.Empty(t, got, "started before the bootstrap repository was reconciled")

			close(bootstrap)
			synctest.Wait()
			require.Same(t, want, <-got)
		})
	})

	t.Run("returns the cause when cancelled while waiting for bootstrap", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			awaitLoopback, publish := loopbackGate()
			api := newFakeProvisioningAPI(t, awaitLoopback)
			cause := errors.New("shutting down")
			ctx, cancel := context.WithCancelCause(t.Context())

			errs := make(chan error, 1)
			go func() {
				_, err := awaitBootstrap(api, make(fakeBootstrap))(ctx)
				errs <- err
			}()
			publish(&clientrest.Config{})
			synctest.Wait()

			cancel(cause)
			require.ErrorIs(t, <-errs, cause)
		})
	})
}

func TestRepositoryControllerService_Run(t *testing.T) {
	repo := apisprovisioning.Repository{
		TypeMeta:   metav1.TypeMeta{APIVersion: apisprovisioning.SchemeGroupVersion.String(), Kind: "Repository"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "repo", Generation: 1, ResourceVersion: "1"},
		Spec:       apisprovisioning.RepositorySpec{Type: apisprovisioning.LocalRepositoryType},
	}
	mux := http.NewServeMux()
	serveList(t, mux, "repositories", apisprovisioning.RepositoryList{
		TypeMeta: metav1.TypeMeta{APIVersion: apisprovisioning.SchemeGroupVersion.String(), Kind: "RepositoryList"},
		ListMeta: metav1.ListMeta{ResourceVersion: "1"},
		Items:    []apisprovisioning.Repository{repo},
	})
	mux.HandleFunc("PATCH /apis/provisioning.grafana.app/v0alpha1/namespaces/ns/repositories/repo/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, repo)
	})
	server := startFakeAPI(t, mux)

	awaitLoopback, publish := loopbackGate()
	api := newFakeProvisioningAPI(t, awaitLoopback)
	built := make(chan string, 1)
	api.repoFactory.EXPECT().Build(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, r *apisprovisioning.Repository) (repository.Repository, error) {
		select {
		case built <- r.Name:
		default:
		}
		return nil, errors.New("stop after build")
	}).Maybe()
	bootstrap := make(fakeBootstrap)
	done := runService(t, newTestServerHost(api).repositoryController(bootstrap, inprocess.Options{Tracer: tracing.NewNoopTracerService()}).Service)

	publish(&clientrest.Config{Host: server.URL})
	close(bootstrap)
	assert.Equal(t, "repo", receive(t, built, done), "the controller must build repositories with the API's factory")
}

func TestJobQueueService_Run(t *testing.T) {
	job := apisprovisioning.Job{
		TypeMeta:   metav1.TypeMeta{APIVersion: apisprovisioning.SchemeGroupVersion.String(), Kind: "Job"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "job", ResourceVersion: "1"},
		Spec:       apisprovisioning.JobSpec{Action: apisprovisioning.JobActionPull, Repository: "missing", Pull: &apisprovisioning.SyncJobOptions{}},
	}
	mux := http.NewServeMux()
	serveList(t, mux, "jobs", apisprovisioning.JobList{
		TypeMeta: metav1.TypeMeta{APIVersion: apisprovisioning.SchemeGroupVersion.String(), Kind: "JobList"},
		ListMeta: metav1.ListMeta{ResourceVersion: "1"},
		Items:    []apisprovisioning.Job{job},
	})
	// The queue only deletes a finished job it still holds the claim on, so the
	// fake keeps the claim it last stored.
	var (
		mu      sync.Mutex
		stored  = job
		deleted = make(chan struct{})
	)
	mux.HandleFunc("/apis/provisioning.grafana.app/v0alpha1/namespaces/ns/jobs/job", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			writeJSON(t, w, stored)
		case http.MethodPut:
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&stored))
			writeJSON(t, w, stored)
		case http.MethodDelete:
			close(deleted)
			writeJSON(t, w, metav1.Status{Status: metav1.StatusSuccess})
		default:
			t.Errorf("unexpected %s on the job", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("GET /apis/provisioning.grafana.app/v0alpha1/namespaces/ns/repositories/missing", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		writeJSON(t, w, metav1.Status{Status: metav1.StatusFailure, Reason: metav1.StatusReasonNotFound, Code: http.StatusNotFound})
	})
	server := startFakeAPI(t, mux)

	awaitLoopback, publish := loopbackGate()
	api := newFakeProvisioningAPI(t, awaitLoopback)
	written := make(chan *apisprovisioning.Job, 1)
	api.history.EXPECT().WriteJob(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, j *apisprovisioning.Job) error {
		written <- j
		return nil
	})
	done := runService(t, newTestServerHost(api).jobQueue(pullrequest.NewNoOpRenderer(), inprocess.Options{Tracer: tracing.NewNoopTracerService()}).Service)

	publish(&clientrest.Config{Host: server.URL})
	got := receive(t, written, done)
	assert.Equal(t, "job", got.Name, "finished jobs must be recorded by the API's history writer")
	assert.Equal(t, apisprovisioning.JobStateError, got.Status.State)
	receive(t, deleted, done)
}

// fakeProvisioningAPI hands out mocks, so tests can tell whether the operator
// uses the provisioning API's services rather than building its own.
type fakeProvisioningAPI struct {
	awaitLoopback func(context.Context) (*clientrest.Config, error)
	repoFactory   *repository.MockFactory
	connFactory   *connection.MockFactory
	clients       *resources.MockClientFactory
	lister        *resources.MockResourceLister
	validator     *fakeValidator
	quotas        *fakeQuotaGetter
	history       *jobs.MockHistoryWriter
}

func newFakeProvisioningAPI(t *testing.T, awaitLoopback func(context.Context) (*clientrest.Config, error)) *fakeProvisioningAPI {
	return &fakeProvisioningAPI{
		awaitLoopback: awaitLoopback,
		repoFactory:   repository.NewMockFactory(t),
		connFactory:   connection.NewMockFactory(t),
		clients:       resources.NewMockClientFactory(t),
		lister:        resources.NewMockResourceLister(t),
		validator:     &fakeValidator{},
		quotas:        &fakeQuotaGetter{},
		history:       jobs.NewMockHistoryWriter(t),
	}
}

func (f *fakeProvisioningAPI) AwaitLoopbackConfig(ctx context.Context) (*clientrest.Config, error) {
	return f.awaitLoopback(ctx)
}
func (f *fakeProvisioningAPI) GetRepoFactory() repository.Factory          { return f.repoFactory }
func (f *fakeProvisioningAPI) GetConnectionFactory() connection.Factory    { return f.connFactory }
func (f *fakeProvisioningAPI) GetResourceClients() resources.ClientFactory { return f.clients }
func (f *fakeProvisioningAPI) GetResourceLister() resources.ResourceLister { return f.lister }
func (f *fakeProvisioningAPI) GetRepoValidator() repository.Validator      { return f.validator }
func (f *fakeProvisioningAPI) GetQuotaGetter() quotas.QuotaGetter          { return f.quotas }

func (f *fakeProvisioningAPI) HistoryWriter() jobs.HistoryWriter {
	if f.history == nil {
		return nil
	}
	return f.history
}

type fakeValidator struct{}

func (*fakeValidator) Validate(context.Context, *apisprovisioning.Repository) field.ErrorList {
	return nil
}

type fakeQuotaGetter struct{}

func (*fakeQuotaGetter) GetQuotaStatus(context.Context, string) (apisprovisioning.QuotaStatus, error) {
	return apisprovisioning.QuotaStatus{}, nil
}

type fakeBootstrap chan struct{}

func (b fakeBootstrap) Done() <-chan struct{} { return b }

// newTestServerHost lists informer keys over HTTP, as the standalone
// operator does, because the tests have no unified storage.
func newTestServerHost(api apiServices) ServerHost {
	reg := prometheus.NewPedanticRegistry()
	return ServerHost{
		cfg:      setting.NewCfg(),
		api:      api,
		registry: reg,
		keys: func(gvr schema.GroupVersionResource) keysapi.Lister {
			return keysapi.NewHTTPLister(nil, gvr)
		},
		informerMetrics: informer.NewControllerMetrics(reg),
	}
}

// serveList serves list on the cluster-wide resource path, rejects streaming
// lists so informers fall back to list+watch, and holds watches open.
func serveList(t *testing.T, mux *http.ServeMux, resource string, list any) {
	mux.HandleFunc("GET /apis/provisioning.grafana.app/v0alpha1/"+resource, func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		switch {
		case query.Get("sendInitialEvents") == "true":
			w.WriteHeader(http.StatusBadRequest)
			writeJSON(t, w, metav1.Status{Status: metav1.StatusFailure, Reason: metav1.StatusReasonBadRequest, Code: http.StatusBadRequest})
		case query.Get("watch") == "true":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			select {
			case <-r.Context().Done():
			case <-t.Context().Done():
			}
		default:
			writeJSON(t, w, list)
		}
	})
}

func writeJSON(t *testing.T, w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	assert.NoError(t, json.NewEncoder(w).Encode(v))
}
