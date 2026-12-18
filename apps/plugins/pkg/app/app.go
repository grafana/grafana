package app

import (
	"context"
	"fmt"
	"sync"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/k8s"
	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-app-sdk/operator"
	"github.com/grafana/grafana-app-sdk/simple"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/registry/generic"
	"k8s.io/apiserver/pkg/registry/rest"
	restclient "k8s.io/client-go/rest"

	pluginsappapis "github.com/grafana/grafana/apps/plugins/pkg/apis"
	pluginsv0alpha1 "github.com/grafana/grafana/apps/plugins/pkg/apis/plugins/v0alpha1"
	"github.com/grafana/grafana/apps/plugins/pkg/app/meta"
	appsdkapiserver "github.com/grafana/grafana/pkg/apiserver/appsdk"
)

func New(cfg app.Config) (app.App, error) {
	specificConfig, ok := cfg.SpecificConfig.(*PluginAppConfig)
	if !ok {
		return nil, fmt.Errorf("invalid config type")
	}

	metaKind := simple.AppManagedKind{
		Kind: pluginsv0alpha1.MetaKind(),
	}
	pluginKind := simple.AppManagedKind{
		Kind: pluginsv0alpha1.PluginKind(),
	}
	logger := logging.DefaultLogger.With("app", "plugins.app")

	simpleConfig := simple.AppConfig{
		Name:       "plugins",
		KubeConfig: cfg.KubeConfig,
		InformerConfig: simple.AppInformerConfig{
			InformerOptions: operator.InformerOptions{
				ErrorHandler: func(ctx context.Context, err error) {
					logger.Error("Child plugin informer failed", "error", err)
				},
			},
		},
		ManagedKinds: []simple.AppManagedKind{metaKind, pluginKind},
	}

	a, err := simple.NewApp(simpleConfig)
	if err != nil {
		return nil, err
	}

	err = a.ValidateManifest(cfg.ManifestData)
	if err != nil {
		return nil, err
	}

	// Register MetaProviderManager as a runnable so its cleanup goroutine is managed by the app lifecycle
	a.AddRunnable(specificConfig.MetaProviderManager)

	return a, nil
}

type PluginAppConfig struct {
	MetaProviderManager *meta.ProviderManager
}

type PluginAppInstallerConfig struct {
	Logger              logging.Logger
	Authorizer          authorizer.Authorizer
	MetaProviderManager *meta.ProviderManager
	// WrapPluginStorageAfterHooks, if non-nil, wraps the default
	// PluginStorageAfterHookProvider (built around the resolved storage) with
	// additional behavior, e.g. recording installs in an external system. Begin
	// hooks always use the default provider so pre-commit storage mutations stay
	// owned by this app.
	WrapPluginStorageAfterHooks func(base PluginStorageAfterHookProvider) PluginStorageAfterHookProvider
}

func NewPluginsAppInstaller(
	installerConfig PluginAppInstallerConfig,
) (*PluginAppInstaller, error) {
	specificConfig := &PluginAppConfig{
		MetaProviderManager: installerConfig.MetaProviderManager,
	}
	provider := simple.NewAppProvider(pluginsappapis.LocalManifest(), specificConfig, New)
	appConfig := app.Config{
		KubeConfig:     restclient.Config{}, // this will be overridden by the installer's InitializeApp method
		ManifestData:   *pluginsappapis.LocalManifest().ManifestData,
		SpecificConfig: specificConfig,
	}
	defaultInstaller, err := appsdkapiserver.NewDefaultAppInstaller(provider, appConfig, pluginsappapis.NewGoTypeAssociator())
	if err != nil {
		return nil, err
	}

	appInstaller := &PluginAppInstaller{
		AppInstaller: defaultInstaller,
		config:       installerConfig,
		ready:        make(chan struct{}),
	}
	return appInstaller, nil
}

type PluginAppInstaller struct {
	appsdkapiserver.AppInstaller
	config PluginAppInstallerConfig

	// restConfig is set during InitializeApp and used by the client factory
	restConfig *restclient.Config
	ready      chan struct{}
	readyOnce  sync.Once
}

func (p *PluginAppInstaller) InitializeApp(restConfig restclient.Config) error {
	if p.restConfig == nil {
		p.restConfig = &restConfig
		p.readyOnce.Do(func() {
			close(p.ready)
		})
	}
	return p.AppInstaller.InitializeApp(restConfig)
}

func (p *PluginAppInstaller) InstallAPIs(
	server appsdkapiserver.GenericAPIServer,
	restOptsGetter generic.RESTOptionsGetter,
) error {
	// Create a client factory function that will be called lazily when the client is needed.
	// This uses the rest config from the app, which is set during InitializeApp.
	clientFactory := func(ctx context.Context) (*pluginsv0alpha1.PluginClient, error) {
		<-p.ready
		if p.restConfig == nil {
			return nil, fmt.Errorf("rest config not yet initialized, app must be initialized before client can be created")
		}

		clientGenerator := k8s.NewClientRegistry(*p.restConfig, k8s.DefaultClientConfig())
		client, err := pluginsv0alpha1.NewPluginClientFromGenerator(clientGenerator)
		if err != nil {
			return nil, fmt.Errorf("failed to create plugin client: %w", err)
		}

		return client, nil
	}

	pluginMetaGVR := pluginsv0alpha1.MetaKind().GroupVersionResource()
	pluginGVR := pluginsv0alpha1.PluginKind().GroupVersionResource()
	replacedStorage := map[schema.GroupVersionResource]rest.Storage{
		pluginMetaGVR: NewMetaStorage(p.config.Logger, p.config.MetaProviderManager, clientFactory),
	}
	wrappedStorage := map[schema.GroupVersionResource]func(rest.Storage) (rest.Storage, error){
		pluginGVR: func(storage rest.Storage) (rest.Storage, error) {
			return newPluginStorage(storage, p.config.Logger, p.config.MetaProviderManager, p.config.WrapPluginStorageAfterHooks)
		},
	}
	// Meta is computed on read, so its generated status subresource would hit the default store and never
	// return the computed status.resolution. The status is still part of every Meta response.
	removedStorage := []schema.GroupVersionResource{
		{Group: pluginMetaGVR.Group, Version: pluginMetaGVR.Version, Resource: pluginMetaGVR.Resource + "/status"},
	}
	wrappedServer := &customStorageWrapper{
		wrapped: server,
		replace: replacedStorage,
		wrap:    wrappedStorage,
		remove:  removedStorage,
	}
	if err := p.AppInstaller.InstallAPIs(wrappedServer, restOptsGetter); err != nil {
		return err
	}
	meta.AddCallerRequestMetrics(wrappedServer.RegisteredWebServices())
	return nil
}

func (p *PluginAppInstaller) GetAuthorizer() authorizer.Authorizer {
	return authorizer.AuthorizerFunc(func(ctx context.Context, attr authorizer.Attributes) (authorizer.Decision, string, error) {
		if !attr.IsResourceRequest() || attr.GetAPIGroup() != pluginsv0alpha1.APIGroup || attr.GetResource() != pluginsv0alpha1.MetaKind().Plural() {
			return p.config.Authorizer.Authorize(ctx, attr)
		}
		if _, ok := authlib.AuthInfoFrom(ctx); !ok {
			return authorizer.DecisionDeny, "authentication required", nil
		}
		// Metadata is resolved from providers, so reads do not need storage permissions.
		if attr.GetSubresource() == "" && (attr.GetVerb() == "get" || attr.GetVerb() == "list") {
			return authorizer.DecisionAllow, "", nil
		}
		return authorizer.DecisionDeny, "plugin metadata is read only", nil
	})
}
