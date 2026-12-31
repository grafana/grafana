package router

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/gorilla/mux"
	"github.com/grafana/dskit/services"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana/pkg/services/authn"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/util"
)

const readinessPollInterval = time.Second

// ReadyNotifier reports the router's readiness through the module server's
// shared health endpoint.
type ReadyNotifier interface {
	SetReady()
	SetNotReady()
}

// Service runs GrafanaRouter in either the full Grafana server or a dskit
// module target.
type Service struct {
	*services.BasicService

	router  *GrafanaRouter
	ready   ReadyNotifier
	metrics *routerMetrics

	standalone bool
	middleware bool

	shutdownDelay   time.Duration
	shutdownTimeout time.Duration
	targetRequests  handlerUse

	// upstream is the embedded API server, whose groups the router serves in
	// middleware mode.
	upstream embeddedUpstream

	// loaderLifecycle is the routes loader's own background lifecycle (such as
	// sources loader's poll loops), which this service starts, stops and watches.
	// Both are nil for a loader without one; a nil watcher's channel never fires.
	loaderLifecycle services.Service
	loaderFailures  *services.FailureWatcher
}

const (
	// routerSection holds the router's own settings. The [router.aggregate.<name>]
	// and [router.dev.<name>] sections are separate, and have their own prefixes.
	routerSection = "router"
	// statusOpenKey lets requesters with the Admin role read the status, and
	// not only Grafana admins. It is on by default in development, and off
	// elsewhere.
	statusOpenKey = "status_open_to_admin"
)

// ProvideGrafanaRouter creates the router without its routes loader, which
// ProvideService attaches. The loader depends on storage, and in-process
// storage reads the router's published manifests (as a ManifestDiscovery), so
// building the router first keeps the dependency graph acyclic.
func ProvideGrafanaRouter(cfg *setting.Cfg, admission Admission) (*GrafanaRouter, error) {
	var auth authn.TokenAuthenticator
	if standaloneRouter(cfg) {
		var err error
		auth, err = authn.NewGrafanaTokenAuthenticator(cfg)
		if err != nil {
			return nil, err
		}
	}
	r := NewGrafanaRouter(nil, auth)
	r.admission = admission
	r.statusOpenToAdmin = cfg.SectionWithEnvOverrides(routerSection).Key(statusOpenKey).MustBool(cfg.Env == setting.Dev)
	r.podName = podName()
	r.builtinGroups = builtinGroups(context.Background(), resource.AppManifests())
	internalGroups, err := util.SplitStringWithError(cfg.SectionWithEnvOverrides(routerSection).Key("internal_groups").MustString(""))
	if err != nil {
		return nil, fmt.Errorf("%s: internal_groups: %w", routerSection, err)
	}
	if err := r.SetGroupVisibility(internalGroups, nil); err != nil {
		return nil, err
	}
	return r, nil
}

// ProvideService creates the router service around router, attaching loader.
// RegisterTargetRoutes enables it for the router module. Inside Grafana it
// always runs, so the /apis/discovery tree stays current; the middleware
// feature toggle controls whether it routes any other request.
func ProvideService(cfg *setting.Cfg, features featuremgmt.FeatureToggles, loader RoutesLoader, reg prometheus.Registerer, router *GrafanaRouter) (*Service, error) {
	if loader == nil {
		return nil, fmt.Errorf("routes loader is required")
	}
	router.loader = loader
	if source, ok := loader.(customAPIsSource); ok {
		router.SetCustomAPIs(source.CustomAPIs(), CustomAPILimits{})
	}

	s := newService(router, reg)
	s.standalone = standaloneRouter(cfg)
	if s.standalone {
		if err := s.readShutdownSettings(cfg.SectionWithEnvOverrides(routerSection)); err != nil {
			return nil, fmt.Errorf("%s: %w", routerSection, err)
		}
	}
	s.middleware = MiddlewareEnabled(cfg, features)
	if lifecycle, ok := loader.(services.Service); ok {
		s.loaderLifecycle = lifecycle
		s.loaderFailures = services.NewFailureWatcher()
		s.loaderFailures.WatchService(lifecycle)
	}
	// In middleware mode the router serves the whole /apis tree, so it serves
	// the embedded API server's groups too.
	if s.middleware {
		router.loader = newEmbeddedLoader(loader, &s.upstream)
	}
	return s, nil
}

