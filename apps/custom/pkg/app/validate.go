package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"strings"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/resource"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/validation"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
	"github.com/grafana/grafana/apps/custom/pkg/manifests"
)

// These limits also keep each declared kind's RBAC actions, <group>/<resource>:<verb>,
// within the 190-character action column: the longest is 132 characters.
const (
	maxAPINameLength  = 15
	maxKindNameLength = 31
)

const (
	maxUILabelLength = 63
	maxUIRouteLength = 255
	routeNameParam   = "{name}"
)

var (
	kindNamePattern = regexp.MustCompile(`^[A-Z][a-zA-Z0-9]*$`)
	iconNamePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	// routePattern is what a UI route may contain besides {name}: a plain path,
	// with no escapes, query or fragment for a user interface to resolve
	// differently than admission does.
	routePattern = regexp.MustCompile(`^[A-Za-z0-9/._~-]+$`)
)

// Store reads the stored definitions admission checks against.
type Store interface {
	// GetCustomAPI returns the CustomAPI name in namespace, or an error that
	// apierrors.IsNotFound reports when there is none.
	GetCustomAPI(ctx context.Context, namespace, name string) (*customv0alpha1.CustomAPI, error)
	// ListCustomKinds returns every CustomKind in namespace.
	ListCustomKinds(ctx context.Context, namespace string) ([]customv0alpha1.CustomKind, error)
	// GetCustomRoutes returns the CustomRoutes name in namespace, or an error
	// that apierrors.IsNotFound reports when there is none.
	GetCustomRoutes(ctx context.Context, namespace, name string) (*customv0alpha1.CustomRoutes, error)
}

// Caller is who writes a definition, as far as the owner rule needs to know.
type Caller struct {
	// Plugin is the ID of the plugin the caller is, when it calls as its own
	// access policy. It is empty for anyone else, a plugin acting on behalf of a
	// user included.
	Plugin string
	// Grafana is set for Grafana's own service identity, which may write any
	// definition.
	Grafana bool
}

type validator struct {
	store  Store
	caller func(context.Context) Caller
}

// forbiddenError refuses a write with 403 Forbidden rather than as an invalid object.
type forbiddenError struct{ error }

var _ resource.AdmissionError = forbiddenError{}

func (forbiddenError) StatusCode() int { return http.StatusForbidden }
func (forbiddenError) Reason() string  { return "Forbidden" }

// requireOwner refuses a write to an API or its definitions unless
// the caller is the plugin that owns it. An API without a plugin has no owner.
func (v *validator) requireOwner(ctx context.Context, api *customv0alpha1.CustomAPI) error {
	plugin := manifests.APIPlugin(api)
	if plugin == "" {
		return nil
	}
	caller := v.caller(ctx)
	if caller.Grafana || caller.Plugin == plugin {
		return nil
	}
	return forbiddenError{fmt.Errorf("custom API %q is owned by plugin %q: only that plugin can write it, its kinds and its routes", api.Name, plugin)}
}

// getCustomAPI returns the CustomAPI name in namespace, or nil when there is
// none.
func (v *validator) getCustomAPI(ctx context.Context, namespace, name string) (*customv0alpha1.CustomAPI, error) {
	api, err := v.store.GetCustomAPI(ctx, namespace, name)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting custom API %q: %w", name, err)
	}
	return api, nil
}

// getCustomRoutes returns the CustomRoutes of api's served version, or nil
// when there is none.
func (v *validator) getCustomRoutes(ctx context.Context, namespace, api string) (*customv0alpha1.CustomRoutes, error) {
	name := manifests.RoutesName(api, manifests.Version)
	routes, err := v.store.GetCustomRoutes(ctx, namespace, name)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting custom routes %q: %w", name, err)
	}
	return routes, nil
}

