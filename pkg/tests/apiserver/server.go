// Package apiserver runs the production API server with isolated storage for tests.
package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/dskit/services"
	"github.com/grafana/grafana-app-sdk/k8s"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"gopkg.in/ini.v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/util/yaml"
	genericapiserver "k8s.io/apiserver/pkg/server"
	"k8s.io/client-go/dynamic"
	clientrest "k8s.io/client-go/rest"
	"k8s.io/kube-openapi/pkg/spec3"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apiserver/auditing"
	"github.com/grafana/grafana/pkg/apiserver/endpoints/responsewriter"
	"github.com/grafana/grafana/pkg/extensions"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/modules"
	"github.com/grafana/grafana/pkg/registry"
	dashboardapi "github.com/grafana/grafana/pkg/registry/apis/dashboard"
	folderapi "github.com/grafana/grafana/pkg/registry/apis/folders"
	"github.com/grafana/grafana/pkg/registry/apis/folders/foldercontroller"
	iamapi "github.com/grafana/grafana/pkg/registry/apis/iam"
	"github.com/grafana/grafana/pkg/registry/apis/iam/resourcepermission"
	"github.com/grafana/grafana/pkg/router"
	grafanaserver "github.com/grafana/grafana/pkg/server"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	grafanaapiserver "github.com/grafana/grafana/pkg/services/apiserver"
	"github.com/grafana/grafana/pkg/services/apiserver/aggregatorrunner"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	apirequest "github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/apiserver/options"
	"github.com/grafana/grafana/pkg/services/authz/zanzana"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginauth/tokenexchange"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/tests/testsuite"
	"github.com/grafana/grafana/pkg/util/testutil"
	"github.com/grafana/grafana/pkg/web"

	// Register the OSS dependency-injection entrypoints.
	_ "github.com/grafana/grafana/pkg/server/bootstrap/wire"
)

// Options configures dependencies before APIs are registered and started.
// Each call must supply fresh builders and app installers through Register.
type Options struct {
	Configure    func(*setting.Cfg)
	FeatureFlags []string
	Register     func(*Environment)
	// Start starts background services after the server starts, before checking readiness.
	Start func(*Environment)
	// Database lets a restarted server reuse a database owned by the same test.
	Database *sqlstore.SQLStore
}

// Environment owns one API server and its database. Register APIs using their
// production constructors and Registrar, just as the application does.
type Environment struct {
	*grafanaserver.APIServices
	ctx             context.Context
	Cfg             *setting.Cfg
	DB              *sqlstore.SQLStore
	Registry        *prometheus.Registry
	Registrar       builder.APIRegistrar
	handler         http.Handler
	featureProvider atomic.Pointer[openfeature.FeatureProvider]
	featureMu       sync.Mutex
	featureFlags    map[string]memprovider.InMemoryFlag
	folderAPI       *folderapi.FolderAPIBuilder
	stop            func()
}

// Run installs feature evaluation for packages using isolated environments.
// Each environment selects its own flags through request contexts.
func Run(m *testing.M) {
	provider, err := featuremgmt.CreateStaticProviderWithStandardFlags(nil)
	if err != nil {
		panic(err)
	}
	if err := testsuite.SetSuiteFeatureProvider(&environmentFeatureProvider{FeatureProvider: provider}); err != nil {
		panic(err)
	}
	db.SetupTestDB()
	m.Run()
	db.CleanupTestDB()
	openfeature.Shutdown()
}

const environmentFeatureProviderName = "grafana-api-integration"

type featureProviderKey struct{}

type environmentFeatureProvider struct {
	openfeature.FeatureProvider
}

func (p *environmentFeatureProvider) Metadata() openfeature.Metadata {
	return openfeature.Metadata{Name: environmentFeatureProviderName}
}

func (p *environmentFeatureProvider) provider(ctx context.Context) openfeature.FeatureProvider {
	if provider, ok := ctx.Value(featureProviderKey{}).(openfeature.FeatureProvider); ok {
		return provider
	}
	return p.FeatureProvider
}

func (p *environmentFeatureProvider) BooleanEvaluation(ctx context.Context, key string, fallback bool, eval openfeature.FlattenedContext) openfeature.BoolResolutionDetail {
	return p.provider(ctx).BooleanEvaluation(ctx, key, fallback, eval)
}

func (p *environmentFeatureProvider) StringEvaluation(ctx context.Context, key string, fallback string, eval openfeature.FlattenedContext) openfeature.StringResolutionDetail {
	return p.provider(ctx).StringEvaluation(ctx, key, fallback, eval)
}

