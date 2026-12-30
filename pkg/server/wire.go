//go:build wireinject && (enterprise || pro)
// +build wireinject
// +build enterprise pro

// Enterprise Wire injectors. Core provider sets live in wire_core.go; edition
// bindings live in the overlaid wireexts_enterprise.go.
package server

import (
	"context"

	"github.com/google/wire"
	promclient "github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/mock"

	comments "github.com/grafana/grafana-enterprise/pkg/apps/comments/pkg/app"
	teamlbaccontract "github.com/grafana/grafana-enterprise/pkg/teamlbac/contract"

	"github.com/grafana/grafana/pkg/api"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/registry"
	"github.com/grafana/grafana/pkg/registry/apis/dashboard"
	"github.com/grafana/grafana/pkg/router"
	"github.com/grafana/grafana/pkg/server/wireext"
	"github.com/grafana/grafana/pkg/services/apiserver/standalone"
	"github.com/grafana/grafana/pkg/services/authz/zanzana/server/reconciler"
	datasourceservice "github.com/grafana/grafana/pkg/services/datasources/service"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	ngrules "github.com/grafana/grafana/pkg/services/ngalert/store/rules"
	"github.com/grafana/grafana/pkg/services/notifications"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/services/sqlstore/sqlutil"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/search/builders"
)

func Initialize(ctx context.Context, cfg *setting.Cfg, opts Options, apiOpts api.ServerOptions) (*Server, error) {
	wire.Build(wireExtsSet)
	return &Server{}, nil
}

func InitializeForTest(ctx context.Context, t sqlutil.ITestDB, testingT interface {
	mock.TestingT
	Cleanup(func())
}, cfg *setting.Cfg, opts Options, apiOpts api.ServerOptions,
) (*TestEnv, error) {
	wire.Build(wireExtsTestSet)
	return &TestEnv{Server: &Server{}, TestingT: testingT, SQLStore: &sqlstore.SQLStore{}, Cfg: &setting.Cfg{}}, nil
}

// InitializeAPITestMigrator selects the schema needed by the Enterprise API test graph.
func InitializeAPITestMigrator(cfg *setting.Cfg, features featuremgmt.FeatureToggles) registry.DatabaseMigrator {
	wire.Build(wireExtsAPITestMigratorSet)
	return nil
}

// InitializeAPIServices constructs the isolated API test graph using Enterprise providers.
func InitializeAPIServices(ctx context.Context, cfg *setting.Cfg, store *sqlstore.SQLStore, reg *promclient.Registry) (*APIServices, error) {
	wire.Build(wireExtsAPITestsSet, wireext.APITestsSet,
		comments.ProvideNotebookDeleteExtras,
		wire.Bind(new(teamlbaccontract.DataSourceStore), new(*datasourceservice.Service)),
		wire.Bind(new(dashboard.NotebookDeleteExtras), new(comments.NotebookDeleteExtras)),
		wire.Bind(new(db.DB), new(*sqlstore.SQLStore)),
		wire.Bind(new(promclient.Registerer), new(*promclient.Registry)),
		wire.Bind(new(promclient.Gatherer), new(*promclient.Registry)),
		wire.Bind(new(notifications.Service), new(*notifications.NotificationService)),
		wire.Bind(new(ngrules.MaintenanceStore), new(*ngrules.RuleStore)),
		wire.Struct(new(ProvisioningAPIDependencies), "*"),
		wire.Struct(new(APIServices), "*"),
	)
	return nil, nil
}

func InitializeForCLI(ctx context.Context, cfg *setting.Cfg) (Runner, error) {
	wire.Build(wireExtsCLISet)
	return Runner{}, nil
}

// InitializeForCLITarget is a simplified set of dependencies for the CLI, used
// by the server target subcommand to launch specific dskit modules.
func InitializeForCLITarget(ctx context.Context, cfg *setting.Cfg) (ModuleRunner, error) {
	wire.Build(wireExtsBaseCLISet)
	return ModuleRunner{}, nil
}

// InitializeModuleServer is a simplified set of dependencies for the CLI,
// suitable for running background services and targeting dskit modules.
func InitializeModuleServer(cfg *setting.Cfg, opts Options, apiOpts api.ServerOptions) (*ModuleServer, error) {
	wire.Build(wireExtsModuleServerSet)
	return &ModuleServer{}, nil
}

// Initialize the standalone APIServer factory
func InitializeAPIServerFactory() (standalone.APIServerFactory, error) {
	wire.Build(wireExtsStandaloneAPIServerSet)
	return &standalone.NoOpAPIServerFactory{}, nil // Wire will replace this with a real interface
}

// InitializeRoutesLoader selects the edition-specific routes loader using the
// clients configured by the router module.
func InitializeRoutesLoader(cfg *setting.Cfg, clients router.RoutesLoaderClients) (router.RoutesLoader, error) {
	wire.Build(wireExtsRoutesLoaderSet)
	return nil, nil
}

// InitializeCloudRoutesLoader supplies remote clients without the local loader's SQL graph.
func InitializeCloudRoutesLoader(cfg *setting.Cfg, clients router.RoutesLoaderClients, tracer tracing.Tracer, features featuremgmt.FeatureToggles, reg promclient.Registerer) (router.RoutesLoader, error) {
	wire.Build(wireExtsCloudRoutesLoaderSet)
	return nil, nil
}

// InitializeRouterAdmission builds the router target's Admission.
func InitializeRouterAdmission(cfg *setting.Cfg) (router.Admission, error) {
	wire.Build(wireExtsRouterAdmissionSet)
	return nil, nil
}

// InitializeRouterTokenAuthentication builds what wraps the router target's token authenticator.
func InitializeRouterTokenAuthentication(cfg *setting.Cfg) (router.TokenAuthentication, error) {
	wire.Build(wireExtsRouterTokenAuthenticationSet)
	return nil, nil
}

func provideRoutesLoaderContext() context.Context {
	return context.Background()
}

// InitializeZanzanaReconcilerState builds the MT reconciler's state store for
// the zanzana-server target, which runs without the SQL store the full server
// graph provides.
func InitializeZanzanaReconcilerState(cfg *setting.Cfg, features featuremgmt.FeatureToggles, tracer tracing.Tracer) (reconciler.StateStore, error) {
	wire.Build(wireExtsZanzanaReconcilerStateSet)
	return nil, nil
}

// InitializeSearchSupport builds the document builders together with the
// dashboard stats they use, so the storage-server target shares a single
// stats instance (and a single metrics registration) between the search
// document builders and the vector backfiller. It receives the dependencies
// the module server has already constructed so they aren't recreated.
func InitializeSearchSupport(cfg *setting.Cfg, features featuremgmt.FeatureToggles, tracer tracing.Tracer, reg promclient.Registerer) (SearchSupport, error) {
	wire.Build(wireExtsSearchSupportSet, wire.Struct(new(SearchSupport), "*"))
	return SearchSupport{}, nil
}

// InitializeDashboardStats builds only the dashboard stats dependency used by
// the vector backfiller views filter, for the storage-server target running
// without enable_search. It receives the dependencies the module server has
// already constructed so they aren't recreated.
func InitializeDashboardStats(cfg *setting.Cfg, features featuremgmt.FeatureToggles, tracer tracing.Tracer, reg promclient.Registerer) (builders.DashboardStats, error) {
	wire.Build(wireExtsDashboardStatsSet)
	return nil, nil
}

func InitializeEnterpriseOperators() []runner.Operator {
	wire.Build(wireExtsOperatorsSet)
	return nil
}