func (v *validator) validateCustomAPI(ctx context.Context, req *app.AdmissionRequest) error {
	if req.Action == resource.AdmissionActionDelete {
		old, ok := req.OldObject.(*customv0alpha1.CustomAPI)
		if !ok {
			return fmt.Errorf("expected CustomAPI, got %T", req.OldObject)
		}
		if err := v.requireOwner(ctx, old); err != nil {
			return err
		}
		return v.validateCustomAPIDelete(ctx, old)
	}

	obj, ok := req.Object.(*customv0alpha1.CustomAPI)
	if !ok {
		return fmt.Errorf("expected CustomAPI, got %T", req.Object)
	}
	owner := obj
	if req.Action == resource.AdmissionActionUpdate {
		old, ok := req.OldObject.(*customv0alpha1.CustomAPI)
		if !ok {
			return fmt.Errorf("expected CustomAPI, got %T", req.OldObject)
		}
		// The plugin's hooks and routes are its own: another plugin, or none,
		// would serve them differently.
		if manifests.APIPlugin(old) != manifests.APIPlugin(obj) {
			return errors.New("spec.plugin can't be changed")
		}
		owner = old
	}
	if err := validateCustomAPIFields(obj); err != nil {
		return err
	}
	return v.requireOwner(ctx, owner)
}

func validateCustomAPIFields(obj *customv0alpha1.CustomAPI) error {
	if err := validateAPIName("name", obj.Name); err != nil {
		return err
	}
	group := manifests.GroupName(obj.Name, obj.Namespace)
	if errs := validation.IsDNS1123Subdomain(group); len(errs) > 0 {
		return fmt.Errorf("group %q is invalid: %s", group, strings.Join(errs, "; "))
	}
	if strings.TrimSpace(obj.Spec.Title) == "" {
		return errors.New("spec.title is required")
	}
	if obj.Spec.Plugin != nil {
		if errs := validation.IsDNS1123Subdomain(*obj.Spec.Plugin); len(errs) > 0 {
			return fmt.Errorf("spec.plugin %q must be a plugin ID: %s", *obj.Spec.Plugin, strings.Join(errs, "; "))
		}
	}
	return nil
}

func (v *validator) validateCustomAPIDelete(ctx context.Context, old *customv0alpha1.CustomAPI) error {
	kinds, err := v.store.ListCustomKinds(ctx, old.Namespace)
	if err != nil {
		return fmt.Errorf("listing custom kinds: %w", err)
	}
	var used []string
	for _, def := range kinds {
		if def.Spec.Api == old.Name {
			used = append(used, def.Name)
		}
	}
	if len(used) > 0 {
		return fmt.Errorf("custom API %q is used by custom kinds %s; delete them first", old.Name, strings.Join(used, ", "))
	}
	routes, err := v.getCustomRoutes(ctx, old.Namespace, old.Name)
	if err != nil {
		return err
	}
	if routes != nil {
		return fmt.Errorf("custom API %q is used by custom routes %s; delete them first", old.Name, routes.Name)
	}
	return nil
}

// apiKinds returns the stored kinds of api as the route rules see them,
// excluding the definition being replaced.
func apiKinds(stored []customv0alpha1.CustomKind, api, except string) []app.ManifestVersionKind {
	var kinds []app.ManifestVersionKind
	for _, def := range stored {
		if def.Spec.Api == api && def.Name != except {
			kinds = append(kinds, app.ManifestVersionKind{Kind: def.Spec.Kind, Resource: def.Spec.Resource, Scope: string(resource.NamespacedScope)})
		}
	}
	return kinds
}

func (v *validator) validateCustomKindDelete(ctx context.Context, old *customv0alpha1.CustomKind) error {
	api, err := v.getCustomAPI(ctx, old.Namespace, old.Spec.Api)
	if err != nil || api == nil {
		return err
	}
	if err := v.requireOwner(ctx, api); err != nil {
		return err
	}
	routes, err := v.getCustomRoutes(ctx, old.Namespace, old.Spec.Api)
	if err != nil || routes == nil {
		return err
	}
	var used []string
	for _, path := range manifests.RoutePaths(routes) {
		root, _, _ := strings.Cut(strings.TrimPrefix(path, manifests.NamespacePathPrefix), "/")
		if root == old.Spec.Resource {
			used = append(used, path)
		}
	}
	if len(used) > 0 {
		return fmt.Errorf("custom kind %q has routes %s in custom routes %s; remove them first", old.Name, strings.Join(used, ", "), routes.Name)
	}
	return nil
}

