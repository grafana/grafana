package app

import (
	"context"
	"errors"
	"fmt"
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
}

type validator struct {
	store Store
}

func (v *validator) validateCustomAPI(ctx context.Context, req *app.AdmissionRequest) error {
	if req.Action == resource.AdmissionActionDelete {
		old, ok := req.OldObject.(*customv0alpha1.CustomAPI)
		if !ok {
			return fmt.Errorf("expected CustomAPI, got %T", req.OldObject)
		}
		return v.validateCustomAPIDelete(ctx, old)
	}

	obj, ok := req.Object.(*customv0alpha1.CustomAPI)
	if !ok {
		return fmt.Errorf("expected CustomAPI, got %T", req.Object)
	}
	return validateCustomAPIFields(obj)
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
	return nil
}

func (v *validator) validateCustomKind(ctx context.Context, req *app.AdmissionRequest) error {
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

	if _, err := v.store.GetCustomAPI(ctx, obj.Namespace, obj.Spec.Api); err != nil {
		if apierrors.IsNotFound(err) {
			return fmt.Errorf("custom API %q not found", obj.Spec.Api)
		}
		return fmt.Errorf("getting custom API %q: %w", obj.Spec.Api, err)
	}

	stored, err := v.store.ListCustomKinds(ctx, obj.Namespace)
	if err != nil {
		return fmt.Errorf("listing custom kinds: %w", err)
	}
	kinds := []app.ManifestVersionKind{{Kind: obj.Spec.Kind, Resource: obj.Spec.Resource}}
	for _, def := range stored {
		if def.Name != obj.Name && def.Spec.Api == obj.Spec.Api && def.Spec.Kind == obj.Spec.Kind {
			return fmt.Errorf("kind %q is already declared in custom API %q by %s", obj.Spec.Kind, obj.Spec.Api, def.Name)
		}
		if def.Name != obj.Name && def.Spec.Api == obj.Spec.Api {
			kinds = append(kinds, app.ManifestVersionKind{Kind: def.Spec.Kind, Resource: def.Spec.Resource})
		}
	}
	return manifests.ValidateKinds(kinds)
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
	if want := manifests.KindName(spec.Resource, spec.Api); obj.Name != want {
		return fmt.Errorf("name must be %q (<spec.resource>.<spec.api>)", want)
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
