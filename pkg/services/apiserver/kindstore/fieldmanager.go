package kindstore

import (
	"encoding/json"
	"fmt"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	structuralschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	structuralpruning "k8s.io/apiextensions-apiserver/pkg/apiserver/schema/pruning"
	crdopenapi "k8s.io/apiextensions-apiserver/pkg/controller/openapi/builder"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/managedfields"
	"k8s.io/kube-openapi/pkg/validation/spec"
	"sigs.k8s.io/structured-merge-diff/v6/fieldpath"
)

// defaultFieldManager names the manager for a request that does not name one.
// The generic handler falls back to the request's user agent, which storage
// cannot see.
const defaultFieldManager = "grafana"

// newFieldManager tracks managedFields when callers create directly in the store
// and therefore do not run the API handler's field manager.
func (s *Store) newFieldManager(models map[string]*spec.Schema) (*managedfields.FieldManager, error) {
	converter := managedfields.NewDeducedTypeConverter()
	if models != nil {
		var err error
		converter, err = managedfields.NewTypeConverter(models, false)
		if err != nil {
			return nil, err
		}
	}
	return managedfields.NewDefaultCRDFieldManager(
		converter,
		NewFieldManagerConvertor(s),
		unstructuredDefaulter{},
		unstructuredCreator{},
		s.gvk,
		schema.GroupVersion{Group: s.gvk.Group, Version: runtime.APIVersionInternal},
		"", // the main resource; status is dropped through resetFields
		fieldpath.NewExcludeFilterSetMap(s.GetResetFields()),
	)
}

// unstructuredCreator returns the empty objects the field manager diffs against,
// with their GVK set.
type unstructuredCreator struct{}

func (unstructuredCreator) New(gvk schema.GroupVersionKind) (runtime.Object, error) {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(gvk)
	return u, nil
}

// NewFieldManagerConvertor resolves manifest kinds by GVK because they all
// share the same Go type and a scheme cannot distinguish them by type.
func NewFieldManagerConvertor(stores ...*Store) runtime.ObjectConvertor {
	schemas := make(unstructuredConvertor, len(stores))
	for _, store := range stores {
		schemas[store.gvk] = store.structural
	}
	return schemas
}

type unstructuredConvertor map[schema.GroupVersionKind]*structuralschema.Structural

func (c unstructuredConvertor) ConvertToVersion(in runtime.Object, target runtime.GroupVersioner) (runtime.Object, error) {
	u, ok := in.(*unstructured.Unstructured)
	if !ok {
		return nil, fmt.Errorf("cannot convert %T, expected an unstructured object", in)
	}
	from := u.GroupVersionKind()
	to, ok := target.KindForGroupVersionKinds([]schema.GroupVersionKind{from})
	if !ok {
		return nil, fmt.Errorf("%v cannot be converted to %q", from, target)
	}
	out := u.DeepCopy()
	// Manifest kinds have no internal version.
	if to.Version == runtime.APIVersionInternal {
		return out, nil
	}
	out.SetGroupVersionKind(to)
	// Field management runs before the store prunes writes. It versions live
	// objects and ordinary writes here, but types apply patches directly.
	if structural := c[to]; structural != nil {
		structuralpruning.Prune(out.Object, structural, true)
	}
	return out, nil
}

func (c unstructuredConvertor) Convert(in, out, context interface{}) error {
	inObj, ok := in.(runtime.Object)
	if !ok {
		return fmt.Errorf("cannot convert %T, expected a runtime object", in)
	}
	outObj, ok := out.(*unstructured.Unstructured)
	if !ok {
		return fmt.Errorf("cannot convert to %T, expected an unstructured object", out)
	}
	converted, err := c.ConvertToVersion(inObj, outObj.GroupVersionKind().GroupVersion())
	if err != nil {
		return err
	}
	outObj.SetUnstructuredContent(converted.(*unstructured.Unstructured).UnstructuredContent())
	return nil
}

func (unstructuredConvertor) ConvertFieldLabel(gvk schema.GroupVersionKind, label, value string) (string, string, error) {
	return label, value, nil
}

// unstructuredDefaulter is a no-op: a manifest kind has no defaulting funcs.
type unstructuredDefaulter struct{}

func (unstructuredDefaulter) Default(runtime.Object) {}

// ManagedFieldsModels uses the CRD builder so list/map topology, embedded resources,
// and Kubernetes metadata have the same ownership model as custom resources.
func (s *Store) ManagedFieldsModels() (map[string]*spec.Schema, error) {
	version := apiextensionsv1.CustomResourceDefinitionVersion{Name: s.gvk.Version, Served: true, Storage: true}
	if s.structural != nil {
		raw, err := json.Marshal(s.structural.ToKubeOpenAPI())
		if err != nil {
			return nil, err
		}
		schema := &apiextensionsv1.JSONSchemaProps{}
		if err := json.Unmarshal(raw, schema); err != nil {
			return nil, err
		}
		version.Schema = &apiextensionsv1.CustomResourceValidation{OpenAPIV3Schema: schema}
	}
	scope := apiextensionsv1.NamespaceScoped
	if s.clusterScoped {
		scope = apiextensionsv1.ClusterScoped
	}
	crd := &apiextensionsv1.CustomResourceDefinition{Spec: apiextensionsv1.CustomResourceDefinitionSpec{
		Group: s.gvk.Group, Scope: scope,
		Names:    apiextensionsv1.CustomResourceDefinitionNames{Kind: s.gvk.Kind, ListKind: s.gvk.Kind + "List", Plural: "resources", Singular: "resource"},
		Versions: []apiextensionsv1.CustomResourceDefinitionVersion{version},
	}}
	document, err := crdopenapi.BuildOpenAPIV3(crd, s.gvk.Version, crdopenapi.Options{})
	if err != nil {
		return nil, err
	}
	return document.Components.Schemas, nil
}
