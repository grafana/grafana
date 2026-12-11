package router

import (
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gorilla/mux"
	"github.com/grafana/dskit/services"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

type testReadyNotifier struct {
	ready atomic.Bool
}

func (n *testReadyNotifier) SetReady()    { n.ready.Store(true) }
func (n *testReadyNotifier) SetNotReady() { n.ready.Store(false) }

func TestServiceRunsRouterAndRegistersRoutes(t *testing.T) {
	cfg := shutdownTestConfig(t, "", "")
	cfg.ExtJWTAuth.JWKSUrl = "https://jwks.invalid/keys"
	cfg.ExtJWTAuth.Audiences = []string{"grafana"}
	httpRouter := mux.NewRouter()
	ready := &testReadyNotifier{}
	features := featuremgmt.WithFeatures(featuremgmt.FlagGrafanaUseRouterMiddleware)
	router, err := ProvideGrafanaRouter(cfg, nil)
	require.NoError(t, err)
	synctest.Test(t, func(t *testing.T) {
		svc, err := ProvideService(cfg, features, dummyRoutesLoader{}, prometheus.NewRegistry(), router)
		require.NoError(t, err)
		require.NoError(t, svc.RegisterTargetRoutes(httpRouter, ready))

		require.NoError(t, services.StartAndAwaitRunning(t.Context(), svc))
		t.Cleanup(func() {
			require.NoError(t, services.StopAndAwaitTerminated(context.WithoutCancel(t.Context()), svc))
		})

		// Complete initial reconciliation before asking the service to publish readiness.
		synctest.Wait()

		svc.reportReady(t.Context())
		require.True(t, ready.ready.Load())

		recorder := httptest.NewRecorder()
		httpRouter.ServeHTTP(recorder, newAuthenticatedRequest(http.MethodGet, "/apis", nil))
		require.Equal(t, http.StatusOK, recorder.Code)
		require.JSONEq(t, `{"kind":"APIGroupList","apiVersion":"v1","groups":[
		{"name":"discovery","versions":[{"groupVersion":"discovery/v1alpha2","version":"v1alpha2"}],"preferredVersion":{"groupVersion":"discovery/v1alpha2","version":"v1alpha2"}}
	]}`, recorder.Body.String())

		recorder = httptest.NewRecorder()
		httpRouter.ServeHTTP(recorder, newAuthenticatedRequest(http.MethodGet, "/not-owned", nil))
		require.Equal(t, http.StatusNotFound, recorder.Code)

		for _, path := range []string{
			"/apis/unknown.grafana.app/v1/widgets",
			"/openapi/v3/apis/unknown.grafana.app/v1",
		} {
			recorder = httptest.NewRecorder()
			httpRouter.ServeHTTP(recorder, newAuthenticatedRequest(http.MethodGet, path, nil))
			require.Equal(t, http.StatusNotFound, recorder.Code, path)
		}
	})
}

type shutdownTestSource struct {
	backend Backend
	closed  chan struct{}
}

func (s shutdownTestSource) Fetch(context.Context) ([]Backend, int, error) {
	return []Backend{s.backend}, 0, nil
}

func (s shutdownTestSource) Close() { close(s.closed) }

func TestRouterShutdownDrainsBeforeClosingSources(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stream bool
		finish bool
	}{
		{name: "unary finishes", finish: true},
		{name: "stream finishes", stream: true, finish: true},
		{name: "total timeout expires"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const group = "test.grafana.app"
				const path = "/apis/" + group + "/v1/namespaces/stacks-1/widgets"
				const delay, timeout = 2 * time.Second, 5 * time.Second
				cfg := shutdownTestConfig(t, delay.String(), timeout.String())
				httpRouter := mux.NewRouter()
				loopback, err := NewLoopbackRestConfigProvider(httpRouter).GetRestConfig(t.Context())
				require.NoError(t, err)
				source := shutdownTestSource{closed: make(chan struct{})}
				release := make(chan struct{})
				watchEnded := make(chan struct{})
				var parentRequest context.Context
				source.backend = &fakeBackend{
					group: metav1.APIGroup{Name: group},
					key:   group,
					handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
						switch {
						case req.Method == http.MethodPost:
							parentRequest = req.Context()
							if tc.stream {
								_, _ = io.WriteString(w, "start\n")
								w.(http.Flusher).Flush()
							}
							select {
							case <-release:
								resp, err := loopback.Transport.RoundTrip(httptest.NewRequestWithContext(req.Context(), http.MethodGet, path, nil))
								if err != nil {
									t.Error(err)
									return
								}
								_ = resp.Body.Close()
								if resp.StatusCode != http.StatusNoContent {
									t.Errorf("loopback returned %d, want 204", resp.StatusCode)
									return
								}
								if tc.stream {
									_, _ = io.WriteString(w, "finish\n")
								} else {
									w.WriteHeader(http.StatusNoContent)
								}
							case <-source.closed:
								select {
								case <-release:
								case <-req.Context().Done():
								}
								w.WriteHeader(http.StatusBadGateway)
							case <-req.Context().Done():
								w.WriteHeader(http.StatusGatewayTimeout)
							}
						case req.URL.RawQuery == "watch=true":
							<-req.Context().Done()
							close(watchEnded)
							<-source.closed
						default:
							w.WriteHeader(http.StatusNoContent)
						}
					}),
				}
				loader := newSourcesLoader(SourcesLoaderOptions{Sources: []*PolledSource{NewPolledSource("test", source, time.Hour)}})
				svc, err := ProvideService(cfg, featuremgmt.WithFeatures(), loader, prometheus.NewRegistry(), NewGrafanaRouter(nil, nil))
				require.NoError(t, err)
				ready := &testReadyNotifier{}
				require.NoError(t, svc.RegisterTargetRoutes(httpRouter, ready))
				ctx, stop := context.WithCancel(t.Context())
				requestCtx, cancelRequests := context.WithCancel(t.Context())
				t.Cleanup(func() {
					cancelRequests()
					stop()
					require.NoError(t, svc.AwaitTerminated(context.WithoutCancel(t.Context())))
				})
				require.NoError(t, services.StartAndAwaitRunning(ctx, svc))
				synctest.Wait()
				svc.reportReady(t.Context())
				require.True(t, ready.ready.Load())
				require.True(t, svc.router.KnownGroup(group))

				serve := func(method, path string) *httptest.ResponseRecorder {
					rec := httptest.NewRecorder()
					req := httptest.NewRequestWithContext(authenticatedTestContext(requestCtx), method, path, nil)
					httpRouter.ServeHTTP(rec, req)
					return rec
				}
				result, watch := make(chan struct{}), make(chan *httptest.ResponseRecorder, 1)
				record := httptest.NewRecorder()
				go func() {
					defer close(result)
					req := httptest.NewRequestWithContext(authenticatedTestContext(requestCtx), http.MethodPost, path, nil)
					httpRouter.ServeHTTP(record, req)
				}()
				go func() { watch <- serve(http.MethodGet, path+"?watch=true") }()
				synctest.Wait()
				require.NotNil(t, parentRequest, "the non-watch handler must be running")
				if tc.stream {
					require.True(t, record.Flushed)
					require.Equal(t, http.StatusOK, record.Code)
					require.Equal(t, "start\n", record.Body.String())
				}
				started := time.Now()
				stop()
				synctest.Wait()
				require.False(t, ready.ready.Load())
				require.Equal(t, services.Running, loader.State(), "the source must not stop with the parent context")
				require.Equal(t, http.StatusNoContent, serve(http.MethodGet, path).Code, "keep serving during propagation")

				time.Sleep(delay - time.Nanosecond)
				require.Equal(t, http.StatusNoContent, serve(http.MethodGet, path).Code)
				select {
				case <-watchEnded:
					t.Fatal("watch ended before the propagation delay")
				default:
				}
				time.Sleep(time.Nanosecond)
				synctest.Wait()
				rejected := serve(http.MethodGet, path)
				require.Equal(t, http.StatusServiceUnavailable, rejected.Code)
				require.Equal(t, "1", rejected.Header().Get("Retry-After"))
				require.Equal(t, http.StatusServiceUnavailable, serve(http.MethodGet, path+"?watch=true&probe=true").Code)
				require.Equal(t, http.StatusServiceUnavailable, serve(http.MethodGet, "/openapi/v3").Code)
				require.Equal(t, services.Stopping, svc.State())
				require.Equal(t, services.Running, loader.State())
				requireClosed(t, watchEnded, "watch must be canceled when admission closes")
				require.NoError(t, parentRequest.Err(), "non-watch requests must not be canceled")
				resp, err := loopback.Transport.RoundTrip(httptest.NewRequestWithContext(authenticatedTestContext(requestCtx), http.MethodGet, path, nil))
				require.NoError(t, err)
				_ = resp.Body.Close()
				require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode, "independent loopback requests must be rejected")

				if tc.finish {
					close(release)
					<-result
					if tc.stream {
						require.Equal(t, "start\nfinish\n", record.Body.String())
					} else {
						require.Equal(t, http.StatusNoContent, record.Code)
					}
				} else {
					<-source.closed
					require.NoError(t, parentRequest.Err(), "the parent must still be active")
					resp, err := loopback.Transport.RoundTrip(httptest.NewRequestWithContext(parentRequest, http.MethodGet, path, nil))
					require.NoError(t, err)
					_ = resp.Body.Close()
					require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode, "no continuations after the deadline")
					close(release)
					<-result
					require.Equal(t, http.StatusBadGateway, record.Code)
				}
				<-watch
				require.NoError(t, svc.AwaitTerminated(t.Context()))
				require.Equal(t, services.Terminated, loader.State())
				if tc.finish {
					require.Equal(t, delay, time.Since(started), "the watch must not extend the drain")
				} else {
					require.Equal(t, timeout, time.Since(started), "the propagation delay must count towards the total")
				}
			})
		})
	}
}

