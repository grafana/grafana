package appsettings

import (
	"context"
	"fmt"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apiserver/pkg/admission"
	"k8s.io/apiserver/pkg/warning"

	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/services/apiserver/kindstore"
)

var _ builder.APIGroupValidation = (*Builder)(nil)

type specValidator = func(spec map[string]any) field.ErrorList

// newSpecValidator returns nil when the plugin declares no schema. A schema that
// cannot be used is logged instead of making the settings unavailable.
func (b *Builder) newSpecValidator() specValidator {
	kind, err := b.settingsKind()
	if err == nil && kind.Schema == nil {
		return nil
	}
	var validate specValidator
	if err == nil {
		validate, err = kindstore.NewSpecValidator(kind.Schema, b.GetGroupVersions()[0].WithKind("Settings"))
	}
	if err != nil {
		logger.Warn("plugin settings are not validated", "plugin", b.group, "reason", err)
		return nil
	}
	return validate
}

// Validate implements [builder.APIGroupValidation].
func (b *Builder) Validate(ctx context.Context, a admission.Attributes, _ admission.ObjectInterfaces) error {
	if b.validateSpec == nil || a.GetSubresource() != "" || a.GetResource().Resource != apppluginV0.APP_RESOURCE_NAME {
		return nil
	}
	var mode string
	switch opts := a.GetOperationOptions().(type) {
	case *metav1.CreateOptions:
		mode = opts.FieldValidation
	case *metav1.UpdateOptions:
		mode = opts.FieldValidation
	default:
		return nil
	}
	if mode == metav1.FieldValidationIgnore {
		return nil
	}

	settings, ok := a.GetObject().(*apppluginV0.Settings)
	if !ok {
		return fmt.Errorf("expected Settings object, got %T", a.GetObject())
	}
	// Creating settings is how an app is enabled, which happens before it is configured.
	if len(settings.Spec.Object) == 0 {
		return nil
	}
	// Settings saved before the plugin changed its schema must not block other
	// changes, such as replacing a secure value.
	if old, ok := a.GetOldObject().(*apppluginV0.Settings); ok && old != nil && apiequality.Semantic.DeepEqual(old.Spec.Object, settings.Spec.Object) {
		return nil
	}

	errs := b.validateSpec(settings.Spec.Object)
	if len(errs) == 0 {
		return nil
	}
	if mode == metav1.FieldValidationWarn {
		for _, err := range errs {
			warning.AddWarning(ctx, "", err.Error())
		}
		return nil
	}
	return apierrors.NewInvalid(a.GetKind().GroupKind(), apppluginV0.INSTANCE_NAME, errs)
}
