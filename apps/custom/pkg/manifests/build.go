// Package manifests turns stored CustomAPI and CustomKind objects into the
// app manifests of the runtime API groups they declare.
package manifests

import (
	"cmp"
	"errors"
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

// KindName is the name a CustomKind must have: <api>.<resource>.
func KindName(api, resource string) string {
	return api + "." + resource
}

// API is a runtime API group as the router serves it: its manifest, and the
// plugin the CustomAPI delegates to, if any.
type API struct {
	Manifest *app.ManifestData
	// Plugin is the CustomAPI's spec.plugin: the plugin its kinds' admission
	// hooks and its routes are sent to. Empty for an API served from storage alone.
	Plugin string
}

// Definitions are a namespace's stored definitions.
type Definitions struct {
	APIs   []customv0alpha1.CustomAPI
	Kinds  []customv0alpha1.CustomKind
	Routes []customv0alpha1.CustomRoutes
}

// Build joins apis and kinds into one manifest per CustomAPI that has at least
// one kind, as BuildAPIs does for definitions without routes.
func Build(apis []customv0alpha1.CustomAPI, kinds []customv0alpha1.CustomKind) ([]*app.ManifestData, []error) {
	built, errs := BuildAPIs(Definitions{APIs: apis, Kinds: kinds})
	out := make([]*app.ManifestData, len(built))
	for i, api := range built {
		out[i] = api.Manifest
	}
	return out, errs
}

// BuildAPIs joins the definitions into one API per CustomAPI that has at least
// one kind or route, sorted by API group, with each manifest's kinds sorted by
// kind name.
//
// Objects that can't be served are left out, and each is reported in the returned
// errors. This includes missing parent APIs, duplicate kinds, invalid OpenAPI
// declarations, and hooks or routes without a plugin to serve them.
func BuildAPIs(defs Definitions) ([]API, []error) {
	type apiRef struct{ namespace, name string }
	type apiManifest struct {
		manifest *app.ManifestData
		plugin   string
		names    *kindNameRegistry
		routes   []*customv0alpha1.CustomRoutes
	}

	var errs []error
	byAPI := make(map[apiRef]*apiManifest, len(defs.APIs))
	for i := range defs.APIs {
		g := &defs.APIs[i]
		byAPI[apiRef{g.Namespace, g.Name}] = &apiManifest{
			names:  newKindNameRegistry(0),
			plugin: APIPlugin(g),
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
	sorted := make([]*customv0alpha1.CustomKind, len(defs.Kinds))
	for i := range defs.Kinds {
		sorted[i] = &defs.Kinds[i]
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
		// Without a plugin there is nothing to send the hooks to, and serving the
		// kind without them would admit what they would refuse.
		if HasAdmission(def) && api.plugin == "" {
			errs = append(errs, fmt.Errorf("custom kind %s/%s: admission hooks need a custom API with a plugin", def.Namespace, def.Name))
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

	for i := range defs.Routes {
		def := &defs.Routes[i]
		api, ok := byAPI[apiRef{def.Namespace, def.Spec.Api}]
		switch {
		case !ok:
			errs = append(errs, fmt.Errorf("custom routes %s/%s: custom API %q not found", def.Namespace, def.Name, def.Spec.Api))
		case api.plugin == "":
			errs = append(errs, fmt.Errorf("custom routes %s/%s: %w", def.Namespace, def.Name, ErrRoutesNeedPlugin))
		default:
			api.routes = append(api.routes, def)
		}
	}

	apis := make([]API, 0, len(byAPI))
	for _, api := range byAPI {
		manifest := api.manifest
		version := &manifest.Versions[0]
		slices.SortFunc(version.Kinds, func(a, b app.ManifestVersionKind) int { return cmp.Compare(a.Kind, b.Kind) })
		// After the kinds, since a route may be one of a kind's objects. Only the
		// one named for the version is served.
		for _, def := range api.routes {
			for _, err := range addRoutes(version, def) {
				errs = append(errs, fmt.Errorf("custom routes %s/%s: %w", def.Namespace, def.Name, err))
			}
		}
		if len(version.Kinds) == 0 && len(version.OpenAPI.Paths) == 0 {
			continue
		}
		apis = append(apis, API{Manifest: manifest, Plugin: api.plugin})
	}
	slices.SortFunc(apis, func(a, b API) int { return cmp.Compare(a.Manifest.Group, b.Manifest.Group) })
	return apis, errs
}

// APIPlugin is the plugin a CustomAPI delegates to, or "".
func APIPlugin(api *customv0alpha1.CustomAPI) string {
	if api == nil || api.Spec.Plugin == nil {
		return ""
	}
	return *api.Spec.Plugin
}

// HasAdmission reports whether def declares any admission hook.
func HasAdmission(def *customv0alpha1.CustomKind) bool {
	a := def.Spec.Admission
	return a != nil && (a.Create != nil || a.Update != nil || a.Delete != nil)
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

	admission, err := kindAdmission(def.Spec.Admission)
	if err != nil {
		return app.ManifestVersionKind{}, err
	}
	folderScoped := def.Spec.FolderScoped != nil && *def.Spec.FolderScoped
	return app.ManifestVersionKind{
		Kind:         def.Spec.Kind,
		Plural:       capitalize(def.Spec.Resource),
		Resource:     def.Spec.Resource,
		Scope:        string(resource.NamespacedScope),
		FolderScoped: &folderScoped,
		Schema:       schema,
		Admission:    admission,
		Search:       kindSearch(def.Spec.Search),
		Extensions:   kindExtensions(def.Spec.Extensions),
	}, nil
}

// kindSearch is the search endpoints a CustomKind declares, or nil to keep
// every default. Admission refuses trash, hybrid and global, which runtime
// kinds can't serve yet.
func kindSearch(s *customv0alpha1.CustomKindKindSearch) *app.ManifestVersionKindSearch {
	if s == nil {
		return nil
	}
	return &app.ManifestVersionKindSearch{Endpoint: s.Endpoint, Trash: s.Trash, Hybrid: s.Hybrid, Global: s.Global}
}

// kindExtensions is the extensions a CustomKind declares, or nil for none.
func kindExtensions(e *customv0alpha1.CustomKindKindExtensions) *app.ManifestVersionKindExtensions {
	if e == nil {
		return nil
	}
	out := &app.ManifestVersionKindExtensions{}
	if e.Provisioning != nil {
		out.Provisioning = &app.ManifestVersionKindProvisioning{Enabled: e.Provisioning.Enabled}
	}
	if ui := e.Ui; ui != nil {
		out.UI = &app.ManifestVersionKindUI{
			Icon:        deref(ui.Icon),
			Route:       deref(ui.Route),
			CreateRoute: deref(ui.CreateRoute),
			Label:       deref(ui.Label),
			LabelPlural: deref(ui.LabelPlural),
		}
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// kindAdmission is the admission capabilities a CustomKind declares, or nil
// for none: a kind with capabilities needs a plugin to call. A mutating hook is
// also listed as validating, since its one review carries the plugin's
// decision too.
func kindAdmission(a *customv0alpha1.CustomKindKindAdmission) (*app.AdmissionCapabilities, error) {
	if a == nil {
		return nil, nil
	}
	var validation, mutation []app.AdmissionOperation
	for _, hook := range []struct {
		field string
		op    app.AdmissionOperation
		hook  *customv0alpha1.CustomKindAdmissionHook
	}{
		{"create", app.AdmissionOperationCreate, a.Create},
		{"update", app.AdmissionOperationUpdate, a.Update},
		{"delete", app.AdmissionOperationDelete, a.Delete},
	} {
		if hook.hook == nil {
			continue
		}
		switch *hook.hook {
		case customv0alpha1.CustomKindAdmissionHookValidate:
		case customv0alpha1.CustomKindAdmissionHookMutate:
			if hook.op == app.AdmissionOperationDelete {
				return nil, errors.New("spec.admission.delete can only be validate: a delete has no object to change")
			}
			mutation = append(mutation, hook.op)
		default:
			return nil, fmt.Errorf("spec.admission.%s must be validate or mutate, not %q", hook.field, *hook.hook)
		}
		validation = append(validation, hook.op)
	}
	if len(validation) == 0 {
		return nil, nil
	}
	caps := &app.AdmissionCapabilities{Validation: &app.ValidationCapability{Operations: validation}}
	if len(mutation) > 0 {
		caps.Mutation = &app.MutationCapability{Operations: mutation}
	}
	return caps, nil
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
