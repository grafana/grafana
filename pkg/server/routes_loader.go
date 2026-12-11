package server

import (
	"fmt"

	"github.com/grafana/authlib/types"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"

	secret "github.com/grafana/grafana/pkg/registry/apis/secret/contracts"
	secretinline "github.com/grafana/grafana/pkg/registry/apis/secret/inline"
	"github.com/grafana/grafana/pkg/router"
	"github.com/grafana/grafana/pkg/services/apiserver/options"
	"github.com/grafana/grafana/pkg/services/authz"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/sql"
)

func (s *ModuleServer) provideRoutesLoader() (router.RoutesLoader, error) {
	authzClients, err := authz.ProvideStandaloneAuthZClients(s.cfg, s.features, s.tracer, s.registerer)
	if err != nil {
		return nil, fmt.Errorf("creating router authorization client: %w", err)
	}
	accessClient := authz.ProvideAuthZAccessClient(authzClients)

	client, err := s.routerStorageClient(accessClient)
	if err != nil {
		return nil, fmt.Errorf("creating router unified storage client: %w", err)
	}
	exchanger, err := router.NewServiceTokenExchanger(s.cfg)
	if err != nil {
		return nil, fmt.Errorf("creating router service token exchanger: %w", err)
	}
	clients := router.RoutesLoaderClients{
		Resource:           client,
		RESTConfigProvider: router.NewLoopbackRestConfigProvider(s.httpServerRouter, exchanger),
		Access:             accessClient,
		LegacyAccess:       authz.ProvideAuthZLegacyAccessClient(authzClients),
	}
	clients.SecureValues, err = routerSecureValues(s.cfg, s.tracer, accessClient)
	if err != nil {
		return nil, fmt.Errorf("creating router secure value client: %w", err)
	}

	// Enterprise builds return the cloud loader when it has a source to
	// serve. Only the local plugin loader needs the SQL database, which
	// InitializeRoutesLoader opens and migrates.
	if cloud, err := InitializeCloudRoutesLoader(s.cfg, clients, s.tracer, s.features, s.registerer); err != nil || cloud != nil {
		return cloud, err
	}
	return InitializeRoutesLoader(s.cfg, clients)
}

// routerSecureValues returns the secrets manager's gRPC inline client, or nil
// when it is disabled: the in-process implementation needs the SQL secrets
// service, which the standalone router doesn't have. A nil client fails only
// the writes that carry secure values.
func routerSecureValues(cfg *setting.Cfg, tracer trace.Tracer, accessClient types.AccessClient) (secret.InlineSecureValueSupport, error) {
	if !cfg.SecretsManagement.GrpcClientEnable {
		return nil, nil
	}
	return secretinline.ProvideInlineSecureValueService(cfg, tracer, nil, accessClient)
}

func (s *ModuleServer) routerStorageClient(accessClient types.AccessClient) (resource.ResourceClient, error) {
	if !routerUsesLocalStorage(s.cfg) {
		return router.NewRemoteResourceClient(s.cfg, s.tracer, s.registerer)
	}

	// A local ResourceServer exposes the write APIs and initializes a write-event
	// watcher, so its backend must not have storage services disabled.
	resourceServer, err := sql.NewResourceServer(sql.ServerOptions{
		Backend:        s.storageBackend,
		WatchExpiry:    s.watchExpiry,
		VectorBackend:  s.vectorBackend,
		Embedder:       s.embedder,
		Reranker:       s.reranker,
		Cfg:            s.cfg,
		Tracer:         otel.Tracer("router"),
		Reg:            s.registerer,
		AccessClient:   accessClient,
		SearchClient:   s.searchClient,
		StorageMetrics: s.storageMetrics,
		IndexMetrics:   s.indexMetrics,
		VectorMetrics:  s.vectorMetrics,
		Features:       s.features,
	})
	if err != nil {
		return nil, err
	}
	return resource.NewLocalResourceClient(resourceServer), nil
}

func routerUsesLocalStorage(cfg *setting.Cfg) bool {
	apiserverCfg := cfg.SectionWithEnvOverrides("grafana-apiserver")
	storageType := options.StorageType(apiserverCfg.Key("storage_type").MustString(string(options.StorageTypeUnified)))
	return storageType != options.StorageTypeUnifiedGrpc
}

func routerNeedsWritableStorageBackend(cfg *setting.Cfg, routerEnabled bool) bool {
	return routerEnabled && routerUsesLocalStorage(cfg)
}
