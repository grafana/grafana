package datasource

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	authlib "github.com/grafana/authlib/types"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/attribute"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"
	genericapiserver "k8s.io/apiserver/pkg/server"
	openapi "k8s.io/kube-openapi/pkg/common"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/experimental/pluginschema"
	"github.com/grafana/grafana/apps/secret/pkg/decrypt"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	datasourceV0 "github.com/grafana/grafana/pkg/apis/datasource/v0alpha1"
	grafanaregistry "github.com/grafana/grafana/pkg/apiserver/registry/generic"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/infra/metrics"
	"github.com/grafana/grafana/pkg/infra/metrics/metricutil"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/plugins/manager/sources"
	"github.com/grafana/grafana/pkg/registry/apis/iam/resourcepermission/rpclient"
	"github.com/grafana/grafana/pkg/registry/apis/query/queryschema"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/validations"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/apistore"
)

var (
	_ builder.APIGroupBuilder = (*DataSourceAPIBuilder)(nil)
)

type DataSourceAPIBuilderConfig struct {
	LoadQueryTypes              bool
	LoadOpenAPISpec             bool
	UseDualWriter               bool
	EnableResourceEndpoint      bool
	EnableHealthEndpoint        bool
	EnableProxyEndpoint         bool
	EnableChunkedQueryStreaming bool

	// HandlerOrigin, when non-empty, is written as the X-Grafana-DS-Apiserver
	// response header on every subresource request. Set to "remote" when MultiTenancy is enabled.
	HandlerOrigin string

	// RecordProxyRequest lets the hosting service count completed HTTP proxy requests.
	RecordProxyRequest func(ctx context.Context, pluginID string, statusCode int, statusSource string)
}

// DataSourceAPIBuilder is used just so wire has something unique to return
type DataSourceAPIBuilder struct {
	datasourceResourceInfo utils.ResourceInfo
	pluginJSON             plugins.JSONData
	client                 PluginClient // will only ever be called with the same plugin id!
	datasources            PluginDatasourceProvider
	contextProvider        PluginContextWrapper
	decrypter              decrypt.DecryptService // when not reading legacy
	accessClient           authlib.AccessClient   // MT+ST
	schemas                map[string]*pluginschema.PluginSchema
	queryTypes             *datasourceV0.QueryTypeDefinitionList
	cfg                    DataSourceAPIBuilderConfig
	proxyDependencies      ProxyDependenciesProvider
	dataSourceCRUDMetric   *prometheus.HistogramVec

	// dataSourceRequestValidator gates outbound datasource requests (proxy and
	// health), matching the legacy HTTP API behavior.
	dataSourceRequestValidator validations.DataSourceRequestValidator

	permissionClient *rpclient.Client

	// Legacy or Unified -- depending on config
	store grafanarest.Storage
}

func ProvideNilDatasourceResourcePermissions() *rpclient.Client {
	return nil
}

func ProvideDatasourcePermissionsClient(client *rpclient.Client) datasources.DatasourcePermissionsClient {
	// A nil interface keeps SQL permission cleanup enabled.
	if client == nil {
		return nil
	}
	return client
}