func (v *validator) validateCustomKind(ctx context.Context, req *app.AdmissionRequest) error {
	if req.Action == resource.AdmissionActionDelete {
		old, ok := req.OldObject.(*customv0alpha1.CustomKind)
		if !ok {
			return fmt.Errorf("expected CustomKind, got %T", req.OldObject)
		}
		return v.validateCustomKindDelete(ctx, old)
	}
	obj, ok := req.Object.(*customv0alpha1.CustomKind)
	if !ok {
		return fmt.Errorf("expected CustomKind, got %T", req.Object)
	}
	if req.Action == resource.AdmissionActionUpdate {
		old, ok := req.OldObject.(*customv0alpha1.CustomKind)
		if !ok {
			return fmt.Errorf("expected CustomKind, got %T", req.OldObject)
		}
		// The router serves objects of the declared kind by its API group and resource,
		// so changing them would strand the stored objects.
		if old.Spec.Api != obj.Spec.Api || old.Spec.Kind != obj.Spec.Kind || old.Spec.Resource != obj.Spec.Resource {
			return errors.New("spec.api, spec.kind and spec.resource can't be changed")
		}
	}

	if err := validateCustomKindFields(obj); err != nil {
		return err
	}

	api, err := v.getCustomAPI(ctx, obj.Namespace, obj.Spec.Api)
	if err != nil {
		return err
	}
	if api == nil {
		return fmt.Errorf("custom API %q not found", obj.Spec.Api)
	}
	if manifests.HasAdmission(obj) && manifests.APIPlugin(api) == "" {
		return fmt.Errorf("spec.admission needs a custom API with a plugin to send the hooks to; custom API %q has none", api.Name)
	}
	if err := validateUIRoutes(obj, api); err != nil {
		return err
	}
	if err := v.requireOwner(ctx, api); err != nil {
		return err
	}

	stored, err := v.store.ListCustomKinds(ctx, obj.Namespace)
	if err != nil {
		return fmt.Errorf("listing custom kinds: %w", err)
	}
	for _, def := range stored {
		if def.Name != obj.Name && def.Spec.Api == obj.Spec.Api && def.Spec.Kind == obj.Spec.Kind {
			return fmt.Errorf("kind %q is already declared in custom API %q by %s", obj.Spec.Kind, obj.Spec.Api, def.Name)
		}
	}
	kinds := apiKinds(stored, obj.Spec.Api, obj.Name)
	kinds = append(kinds, app.ManifestVersionKind{Kind: obj.Spec.Kind, Resource: obj.Spec.Resource, Scope: string(resource.NamespacedScope)})
	if err := manifests.ValidateKinds(kinds); err != nil {
		return err
	}
	if manifests.APIPlugin(api) == "" {
		return nil
	}
	// A new kind must not take a path one of the API's routes serves.
	routes, err := v.getCustomRoutes(ctx, obj.Namespace, api.Name)
	if err != nil || routes == nil {
		return err
	}
	return manifests.ValidateRoutes(kinds, routes)
}

