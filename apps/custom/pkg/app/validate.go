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
	maxPathNameLength = 31
)

var kindNamePattern = regexp.MustCompile(`^[A-Z][a-zA-Z0-9]*$`)

// Store reads the stored definitions admission checks against.
type Store interface {
	// GetCustomAPI returns the CustomAPI name in namespace, or an error that
	// apierrors.IsNotFound reports when there is none.
	GetCustomAPI(ctx context.Context, namespace, name string) (*customv0alpha1.CustomAPI, error)
	// ListCustomKinds returns every CustomKind in namespace.
	ListCustomKinds(ctx context.Context, namespace string) ([]customv0alpha1.CustomKind, error)
	// ListCustomPaths returns every CustomPath in namespace.
	ListCustomPaths(ctx context.Context, namespace string) ([]customv0alpha1.CustomPath, error)
	ListCustomComponents(ctx context.Context, namespace string) ([]customv0alpha1.CustomComponents, error)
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
	return forbiddenError{fmt.Errorf("custom API %q is owned by plugin %q: only that plugin can write it, its kinds, paths and components", api.Name, plugin)}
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
	routes, err := v.apiPaths(ctx, old.Namespace, old.Name, "")
	if err != nil {
		return err
	}
	if len(routes) > 0 {
		return fmt.Errorf("custom API %q is used by custom paths %s; delete them first", old.Name, strings.Join(pathNames(routes), ", "))
	}
	components, err := v.store.ListCustomComponents(ctx, old.Namespace)
	if err != nil {
		return fmt.Errorf("listing custom components: %w", err)
	}
	for _, def := range components {
		if def.Spec.Api == old.Name {
			return fmt.Errorf("custom API %q is used by custom components %s; delete them first", old.Name, def.Name)
		}
	}
	return nil
}

// apiPaths returns the CustomPaths of api in namespace, but the one named except.
func (v *validator) apiPaths(ctx context.Context, namespace, api, except string) ([]*customv0alpha1.CustomPath, error) {
	stored, err := v.store.ListCustomPaths(ctx, namespace)
	if err != nil {
		return nil, fmt.Errorf("listing custom paths: %w", err)
	}
	var routes []*customv0alpha1.CustomPath
	for i := range stored {
		if stored[i].Spec.Api == api && stored[i].Name != except {
			routes = append(routes, &stored[i])
		}
	}
	return routes, nil
}

