// Package manifests turns stored CustomAPI and CustomKind objects into the
// app manifests of the runtime API groups they declare.
package manifests

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
)

const (
	// GroupSuffix ends every runtime API group: <name>.<namespace>.x.grafana.app,
	// where namespace is the Grafana namespace, such as default, org-4 or stacks-1234.
	// It is its own suffix, not the custom.grafana.app group that stores the
	// definitions, so the runtime groups' names stay short.
	GroupSuffix = ".x.grafana.app"

	// Version is the only version a runtime API group serves for now.
	Version = "v0alpha1"
)

// GroupName is the runtime API group a CustomAPI named name declares in namespace.
func GroupName(name, namespace string) string {
	return name + "." + namespace + GroupSuffix
}

// ParseGroupName returns the name and namespace of a runtime API group: exactly
// two DNS labels before GroupSuffix. Any other group, custom.grafana.app itself
// included, isn't one.
func ParseGroupName(group string) (name, namespace string, ok bool) {
	rest, found := strings.CutSuffix(group, GroupSuffix)
	if !found {
		return "", "", false
	}
	name, namespace, found = strings.Cut(rest, ".")
	if !found || strings.Contains(namespace, ".") ||
		len(validation.IsDNS1123Label(name)) > 0 || len(validation.IsDNS1123Label(namespace)) > 0 {
		return "", "", false
	}
	return name, namespace, true
}

// capitalize returns resource with its first letter upper-cased: a manifest
// kind's Plural is its resource, capitalized.
func capitalize(resource string) string {
	if resource == "" {
		return ""
	}
	return strings.ToUpper(resource[:1]) + resource[1:]
}

// KindName is the name a CustomKind must have: <resource>.<api>.
func KindName(resource, api string) string {
	return resource + "." + api
}

// Build joins apis and kinds into one manifest per CustomAPI that has at least one
// kind, sorted by API group, with each manifest's kinds sorted by kind name.
//
// Objects that can't be served are left out, and each is reported in the returned
// errors: a CustomKind naming a missing CustomAPI, one whose kind another
// CustomKind of its API already declares, and one that fails KindManifest.
func Build(apis []customv0alpha1.CustomAPI, kinds []customv0alpha1.CustomKind) ([]*app.ManifestData, []error) {
	type apiRef struct{ namespace, name string }
	type apiManifest struct {
		manifest *app.ManifestData
		names    *kindNameRegistry
	}

	var errs []error
	byAPI := make(map[apiRef]apiManifest, len(apis))
	for i := range apis {
		g := &apis[i]
		byAPI[apiRef{g.Namespace, g.Name}] = apiManifest{
			names: newKindNameRegistry(0),
			manifest: &app.ManifestData{
				AppName:          g.Name,
				AppDisplayName:   cmp.Or(g.Spec.Title, g.Name),
				Group:            GroupName(g.Name, g.Namespace),
				PreferredVersion: Version,
				Versions:         []app.ManifestVersion{{Name: Version, Served: true}},
			},
		}
	}

	// Sorted by namespace and name, so which of two duplicates wins doesn't depend
	// on the input order.
	sorted := make([]*customv0alpha1.CustomKind, len(kinds))
	for i := range kinds {
		sorted[i] = &kinds[i]
	}
	slices.SortFunc(sorted, func(a, b *customv0alpha1.CustomKind) int {
		return cmp.Or(cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Name, b.Name))
	})

	for _, def := range sorted {
		api, ok := byAPI[apiRef{def.Namespace, def.Spec.Api}]
		if !ok {
			errs = append(errs, fmt.Errorf("custom kind %s/%s: custom API %q not found", def.Namespace, def.Name, def.Spec.Api))
			continue
		}
		manifest := api.manifest
		version := &manifest.Versions[0]
		if api.names.hasKind(def.Spec.Kind) {
			errs = append(errs, fmt.Errorf("custom kind %s/%s: kind %q is already declared in %s", def.Namespace, def.Name, def.Spec.Kind, manifest.Group))
			continue
		}
		kind, err := KindManifest(def)
		if err != nil {
			errs = append(errs, fmt.Errorf("custom kind %s/%s: %w", def.Namespace, def.Name, err))
			continue
		}
		if err := api.names.add(kind); err != nil {
			errs = append(errs, fmt.Errorf("custom kind %s/%s: %w", def.Namespace, def.Name, err))
			continue
		}
		version.Kinds = append(version.Kinds, kind)
	}

	manifests := make([]*app.ManifestData, 0, len(byAPI))
	for _, api := range byAPI {
		manifest := api.manifest
		if len(manifest.Versions[0].Kinds) == 0 {
			continue
		}
		slices.SortFunc(manifest.Versions[0].Kinds, func(a, b app.ManifestVersionKind) int { return cmp.Compare(a.Kind, b.Kind) })
		manifests = append(manifests, manifest)
	}
	slices.SortFunc(manifests, func(a, b *app.ManifestData) int { return cmp.Compare(a.Group, b.Group) })
	return manifests, errs
}

