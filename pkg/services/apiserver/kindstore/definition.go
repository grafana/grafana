package kindstore

import (
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/kube-openapi/pkg/common"

	sdkmanifest "github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"

	"github.com/grafana/grafana/pkg/apimachinery/manifestcompat"
)

// The entry points below take a plugin SDK declaration, so a host built on the
// plugin SDK never handles the app SDK model this package still stores.

// CheckGroupDefinition reports why the store cannot serve the kinds of def, if
// it cannot: it serves plugin callbacks only, not scripted hooks.
func CheckGroupDefinition(def sdkmanifest.GroupDefinition) error {
	_, err := manifestcompat.AppManifest(def)
	return err
}

// NewForKindDefinition is New for the version of kind that gvk names.
func NewForKindDefinition(
	gvk schema.GroupVersionKind,
	kind sdkmanifest.KindDefinition,
	admission clientv3.AdmissionClient,
	conversion clientv3.ConversionClient,
	opts Options,
	defs map[string]common.OpenAPIDefinition,
) (*Store, error) {
	projected, err := manifestcompat.VersionKind(gvk.Kind, gvk.Version, kind)
	if err != nil {
		return nil, err
	}
	return New(gvk, projected, admission, conversion, opts, defs)
}

// AddKindDefinitionFieldLabelConversions is AddFieldLabelConversions for the
// version of kind that gvk names.
func AddKindDefinitionFieldLabelConversions(scheme *runtime.Scheme, gvk schema.GroupVersionKind, kind sdkmanifest.KindDefinition) error {
	projected, err := manifestcompat.VersionKind(gvk.Kind, gvk.Version, kind)
	if err != nil {
		return err
	}
	return AddFieldLabelConversions(scheme, gvk, projected)
}

// LoadGroupOpenAPIDefinitions is LoadOpenAPIDefinitions for a plugin SDK group.
func LoadGroupOpenAPIDefinitions(ref common.ReferenceCallback, group string, def sdkmanifest.GroupDefinition) (map[string]common.OpenAPIDefinition, error) {
	projected, err := manifestcompat.AppManifest(def)
	if err != nil {
		return nil, err
	}
	return LoadOpenAPIDefinitions(ref, group, projected), nil
}