func pathNames(routes []*customv0alpha1.CustomPath) []string {
	names := make([]string, len(routes))
	for i, r := range routes {
		names[i] = r.Name
	}
	return names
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
	routes, err := v.apiPaths(ctx, old.Namespace, old.Spec.Api, "")
	if err != nil {
		return err
	}
	var used []string
	for _, r := range routes {
		root, _, _ := strings.Cut(strings.TrimPrefix(r.Spec.Path, manifests.NamespacePathPrefix), "/")
		// The route parser unescapes resource names before resolving subresources.
		if root, err := url.PathUnescape(root); err == nil && root == old.Spec.Resource {
			used = append(used, r.Name)
		}
	}
	if len(used) > 0 {
		return fmt.Errorf("custom kind %q has custom paths %s; delete them first", old.Name, strings.Join(used, ", "))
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
	routes, err := v.apiPaths(ctx, obj.Namespace, api.Name, "")
	if err != nil || len(routes) == 0 {
		return err
	}
	return manifests.ValidatePaths(kinds, routes)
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

func (v *validator) validateCustomPath(ctx context.Context, req *app.AdmissionRequest) error {
	if req.Action == resource.AdmissionActionDelete {
		old, ok := req.OldObject.(*customv0alpha1.CustomPath)
		if !ok {
			return fmt.Errorf("expected CustomPath, got %T", req.OldObject)
		}
		api, err := v.getCustomAPI(ctx, old.Namespace, old.Spec.Api)
		if err != nil || api == nil {
			return err
		}
		return v.requireOwner(ctx, api)
	}

	obj, ok := req.Object.(*customv0alpha1.CustomPath)
	if !ok {
		return fmt.Errorf("expected CustomPath, got %T", req.Object)
	}
	if req.Action == resource.AdmissionActionUpdate {
		old, ok := req.OldObject.(*customv0alpha1.CustomPath)
		if !ok {
			return fmt.Errorf("expected CustomPath, got %T", req.OldObject)
		}
		if old.Spec.Api != obj.Spec.Api || old.Spec.Version != obj.Spec.Version || old.Spec.Path != obj.Spec.Path {
			return errors.New("spec.api, spec.version and spec.path can't be changed")
		}
	}
	if err := validateCustomPathFields(obj); err != nil {
		return err
	}

	api, err := v.getCustomAPI(ctx, obj.Namespace, obj.Spec.Api)
	if err != nil {
		return err
	}
	if api == nil {
		return fmt.Errorf("custom API %q not found", obj.Spec.Api)
	}
	// Before the owner rule: no caller can add a route nothing would serve.
	if pluginOf(api) == "" {
		return fmt.Errorf("custom API %q has no plugin: %w", api.Name, manifests.ErrPathNeedsPlugin)
	}
	if err := v.requireOwner(ctx, api); err != nil {
		return err
	}

	stored, err := v.store.ListCustomKinds(ctx, obj.Namespace)
	if err != nil {
		return fmt.Errorf("listing custom kinds: %w", err)
	}
	routes, err := v.apiPaths(ctx, obj.Namespace, api.Name, obj.Name)
	if err != nil {
		return err
	}
	return manifests.ValidatePaths(apiKinds(stored, api.Name, ""), append(routes, obj))
}

func validateCustomPathFields(obj *customv0alpha1.CustomPath) error {
	spec := obj.Spec
	if err := validateAPIName("spec.api", spec.Api); err != nil {
		return err
	}
	name, ok := strings.CutPrefix(obj.Name, spec.Api+"."+spec.Version+".")
	if !ok || len(validation.IsDNS1123Label(name)) > 0 || len(name) > maxPathNameLength {
		return fmt.Errorf("name must be %s.%s.<path-name>, where path-name is a DNS label of at most %d characters", spec.Api, spec.Version, maxPathNameLength)
	}
	_, err := manifests.PathItem(obj)
	return err
}

func (v *validator) validateCustomComponents(ctx context.Context, req *app.AdmissionRequest) error {
	if req.Action == resource.AdmissionActionDelete {
		old, ok := req.OldObject.(*customv0alpha1.CustomComponents)
		if !ok {
			return fmt.Errorf("expected CustomComponents, got %T", req.OldObject)
		}
		api, err := v.getCustomAPI(ctx, old.Namespace, old.Spec.Api)
		if err != nil || api == nil {
			return err
		}
		return v.requireOwner(ctx, api)
	}
	obj, ok := req.Object.(*customv0alpha1.CustomComponents)
	if !ok {
		return fmt.Errorf("expected CustomComponents, got %T", req.Object)
	}
	if req.Action == resource.AdmissionActionUpdate {
		old, ok := req.OldObject.(*customv0alpha1.CustomComponents)
		if !ok {
			return fmt.Errorf("expected CustomComponents, got %T", req.OldObject)
		}
		if old.Spec.Api != obj.Spec.Api || old.Spec.Version != obj.Spec.Version {
			return errors.New("spec.api and spec.version can't be changed")
		}
	}
	if err := validateAPIName("spec.api", obj.Spec.Api); err != nil {
		return err
	}
	if _, err := manifests.Components(obj); err != nil {
		return err
	}
	api, err := v.getCustomAPI(ctx, obj.Namespace, obj.Spec.Api)
	if err != nil {
		return err
	}
	if api == nil {
		return fmt.Errorf("custom API %q not found", obj.Spec.Api)
	}
	return v.requireOwner(ctx, api)
}