func (p *environmentFeatureProvider) IntEvaluation(ctx context.Context, key string, fallback int64, eval openfeature.FlattenedContext) openfeature.IntResolutionDetail {
	return p.provider(ctx).IntEvaluation(ctx, key, fallback, eval)
}

func (p *environmentFeatureProvider) FloatEvaluation(ctx context.Context, key string, fallback float64, eval openfeature.FlattenedContext) openfeature.FloatResolutionDetail {
	return p.provider(ctx).FloatEvaluation(ctx, key, fallback, eval)
}

func (p *environmentFeatureProvider) ObjectEvaluation(ctx context.Context, key string, fallback any, eval openfeature.FlattenedContext) openfeature.InterfaceResolutionDetail {
	return p.provider(ctx).ObjectEvaluation(ctx, key, fallback, eval)
}

func (e *Environment) configureFeatureFlags(t *testing.T, enabled []string) []string {
	t.Helper()
	flags, err := setting.ReadFeatureTogglesFromInitFile(e.Cfg.Raw.Section("feature_toggles"))
	require.NoError(t, err)
	if len(enabled) > 0 || len(flags) > 0 {
		require.Equal(t, environmentFeatureProviderName, openfeature.ProviderMetadata().Name,
			"use apiserver.Run in TestMain; do not replace the provider during parallel tests")
	}
	for _, flag := range enabled {
		flags[flag] = setting.NewInMemoryFlag(flag, true)
		e.Cfg.Raw.Section("feature_toggles").Key(flag).SetValue("true")
	}
	e.featureFlags = flags
	e.refreshFeatureProvider(t)
	var legacyFlags []string
	for name, flag := range flags {
		if value, ok := flag.Variants[flag.DefaultVariant].(bool); ok && value {
			legacyFlags = append(legacyFlags, name)
		}
	}
	slices.Sort(legacyFlags)
	return legacyFlags
}

// Context selects this environment's flags for direct service calls.
func (e *Environment) Context(ctx context.Context) context.Context {
	return context.WithValue(ctx, featureProviderKey{}, *e.featureProvider.Load())
}

// SetFeatureFlag changes OpenFeature evaluation for this environment's future requests.
func (e *Environment) SetFeatureFlag(t *testing.T, flag string, enabled bool) {
	t.Helper()
	e.featureMu.Lock()
	defer e.featureMu.Unlock()
	e.featureFlags[flag] = setting.NewInMemoryFlag(flag, enabled)
	e.refreshFeatureProvider(t)
}

func (e *Environment) refreshFeatureProvider(t *testing.T) {
	t.Helper()
	provider, err := featuremgmt.CreateStaticProviderWithStandardFlags(e.featureFlags)
	require.NoError(t, err)
	e.featureProvider.Store(&provider)
}

func (e *Environment) withFeatureFlags(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(e.Context(r.Context())))
	})
}