func requireClosed(t *testing.T, ch <-chan struct{}, msg string) {
	t.Helper()
	select {
	case <-ch:
	default:
		t.Fatal(msg)
	}
}

func shutdownTestConfig(t *testing.T, delay, timeout string) *setting.Cfg {
	t.Helper()
	t.Setenv("GF_ROUTER_SHUTDOWN_DELAY", "")
	t.Setenv("GF_ROUTER_SHUTDOWN_TIMEOUT", "")
	cfg := setting.NewCfg()
	cfg.Target = []string{"router"}
	section := cfg.Raw.Section("router")
	section.Key("shutdown_delay").SetValue(delay)
	section.Key("shutdown_timeout").SetValue(timeout)
	return cfg
}

func TestRouterShutdownSettings(t *testing.T) {
	for _, tc := range []struct {
		name, delay, timeout, wantErr string
		middleware                    bool
		want                          time.Duration
	}{
		{name: "default"},
		{name: "equal", delay: "5s", timeout: "5s", want: 5 * time.Second},
		{name: "delay exceeds timeout", delay: "6s", timeout: "5s", wantErr: "must not exceed"},
		{name: "negative", delay: "-1s", wantErr: "shutdown_delay must be a non-negative duration"},
		{name: "malformed", timeout: "typo", wantErr: "shutdown_timeout must be a non-negative duration"},
		{name: "ignored in middleware", timeout: "typo", middleware: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := shutdownTestConfig(t, tc.delay, tc.timeout)
			if tc.middleware {
				cfg.Target = nil
			}
			svc, err := ProvideService(cfg, featuremgmt.WithFeatures(featuremgmt.FlagGrafanaUseRouterMiddleware), dummyRoutesLoader{}, prometheus.NewRegistry(), NewGrafanaRouter(nil, nil))
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, svc.shutdownDelay)
			require.Equal(t, tc.want, svc.shutdownTimeout)
		})
	}
}

