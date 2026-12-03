package pluginroute

import (
	"fmt"
	"maps"
	"net/http"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	apidiscoveryv2 "k8s.io/api/apidiscovery/v2"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/managedfields"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	genericapi "k8s.io/apiserver/pkg/endpoints"
	"k8s.io/apiserver/pkg/endpoints/discovery"
	discoveryendpoint "k8s.io/apiserver/pkg/endpoints/discovery/aggregated"
	genericapiserver "k8s.io/apiserver/pkg/server"
	"k8s.io/apiserver/pkg/server/mux"
	"k8s.io/apiserver/pkg/server/routes"
	serverstorage "k8s.io/apiserver/pkg/server/storage"
	clientrest "k8s.io/client-go/rest"
	builder2 "k8s.io/kube-openapi/pkg/builder"
	"k8s.io/kube-openapi/pkg/builder3"
	"k8s.io/kube-openapi/pkg/common"
	"k8s.io/kube-openapi/pkg/common/restfuladapter"
	openapihandler "k8s.io/kube-openapi/pkg/handler"
	openapiutil "k8s.io/kube-openapi/pkg/util"

	"github.com/grafana/grafana-app-sdk/app"
	appsdkapiserver "github.com/grafana/grafana/pkg/apiserver/appsdk"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	apiserverauthenticator "github.com/grafana/grafana/pkg/services/apiserver/auth/authenticator"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/services/apiserver/options"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/util/errhttp"
)

// This test-only prototype keeps Kubernetes' endpoint installer and request chain,
// but never constructs or prepares a GenericAPIServer. It is deliberately not
// selectable in production until the compatibility and capacity gates are met.
func newEndpointPrototype(pluginID string, manifest *app.ManifestData, opts Options) (*Handler, error) {
	return newEndpointPrototypeWithOpenAPI(pluginID, manifest, opts, false)
}

func newLazyEndpointPrototype(pluginID string, manifest *app.ManifestData, opts Options) (*Handler, error) {
	return newEndpointPrototypeWithOpenAPI(pluginID, manifest, opts, true)
}

func newEndpointPrototypeWithOpenAPI(pluginID string, manifest *app.ManifestData, opts Options, lazyV2 bool) (*Handler, error) {
	b, err := newManifestBuilder(pluginID, manifest, opts)
	if err != nil {
		return nil, err
	}
	if len(b.GetGroupVersions()) == 0 {
		return nil, fmt.Errorf("plugin %q has no served versions", pluginID)
	}
	reg := opts.MetricsRegister
	if reg == nil {
		reg = prometheus.NewRegistry()
	}
	if !hasKinds(manifest) {
		return newRoutesOnlyHandler(b, reg)
	}
	authz, err := b.unionAuthorizer()
	if err != nil {
		return nil, fmt.Errorf("%s: authorization: %w", manifest.Group, err)
	}
	if b.documents, err = b.versionDocuments(b.kindlessVersions()); err != nil {
		return nil, err
	}
	return newEndpointServer(b, opts, reg, authz, b.buildHandlerChain, lazyV2)
}