// New starts the API server with production dependencies and isolated SQL storage.
// GRAFANA_TEST_DB selects SQLite, MySQL, or PostgreSQL via db.NewTestStore.
func New(t *testing.T, opts Options) *Environment {
	t.Helper()
	homePath := testutil.GrafanaRootDir(t)
	dataPath := t.TempDir()
	settings, err := ini.Load(filepath.Join(homePath, "conf", "defaults.ini"))
	require.NoError(t, err)
	settings.Section("").Key("target").SetValue(modules.GrafanaAPIServer)
	settings.Section("server").Key("static_root_path").SetValue(filepath.Join(homePath, "public"))
	settings.Section("paths").Key("data").SetValue(dataPath)
	for _, key := range []string{"plugins", "bundled_plugins", "provisioning"} {
		settings.Section("paths").Key(key).SetValue(filepath.Join(dataPath, key))
	}
	settings.Section("unified_alerting").Key("enabled").SetValue("false")
	settings.Section("rbac").Key("permission_cache").SetValue("false")
	settings.Section("grafana-apiserver").Key("enable_search").SetValue("false")
	settings.Section("plugins").Key("public_key_retrieval_disabled").SetValue("true")
	settings.Section("database").Key("query_retries").SetValue("10")
	settings.Section("database").Key("transaction_retries").SetValue("10")
	cfg, err := setting.NewCfgFromINIFileWithoutGlobals(settings)
	require.NoError(t, err)
	cfg.HomePath = homePath
	cfg.DataPath = dataPath
	cfg.BuildVersion = "0.0.0"
	cfg.DisablePruner = true
	defaultLicensePath := cfg.EnterpriseLicensePath
	if opts.Configure != nil {
		opts.Configure(cfg)
	}
	env := &Environment{
		Cfg:      cfg,
		Registry: prometheus.NewRegistry(),
	}
	flags := env.configureFeatureFlags(t, opts.FeatureFlags)
	env.DB = opts.Database
	if env.DB == nil {
		env.DB = db.NewTestStore(t,
			db.WithCfg(cfg),
			db.WithFeatureFlags(flags...),
			db.WithMigratorFactory(func(features featuremgmt.FeatureToggles) registry.DatabaseMigrator {
				return grafanaserver.InitializeAPITestMigrator(cfg, features)
			}),
			db.WithSQLiteImmediateTransactions(),
		)
	} else {
		database := cfg.Raw.Section("database")
		database.Key("type").SetValue(env.DB.GetEngine().DriverName())
		database.Key("connection_string").SetValue(env.DB.GetEngine().DataSourceName())
	}
	zanzanaEnabled := slices.Contains(flags, featuremgmt.FlagZanzana)
	if zanzanaEnabled && cfg.InProcessZanzanaReconcilerMode() == setting.ZanzanaReconcilerModeMT && extensions.IsEnterprise && cfg.EnterpriseLicensePath == defaultLicensePath {
		if licensePath := testsuite.FindTestLicense(homePath); licensePath != "" {
			cfg.EnterpriseLicensePath = licensePath
		}
	}
	// The embedded OpenFGA store opens its own SQL connections from this section.
	if !zanzanaEnabled {
		cfg.Raw.Section("database").Key("type").SetValue("")
	}
	var pluginAPI *httptest.Server
	if slices.Contains(flags, featuremgmt.FlagRouterRegisterCoreAPIs) {
		// Core apps call Grafana's API as the requester over the local token exchange.
		pluginAPI = httptest.NewUnstartedServer(nil)
		t.Cleanup(pluginAPI.Close)
		cfg.Raw.Section("plugins").Key("local_api_url").SetValue("http://" + pluginAPI.Listener.Addr().String())
	}
	env.ctx = env.Context(t.Context())
	env.APIServices, err = grafanaserver.InitializeAPIServices(env.ctx, cfg, env.DB, env.Registry)
	require.NoError(t, err)
	t.Cleanup(func() {
		env.ZanzanaServer.Close()
		if am := env.HTTPServer.AlertNG.MultiOrgAlertmanager; am != nil {
			am.StopAndWait()
		}
		env.GRPCServer.GetServer().Stop()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
		defer cancel()
		require.NoError(t, env.HTTPServer.Live.Shutdown(ctx))
		require.NoError(t, env.Tracer.GetTracerProvider().Shutdown(ctx))
	})
	configProvider := env.RestConfigProvider
	eventualResource := env.EventualResource
	routerDeps := router.PluginLoaderDependencies{}
	if pluginAPI != nil {
		tokenexchange.ProvideService(cfg, env.PluginAuth, env.Routes)
		routerDeps.PluginDependencies = router.PluginDependencies{
			AccessControl:      env.AccessControl,
			AccessClient:       env.AccessClient,
			DualWrite:          env.DualWriter,
			SecureValues:       env.InlineSecrets,
			MetricsRegister:    env.Registry,
			RESTConfigProvider: configProvider,
			Unified:            env.ResourceClient,
			PluginAuth:         env.PluginAuth,
			Tracer:             env.Tracer,
			Features:           env.Features,
			Cfg:                cfg,
		}
	}
	routesLoader, err := router.ProvideRoutesLoader(env.ctx, cfg, routerDeps, nil, router.ProvideNoRemoteRoutes())
	require.NoError(t, err)
	requestRouter, err := router.ProvideService(cfg, env.Features, routesLoader, env.Registry, env.Router)
	require.NoError(t, err)
	buildHandlerChain := func(builders []builder.APIGroupBuilder, reg prometheus.Registerer) builder.BuildHandlerChainFunc {
		chain := builder.GetDefaultBuildHandlerChainFunc(builders, reg)
		return func(handler http.Handler, config *genericapiserver.Config) http.Handler {
			return env.withFeatureFlags(chain(handler, config))
		}
	}
	server, err := grafanaapiserver.ProvideService(cfg, env.Features, env.Routes,
		env.Tracer, env.DB, env.DualWriter, env.ResourceClient, env.InlineSecrets, configProvider, env.AccessClient,
		buildHandlerChain, configProvider,
		eventualResource, env.Registry,
		aggregatorrunner.ProvideNoopAggregatorConfigurator(), grafanaapiserver.ProvideNoopApiExtensionsRunner(),
		nil, builder.ProvideBuilderMetrics(env.Registry), auditing.ProvideNoopBackend(),
		auditing.ProvideNoopPolicyRuleProvider(), requestRouter)
	require.NoError(t, err)
	env.Registrar = server
	if opts.Register != nil {
		opts.Register(env)
	}
	require.NoError(t, env.RoleRegistry.RegisterFixedRoles(env.Context(t.Context())))
	env.stop = sync.OnceFunc(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
		defer cancel()
		err := errors.Join(
			services.StopAndAwaitTerminated(ctx, requestRouter),
			services.StopAndAwaitTerminated(ctx, server),
		)
		if pluginAPI != nil {
			pluginAPI.Close()
		}
		require.NoError(t, err)
	})
	t.Cleanup(env.Stop)
	ctx, cancel := context.WithTimeout(env.Context(t.Context()), 30*time.Second)
	defer cancel()
	require.NoError(t, server.StartAsync(env.Context(t.Context())))
	require.NoError(t, server.AwaitRunning(ctx))
	mux := web.NewWithEnv(cfg.Env)
	mux.UseMiddleware(env.HTTPServer.LoggerMiddleware.Middleware())
	mux.UseMiddleware(env.HTTPServer.ContextHandler.Middleware)
	env.Routes.Register(mux)
	env.handler = env.withFeatureFlags(mux)
	if pluginAPI != nil {
		pluginAPI.Config.Handler = env.handler
		pluginAPI.Start()
	}
	require.NoError(t, requestRouter.StartAsync(env.Context(t.Context())))
	require.NoError(t, requestRouter.AwaitRunning(ctx))
	if opts.Start != nil {
		opts.Start(env)
	}
	loopback, err := server.GetRestConfig(ctx)
	require.NoError(t, err)
	client, err := clientrest.HTTPClientFor(loopback)
	require.NoError(t, err)
	require.NoError(t, wait.PollUntilContextCancel(ctx, 10*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, loopback.Host+"/readyz", nil)
		if err != nil {
			return false, err
		}
		response, err := client.Do(request)
		if err != nil {
			return false, err
		}
		_, err = io.Copy(io.Discard, response.Body)
		return response.StatusCode == http.StatusOK, errors.Join(err, response.Body.Close())
	}))

	if zanzanaEnabled {
		env.startZanzanaReconciler(t)
	}
	return env
}

