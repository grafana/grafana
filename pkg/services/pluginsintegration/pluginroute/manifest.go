package pluginroute

import (
	"context"
	"fmt"
	"net/http"
	"slices"

	authlib "github.com/grafana/authlib/types"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/registry/rest"
	genericapiserver "k8s.io/apiserver/pkg/server"
	"k8s.io/kube-openapi/pkg/validation/spec"

	sdkmanifest "github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/services/apiserver/kindstore"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginaccesscontrol"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

type getter = func(ctx context.Context, gvr schema.GroupVersionResource, name string) (runtime.Object, error)

type manifestBuilder struct {
	group    string
	pluginID string
	// def is the group the handler serves.
	def           sdkmanifest.GroupDefinition
	clientV3      clientv3.Client
	decrypter     *secureValueLookup
	accessChecker pluginaccesscontrol.AppAccessChecker
	accessClient  authlib.AccessChecker
	search        resourcepb.ResourceIndexClient
	store         resourcepb.ResourceStoreClient
	tracer        tracing.Tracer
	opts          Options
	getter        getter
	kinds         map[schema.GroupVersionResource]*kindstore.Store
	kindPolicies  map[string]kindPolicy

	// documents serves what the API server cannot for versions without kinds.
	// NewHandler sets it before the handler chain is built.
	documents func(next http.Handler) http.Handler
}

// GetGroupVersions returns the served versions, preferred version first.
func (b *manifestBuilder) GetGroupVersions() []schema.GroupVersion {
	group := APIGroup(b.def)
	gvs := make([]schema.GroupVersion, len(group.Versions))
	for i, v := range group.Versions {
		gvs[i] = schema.GroupVersion{Group: group.Name, Version: v.Version}
	}
	return gvs
}

func (b *manifestBuilder) InstallSchema(scheme *runtime.Scheme) error {
	gvs := b.GetGroupVersions()
	if len(gvs) == 0 {
		return fmt.Errorf("plugin %s has no served versions", b.pluginID)
	}
	for _, gv := range gvs {
		// Settings are served by their own handler and scheme, so the settings
		// types stay out of this one and a manifest may declare a Settings kind.
		scheme.AddKnownTypes(gv, &apppluginV0.HealthCheckResult{}, &v1.Status{})
		v1.AddToGroupVersion(scheme, gv)
	}

	registered := map[schema.GroupVersionKind]bool{}
	addKind := func(gvk schema.GroupVersionKind) error {
		if registered[gvk] {
			return nil
		}
		registered[gvk] = true
		listGVK := gvk.GroupVersion().WithKind(gvk.Kind + "List")
		// The metav1 types are registered in every served version above, and
		// AddKnownTypeWithName panics when a GVK is already bound to a
		// different Go type -- so a kind named Status would take the whole
		// server down at startup.
		for _, taken := range []schema.GroupVersionKind{gvk, listGVK} {
			if scheme.Recognizes(taken) {
				return fmt.Errorf("kind %s in %s claims the reserved kind name %q",
					gvk.Kind, gvk.GroupVersion().String(), taken.Kind)
			}
		}
		scheme.AddKnownTypeWithName(gvk, &unstructured.Unstructured{})
		scheme.AddKnownTypeWithName(listGVK, &unstructured.UnstructuredList{})
		return nil
	}

	// Server-side apply uses the internal version to track managed fields.
	internalGV := schema.GroupVersion{Group: b.group, Version: runtime.APIVersionInternal}
	for _, version := range b.def.Versions {
		if !version.Served {
			continue
		}
		gv := schema.GroupVersion{Group: b.group, Version: version.Name}
		for _, name := range b.def.KindNamesForVersion(version.Name) {
			// The app resource is the settings URL, which this group never serves.
			if resource := b.def.Kinds[name].Resource; resource == apppluginV0.APP_RESOURCE_NAME {
				return fmt.Errorf("kind %s in %s claims the reserved resource name %q",
					name, gv.String(), resource)
			}
			if err := addKind(gv.WithKind(name)); err != nil {
				return err
			}
			if err := kindstore.AddKindDefinitionFieldLabelConversions(scheme, gv.WithKind(name), b.def.Kinds[name]); err != nil {
				return err
			}
			if err := addKind(internalGV.WithKind(name)); err != nil {
				return err
			}
		}
	}

	return scheme.SetVersionPriority(gvs...)
}

func (b *manifestBuilder) UpdateAPIGroupInfo(apiGroupInfo *genericapiserver.APIGroupInfo, opts builder.APIGroupOptions) error {
	if opts.OptsGetter == nil {
		return fmt.Errorf("apps require a storage options getter")
	}
	kinds := make(map[schema.GroupVersionResource]*kindstore.Store)

	defs, err := kindstore.LoadGroupOpenAPIDefinitions(func(name string) spec.Ref {
		return spec.MustCreateRef(name)
	}, b.group, b.def)
	if err != nil {
		return err
	}

	for _, gv := range b.GetGroupVersions() {
		storage := map[string]rest.Storage{}

		// Configure storage for the group's kinds.
		for _, name := range b.def.KindNamesForVersion(gv.Version) {
			def := b.def.Kinds[name]
			var admission clientv3.AdmissionClient
			var conversion clientv3.ConversionClient
			if admits(def.Hooks, gv.Version) {
				admission = b.clientV3
			}
			if len(def.Hooks.Conversions) > 0 {
				conversion = b.clientV3
			}
			store, err := kindstore.NewForKindDefinition(gv.WithKind(name), def, admission, conversion, kindstore.Options{
				StorageOptsGetter: opts.StorageOptsGetter,
				NamespaceReadable: hardcodedNamespaceReadable(b.group, def.Resource),
			}, defs)
			if err != nil {
				return err
			}

			// Reject duplicate plurals rather than silently replacing a kind.
			resource := store.DefaultQualifiedResource.Resource
			if _, taken := storage[resource]; taken {
				return fmt.Errorf("kind %s in %s claims the already registered resource %q",
					name, gv.String(), resource)
			}
			storage[resource] = b.withListScope(resource, store)
			kinds[gv.WithResource(resource)] = store

			if store.HasStatus() {
				storage[resource+"/status"] = kindstore.NewStatusStore(store)
			}
		}

		if len(storage) > 0 {
			apiGroupInfo.VersionedResourcesStorageMap[gv.Version] = storage
		}
	}

	b.kinds = kinds

	// Direct reads of this plugin's own storage, by group version resource.
	b.getter = func(ctx context.Context, gvr schema.GroupVersionResource, name string) (runtime.Object, error) {
		store, ok := kinds[gvr]
		if !ok {
			// This indicates a setup error not a bad request
			return nil, apierrors.NewInternalError(fmt.Errorf("no storage registered for %s", gvr))
		}
		return store.Get(ctx, name, &v1.GetOptions{})
	}
	return nil
}

// admits reports whether the plugin admits a kind's objects in a version: a
// hook names a handler for it and at least one operation.
func admits(hooks sdkmanifest.KindHooks, version string) bool {
	declares := func(h sdkmanifest.AdmissionHook) bool {
		_, ok := h.Handler(version)
		return ok && len(h.Operations) > 0
	}
	return hooks.Mutation != nil && declares(*hooks.Mutation) || slices.ContainsFunc(hooks.Validation, declares)
}

func (b *manifestBuilder) AllowedV0Alpha1Resources() []string {
	return []string{builder.AllResourcesAllowed}
}

// withListScope applies the kind's list scope to its served storage. Direct
// reads (the getter) keep using the unwrapped store.
func (b *manifestBuilder) withListScope(resource string, store *kindstore.Store) rest.Storage {
	policy := b.kindPolicies[resource]
	if policy.ownerFromName != nil {
		return newOwnerScopedStore(store, policy.ownerFromName, b.accessClient)
	}
	return store
}
