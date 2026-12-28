package appsdk

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana-app-sdk/resource"
)

// Kind is a kind in one version, as the installer registers, stores and
// serves it. It is built from an app-sdk resource.Kind with KindFromAppSDK, or
// from any other description of a kind, such as a grafana-plugin-sdk-go/v3
// kind and its manifest entry.
//
// The objects of a kind are runtime.Objects that are also metav1.Objects. The
// installer reads and writes their spec and subresources with GetSpec, SetSpec,
// GetSubresource and SetSubresource when the object has them, and otherwise
// through the struct field whose JSON name is "spec" or the subresource name.
type Kind struct {
	Group   string
	Version string
	Kind    string
	// Plural is the resource name in the API path.
	Plural string
	// Namespaced is false for a cluster-scoped kind.
	Namespaced bool
	// Subresources are the names of the object's subresources, such as status.
	// Each is stored with the object and updated through its own endpoint.
	Subresources []string
	// SelectableFields are the fields a list can select on, besides
	// metadata.name and metadata.namespace.
	SelectableFields []SelectableField
	// ZeroValue returns a new, empty object of the kind. The scheme registers its
	// Go type for the kind in this version.
	ZeroValue func() runtime.Object
	// ZeroListValue returns a new, empty list of the kind.
	ZeroListValue func() runtime.Object
}

// SelectableField is a field a list of a kind can select on.
type SelectableField struct {
	// FieldSelector is the path of the field, such as .spec.title.
	FieldSelector string
	// FieldValueFunc returns the field's value in obj.
	FieldValueFunc func(obj runtime.Object) (string, error)
}

// GroupVersionKind returns the kind's GroupVersionKind.
func (k Kind) GroupVersionKind() schema.GroupVersionKind {
	return schema.GroupVersionKind{Group: k.Group, Version: k.Version, Kind: k.Kind}
}

// GroupVersionResource returns the kind's GroupVersionResource.
func (k Kind) GroupVersionResource() schema.GroupVersionResource {
	return schema.GroupVersionResource{Group: k.Group, Version: k.Version, Resource: k.Plural}
}

// KindFromAppSDK describes an app-sdk kind.
func KindFromAppSDK(k resource.Kind) Kind {
	out := Kind{
		Group:      k.Group(),
		Version:    k.Version(),
		Kind:       k.Kind(),
		Plural:     k.Plural(),
		Namespaced: k.Scope() != resource.ClusterScope,
		ZeroValue:  func() runtime.Object { return k.ZeroValue() },
		ZeroListValue: func() runtime.Object {
			return k.ZeroListValue()
		},
	}
	for sr := range k.ZeroValue().GetSubresources() {
		out.Subresources = append(out.Subresources, sr)
	}
	slices.Sort(out.Subresources)
	for _, f := range k.SelectableFields() {
		valueFunc := f.FieldValueFunc
		out.SelectableFields = append(out.SelectableFields, SelectableField{
			FieldSelector: f.FieldSelector,
			FieldValueFunc: func(obj runtime.Object) (string, error) {
				resourceObj, ok := obj.(resource.Object)
				if !ok {
					return "", fmt.Errorf("object (%T) is not a resource.Object", obj)
				}
				return valueFunc(resourceObj)
			},
		})
	}
	return out
}

// StructSubresources returns the subresources of an object that is a pointer
// to a struct: the JSON names of its fields other than the type and object
// metadata and spec. It is for kinds whose objects do not list their
// subresources themselves.
func StructSubresources(obj runtime.Object) []string {
	t := reflect.TypeOf(obj)
	if t == nil || t.Kind() != reflect.Pointer || t.Elem().Kind() != reflect.Struct {
		return nil
	}
	var out []string
	for i := range t.Elem().NumField() {
		f := t.Elem().Field(i)
		if f.Anonymous || !f.IsExported() {
			continue
		}
		name := jsonFieldName(f)
		if name == "" || name == "metadata" || name == "spec" {
			continue
		}
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

func jsonFieldName(f reflect.StructField) string {
	tag, ok := f.Tag.Lookup("json")
	if !ok {
		return f.Name
	}
	name, _, _ := strings.Cut(tag, ",")
	if name == "-" {
		return ""
	}
	if name == "" {
		return f.Name
	}
	return name
}

// structField returns the settable struct field of obj whose JSON name is name.
func structField(obj runtime.Object, name string) (reflect.Value, bool) {
	v := reflect.ValueOf(obj)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return reflect.Value{}, false
	}
	v = v.Elem()
	for i := range v.NumField() {
		f := v.Type().Field(i)
		if f.Anonymous || !f.IsExported() {
			continue
		}
		if jsonFieldName(f) == name {
			return v.Field(i), true
		}
	}
	return reflect.Value{}, false
}

// objectMeta returns obj's object metadata.
func objectMeta(obj runtime.Object) (metav1.Object, error) {
	m, ok := obj.(metav1.Object)
	if !ok {
		return nil, fmt.Errorf("object (%T) has no object metadata", obj)
	}
	return m, nil
}

// copySpec sets dst's spec to src's. dst and src are of the same kind.
func copySpec(dst, src runtime.Object) error {
	type specGetter interface{ GetSpec() any }
	type specSetter interface{ SetSpec(any) error }
	if g, ok := src.(specGetter); ok {
		if s, ok := dst.(specSetter); ok {
			return s.SetSpec(g.GetSpec())
		}
	}
	return copyStructField(dst, src, "spec")
}

// copySubresource sets dst's subresource name to src's, if src has it. dst and
// src are of the same kind.
func copySubresource(dst, src runtime.Object, name string) error {
	type subresourceGetter interface {
		GetSubresource(string) (any, bool)
	}
	type subresourceSetter interface {
		SetSubresource(string, any) error
	}
	if g, ok := src.(subresourceGetter); ok {
		if s, ok := dst.(subresourceSetter); ok {
			value, ok := g.GetSubresource(name)
			if !ok {
				return nil
			}
			return s.SetSubresource(name, value)
		}
	}
	if _, ok := structField(src, name); !ok {
		return nil
	}
	return copyStructField(dst, src, name)
}

func copyStructField(dst, src runtime.Object, name string) error {
	from, ok := structField(src, name)
	if !ok {
		return fmt.Errorf("object (%T) has no field %q", src, name)
	}
	to, ok := structField(dst, name)
	if !ok {
		return fmt.Errorf("object (%T) has no field %q", dst, name)
	}
	if from.Type() != to.Type() {
		return fmt.Errorf("cannot set %s of %T from %T", name, dst, src)
	}
	to.Set(from)
	return nil
}