func newEndpointServer(b builder.APIGroupBuilder, opts Options, reg prometheus.Registerer, authz authorizer.Authorizer,
	chain func([]builder.APIGroupBuilder, prometheus.Registerer) builder.BuildHandlerChainFunc, lazyV2 bool) (*Handler, error) {
	gvs := builder.GetGroupVersions(b)
	group := gvs[0].Group
	if opts.Storage == nil {
		return nil, fmt.Errorf("%s: a storage provider is required", group)
	}
	scheme := builder.ProvideScheme()
	if err := b.InstallSchema(scheme); err != nil {
		return nil, fmt.Errorf("%s: install schema: %w", group, err)
	}
	codecs := builder.ProvideCodecFactory(scheme)
	getter, err := opts.Storage(scheme, codecs, gvs)
	if err != nil {
		return nil, fmt.Errorf("%s: storage: %w", group, err)
	}
	if getter == nil {
		return nil, fmt.Errorf("%s: storage provider returned no REST options getter", group)
	}
	resources := serverstorage.NewResourceConfig()
	resources.EnableVersions(gvs...)
	builders := []builder.APIGroupBuilder{b}
	config := genericapiserver.NewRecommendedConfig(codecs)
	// Complete otherwise derives an address from a listener and exits without one.
	config.ExternalAddress = "localhost:3000"
	config.LoopbackClientConfig = &clientrest.Config{Host: config.ExternalAddress}
	config.EffectiveVersion = builder.GetEffectiveVersion(0, opts.BuildVersion, "", "")
	config.RESTOptionsGetter = getter
	config.AggregatedDiscoveryGroupManager = discoveryendpoint.NewResourceManager("apis")
	config.Authorization.Authorizer = authz
	config.Authentication.Authenticator = apiserverauthenticator.NewAuthenticator()
	if routes, ok := b.(longRunningRoutes); ok {
		config.LongRunningFunc = routes.withLongRunningRoutes(config.LongRunningFunc)
	}
	if err := builder.SetupConfig(scheme, config, builders, opts.BuildVersion,
		chain, gvs,
		[]common.GetOpenAPIDefinitions{appsdkapiserver.GetCommonOpenAPIDefinitions}, reg, resources); err != nil {
		return nil, fmt.Errorf("%s: setup config: %w", group, err)
	}
	storageOpts := &options.StorageOptions{}
	if opts.StorageOpts != nil {
		*storageOpts = *opts.StorageOpts
	}
	// Installing settings adds a per-plugin default; do not mutate shared config.
	storageOpts.UnifiedStorageConfig = maps.Clone(storageOpts.UnifiedStorageConfig)
	if storageOpts.UnifiedStorageConfig == nil {
		storageOpts.UnifiedStorageConfig = map[string]setting.UnifiedStorageConfig{}
	}
	var dualWriteBuilder grafanarest.DualWriteBuilder
	if opts.DualWrite != nil && opts.Settings.LegacyStore != nil {
		dualWriteBuilder = builder.NewDualWriteBuilder(scheme, storageOpts, opts.DualWrite, opts.BuilderMetrics)
	}
	info := genericapiserver.NewDefaultAPIGroupInfo(group, scheme, metav1.ParameterCodec, codecs)
	destroy := func() {
		for _, stores := range info.VersionedResourcesStorageMap {
			for _, store := range stores {
				store.Destroy()
			}
		}
	}
	installed := false
	defer func() {
		if !installed {
			destroy()
		}
	}()
	if err := b.UpdateAPIGroupInfo(&info, builder.APIGroupOptions{
		Scheme: scheme, OptsGetter: getter, MetricsRegister: reg,
		StorageOpts:      storageOpts,
		DualWriteBuilder: dualWriteBuilder,
	}); err != nil {
		return nil, fmt.Errorf("%s: build group: %w", group, err)
	}
	info.NegotiatedSerializer = typeMetaDefaulting{grafanarest.DefaultNoProtobufNegotiatedSerializer(codecs)}

	config.Complete()
	handler := genericapiserver.NewAPIServerHandler(group, config.Serializer,
		func(next http.Handler) http.Handler { return config.BuildHandlerChainFunc(next, &config.Config) },
		genericapiserver.NewEmptyDelegate().UnprotectedHandler())

	// Field management must use the same structural OpenAPI converter as the
	// existing server; a deduced converter would change apply/patch semantics.
	var modelNames []string
	served := map[string][]string{}
	for _, gv := range info.PrioritizedVersions {
		for name, store := range info.VersionedResourcesStorageMap[gv.Version] {
			gvk, err := genericapi.GetResourceKind(gv, store, scheme)
			if err != nil {
				return nil, err
			}
			obj, err := scheme.New(gvk)
			if err != nil {
				return nil, err
			}
			modelNames = append(modelNames, openapiutil.GetCanonicalTypeName(obj))
			served[name] = append(served[name], gv.String())
		}
	}
	models, err := builder3.BuildOpenAPIDefinitionsForResources(config.OpenAPIV3Config, modelNames...)
	if err != nil {
		return nil, err
	}
	converter, err := managedfields.NewTypeConverter(models, false)
	if err != nil {
		return nil, err
	}
	for _, gv := range info.PrioritizedVersions {
		stores := info.VersionedResourcesStorageMap[gv.Version]
		if len(stores) == 0 {
			continue
		}
		version := &genericapi.APIGroupVersion{
			Root: "/apis", GroupVersion: gv, Storage: stores,
			AllServedVersionsByResource: served,
			OptionsExternalVersion:      info.OptionsExternalVersion, MetaGroupVersion: info.MetaGroupVersion,
			ParameterCodec: info.ParameterCodec, Serializer: info.NegotiatedSerializer,
			Creater: scheme, Convertor: scheme, ConvertabilityChecker: scheme,
			UnsafeConvertor: runtime.UnsafeObjectConvertor(scheme), Defaulter: scheme, Typer: scheme,
			Namer: runtime.Namer(meta.NewAccessor()), TypeConverter: converter,
			EquivalentResourceRegistry: config.EquivalentResourceRegistry,
			Admit:                      config.AdmissionControl, Authorizer: config.Authorization.Authorizer,
			MinRequestTimeout:   time.Duration(config.MinRequestTimeout) * time.Second,
			MaxRequestBodyBytes: config.MaxRequestBodyBytes,
		}
		discovered, _, err := version.InstallREST(handler.GoRestfulContainer)
		if err != nil {
			return nil, err
		}
		config.AggregatedDiscoveryGroupManager.AddGroupVersion(gv.Group, apidiscoveryv2.APIVersionDiscovery{
			Version: gv.Version, Freshness: apidiscoveryv2.DiscoveryFreshnessCurrent, Resources: discovered,
		})
	}
	apiGroup := metav1.APIGroup{Name: group}
	for _, gv := range info.PrioritizedVersions {
		if len(info.VersionedResourcesStorageMap[gv.Version]) != 0 {
			apiGroup.Versions = append(apiGroup.Versions, metav1.GroupVersionForDiscovery{GroupVersion: gv.String(), Version: gv.Version})
		}
	}
	preferred := info.PrioritizedVersions[0]
	apiGroup.PreferredVersion = metav1.GroupVersionForDiscovery{GroupVersion: preferred.String(), Version: preferred.Version}
	root := discovery.NewRootAPIsHandler(config.DiscoveryAddresses, config.Serializer)
	root.AddGroup(apiGroup)
	handler.GoRestfulContainer.Add(discovery.NewAPIGroupHandler(config.Serializer, apiGroup).WebService())
	handler.GoRestfulContainer.Add(discoveryendpoint.WrapAggregatedDiscoveryToHandler(root, config.AggregatedDiscoveryGroupManager, nil).GenerateWebService("/apis", metav1.APIGroupList{}))
	if err := builder.AugmentWebServicesWithCustomRoutes(handler.GoRestfulContainer, builders, reg, resources); err != nil {
		return nil, err
	}
	routes.Version{Version: config.EffectiveVersion.Info()}.Install(handler.GoRestfulContainer)
	openapi := routes.OpenAPI{Config: config.OpenAPIConfig, V3Config: config.OpenAPIV3Config}
	if lazyV2 {
		// Build into a private mux so the published request mux never changes.
		load := sync.OnceValues(func() (http.Handler, error) {
			doc, err := builder2.BuildOpenAPISpecFromRoutes(restfuladapter.AdaptWebServices(handler.GoRestfulContainer.RegisteredWebServices()), config.OpenAPIConfig)
			if err != nil {
				return nil, err
			}
			doc.Definitions = openapihandler.PruneDefaults(doc.Definitions)
			service := openapihandler.NewOpenAPIService(doc)
			target := mux.NewPathRecorderMux(group + "-openapi-v2")
			service.RegisterOpenAPIVersionedService("/openapi/v2", target)
			return target, nil
		})
		handler.NonGoRestfulMux.Handle("/openapi/v2", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			target, err := load()
			if err != nil {
				_ = errhttp.Write(r.Context(), err, w)
				return
			}
			target.ServeHTTP(w, r)
		}))
	} else {
		openapi.InstallV2(handler.GoRestfulContainer, handler.NonGoRestfulMux)
	}
	openapi.InstallV3(handler.GoRestfulContainer, handler.NonGoRestfulMux)
	installed = true
	return &Handler{Handler: handler, destroy: destroy}, nil
}