func TestProvideServiceRequiresCollaborators(t *testing.T) {
	cfg := setting.NewCfg()
	features := featuremgmt.WithFeatures()
	_, err := provideTestService(cfg, features, nil)
	require.ErrorContains(t, err, "routes loader is required")
}

func TestServiceRegistersTargetPathPrefixes(t *testing.T) {
	cfg := shutdownTestConfig(t, "", "")
	cfg.ExtJWTAuth.JWKSUrl = "https://jwks.invalid/keys"
	cfg.ExtJWTAuth.Audiences = []string{"grafana"}
	httpRouter := mux.NewRouter()
	features := featuremgmt.WithFeatures()

	svc, err := provideTestService(cfg, features, dummyRoutesLoader{})
	require.NoError(t, err)
	err = svc.RegisterTargetRoutes(httpRouter, nil)
	require.NoError(t, err)

	for _, path := range []string{
		"/apis/example.grafana.app/v1/widgets",
		"/openapi/v3/apis/example.grafana.app/v1",
	} {
		t.Run(path, func(t *testing.T) {
			var match mux.RouteMatch
			require.True(t, httpRouter.Match(newAuthenticatedRequest(http.MethodGet, path, nil), &match))
			require.NoError(t, match.MatchErr)
		})
	}
}

func TestServiceMiddlewareServesTheAPITree(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := setting.NewCfg()
		httpRouter := mux.NewRouter()
		httpRouter.HandleFunc("/apis/legacy.grafana.app/v1", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		})
		httpRouter.NotFoundHandler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusTeapot)
		})
		features := featuremgmt.WithFeatures(featuremgmt.FlagGrafanaUseRouterMiddleware)

		svc, err := provideTestService(cfg, features, dummyRoutesLoader{groups: []string{"dummy-backend-1.ext.grafana.app"}})
		require.NoError(t, err)
		svc.SetUpstream(&fakeEmbeddedAPIServer{groups: []string{"legacy.grafana.app"}, status: http.StatusNoContent})
		require.NoError(t, services.StartAndAwaitRunning(t.Context(), svc))
		t.Cleanup(func() {
			require.NoError(t, services.StopAndAwaitTerminated(context.WithoutCancel(t.Context()), svc))
		})

		// Finish initial route reconciliation before sending middleware requests.
		synctest.Wait()

		require.True(t, svc.router.KnownGroup("dummy-backend-1.ext.grafana.app"))

		{
			recorder := httptest.NewRecorder()
			svc.HandleFunc(recorder, newAuthenticatedRequest(http.MethodGet, "/apis/dummy-backend-1.ext.grafana.app/v0alpha1", nil), httpRouter)

			require.Equal(t, http.StatusOK, recorder.Code)
			require.Equal(t, "dummy backend for group: dummy-backend-1.ext.grafana.app", recorder.Body.String())
		}

		{
			recorder := httptest.NewRecorder()
			svc.HandleFunc(recorder, newAuthenticatedRequest(http.MethodGet, "/apis/legacy.grafana.app/v1", nil), httpRouter)

			require.Equal(t, http.StatusNoContent, recorder.Code)
		}

		{
			recorder := httptest.NewRecorder()
			svc.HandleFunc(recorder, newAuthenticatedRequest(http.MethodGet, "/apis/unknown.grafana.app/v1", nil), httpRouter)

			require.Equal(t, http.StatusNotFound, recorder.Code)
		}

		{
			recorder := httptest.NewRecorder()
			svc.HandleFunc(recorder, newAuthenticatedRequest(http.MethodGet, "/api/health", nil), httpRouter)

			require.Equal(t, http.StatusTeapot, recorder.Code)
		}
	})
}

