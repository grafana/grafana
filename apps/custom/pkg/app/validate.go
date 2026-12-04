package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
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

var kindNamePattern = regexp.MustCompile(`^[A-Z][a-zA-Z0-9]*$`)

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

// pluginOf is the plugin a CustomAPI delegates to, or "".
func pluginOf(api *customv0alpha1.CustomAPI) string {
	if api == nil || api.Spec.Plugin == nil {
		return ""
	}
	return *api.Spec.Plugin
}

// requireOwner refuses a write to an API or its definitions unless
// the caller is the plugin that owns it. An API without a plugin has no owner.
func (v *validator) requireOwner(ctx context.Context, api *customv0alpha1.CustomAPI) error {
	plugin := pluginOf(api)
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
		if pluginOf(old) != pluginOf(obj) {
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
		// The route parser unescapes resource names before resolving subresources.
		if root, err := url.PathUnescape(root); err == nil && root == old.Spec.Resource {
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
	if admission := obj.Spec.Admission; admission != nil && (len(admission.Validation) > 0 || len(admission.Mutation) > 0) && pluginOf(api) == "" {
		return fmt.Errorf("spec.admission needs a custom API with a plugin to send the hooks to; custom API %q has none", api.Name)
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
	if pluginOf(api) == "" {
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
	if pluginOf(api) == "" {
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