// Stop drains this environment's API server. The test still owns and can reuse its database.
func (e *Environment) Stop() {
	e.stop()
}

// ClientConfig authenticates with the fixture's credentials through Grafana's
// production context middleware and API-server HTTP handler chain.
func (e *Environment) ClientConfig(caller User) *clientrest.Config {
	cfg := &clientrest.Config{
		Host: "http://grafana.test",
		// Requests stay within the test process and do not need client-side throttling.
		QPS:         -1,
		Transport:   &options.RoundTripperFunc{Fn: responsewriter.WrapHandler(e.handler)}, //nolint:bodyclose // The HTTP caller owns the response body.
		BearerToken: caller.BearerToken,
	}
	if caller.Identity != nil {
		cfg.Username = caller.Identity.Login
		cfg.Password = string(caller.Password)
	}
	return cfg
}

// RegisterDashboards installs the dashboard and folder APIs with their production dependencies.
func (e *Environment) RegisterDashboards() {
	e.RegisterFolders()
	e.RegisterDashboardAPI()
}

// RegisterDashboardAPI installs the dashboard API when folders are already registered.
func (e *Environment) RegisterDashboardAPI() {
	httpServer := e.HTTPServer
	dashboardapi.RegisterAPIService(e.Features, e.IAMFeatures, e.Registrar,
		httpServer.DashboardService, httpServer.DataSourcesService, e.DashboardPermissionsRegistry, e.DashboardPermissions,
		e.AccessControl, e.AccessClient, httpServer.ProvisioningService, e.Registry, e.DB,
		e.Tracer, e.ResourceClient, e.DualWriter, httpServer.QuotaService, e.RestConfigProvider,
		e.Users, httpServer.LibraryElementService, e.PublicDashboards, e.DashboardSnapshots,
		e.DashboardActivity, e.ConfigProvider, e.Folders, e.DashboardLifecycle, e.NotebookDelete)
}