func TestProvideServiceHonorsFeatureToggle(t *testing.T) {
	cfg := setting.NewCfg()
	loader := dummyRoutesLoader{groups: []string{"dummy-backend-1.ext.grafana.app"}}

	// Without the toggle the router still runs, to keep /apis/discovery current,
	// but leaves every other request to the embedded API server.
	svc, err := provideTestService(cfg, featuremgmt.WithFeatures(), loader)
	require.NoError(t, err)

	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	recorder := httptest.NewRecorder()
	svc.HandleFunc(recorder, newAuthenticatedRequest(http.MethodGet, "/apis/dummy-backend-1.ext.grafana.app/v0alpha1", nil), next)
	require.Equal(t, http.StatusNoContent, recorder.Code)

	recorder = httptest.NewRecorder()
	svc.HandleFunc(recorder, newAuthenticatedRequest(http.MethodGet, manifestDiscoveryList, nil), next)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Contains(t, recorder.Body.String(), `"kind":"AppManifestList"`)
}

// provideTestService builds the service the way wire does: the router first,
// then the service around it.
func provideTestService(cfg *setting.Cfg, features featuremgmt.FeatureToggles, loader RoutesLoader) (*Service, error) {
	r, err := ProvideGrafanaRouter(cfg, nil)
	if err != nil {
		return nil, err
	}
	return ProvideService(cfg, features, loader, prometheus.NewRegistry(), r)
}