func (s *Service) readShutdownSettings(section *setting.DynamicSection) error {
	var err error
	if s.shutdownDelay, err = parseDurationKey(section, "shutdown_delay", 0); err != nil {
		return err
	}
	if s.shutdownTimeout, err = parseDurationKey(section, "shutdown_timeout", 0); err != nil {
		return err
	}
	if s.shutdownDelay > s.shutdownTimeout {
		return fmt.Errorf("shutdown_delay (%s) must not exceed shutdown_timeout (%s)", s.shutdownDelay, s.shutdownTimeout)
	}
	return nil
}

// SetUpstream gives the router the embedded API server's handler, once the
// server has started. In middleware mode the router serves the server's groups
// through it. The router starts after the server, so it is set before the
// router's first reconcile.
func (s *Service) SetUpstream(handler http.Handler) {
	s.upstream.set(handler)
}

// MiddlewareEnabled reports whether the router serves API groups ahead of the
// embedded API server, as MiddlewareEnabled decided at startup.
func (s *Service) MiddlewareEnabled() bool {
	return s.middleware
}

// RegisterTargetRoutes enables the service and mounts it on the dskit module server.
func (s *Service) RegisterTargetRoutes(httpRouter *mux.Router, ready ReadyNotifier) error {
	if !s.standalone || httpRouter == nil {
		return nil // do not register!
	}

	s.ready = ready

	// The standalone router is never middleware, so the loader's handler for
	// unregistered groups always applies.
	if loader, ok := s.router.loader.(unregisteredGroupLoader); ok {
		s.router.unregisteredGroupHandler = loader.UnregisteredGroupHandler()
	}

	for _, path := range []string{APIsPrefix, OpenAPIV3Prefix} {
		handler := s.instrumentedTarget(s.router.handlerFor(path))
		httpRouter.Handle(path, handler)
		httpRouter.PathPrefix(path + "/").Handler(handler)
	}
	return nil
}

func (s *Service) instrumentedTarget(handle http.HandlerFunc, parseInfo bool) http.HandlerFunc {
	serve := func(w http.ResponseWriter, req *http.Request) {
		ctx := req.Context()
		info := outcomeOf(req).info
		watch := info != nil && info.Verb == "watch"
		track := !watch && s.shutdownTimeout > 0
		continues := func() bool {
			parent, _ := ctx.Value(targetRequestKey{}).(targetRequest)
			return track && parent.service == s && parent.lifetime.Err() == nil
		}
		if !s.targetRequests.enter(track, continues) {
			serveShuttingDown(w, req)
			return
		}
		switch {
		case watch:
			watchCtx, cancel := context.WithCancelCause(ctx)
			defer cancel(nil)
			stop := context.AfterFunc(s.router.watches, func() { cancel(errRouterShuttingDown) })
			defer stop()
			if s.router.watches.Err() != nil {
				serveShuttingDown(w, req)
				return
			}
			ctx = context.WithValue(watchCtx, targetWatchCallerKey{}, ctx)
		case track:
			defer s.targetRequests.exit()
			lifetime, cancel := context.WithCancel(ctx)
			defer cancel()
			ctx = context.WithValue(lifetime, targetRequestKey{}, targetRequest{s, lifetime})
		}
		handle(w, req.WithContext(ctx))
	}
	return func(w http.ResponseWriter, req *http.Request) {
		s.metrics.instrument(s.router, w, req, serve, parseInfo)
	}
}

func newService(router *GrafanaRouter, reg prometheus.Registerer) *Service {
	s := &Service{
		router:  router,
		metrics: newRouterMetrics(reg),
	}
	s.router.onBreakerChange = s.metrics.breakerChanged
	s.router.onDiscovery = s.metrics.discoveryResult
	s.router.onBackendFailure = s.metrics.backendFailure
	s.router.onGroupsRemoved = s.metrics.forgetGroups
	// The collector reads this router's state, so another router's must not be
	// reused for it. A second router on one registry, as in tests, goes
	// unreported rather than panicking.
	var already prometheus.AlreadyRegisteredError
	collectors := append([]prometheus.Collector{newRouterCollector(s.router)}, newLoaderCounterCollectors(s.router.loader)...)
	collectors = append(collectors, newLoaderDurationCollectors(s.router.loader)...)
	for _, collector := range collectors {
		if err := reg.Register(collector); err != nil && !errors.As(err, &already) {
			panic(err)
		}
	}
	s.BasicService = services.NewBasicService(s.starting, s.running, s.stopping).WithName("router")
	return s
}

