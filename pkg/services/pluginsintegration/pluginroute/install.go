package pluginroute

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	apidiscoveryv2 "k8s.io/api/apidiscovery/v2"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/managedfields"
	"k8s.io/apiserver/pkg/endpoints"
	"k8s.io/apiserver/pkg/endpoints/discovery"
	"k8s.io/apiserver/pkg/features"
	"k8s.io/apiserver/pkg/registry/rest"
	genericapiserver "k8s.io/apiserver/pkg/server"
	"k8s.io/kube-openapi/pkg/validation/spec"

	"github.com/grafana/grafana/pkg/services/apiserver/kindstore"
)

// manifestObjectCreator gives native server-side apply a versionable empty
// object when no object exists. Scheme.New returns a zero-valued unstructured
// object, which the field manager cannot convert without its GVK.
type manifestObjectCreator struct{ runtime.ObjectCreater }

func (c manifestObjectCreator) New(gvk schema.GroupVersionKind) (runtime.Object, error) {
	obj, err := c.ObjectCreater.New(gvk)
	if u, ok := obj.(*unstructured.Unstructured); ok {
		u.SetGroupVersionKind(gvk)
	}
	return obj, err
}

type manifestObjectConvertor struct {
	runtime.ObjectConvertor
	manifest runtime.ObjectConvertor
}

func (c manifestObjectConvertor) ConvertToVersion(obj runtime.Object, target runtime.GroupVersioner) (runtime.Object, error) {
	if _, ok := obj.(*unstructured.Unstructured); ok {
		return c.manifest.ConvertToVersion(obj, target)
	}
	return c.ObjectConvertor.ConvertToVersion(obj, target)
}

// installAPIGroup uses the lower-level API because the generic server's
// InstallAPIGroup fixes the creator and convertor to the scheme.
func (b *manifestBuilder) installAPIGroup(server *genericapiserver.GenericAPIServer, config *genericapiserver.Config, info *genericapiserver.APIGroupInfo) error {
	server.RegisterDestroyFunc(func() {
		for _, storage := range info.VersionedResourcesStorageMap {
			for _, resource := range storage {
				resource.Destroy()
			}
		}
	})

	models := map[string]*spec.Schema{}
	for _, store := range b.kinds {
		definitions, err := store.ManagedFieldsModels()
		if err != nil {
			return err
		}
		maps.Copy(models, definitions)
	}
	typeConverter, err := managedfields.NewTypeConverter(models, false)
	if err != nil {
		return err
	}

	convertor := manifestObjectConvertor{
		ObjectConvertor: info.Scheme,
		manifest:        kindstore.NewFieldManagerConvertor(slices.Collect(maps.Values(b.kinds))...),
	}
	unsafeConvertor := convertor
	unsafeConvertor.ObjectConvertor = runtime.UnsafeObjectConvertor(info.Scheme)
	apiGroup := metav1.APIGroup{Name: b.group.Group}
	preferred := info.PrioritizedVersions[0]
	apiGroup.PreferredVersion = metav1.GroupVersionForDiscovery{GroupVersion: preferred.String(), Version: preferred.Version}
	servedVersions := make(map[string][]string)
	for _, gv := range info.PrioritizedVersions {
		for resource := range info.VersionedResourcesStorageMap[gv.Version] {
			if strings.ToLower(resource) != resource {
				return fmt.Errorf("resource names must be lowercase only, not %q", resource)
			}
			servedVersions[resource] = append(servedVersions[resource], gv.String())
		}
	}

	for _, gv := range info.PrioritizedVersions {
		storage := info.VersionedResourcesStorageMap[gv.Version]
		if len(storage) == 0 {
			continue
		}
		version := endpoints.APIGroupVersion{
			Root:                        genericapiserver.APIGroupPrefix,
			Storage:                     storage,
			GroupVersion:                gv,
			AllServedVersionsByResource: servedVersions,
			OptionsExternalVersion:      info.OptionsExternalVersion,
			MetaGroupVersion:            info.MetaGroupVersion,
			Serializer:                  info.NegotiatedSerializer,
			ParameterCodec:              info.ParameterCodec,
			Typer:                       info.Scheme,
			Creater:                     manifestObjectCreator{info.Scheme},
			Convertor:                   convertor,
			ConvertabilityChecker:       info.Scheme,
			Defaulter:                   info.Scheme,
			Namer:                       runtime.Namer(meta.NewAccessor()),
			UnsafeConvertor:             unsafeConvertor,
			TypeConverter:               typeConverter,
			EquivalentResourceRegistry:  server.EquivalentResourceRegistry,
			Authorizer:                  server.Authorizer,
			Admit:                       config.AdmissionControl,
			MinRequestTimeout:           time.Duration(config.MinRequestTimeout) * time.Second,
			MaxRequestBodyBytes:         config.MaxRequestBodyBytes,
		}
		resources, resourceInfos, err := version.InstallREST(server.Handler.GoRestfulContainer)
		if err != nil {
			return fmt.Errorf("install %s: %w", gv, err)
		}
		server.AggregatedDiscoveryGroupManager.AddGroupVersion(gv.Group, apidiscoveryv2.APIVersionDiscovery{
			Version: gv.Version, Freshness: apidiscoveryv2.DiscoveryFreshnessCurrent, Resources: resources,
		})
		if server.FeatureGate.Enabled(features.StorageVersionAPI) && server.FeatureGate.Enabled(features.APIServerIdentity) {
			server.StorageVersionManager.AddResourceInfo(resourceInfos...)
		}
		for name, resource := range storage {
			if ready, ok := resource.(rest.StorageWithReadiness); ok {
				server.StorageReadinessHook.RegisterStorage(metav1.GroupVersionResource{Group: gv.Group, Version: gv.Version, Resource: name}, ready)
			}
		}
		apiGroup.Versions = append(apiGroup.Versions, metav1.GroupVersionForDiscovery{GroupVersion: gv.String(), Version: gv.Version})
	}
	server.DiscoveryGroupManager.AddGroup(apiGroup)
	server.Handler.GoRestfulContainer.Add(discovery.NewAPIGroupHandler(server.Serializer, apiGroup).WebService())
	return nil
}