// Wire hands the same router to storage, as a ManifestDiscovery, and to the
// service, so storage reads what the running service publishes.
func TestProvideServiceUsesTheProvidedRouter(t *testing.T) {
	r := NewGrafanaRouter(nil, nil)
	svc, err := ProvideService(setting.NewCfg(), featuremgmt.WithFeatures(), dummyRoutesLoader{}, prometheus.NewRegistry(), r)
	require.NoError(t, err)
	require.Same(t, r, svc.router)
}

func TestRouterTargetCloudFallback(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		cfg := shutdownTestConfig(t, "", "")
		cfg.ExtJWTAuth.JWKSUrl = "https://jwks.invalid/keys"
		cfg.ExtJWTAuth.Audiences = []string{"grafana"}
		var opts SourcesLoaderOptions
		if enabled {
			tenant, err := url.Parse("https://tenant.example.com")
			require.NoError(t, err)
			opts.Fallback = newTestFallback(newPerDestinationProxy(tenant, testFallbackTransport(func(req *http.Request) (*http.Response, error) {
				require.Equal(t, "tenant.example.com", req.URL.Host)
				return &http.Response{StatusCode: http.StatusNoContent, Header: make(http.Header), Body: http.NoBody}, nil
			})))
		}
		svc, err := provideTestService(cfg, featuremgmt.WithFeatures(), newSourcesLoader(opts))
		require.NoError(t, err)
		httpRouter := mux.NewRouter()
		httpRouter.NotFoundHandler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
		require.NoError(t, svc.RegisterTargetRoutes(httpRouter, nil))
		recorder := httptest.NewRecorder()
		httpRouter.ServeHTTP(recorder, newAuthenticatedRequest(http.MethodGet, "/apis/example/v1/namespaces/stacks-123/widgets", nil))
		if enabled {
			require.Equal(t, http.StatusNoContent, recorder.Code)
		} else {
			require.Equal(t, http.StatusNotFound, recorder.Code)
		}
	}
}

func TestRouterMiddlewareDoesNotUseFallback(t *testing.T) {
	cfg := setting.NewCfg()
	loader := newSourcesLoader(SourcesLoaderOptions{Fallback: newTestFallback(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("middleware must not use the fallback")
	}))})
	svc, err := provideTestService(cfg, featuremgmt.WithFeatures(featuremgmt.FlagGrafanaUseRouterMiddleware), loader)
	require.NoError(t, err)
	require.NoError(t, svc.RegisterTargetRoutes(mux.NewRouter(), nil))
	// As if its first reconcile succeeded, so the router serves the request.
	svc.router.initialized.Store(true)
	recorder := httptest.NewRecorder()
	svc.HandleFunc(recorder, newAuthenticatedRequest(http.MethodGet, "/apis/unknown/v1/namespaces/stacks-123/widgets", nil), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	require.Equal(t, http.StatusNotFound, recorder.Code)
}

// lifecycleLoader is a routes loader with its own background lifecycle, like
// the cloud loader.
type lifecycleLoader struct {
	dummyRoutesLoader
	services.Service
}

// The service runs the loader's own lifecycle, both inside Grafana and as the
// router module, so it starts and stops with the router.
func TestServiceRunsLoaderLifecycle(t *testing.T) {
	for _, target := range [][]string{nil, {"router"}} {
		cfg := shutdownTestConfig(t, "", "")
		cfg.Target = target
		loader := lifecycleLoader{Service: services.NewIdleService(nil, nil)}
		svc, err := ProvideService(cfg, featuremgmt.WithFeatures(), loader, prometheus.NewRegistry(), NewGrafanaRouter(nil, nil))
		require.NoError(t, err)

		require.NoError(t, services.StartAndAwaitRunning(t.Context(), svc))
		require.Equal(t, services.Running, loader.State())

		require.NoError(t, services.StopAndAwaitTerminated(t.Context(), svc))
		require.Equal(t, services.Terminated, loader.State())
	}
}