// RegisterIAM installs the IAM API with the production providers for the current edition.
func (e *Environment) RegisterIAM(t *testing.T) {
	t.Helper()
	_, err := iamapi.RegisterAPIService(e.Cfg, e.IAMFeatures, e.ConfigProvider, e.Registrar,
		e.SSOSettings, e.DB, e.AccessControl, e.AccessClient, e.UserPermissions, e.Zanzana, e.Registry,
		e.RoleAPI, e.GlobalRoleAPI, e.TeamLBACAPI, e.Tracer, e.RoleBindingAPI, e.TeamGroups,
		e.ExternalGroupSearch, e.ExternalGroupReconciler, e.DualWriter, e.ResourceClient,
		e.Organizations, e.Users, e.Teams, e.RestConfigProvider, resourcepermission.ProvideMappersRegistry(),
		e.LegacyAuthInfoStore, e.AuthInfoStore, e.RemoteCache, e.LegacyWatch)
	require.NoError(t, err)
}

// WithZanzana configures the embedded authorizer and its reconciler for a test environment.
func WithZanzana(opts Options, mode setting.ZanzanaReconcilerMode, interval time.Duration, disableCache bool) Options {
	opts.FeatureFlags = append(slices.Clone(opts.FeatureFlags),
		featuremgmt.FlagZanzana, featuremgmt.FlagZanzanaNoLegacyClient, featuremgmt.FlagKubernetesAuthzZanzanaSync)
	if mode == setting.ZanzanaReconcilerModeMT {
		opts.FeatureFlags = append(opts.FeatureFlags,
			featuremgmt.FlagKubernetesUsersApi, featuremgmt.FlagKubernetesUsersRedirect,
			featuremgmt.FlagKubernetesTeamsApi, featuremgmt.FlagKubernetesTeamsRedirect,
			featuremgmt.FlagKubernetesServiceAccountsApi, featuremgmt.FlagKubernetesAuthzGlobalRolesApi,
			featuremgmt.FlagKubernetesAuthzRolesApi, featuremgmt.FlagKubernetesAuthzRoleBindingsApi,
			featuremgmt.FlagKubernetesAuthzResourcePermissionApis)
	}
	configure := opts.Configure
	opts.Configure = func(cfg *setting.Cfg) {
		cfg.ZanzanaReconciler.Mode = mode
		cfg.ZanzanaReconciler.Interval = interval
		if disableCache {
			cfg.Raw.Section("authorization").Key("cache_ttl").SetValue("0")
			cfg.Raw.Section("rbac").Key("disable_zanzana_cache").SetValue("true")
			cfg.ZanzanaServer.CacheSettings = setting.OpenFgaCacheSettings{}
		}
		iam := cfg.Raw.Section("iam")
		iam.Key("zanzana_sync_enabled").SetValue("true")
		if mode == setting.ZanzanaReconcilerModeMT {
			cfg.RBAC.SingleOrganization = true
			cfg.ZanzanaServer.AllowInsecure = true
			iam.Key("api").SetValue("users,teams,serviceaccounts,globalroles,roles,rolebindings,resourcepermissions")
		} else {
			iam.Key("api").SetValue("none")
		}
		if configure != nil {
			configure(cfg)
		}
	}
	return opts
}

func (e *Environment) startZanzanaReconciler(t *testing.T) {
	t.Helper()
	run := e.ZanzanaReconciler.Run
	if e.Cfg.InProcessZanzanaReconcilerMode() == setting.ZanzanaReconcilerModeMT {
		server, ok := e.ZanzanaServer.(zanzana.ServerInternal)
		require.True(t, ok)
		run = server.RunReconciler
	}
	ctx, cancel := context.WithCancel(e.ctx)
	stopped := make(chan error, 1)
	go func() { stopped <- run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-stopped; !errors.Is(err, context.Canceled) {
			require.NoError(t, err)
		}
	})
}

// AwaitZanzanaReconcile waits for the reconciler to observe writes made before this call.
func (e *Environment) AwaitZanzanaReconcile(t *testing.T, admin User) {
	t.Helper()
	if !e.Features.GetEnabled(e.Context(t.Context()))[featuremgmt.FlagZanzana] {
		return
	}
	mt := e.Cfg.InProcessZanzanaReconcilerMode() == setting.ZanzanaReconcilerModeMT
	if mt {
		ns := admin.Identity.GetNamespace()
		rsp := DoRequest(t, e, RequestParams{
			User: admin, Path: fmt.Sprintf("/apis/iam.grafana.app/v0alpha1/namespaces/%s/users", ns),
		}, &struct{}{})
		require.Less(t, rsp.Response.StatusCode, http.StatusInternalServerError, string(rsp.Body))
	}
	// Require two completions because the current cycle might have started before the write.
	baseline, err := e.readZanzanaReconcileProgress(mt)
	require.NoError(t, err)
	seen := 0
	require.Eventually(t, func() bool {
		now, err := e.readZanzanaReconcileProgress(mt)
		if err != nil {
			return false
		}
		if mt {
			return now >= baseline+2
		}
		if now > baseline {
			seen++
			baseline = now
		}
		return seen >= 2
	}, 30*time.Second, 25*time.Millisecond, "waiting for Zanzana reconciliation")
}