func validateCustomKindFields(obj *customv0alpha1.CustomKind) error {
	spec := obj.Spec
	if err := validateAPIName("spec.api", spec.Api); err != nil {
		return err
	}
	if !kindNamePattern.MatchString(spec.Kind) {
		return fmt.Errorf("spec.kind %q must match %s", spec.Kind, kindNamePattern)
	}
	if len(spec.Kind) > maxKindNameLength {
		return fmt.Errorf("spec.kind %q must be at most %d characters", spec.Kind, maxKindNameLength)
	}
	if errs := validation.IsDNS1123Label(spec.Resource); len(errs) > 0 {
		return fmt.Errorf("spec.resource %q must be a DNS label: %s", spec.Resource, strings.Join(errs, "; "))
	}
	if len(spec.Resource) > maxKindNameLength {
		return fmt.Errorf("spec.resource %q must be at most %d characters", spec.Resource, maxKindNameLength)
	}
	// The router authorizes these kinds by basic role alone, which can't apply
	// folder permissions.
	if spec.FolderScoped != nil && *spec.FolderScoped {
		return errors.New("spec.folderScoped isn't supported yet")
	}
	if err := validateSearch(spec.Search); err != nil {
		return err
	}
	if err := validateUI(spec.Extensions); err != nil {
		return err
	}
	if want := manifests.KindName(spec.Api, spec.Resource); obj.Name != want {
		return fmt.Errorf("name must be %q (<spec.api>.<spec.resource>)", want)
	}
	group := manifests.GroupName(spec.Api, obj.Namespace)

	// Before KindManifest, so a keyword serving can't use, such as $ref or
	// $defs, is reported by name rather than as a failure to resolve it.
	if len(spec.Versions) == 1 {
		if err := manifests.ValidateSchema("spec.versions[0].schema", spec.Versions[0].Schema); err != nil {
			return fmt.Errorf("invalid schema: %w", err)
		}
	}
	kind, err := manifests.KindManifest(obj)
	if err != nil {
		return err
	}
	if err := manifests.ValidateKinds([]app.ManifestVersionKind{kind}); err != nil {
		return err
	}
	// Validate the kind as the router will see it, in a manifest of its own.
	manifest := app.ManifestData{
		AppName:          spec.Api,
		Group:            group,
		PreferredVersion: manifests.Version,
		Versions:         []app.ManifestVersion{{Name: manifests.Version, Served: true, Kinds: []app.ManifestVersionKind{kind}}},
	}
	if err := manifest.Validate(); err != nil {
		return err
	}
	return nil
}

// validateSearch refuses the search endpoints runtime kinds can't serve yet.
func validateSearch(s *customv0alpha1.CustomKindKindSearch) error {
	if s == nil {
		return nil
	}
	// Storage serves trash search only for the kinds it allows, which runtime
	// kinds aren't, so the router never mounts the endpoint.
	if s.Trash != nil && *s.Trash {
		return errors.New("spec.search.trash isn't supported yet")
	}
	// Serving hybrid search needs embeddings, and runtime kinds declare none.
	if s.Hybrid != nil && *s.Hybrid {
		return errors.New("spec.search.hybrid isn't supported yet")
	}
	// Storage builds the namespace-wide index from published manifests, which
	// leave out runtime groups, and checks its results by RBAC roles, which
	// runtime groups don't have: the kind would never be searched.
	if s.Global != nil && *s.Global {
		return errors.New("spec.search.global isn't supported yet")
	}
	return nil
}

// validateUI checks the UI extension's fields that don't depend on the
// CustomAPI. validateUIRoutes checks the routes.
func validateUI(e *customv0alpha1.CustomKindKindExtensions) error {
	if e == nil || e.Ui == nil {
		return nil
	}
	ui := e.Ui
	if ui.Icon != nil && !iconNamePattern.MatchString(*ui.Icon) {
		return fmt.Errorf("spec.extensions.ui.icon %q must match %s", *ui.Icon, iconNamePattern)
	}
	for _, label := range []struct {
		field string
		value *string
	}{{"label", ui.Label}, {"labelPlural", ui.LabelPlural}} {
		if label.value == nil {
			continue
		}
		if *label.value == "" || len(*label.value) > maxUILabelLength {
			return fmt.Errorf("spec.extensions.ui.%s must be 1 to %d characters", label.field, maxUILabelLength)
		}
	}
	return nil
}

// validateUIRoutes requires the UI extension's routes to be pages of the
// CustomAPI's plugin, as user interfaces only follow a kind's routes to its
// own plugin's pages. An API without a plugin has no pages to link to.
func validateUIRoutes(obj *customv0alpha1.CustomKind, api *customv0alpha1.CustomAPI) error {
	ext := obj.Spec.Extensions
	if ext == nil || ext.Ui == nil || (ext.Ui.Route == nil && ext.Ui.CreateRoute == nil) {
		return nil
	}
	plugin := manifests.APIPlugin(api)
	if plugin == "" {
		return fmt.Errorf("spec.extensions.ui routes need a custom API with a plugin whose pages they link to; custom API %q has none", api.Name)
	}
	if route := ext.Ui.Route; route != nil {
		if !strings.Contains(*route, routeNameParam) {
			return fmt.Errorf("spec.extensions.ui.route must contain %s", routeNameParam)
		}
		if err := validatePluginPage(plugin, *route, true); err != nil {
			return fmt.Errorf("spec.extensions.ui.route: %w", err)
		}
	}
	if route := ext.Ui.CreateRoute; route != nil {
		if err := validatePluginPage(plugin, *route, false); err != nil {
			return fmt.Errorf("spec.extensions.ui.createRoute: %w", err)
		}
	}
	return nil
}