func TestRouterShutdownCancelsStartingLoader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := shutdownTestConfig(t, "", "")
		starting, canceled, finish := make(chan struct{}), make(chan struct{}), make(chan struct{})
		loader := lifecycleLoader{Service: services.NewIdleService(func(ctx context.Context) error {
			close(starting)
			<-ctx.Done()
			close(canceled)
			<-finish
			return nil
		}, nil)}
		svc, err := ProvideService(cfg, featuremgmt.WithFeatures(), loader, prometheus.NewRegistry(), NewGrafanaRouter(nil, nil))
		require.NoError(t, err)
		httpRouter := mux.NewRouter()
		require.NoError(t, svc.RegisterTargetRoutes(httpRouter, nil))
		require.NoError(t, svc.StartAsync(t.Context()))
		<-starting
		svc.StopAsync()
		func() {
			defer close(finish)
			synctest.Wait()
			requireClosed(t, canceled, "loader startup should be canceled")
			rec := httptest.NewRecorder()
			httpRouter.ServeHTTP(rec, newAuthenticatedRequest(http.MethodGet, "/apis", nil))
			require.Equal(t, http.StatusServiceUnavailable, rec.Code)
		}()
		err = svc.AwaitTerminated(t.Context())
		require.ErrorIs(t, err, context.Canceled)
		require.Equal(t, services.Terminated, loader.State())
	})
}

func TestRouterShutdownCancelsWatchBeforeDispatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		authStarted, authEnded := make(chan struct{}), make(chan struct{})
		auth := tokenAuthenticatorFunc(func(ctx context.Context, _ string) (identity.Requester, error) {
			close(authStarted)
			<-ctx.Done()
			close(authEnded)
			return nil, ctx.Err()
		})
		r := NewGrafanaRouter(nil, auth)
		svc, err := ProvideService(shutdownTestConfig(t, "", "5s"), featuremgmt.WithFeatures(), dummyRoutesLoader{}, prometheus.NewRegistry(), r)
		require.NoError(t, err)
		httpRouter := mux.NewRouter()
		require.NoError(t, svc.RegisterTargetRoutes(httpRouter, nil))
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/apis/example/v1/widgets?watch=true", nil)
		req.Header.Set(accessTokenHeader, "test-token")
		rec := httptest.NewRecorder()
		go httpRouter.ServeHTTP(rec, req)
		<-authStarted
		require.NoError(t, svc.stopping(nil))
		synctest.Wait()
		requireClosed(t, authEnded, "watch setup should have been canceled before dispatch")
		require.Equal(t, http.StatusServiceUnavailable, rec.Code)
		require.Equal(t, "1", rec.Header().Get("Retry-After"))
	})
}

// A failed loader fails the service.
func TestServiceFailsWhenLoaderFails(t *testing.T) {
	loader := lifecycleLoader{Service: services.NewBasicService(nil, func(ctx context.Context) error {
		return errors.New("poll loop crashed")
	}, nil)}
	svc, err := provideTestService(setting.NewCfg(), featuremgmt.WithFeatures(), loader)
	require.NoError(t, err)

	require.NoError(t, svc.StartAsync(t.Context()))
	err = svc.AwaitTerminated(t.Context())
	require.ErrorContains(t, err, "poll loop crashed")
}

// notifyFailingLoader makes the router fail to start after its loader has.
type notifyFailingLoader struct{ lifecycleLoader }

func (notifyFailingLoader) Notify(context.Context) (<-chan struct{}, error) {
	return nil, errors.New("notify unavailable")
}

// dskit doesn't call stopping when starting fails, so the service must stop a
// loader it already started.
func TestServiceStopsLoaderWhenStartingFails(t *testing.T) {
	loader := notifyFailingLoader{lifecycleLoader{Service: services.NewIdleService(nil, nil)}}
	svc, err := provideTestService(setting.NewCfg(), featuremgmt.WithFeatures(), loader)
	require.NoError(t, err)

	require.ErrorContains(t, services.StartAndAwaitRunning(t.Context(), svc), "notify unavailable")
	require.Equal(t, services.Terminated, loader.State())
}