func (e *Environment) readZanzanaReconcileProgress(mt bool) (float64, error) {
	families, err := e.Registry.Gather()
	if err != nil {
		return 0, err
	}
	for _, family := range families {
		switch family.GetName() {
		case "grafana_zanzana_reconcile_last_success_timestamp_seconds":
			if !mt && len(family.Metric) > 0 {
				return family.Metric[0].GetGauge().GetValue(), nil
			}
		case "iam_authz_zanzana_reconciler_namespace_reconcile_duration_seconds":
			if mt {
				var total uint64
				for _, metric := range family.Metric {
					for _, label := range metric.Label {
						if label.GetName() == "status" && label.GetValue() == "success" {
							total += metric.GetHistogram().GetSampleCount()
						}
					}
				}
				return float64(total), nil
			}
		}
	}
	return 0, nil
}

// RegisterFolders installs the production folders API before the environment starts.
func (e *Environment) RegisterFolders() {
	e.folderAPI = folderapi.RegisterAPIService(e.ctx, e.Cfg, e.Features, e.IAMFeatures, e.Registrar,
		e.FolderPermissions, e.Permissions, e.DB, e.AccessClient, e.Registry,
		e.ResourceClient, e.Zanzana, e.RestConfigProvider, e.FolderContents)
}

// StartFolderController runs the production in-process controller against the registered APIs.
func (e *Environment) StartFolderController(t *testing.T) {
	t.Helper()
	require.NotNil(t, e.folderAPI)
	controller := foldercontroller.ProvideService(e.Cfg, e.folderAPI, e.RestConfigProvider, nil,
		e.Registry, e.Tracer, e.ResourceClient, e.DB)
	require.False(t, controller.IsDisabled())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
		defer cancel()
		require.NoError(t, services.StopAndAwaitTerminated(ctx, controller))
	})
	require.NoError(t, controller.StartAsync(e.Context(t.Context())))
}

// HTTPClient sends legacy HTTP requests as the test caller through the in-process server.
func (e *Environment) HTTPClient(t *testing.T, caller User) (*http.Client, string) {
	t.Helper()
	cfg := e.ClientConfig(caller)
	client, err := clientrest.HTTPClientFor(cfg)
	require.NoError(t, err)
	return client, cfg.Host
}

// RESTClient sends requests for a specific API group using the test caller.
func (e *Environment) RESTClient(t *testing.T, caller User, gv *schema.GroupVersion) *clientrest.RESTClient {
	t.Helper()
	cfg := dynamic.ConfigFor(e.ClientConfig(caller))
	cfg.GroupVersion = gv
	cfg.APIPath = "apis"
	client, err := clientrest.RESTClientFor(cfg)
	require.NoError(t, err)
	return client
}

// ClientRegistry builds generated SDK clients for the test caller.
func (e *Environment) ClientRegistry(caller User) *k8s.ClientRegistry {
	return k8s.NewClientRegistry(*e.ClientConfig(caller), k8s.DefaultClientConfig())
}

type User struct {
	Identity    *user.SignedInUser
	Password    user.Password
	BearerToken string
}

type OrgUsers struct {
	OrgID  int64
	Admin  User
	Editor User
	Viewer User
	None   User
}

type OrgUsersArgs struct {
	OrgID        int64
	GrafanaAdmin bool
}

// CreateOrgUsers persists role fixtures without granting server-wide privileges
// unless requested. Organization-specific logins permit multiple org fixtures.
func (e *Environment) CreateOrgUsers(t *testing.T, args OrgUsersArgs) OrgUsers {
	t.Helper()
	if args.OrgID == 0 {
		id, err := e.Organizations.GetOrCreate(e.Context(t.Context()), "Main Org.")
		require.NoError(t, err)
		args.OrgID = id
	}
	create := func(name string, role org.RoleType) User {
		caller := e.CreateUser(t, &user.CreateUserCommand{
			Login:          fmt.Sprintf("%s-org-%d", name, args.OrgID),
			Password:       user.Password("test-password"),
			OrgID:          args.OrgID,
			DefaultOrgRole: string(role),
			IsAdmin:        args.GrafanaAdmin && role == org.RoleAdmin,
		})
		require.Equal(t, role, caller.Identity.OrgRole)
		require.Equal(t, args.OrgID, caller.Identity.OrgID)
		require.Equal(t, args.GrafanaAdmin && role == org.RoleAdmin, caller.Identity.IsGrafanaAdmin)
		return caller
	}
	return OrgUsers{
		OrgID:  args.OrgID,
		Admin:  create("admin", org.RoleAdmin),
		Editor: create("editor", org.RoleEditor),
		Viewer: create("viewer", org.RoleViewer),
		None:   create("none", org.RoleNone),
	}
}

