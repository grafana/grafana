//go:build !enterprise && !pro

package server

import (
	"context"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/mock"

	"github.com/grafana/grafana/pkg/api"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/registry"
	"github.com/grafana/grafana/pkg/router"
	"github.com/grafana/grafana/pkg/services/apiserver/standalone"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/services/sqlstore/migrations"
	"github.com/grafana/grafana/pkg/services/sqlstore/sqlutil"
	"github.com/grafana/grafana/pkg/setting"
)

// This file provides the OSS versions of Initialize, InitializeForTest,
// InitializeForCLI and InitializeAPIServerFactory (build tag !enterprise && !pro).
// In an Enterprise build the generated enterprise_wire_gen.go provides those same
// functions instead.
//
// The generated OSS code that actually builds the server lives in
// pkg/server/bootstrap/wire, not here. That package imports pkg/server (its sets
// call server.New and server.NewRunner), so pkg/server can't import it back. To
// get around that, pkg/server/bootstrap/wire hands its build functions to us
// through RegisterInitializers when it loads, and the functions below just call
// whatever was handed in. For that to happen the program has to import
// pkg/server/bootstrap/wire (main, grafana-cli, and testinfra do, with a blank _
// import); otherwise these variables are nil.
//
// See docs/design/ge-standalone/unify-wire-core-sets.md for the plan to remove
// this by moving server.New and server.NewRunner into their own package.
type (
	initializeFn        func(context.Context, *setting.Cfg, Options, api.ServerOptions) (*Server, error)
	initializeForTestFn func(context.Context, sqlutil.ITestDB, interface {
		mock.TestingT
		Cleanup(func())
	}, *setting.Cfg, Options, api.ServerOptions) (*TestEnv, error)
	initializeAPIServicesFn      func(context.Context, *setting.Cfg, *sqlstore.SQLStore, *prometheus.Registry) (*APIServices, error)
	initializeForCLIFn           func(context.Context, *setting.Cfg) (Runner, error)
	initializeAPIServerFactoryFn func() (standalone.APIServerFactory, error)
	initializeRoutesLoaderFn     func(*setting.Cfg, router.RoutesLoaderClients) (router.RoutesLoader, error)
)

var (
	initializeServer               initializeFn
	initializeForTestServer        initializeForTestFn
	initializeAPIServicesFunc      initializeAPIServicesFn
	initializeForCLIServer         initializeForCLIFn
	initializeAPIServerFactoryFunc initializeAPIServerFactoryFn
	initializeRoutesLoaderFunc     initializeRoutesLoaderFn
)

// RegisterInitializers wires OSS dependency-injection entrypoints implemented in
// pkg/server/bootstrap/wire without creating an import cycle.
func RegisterInitializers(
	initialize initializeFn,
	initializeForTest initializeForTestFn,
	initializeForCLI initializeForCLIFn,
	initializeAPIServerFactory initializeAPIServerFactoryFn,
	initializeRoutesLoader initializeRoutesLoaderFn,
	initializeAPIServices initializeAPIServicesFn,
) {
	initializeServer = initialize
	initializeForTestServer = initializeForTest
	initializeForCLIServer = initializeForCLI
	initializeAPIServerFactoryFunc = initializeAPIServerFactory
	initializeRoutesLoaderFunc = initializeRoutesLoader
	initializeAPIServicesFunc = initializeAPIServices
}

func Initialize(ctx context.Context, cfg *setting.Cfg, opts Options, apiOpts api.ServerOptions) (*Server, error) {
	return initializeServer(ctx, cfg, opts, apiOpts)
}

func InitializeForTest(ctx context.Context, t sqlutil.ITestDB, testingT interface {
	mock.TestingT
	Cleanup(func())
}, cfg *setting.Cfg, opts Options, apiOpts api.ServerOptions,
) (*TestEnv, error) {
	return initializeForTestServer(ctx, t, testingT, cfg, opts, apiOpts)
}

// InitializeAPITestMigrator selects the schema needed by the OSS API test graph.
func InitializeAPITestMigrator(_ *setting.Cfg, features featuremgmt.FeatureToggles) registry.DatabaseMigrator {
	return migrations.ProvideOSSMigrations(features)
}

// InitializeAPIServices constructs the isolated API test graph using OSS providers.
func InitializeAPIServices(ctx context.Context, cfg *setting.Cfg, store *sqlstore.SQLStore, reg *prometheus.Registry) (*APIServices, error) {
	return initializeAPIServicesFunc(ctx, cfg, store, reg)
}

func InitializeForCLI(ctx context.Context, cfg *setting.Cfg) (Runner, error) {
	return initializeForCLIServer(ctx, cfg)
}

func InitializeAPIServerFactory() (standalone.APIServerFactory, error) {
	return initializeAPIServerFactoryFunc()
}

func InitializeRoutesLoader(cfg *setting.Cfg, clients router.RoutesLoaderClients) (router.RoutesLoader, error) {
	return initializeRoutesLoaderFunc(cfg, clients)
}

// InitializeCloudRoutesLoader returns no loader: the cloud sources are built
// only in enterprise builds, so the router module uses the local loader.
func InitializeCloudRoutesLoader(*setting.Cfg, router.RoutesLoaderClients, tracing.Tracer, featuremgmt.FeatureToggles, prometheus.Registerer) (router.RoutesLoader, error) {
	return nil, nil
}

// InitializeRouterAdmission returns no Admission: OSS routers admit every
// request.
func InitializeRouterAdmission(*setting.Cfg) (router.Admission, error) {
	return nil, nil
}

// InitializeRouterTokenAuthentication returns nothing: OSS routers verify only
// signed access tokens.
func InitializeRouterTokenAuthentication(*setting.Cfg) (router.TokenAuthentication, error) {
	return nil, nil
}

func InitializeEnterpriseOperators() []runner.Operator {
	return nil
}