// HandleFunc serves through the router when enabled and otherwise delegates.
// When enabled, the router serves the whole /apis and /openapi/v3 trees, the
// embedded API server's groups included. The /apis/discovery tree is the
// router's own, so it is served either way.
//
// Until the router first becomes ready, it hasn't loaded the embedded server's groups,
// so next, the embedded server, keeps serving them. In-process clients start
// before the router does, such as app installers, and the router's own
// loading calls the server through them.
func (s *Service) HandleFunc(w http.ResponseWriter, req *http.Request, next http.Handler) {
	path := req.URL.Path
	if handle, parseInfo := s.router.handlerFor(path); handle != nil &&
		(isDiscoveryPath(path) || s.middleware && s.router.initialized.Load()) {
		s.metrics.instrument(s.router, w, req, handle, parseInfo)
		return
	}
	next.ServeHTTP(w, req)
}

// Run adapts Service to the full server's background-service lifecycle.
func (s *Service) Run(ctx context.Context) error {
	if err := s.StartAsync(ctx); err != nil {
		return err
	}
	return s.AwaitTerminated(context.Background())
}

func (s *Service) starting(ctx context.Context) (err error) {
	// dskit doesn't call stopping when starting fails.
	defer func() {
		if err != nil {
			_ = s.stopping(err)
		}
	}()
	// A loader with a lifecycle fills its routes only while it runs, so start
	// it before the router's first reconcile.
	if s.loaderLifecycle != nil {
		if err := s.startLoader(ctx); err != nil {
			return fmt.Errorf("starting routes loader: %w", err)
		}
	}
	if err := s.router.Run(ctx); err != nil {
		return fmt.Errorf("starting router: %w", err)
	}
	return nil
}

func (s *Service) startLoader(ctx context.Context) error {
	if !s.standalone {
		return services.StartAndAwaitRunning(ctx, s.loaderLifecycle)
	}
	// dskit cancels ctx before stopping. The loader must survive until the drain ends.
	if err := s.loaderLifecycle.StartAsync(context.WithoutCancel(ctx)); err != nil {
		return err
	}
	err := s.loaderLifecycle.AwaitRunning(ctx)
	if failure := s.loaderLifecycle.FailureCase(); failure != nil {
		return failure
	}
	return err
}

func (s *Service) running(ctx context.Context) error {
	ticker := time.NewTicker(readinessPollInterval)
	defer ticker.Stop()

	s.reportReady(ctx)
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-s.loaderFailures.Chan():
			return fmt.Errorf("routes loader failed: %w", err)
		case <-ticker.C:
			s.reportReady(ctx)
		}
	}
}

func (s *Service) stopping(failure error) error {
	if s.ready != nil {
		s.ready.SetNotReady()
	}
	if s.standalone {
		s.drainTarget(failure == nil)
	}
	s.router.closeWatches()
	if s.loaderLifecycle != nil {
		return services.StopAndAwaitTerminated(context.Background(), s.loaderLifecycle)
	}
	return nil
}

func (s *Service) drainTarget(graceful bool) {
	var deadline time.Time
	if graceful {
		deadline = time.Now().Add(s.shutdownTimeout)
		s.targetRequests.setDeadline(deadline)
		if s.shutdownDelay > 0 {
			time.Sleep(s.shutdownDelay)
		}
	}
	drained := s.targetRequests.retire()
	s.router.cancelWatches()
	if remaining := time.Until(deadline); remaining > 0 {
		timer := time.NewTimer(remaining)
		defer timer.Stop()
		select {
		case <-drained:
		case <-timer.C:
			logging.FromContext(context.Background()).Warn("router: request drain timed out", "timeout", s.shutdownTimeout)
		}
	}
}

func (s *Service) reportReady(ctx context.Context) {
	if s.ready == nil {
		return
	}
	if err := s.router.Ready(ctx); err != nil {
		s.ready.SetNotReady()
		return
	}
	s.ready.SetReady()
}

// podName is the pod's name: POD_NAME, set from the downward API, or else the
// hostname, which Kubernetes sets to the pod's name.
func podName() string {
	if name := os.Getenv("POD_NAME"); name != "" {
		return name
	}
	name, _ := os.Hostname()
	return name
}