// CreateUser persists a user and organization membership using production services.
func (e *Environment) CreateUser(t *testing.T, cmd *user.CreateUserCommand) User {
	t.Helper()
	ctx := e.Context(t.Context())
	if cmd.OrgID == 0 {
		orgID, err := e.Organizations.GetOrCreate(ctx, "Main Org.")
		require.NoError(t, err)
		copy := *cmd
		copy.OrgID = orgID
		cmd = &copy
	}
	ctx = identity.WithServiceIdentityContext(ctx, cmd.OrgID)
	created, err := e.Users.Create(ctx, cmd)
	require.NoError(t, err)
	// Fetch fixture metadata without caching memberships before tests can assign teams.
	signedIn, err := e.Users.GetSignedInUser(ctx, &user.GetSignedInUserQuery{
		UserID: created.ID, OrgID: created.OrgID, SkipTeamLookup: true,
	})
	require.NoError(t, err)
	signedIn.Namespace = apirequest.GetNamespaceMapper(e.Cfg)(signedIn.OrgID)
	return User{Identity: signedIn, Password: cmd.Password}
}

// SetPermissions persists scoped grants through the production permission store.
func (e *Environment) SetPermissions(t *testing.T, caller User, permissions []resourcepermissions.SetResourcePermissionCommand) {
	t.Helper()
	store := resourcepermissions.NewStore(e.Cfg, e.DB, e.Features)
	for _, permission := range permissions {
		_, err := store.SetUserResourcePermission(e.Context(t.Context()), caller.Identity.OrgID,
			accesscontrol.User{ID: caller.Identity.UserID}, permission, nil)
		require.NoError(t, err)
	}
}

type ResourceClientArgs struct {
	User      User
	GVR       schema.GroupVersionResource
	Namespace string
}

// GetResourceClient defaults to the authenticated caller's namespace.
func (e *Environment) GetResourceClient(t *testing.T, args ResourceClientArgs) dynamic.ResourceInterface {
	t.Helper()
	client, err := dynamic.NewForConfig(e.ClientConfig(args.User))
	require.NoError(t, err)
	if args.Namespace == "" {
		require.NotNil(t, args.User.Identity, "a caller is required to infer the namespace")
		args.Namespace = args.User.Identity.Namespace
	}
	return client.Resource(args.GVR).Namespace(args.Namespace)
}

type RequestParams struct {
	User        User
	Method      string
	Path        string
	Body        []byte
	Accept      string
	ContentType string
}

type Response[T any] struct {
	Response *http.Response
	Body     []byte
	Result   *T
	Status   *metav1.Status
}

// WaitForRouterGroup ensures requests reach the expected backend after reconciliation.
func (e *Environment) WaitForRouterGroup(t *testing.T, caller User, group, source string) {
	t.Helper()
	type groupStatus struct {
		Group  string `json:"group"`
		Source string `json:"source"`
	}
	var body []byte
	err := wait.PollUntilContextTimeout(t.Context(), 10*time.Millisecond, 10*time.Second, true, func(context.Context) (bool, error) {
		rsp := DoRequest(t, e, RequestParams{User: caller, Path: "/apis/discovery/v1alpha2/status"}, &struct {
			Ready  bool          `json:"ready"`
			Groups []groupStatus `json:"groups"`
		}{})
		body = rsp.Body
		return rsp.Response.StatusCode == http.StatusOK && rsp.Result != nil && rsp.Result.Ready && slices.Contains(rsp.Result.Groups, groupStatus{Group: group, Source: source}), nil
	})
	require.NoError(t, err, "router does not serve %s from %s: %s", group, source, body)
}

func (e *Environment) List(t *testing.T, caller User, namespace string, gvr schema.GroupVersionResource) Response[unstructured.UnstructuredList] {
	t.Helper()
	return DoRequest(t, e, RequestParams{
		User: caller, Path: fmt.Sprintf("/apis/%s/namespaces/%s/%s", gvr.GroupVersion(), namespace, gvr.Resource),
	}, &unstructured.UnstructuredList{})
}