// validatePluginPage checks that route is a clean path under /a/<plugin>/.
// With withName, it may contain {name} after that prefix.
func validatePluginPage(plugin, route string, withName bool) error {
	prefix := "/a/" + plugin + "/"
	if len(route) > maxUIRouteLength {
		return fmt.Errorf("must be at most %d characters", maxUIRouteLength)
	}
	// Checked before {name} is replaced, so the object's name can't form part
	// of the plugin segment, as in /a/my-{name}-app/ for plugin my-name-app.
	if !strings.HasPrefix(route, prefix) {
		return fmt.Errorf("must be a page of plugin %q, under %s", plugin, prefix)
	}
	p := route
	if withName {
		p = strings.ReplaceAll(route, routeNameParam, "name")
	}
	if !routePattern.MatchString(p) {
		return fmt.Errorf("must be a path of letters, digits, /, ., _, ~ and -, with %s as its only parameter", routeNameParam)
	}
	clean := path.Clean(p)
	if p != clean && p != clean+"/" {
		return errors.New("must be a clean path, without empty, . or .. segments")
	}
	if !strings.HasPrefix(p, prefix) || len(p) == len(prefix) {
		return fmt.Errorf("must be a page of plugin %q, under %s", plugin, prefix)
	}
	return nil
}

func validateAPIName(field, name string) error {
	if errs := validation.IsDNS1123Label(name); len(errs) > 0 {
		return fmt.Errorf("%s %q must be a DNS label: %s", field, name, strings.Join(errs, "; "))
	}
	if len(name) > maxAPINameLength {
		return fmt.Errorf("%s %q must be at most %d characters", field, name, maxAPINameLength)
	}
	return nil
}

func (v *validator) validateCustomRoutes(ctx context.Context, req *app.AdmissionRequest) error {
	if req.Action == resource.AdmissionActionDelete {
		old, ok := req.OldObject.(*customv0alpha1.CustomRoutes)
		if !ok {
			return fmt.Errorf("expected CustomRoutes, got %T", req.OldObject)
		}
		api, err := v.getCustomAPI(ctx, old.Namespace, old.Spec.Api)
		if err != nil || api == nil {
			return err
		}
		return v.requireOwner(ctx, api)
	}

	obj, ok := req.Object.(*customv0alpha1.CustomRoutes)
	if !ok {
		return fmt.Errorf("expected CustomRoutes, got %T", req.Object)
	}
	if req.Action == resource.AdmissionActionUpdate {
		old, ok := req.OldObject.(*customv0alpha1.CustomRoutes)
		if !ok {
			return fmt.Errorf("expected CustomRoutes, got %T", req.OldObject)
		}
		if old.Spec.Api != obj.Spec.Api || old.Spec.Version != obj.Spec.Version {
			return errors.New("spec.api and spec.version can't be changed")
		}
	}
	if err := validateAPIName("spec.api", obj.Spec.Api); err != nil {
		return err
	}

	api, err := v.getCustomAPI(ctx, obj.Namespace, obj.Spec.Api)
	if err != nil {
		return err
	}
	if api == nil {
		return fmt.Errorf("custom API %q not found", obj.Spec.Api)
	}
	// Before the owner rule: no caller can add routes nothing would serve.
	if manifests.APIPlugin(api) == "" {
		return fmt.Errorf("custom API %q has no plugin: %w", api.Name, manifests.ErrRoutesNeedPlugin)
	}
	if err := v.requireOwner(ctx, api); err != nil {
		return err
	}

	stored, err := v.store.ListCustomKinds(ctx, obj.Namespace)
	if err != nil {
		return fmt.Errorf("listing custom kinds: %w", err)
	}
	return manifests.ValidateRoutes(apiKinds(stored, api.Name, ""), obj)
}