func TestServiceMiddlewareCapturesAPITrees(t *testing.T) {
	svc := newService(NewGrafanaRouter(dummyRoutesLoader{groups: []string{"owned.grafana.app"}}, nil), prometheus.NewRegistry())
	svc.middleware = true
	require.NoError(t, svc.router.reconcile(t.Context()))

	for _, tc := range []struct {
		target string
		next   bool
		status int // not found, unless set
	}{
		{target: "/apis/dashboard.grafana.app/v1/namespaces/default/dashboards"},
		{target: "/apis/dashboard.grafana.app"},
		{target: "/apis/Not_A.Group/v1/things", status: http.StatusBadRequest},
		{target: "/openapi/v3/apis/dashboard.grafana.app/v1"},
		{target: "/openapi/v3/apis/owned.grafana.app"},
		{target: "/api/dashboards/uid/abc", next: true},
	} {
		t.Run(tc.target, func(t *testing.T) {
			var called bool
			next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				called = true
				w.WriteHeader(http.StatusTeapot)
			})
			rec := httptest.NewRecorder()
			svc.HandleFunc(rec, newAuthenticatedRequest(http.MethodGet, tc.target, nil), next)
			require.Equal(t, tc.next, called)
			switch {
			case tc.next:
				require.Equal(t, http.StatusTeapot, rec.Code)
			case tc.status != 0:
				require.Equal(t, tc.status, rec.Code)
			default:
				require.Equal(t, http.StatusNotFound, rec.Code)
			}
		})
	}
}

// App plugin settings are only served by the router, so enabling them inside
// Grafana also enables the router middleware. The standalone router has no
// embedded API server, so no flag makes it middleware.
func TestMiddlewareEnabledBySettingsAPI(t *testing.T) {
	grafana := setting.NewCfg()
	standalone := setting.NewCfg()
	standalone.Target = []string{"router"}
	for _, tc := range []struct {
		name       string
		cfg        *setting.Cfg
		toggles    []any
		flags      []string // served by OpenFeature only
		middleware bool
		settings   bool
	}{
		{"no flags", grafana, nil, nil, false, false},
		{"router middleware", grafana, []any{featuremgmt.FlagGrafanaUseRouterMiddleware}, nil, true, false},
		{"settings API", grafana, nil, []string{featuremgmt.FlagApppluginsRegisterAPIServer}, true, true},
		{"standalone router with the settings API", standalone, nil, []string{featuremgmt.FlagApppluginsRegisterAPIServer}, false, false},
		{"standalone router with router middleware", standalone, []any{featuremgmt.FlagGrafanaUseRouterMiddleware}, nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			featuremgmt.WithEnabledFlags(t, tc.flags...)
			features := featuremgmt.WithFeatures(tc.toggles...)
			require.Equal(t, tc.middleware, MiddlewareEnabled(tc.cfg, features))
			require.Equal(t, tc.settings, settingsEnabled(tc.cfg))
			svc, err := ProvideService(tc.cfg, features, dummyRoutesLoader{}, prometheus.NewRegistry(), NewGrafanaRouter(nil, nil))
			require.NoError(t, err)
			require.Equal(t, tc.middleware, svc.middleware)
		})
	}
	require.False(t, MiddlewareEnabled(grafana, nil))
	require.False(t, settingsEnabled(grafana))
}

// The router wire provides publishes the manifests compiled into Grafana for
// the groups it serves.
func TestProvideGrafanaRouterHasTheBuiltinManifests(t *testing.T) {
	r, err := ProvideGrafanaRouter(setting.NewCfg(), nil)
	require.NoError(t, err)
	manifests := resource.AppManifests()
	want := make([]string, 0, len(manifests))
	for _, m := range manifests {
		want = append(want, m.Group)
	}
	require.NotEmpty(t, want)
	require.ElementsMatch(t, want, slices.Collect(maps.Keys(r.builtinManifests)))
}