// DoRequest sends credentials through the same HTTP middleware as API clients.
func DoRequest[T any](t *testing.T, env *Environment, params RequestParams, result *T) Response[T] {
	t.Helper()
	if params.Method == "" {
		params.Method = http.MethodGet
	}
	cfg := env.ClientConfig(params.User)
	client, err := clientrest.HTTPClientFor(cfg)
	require.NoError(t, err)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	// Cleanup callbacks run after t.Context is canceled and still need HTTP access.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 30*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(env.Context(ctx), params.Method, cfg.Host+params.Path, bytes.NewReader(params.Body))
	require.NoError(t, err)
	if params.Body != nil {
		contentType := params.ContentType
		if contentType == "" {
			contentType = "application/json"
		}
		request.Header.Set("Content-Type", contentType)
	}
	if params.Accept != "" {
		request.Header.Set("Accept", params.Accept)
	}
	rsp, err := client.Do(request)
	require.NoError(t, err)
	body, err := io.ReadAll(rsp.Body)
	require.NoError(t, errors.Join(err, rsp.Body.Close()))
	out := Response[T]{Response: rsp, Body: body, Result: result}
	var status metav1.Status
	if json.Unmarshal(body, &status) == nil && status.Kind == "Status" {
		out.Status, out.Result = &status, nil
	} else if result != nil && (rsp.StatusCode < http.StatusBadRequest || json.Valid(body)) && len(body) > 0 {
		require.NoError(t, json.Unmarshal(body, result))
	}
	return out
}

func LoadYAMLOrJSONFile(t *testing.T, path string) *unstructured.Unstructured {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // The test supplies the fixture path.
	require.NoError(t, err)
	return LoadYAMLOrJSON(t, data)
}

// LoadYAMLOrJSON parses a Kubernetes fixture after template rendering.
func LoadYAMLOrJSON(t *testing.T, data []byte) *unstructured.Unstructured {
	t.Helper()
	data, err := yaml.ToJSON(data)
	require.NoError(t, err)
	var object unstructured.Unstructured
	require.NoError(t, json.Unmarshal(data, &object))
	return &object
}

// VerifyOpenAPISnapshot compares a served schema with its checked-in snapshot.
func (e *Environment) VerifyOpenAPISnapshot(t *testing.T, caller User, dir string, gv schema.GroupVersion) {
	t.Helper()
	path := fmt.Sprintf("/openapi/v3/apis/%s/%s", gv.Group, gv.Version)
	t.Run(path[1:], func(t *testing.T) {
		rsp := DoRequest(t, e, RequestParams{User: caller, Path: path}, &spec3.OpenAPI{})
		require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
		expected, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("%s-%s.json", gv.Group, gv.Version))) //nolint:gosec // Test fixture path.
		require.NoError(t, err)
		require.JSONEq(t, string(expected), testsuite.NormalizeOpenAPISnapshot(t, rsp.Result, rsp.Body))
	})
}

// SanitizeJSON replaces generated metadata while preserving resource contents.
func SanitizeJSON(t *testing.T, object *unstructured.Unstructured, replaceMeta ...string) string {
	t.Helper()
	copy := object.DeepCopy()
	copy.SetAnnotations(nil)
	copy.SetManagedFields(nil)
	metadata, ok := copy.Object["metadata"].(map[string]any)
	require.True(t, ok)
	delete(metadata, "generation")
	replaceMeta = append(replaceMeta, "creationTimestamp", "resourceVersion", "uid")
	for _, key := range replaceMeta {
		if key == "labels" {
			delete(metadata, key)
		} else if value, found := metadata[key]; found {
			require.NotEmpty(t, value)
			metadata[key] = fmt.Sprintf("${%s}", key)
		}
	}
	data, err := json.Marshal(copy)
	require.NoError(t, err)
	return string(data)
}

func (e *Environment) GroupVersionInfoJSON(t *testing.T, caller User, group string) (string, error) {
	t.Helper()
	var discovery struct {
		Items []struct {
			Metadata metav1.ObjectMeta `json:"metadata"`
			Versions json.RawMessage   `json:"versions"`
		} `json:"items"`
	}
	response := DoRequest(t, e, RequestParams{
		User: caller, Path: "/apis",
		Accept: "application/json;g=apidiscovery.k8s.io;v=v2;as=APIGroupDiscoveryList,application/json",
	}, &discovery)
	if response.Status != nil {
		return "", fmt.Errorf("discovery failed: %s", response.Status.Message)
	}
	for _, item := range discovery.Items {
		if item.Metadata.Name == group {
			return string(item.Versions), nil
		}
	}
	return "", fmt.Errorf("discovery group %q not found", group)
}