func RegisterAPIService(
	features featuremgmt.FeatureToggles,
	apiRegistrar builder.APIRegistrar,
	pluginClient plugins.Client, // access to everything
	datasources ScopedPluginDatasourceProvider,
	contextProvider PluginContextWrapper,
	decrypter decrypt.DecryptService, // when not reading legacy
	accessClient authlib.AccessClient,
	reg prometheus.Registerer,
	pluginSources sources.Registry,
	dataSourceRequestValidator validations.DataSourceRequestValidator,
	proxyDependencies ProxyDependenciesProvider,
	permissionClient *rpclient.Client,
) (*DataSourceAPIBuilder, error) {
	//nolint:staticcheck // not yet migrated to OpenFeature
	if !features.IsEnabledGlobally(featuremgmt.FlagDatasourceUseNewCRUDAPIs) {
		return nil, nil
	}

	//nolint:staticcheck // not yet migrated to OpenFeature
	flags := DataSourceAPIBuilderConfig{
		HandlerOrigin:               "local",
		LoadQueryTypes:              features.IsEnabledGlobally(featuremgmt.FlagDatasourcesQueryTypes),
		LoadOpenAPISpec:             features.IsEnabledGlobally(featuremgmt.FlagDatasourcesLoadOpenAPI),
		UseDualWriter:               features.IsEnabledGlobally(featuremgmt.FlagDatasourceUseNewCRUDAPIs),
		EnableResourceEndpoint:      features.IsEnabledGlobally(featuremgmt.FlagDatasourcesApiServerEnableResourceEndpoint),
		EnableHealthEndpoint:        features.IsEnabledGlobally(featuremgmt.FlagDatasourcesApiServerEnableHealthEndpoint),
		EnableProxyEndpoint:         features.IsEnabledGlobally(featuremgmt.FlagDatasourcesApiServerEnableProxyEndpoint),
		EnableChunkedQueryStreaming: features.IsEnabledGlobally(featuremgmt.FlagDatasourcesChunkedQueryStreaming),
	}

	var err error
	var builder *DataSourceAPIBuilder

	dataSourceCRUDMetric := metricutil.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: "grafana",
		Name:      "ds_config_handler_apis_requests_duration_seconds",
		Help:      "Duration of requests handled by new k8s style APIs datasource configuration handlers",
	}, []string{"handler"})
	regErr := metrics.ProvideRegisterer().Register(dataSourceCRUDMetric)
	if regErr != nil && !errors.As(regErr, &prometheus.AlreadyRegisteredError{}) {
		return nil, regErr
	}

	pluginDefs, err := definition.LoadPluginDefinition(context.Background(), pluginSources, definition.Options{
		Filter: func(jsonData plugins.JSONData) bool {
			return jsonData.Type == plugins.TypeDataSource
		},
		Schemas:     flags.LoadOpenAPISpec || flags.LoadQueryTypes,
		AppManifest: false, // not yet
	})

	if err != nil {
		return nil, fmt.Errorf("error getting list of datasource plugins: %s", err)
	}

	for _, plugin := range pluginDefs {
		client, ok := pluginClient.(PluginClient)
		if !ok {
			return nil, fmt.Errorf("plugin client is not a PluginClient: %T", pluginClient)
		}

		groupName := plugin.JSONData.ID + ".datasource.grafana.app"
		builder, err = NewDataSourceAPIBuilder(
			groupName,
			plugin.JSONData,
			client,
			datasources.GetDatasourceProvider(plugin.JSONData, permissionClient != nil),
			contextProvider,
			accessClient,
			decrypter,
			flags,
			dataSourceRequestValidator,
			proxyDependencies,
			permissionClient,
		)
		if err != nil {
			return nil, err
		}

		builder.SetDataSourceCRUDMetrics(dataSourceCRUDMetric)

		// Register the openapi and query types
		if plugin.Schemas != nil {
			builder.schemas = plugin.Schemas
		}
		builder.accessClient = accessClient // Only registered in ST for now

		apiRegistrar.RegisterAPI(builder)
	}
	return builder, nil // only used for wire
}

// PluginClient is a subset of the plugins.Client interface with only the
// functions supported (yet) by the datasource API
type PluginClient interface {
	backend.QueryDataHandler
	backend.QueryChunkedDataHandler
	backend.CheckHealthHandler
	backend.CallResourceHandler
}

func NewDataSourceAPIBuilder(
	groupName string,
	plugin plugins.JSONData,
	client PluginClient,
	datasources PluginDatasourceProvider,
	contextProvider PluginContextWrapper,
	accessClient authlib.AccessClient,
	decrypter decrypt.DecryptService, // when not reading legacy
	cfg DataSourceAPIBuilderConfig,
	dataSourceRequestValidator validations.DataSourceRequestValidator,
	proxyDependencies ProxyDependenciesProvider,
	permissionClient *rpclient.Client,
) (*DataSourceAPIBuilder, error) {
	registerSubresourceMetrics(prometheus.DefaultRegisterer)

	builder := &DataSourceAPIBuilder{
		datasourceResourceInfo:     datasourceV0.DataSourceResourceInfo.WithGroupAndShortName(groupName, plugin.ID),
		pluginJSON:                 plugin,
		client:                     client,
		datasources:                datasources,
		contextProvider:            contextProvider,
		accessClient:               accessClient,
		decrypter:                  decrypter,
		cfg:                        cfg,
		dataSourceRequestValidator: dataSourceRequestValidator,
		proxyDependencies:          proxyDependencies,
		permissionClient:           permissionClient,
	}
	return builder, nil
}

// validateDataSourceRequest runs the configured request validator against the
// datasource URL and jsonData. It is used by the proxy and health subresources
// to mirror the legacy HTTP API, which rejects requests the validator denies.
func (b *DataSourceAPIBuilder) validateDataSourceRequest(dsURL string, jsonData map[string]any, req *http.Request) error {
	if b.dataSourceRequestValidator == nil {
		return nil
	}
	return b.dataSourceRequestValidator.Validate(dsURL, jsonData, req)
}