// KindManifest is the manifest kind a CustomKind declares, at Version. It is
// always namespaced, and its object schema has the definition's schema as its spec.
func KindManifest(def *customv0alpha1.CustomKind) (app.ManifestVersionKind, error) {
	if len(def.Spec.Versions) != 1 || def.Spec.Versions[0].Name != Version {
		return app.ManifestVersionKind{}, fmt.Errorf("exactly one version, %s, is required", Version)
	}
	v := def.Spec.Versions[0]

	// The definition may be shared, such as an informer's cached object, and
	// VersionSchemaFromMap keeps the map it's given.
	spec := runtime.DeepCopyJSON(v.Schema)
	schema, err := app.VersionSchemaFromMap(map[string]any{
		def.Spec.Kind: map[string]any{
			"type":       "object",
			"properties": map[string]any{"spec": spec},
			"required":   []any{"spec"},
		},
	}, def.Spec.Kind)
	if err != nil {
		return app.ManifestVersionKind{}, fmt.Errorf("invalid schema: %w", err)
	}

	// Only checks that the schema converts, which serving needs. Admission
	// validates the schema itself (ValidateSchema), once per write: Build
	// calls this on every refresh of a namespace's definitions.
	if _, err := schema.AsCRDOpenAPI3(def.Spec.Kind); err != nil {
		return app.ManifestVersionKind{}, fmt.Errorf("invalid schema: %w", err)
	}

	folderScoped := def.Spec.FolderScoped != nil && *def.Spec.FolderScoped
	return app.ManifestVersionKind{
		Kind:         def.Spec.Kind,
		Plural:       capitalize(def.Spec.Resource),
		Resource:     def.Spec.Resource,
		Scope:        string(resource.NamespacedScope),
		FolderScoped: &folderScoped,
		Schema:       schema,
	}, nil
}

// reservedKinds are the kind names a manifest kind may not take: the API
// server's own types share each group version's scheme with its kinds.
var reservedKinds = func() map[string]bool {
	scheme := runtime.NewScheme()
	metav1.AddToGroupVersion(scheme, schema.GroupVersion{Group: "validation.grafana.app", Version: "v1"})
	names := map[string]bool{"Status": true, "HealthCheckResult": true}
	for gvk := range scheme.AllKnownTypes() {
		names[gvk.Kind] = true
	}
	return names
}()

// ValidateKinds checks the names an assembled version's kinds register,
// without constructing an API server: each kind's own name and its list
// type's must be free, every resource distinct, and none may be the plugin
// settings resource, app. A definition that fails it never reaches the
// API server the router builds for its group. Once the app-sdk's
// ManifestData.Validate checks kind names, only the app resource stays here.
func ValidateKinds(kinds []app.ManifestVersionKind) error {
	names := newKindNameRegistry(len(kinds))
	for _, kind := range kinds {
		if err := names.add(kind); err != nil {
			return err
		}
	}
	return nil
}

type kindNameRegistry struct {
	names     map[string]string
	resources map[string]string
}

func newKindNameRegistry(size int) *kindNameRegistry {
	return &kindNameRegistry{names: make(map[string]string, size*2), resources: make(map[string]string, size)}
}

func (r *kindNameRegistry) hasKind(kind string) bool {
	// A generated list type is owned by its element kind, not by itself.
	owner, ok := r.names[kind]
	return ok && owner == kind
}

func (r *kindNameRegistry) add(kind app.ManifestVersionKind) error {
	if kind.Resource == "app" {
		return fmt.Errorf("kind %s claims the reserved resource name %q", kind.Kind, kind.Resource)
	}
	if owner, ok := r.resources[kind.Resource]; ok {
		return fmt.Errorf("kind %s claims the already registered resource %q of %s", kind.Kind, kind.Resource, owner)
	}
	listKind := kind.Kind + "List"
	for _, name := range []string{kind.Kind, listKind} {
		if reservedKinds[name] {
			return fmt.Errorf("kind %s claims the reserved kind name %q", kind.Kind, name)
		}
		if owner, ok := r.names[name]; ok {
			return fmt.Errorf("kind %s claims the reserved kind name %q already registered by %s", kind.Kind, name, owner)
		}
	}
	// A rejected candidate must not reserve names needed by later valid kinds.
	r.resources[kind.Resource] = kind.Kind
	r.names[kind.Kind], r.names[listKind] = kind.Kind, kind.Kind
	return nil
}