func (b *DataSourceAPIBuilder) GetGroupVersion() schema.GroupVersion {
	return b.datasourceResourceInfo.GroupVersion()
}

func (b *DataSourceAPIBuilder) SetDataSourceCRUDMetrics(datasourceCRUDMetric *prometheus.HistogramVec) {
	b.dataSourceCRUDMetric = datasourceCRUDMetric
}

func addKnownTypes(scheme *runtime.Scheme, gv schema.GroupVersion) {
	scheme.AddKnownTypes(gv,
		&datasourceV0.DataSource{},
		&datasourceV0.DataSourceList{},
		&datasourceV0.HealthCheckResult{},
		&unstructured.Unstructured{},
		&datasourceV0.DatasourceAccessInfo{},

		// Query handler
		&datasourceV0.QueryDataRequest{},
		&datasourceV0.QueryDataResponse{},
		&datasourceV0.QueryTypeDefinition{},
		&datasourceV0.QueryTypeDefinitionList{},
		&metav1.Status{},
	)
}

func (b *DataSourceAPIBuilder) InstallSchema(scheme *runtime.Scheme) error {
	gv := b.datasourceResourceInfo.GroupVersion()
	addKnownTypes(scheme, gv)

	// Link this version to the internal representation.
	// This is used for server-side-apply (PATCH), and avoids the error:
	//   "no kind is registered for the type"
	addKnownTypes(scheme, schema.GroupVersion{
		Group:   gv.Group,
		Version: runtime.APIVersionInternal,
	})

	// If multiple versions exist, then register conversions from zz_generated.conversion.go
	// if err := playlist.RegisterConversions(scheme); err != nil {
	//   return err
	// }
	metav1.AddToGroupVersion(scheme, gv)
	return scheme.SetVersionPriority(gv)
}

func (b *DataSourceAPIBuilder) AllowedV0Alpha1Resources() []string {
	return []string{builder.AllResourcesAllowed}
}

func (b *DataSourceAPIBuilder) UpdateAPIGroupInfo(apiGroupInfo *genericapiserver.APIGroupInfo, opts builder.APIGroupOptions) error {
	storage := map[string]rest.Storage{}

	// Register the raw datasource connection
	ds := b.datasourceResourceInfo
	storage[ds.StoragePath("query")] = &subQueryREST{builder: b}

	if b.cfg.EnableResourceEndpoint {
		storage[ds.StoragePath("resources")] = &subResourceREST{builder: b}
	}

	if b.cfg.EnableHealthEndpoint {
		storage[ds.StoragePath("health")] = &subHealthREST{builder: b}
	}

	if b.cfg.UseDualWriter {
		b.applyDefaultStorageConfig(opts, ds)
		legacyStore := &legacyStorage{
			datasources:                     b.datasources,
			resourceInfo:                    &ds,
			dsConfigHandlerRequestsDuration: b.dataSourceCRUDMetric,
		}
		optsGetter := opts.StorageOptsGetterFor(ds, apistore.StorageOptions{
			Index: nil, // TODO, required to check that they are unique

			// Keep them for now, but we should get rid of them when possible
			DeprecatedInternalID: apistore.DeprecatedID_Required,

			// Every datasource type shares one collection, so a UID is unique across types
			// and permissions are checked against a single group
			SharedStorage: &apistore.SharedStorage{
				Group:      datasourceV0.GROUP,
				LabelKey:   datasourceV0.LabelKeyGroup,
				LabelValue: datasourceV0.GroupLabelValue(ds.GroupResource().Group),
			},
		})
		unified, err := grafanaregistry.NewRegistryStore(opts.Scheme, ds, optsGetter)
		if err != nil {
			return err
		}
		var unifiedStore grafanarest.Storage = unified
		if b.permissionClient != nil {
			unified.AfterDelete = b.afterDelete
		}
		b.store, err = opts.DualWriteBuilder(ds.GroupResource(), legacyStore, unifiedStore)
		if err != nil {
			return err
		}
		if b.permissionClient != nil {
			b.store = newPermissionWrapper(b.store, b.permissionClient, b.datasources.PermissionsOnCreation)
		}
		storage[ds.StoragePath()] = b.store
		storage[ds.StoragePath("access")] = &subAccessREST{
			builder: b,
		}
	} else {
		// Read only datasources
		storage[ds.StoragePath()] = &connectionAccess{
			datasources:    b.datasources,
			resourceInfo:   ds,
			tableConverter: ds.TableConverter(),
		}
	}

	// Frontend proxy
	if b.cfg.EnableProxyEndpoint && len(b.pluginJSON.Routes) > 0 {
		storage[ds.StoragePath("proxy")] = &subProxyREST{builder: b, transports: newProxyTransportCache()}
	}

	// Register query types (convert to real k8s type first)
	if b.cfg.LoadQueryTypes && b.schemas != nil {
		found := b.schemas[ds.GroupVersion().Version]
		if found != nil && found.QueryTypes != nil {
			b.queryTypes = &datasourceV0.QueryTypeDefinitionList{
				ListMeta: metav1.ListMeta{
					ResourceVersion: found.QueryTypes.ResourceVersion,
				},
				Items: make([]datasourceV0.QueryTypeDefinition, 0, len(found.QueryTypes.Items)),
			}
			for _, qt := range found.QueryTypes.Items {
				b.queryTypes.Items = append(b.queryTypes.Items, datasourceV0.QueryTypeDefinition{
					ObjectMeta: metav1.ObjectMeta{
						Name:            qt.Name,
						ResourceVersion: qt.ResourceVersion,
					},
					Spec: qt.Spec,
				})
			}
			if err := queryschema.RegisterQueryTypes(b.queryTypes, storage); err != nil {
				return err
			}
		}
	}

	registerQueryConvert(b.client, b.contextProvider, storage)

	apiGroupInfo.VersionedResourcesStorageMap[ds.GroupVersion().Version] = storage
	return nil
}

// applyDefaultStorageConfig injects a unified storage config entry for this plugin's
// datasource resource when no plugin-specific config exists, copying from the shared
// "all datasources" key (setting.DataSourceResources). This allows operators to set a
// single DualWriter mode for every datasource plugin via:
//
//	[unified_storage.datasources.datasource.grafana.app]
//	dualWriterMode = 1
func (b *DataSourceAPIBuilder) applyDefaultStorageConfig(opts builder.APIGroupOptions, ri utils.ResourceInfo) {
	if opts.StorageOpts == nil {
		return
	}
	key := ri.GroupResource().String()
	if _, exists := opts.StorageOpts.UnifiedStorageConfig[key]; exists {
		return
	}
	fallback, hasFallback := opts.StorageOpts.UnifiedStorageConfig[setting.DataSourceResources]
	if !hasFallback {
		return
	}
	opts.StorageOpts.UnifiedStorageConfig[key] = setting.UnifiedStorageConfig{
		DualWriterMode: fallback.DualWriterMode,
	}
}

func (b *DataSourceAPIBuilder) getPluginContext(ctx context.Context, uid string) (backend.PluginContext, error) {
	ctx, span := tracing.Start(ctx, "datasource.getPluginContext",
		attribute.String("namespace", request.NamespaceValue(ctx)),
		attribute.String("plugin_id", b.pluginJSON.ID),
		attribute.String("datasource_uid", uid),
	)
	defer span.End()

	getInstanceCtx, getInstanceSpan := tracing.Start(ctx, "datasource.getPluginContext.getInstanceSettings")
	var err error
	var instance *backend.DataSourceInstanceSettings
	if b.store != nil && b.decrypter != nil {
		// Load from storage + decrypter (respecting dual write settings)
		instance, err = b.getInstanceSettings(getInstanceCtx, uid)
	} else {
		// This is backed by the datasources abstraction, NOT storage
		instance, err = b.datasources.GetInstanceSettings(getInstanceCtx, uid)
	}
	getInstanceSpan.End()
	if err != nil {
		err = tracing.Error(span, err)
		return backend.PluginContext{}, err
	}

	buildContextCtx, buildContextSpan := tracing.Start(ctx, "datasource.getPluginContext.buildPluginContext")
	pluginCtx, err := b.contextProvider.PluginContextForDataSource(buildContextCtx, instance)
	buildContextSpan.End()
	if err != nil {
		err = tracing.Error(span, err)
		return backend.PluginContext{}, err
	}
	return pluginCtx, nil
}

func (b *DataSourceAPIBuilder) GetOpenAPIDefinitions() openapi.GetOpenAPIDefinitions {
	return func(ref openapi.ReferenceCallback) map[string]openapi.OpenAPIDefinition {
		return datasourceV0.GetOpenAPIDefinitions(ref)
	}
}
