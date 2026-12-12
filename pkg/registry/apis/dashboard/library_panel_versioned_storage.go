package dashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metainternalversion "k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/conversion"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/apiserver/pkg/registry/rest"
	"k8s.io/apiserver/pkg/warning"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	dashv1beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1beta1"
	"github.com/grafana/grafana/apps/dashboard/pkg/migration"
	"github.com/grafana/grafana/pkg/services/libraryelements"
)

// Serve beta through the same authorized, mode-selected store. Keeping alpha
// as the storage version allows a server rollback without unreadable objects.
type libraryPanelBetaStorage struct {
	alpha libraryPanelStorage
}

var _ libraryPanelStorage = (*libraryPanelBetaStorage)(nil)

func registerLibraryPanelConversions(scheme *runtime.Scheme) error {
	if err := scheme.AddConversionFunc((*dashv0.LibraryPanel)(nil), (*dashv1beta1.LibraryPanel)(nil),
		func(src, dst any, _ conversion.Scope) error {
			converted, err := libraryelements.LibraryPanelToV1Beta1(src.(*dashv0.LibraryPanel))
			if err == nil {
				*dst.(*dashv1beta1.LibraryPanel) = *converted
			}
			return err
		}); err != nil {
		return err
	}
	return scheme.AddConversionFunc((*dashv1beta1.LibraryPanel)(nil), (*dashv0.LibraryPanel)(nil),
		func(src, dst any, _ conversion.Scope) error {
			converted, err := libraryelements.LibraryPanelToV0Alpha1(src.(*dashv1beta1.LibraryPanel))
			if err == nil {
				*dst.(*dashv0.LibraryPanel) = *converted
			}
			return err
		})
}

func (s *libraryPanelBetaStorage) New() runtime.Object     { return &dashv1beta1.LibraryPanel{} }
func (s *libraryPanelBetaStorage) NewList() runtime.Object { return &dashv1beta1.LibraryPanelList{} }
func (s *libraryPanelBetaStorage) Destroy()                {} // alpha owns the shared store
func (s *libraryPanelBetaStorage) NamespaceScoped() bool   { return true }
func (s *libraryPanelBetaStorage) GetSingularName() string { return "librarypanel" }

func (s *libraryPanelBetaStorage) ConvertToTable(ctx context.Context, obj runtime.Object, opts runtime.Object) (*metav1.Table, error) {
	return dashv1beta1.LibraryPanelResourceInfo.TableConverter().ConvertToTable(ctx, obj, opts)
}

func (s *libraryPanelBetaStorage) Get(ctx context.Context, name string, opts *metav1.GetOptions) (runtime.Object, error) {
	return libraryPanelBetaResult(s.alpha.Get(ctx, name, opts))
}

func (s *libraryPanelBetaStorage) List(ctx context.Context, opts *metainternalversion.ListOptions) (runtime.Object, error) {
	return libraryPanelBetaResult(s.alpha.List(ctx, opts))
}

func (s *libraryPanelBetaStorage) Create(ctx context.Context, obj runtime.Object, validate rest.ValidateObjectFunc, opts *metav1.CreateOptions) (runtime.Object, error) {
	alpha, err := betaWriteToAlpha(ctx, obj, opts.FieldValidation)
	if err != nil {
		return nil, err
	}
	return libraryPanelBetaResult(s.alpha.Create(ctx, alpha, betaValidation(validate), opts))
}

func (s *libraryPanelBetaStorage) Update(ctx context.Context, name string, info rest.UpdatedObjectInfo, validateCreate rest.ValidateObjectFunc, validateUpdate rest.ValidateObjectUpdateFunc, allowCreate bool, opts *metav1.UpdateOptions) (runtime.Object, bool, error) {
	obj, created, err := s.alpha.Update(ctx, name, betaUpdateInfo{info, opts.FieldValidation}, betaValidation(validateCreate),
		func(ctx context.Context, obj, old runtime.Object) error {
			if validateUpdate == nil {
				return nil
			}
			current, err := libraryPanelBetaResult(obj, nil)
			if err != nil {
				return err
			}
			previous, err := libraryPanelBetaResult(old, nil)
			if err != nil {
				return err
			}
			return validateUpdate(ctx, current, previous)
		}, allowCreate, opts)
	obj, err = libraryPanelBetaResult(obj, err)
	return obj, created, err
}

func (s *libraryPanelBetaStorage) Delete(ctx context.Context, name string, validate rest.ValidateObjectFunc, opts *metav1.DeleteOptions) (runtime.Object, bool, error) {
	obj, deleted, err := s.alpha.Delete(ctx, name, betaValidation(validate), opts)
	obj, err = libraryPanelBetaResult(obj, err)
	return obj, deleted, err
}

type betaUpdateInfo struct {
	rest.UpdatedObjectInfo
	fieldValidation string
}

func (i betaUpdateInfo) UpdatedObject(ctx context.Context, old runtime.Object) (runtime.Object, error) {
	beta, err := libraryPanelBetaResult(old, nil)
	if err != nil {
		return nil, err
	}
	updated, err := i.UpdatedObjectInfo.UpdatedObject(ctx, beta)
	if err != nil {
		return nil, err
	}
	return betaWriteToAlpha(ctx, updated, i.fieldValidation)
}

func betaValidation(validate rest.ValidateObjectFunc) rest.ValidateObjectFunc {
	if validate == nil {
		return nil
	}
	return func(ctx context.Context, obj runtime.Object) error {
		beta, err := libraryPanelBetaResult(obj, nil)
		if err != nil {
			return err
		}
		return validate(ctx, beta)
	}
}

func betaWriteToAlpha(ctx context.Context, obj runtime.Object, mode string) (runtime.Object, error) {
	// The legacy SQL store does not invoke the admission validation callbacks.
	// Validate before either backend can persist the converted object.
	beta, ok := obj.(*dashv1beta1.LibraryPanel)
	if !ok {
		return nil, fmt.Errorf("expected beta library panel, got %T", obj)
	}
	if errs := validateLibraryPanelStorageFields(beta.Spec); len(errs) > 0 {
		return nil, apierrors.NewInvalid(dashv1beta1.LibraryPanelResourceInfo.GroupVersionKind().GroupKind(), beta.Name, errs)
	}
	normalized := *beta
	normalized.Spec.Panel = maps.Clone(beta.Spec.Panel)
	migration.NormalizePanelForSave(normalized.Spec.Panel)
	if mode != metav1.FieldValidationIgnore {
		data, err := json.Marshal(normalized.Spec)
		if err != nil {
			return nil, apierrors.NewBadRequest(err.Error())
		}
		if errs := dashv1.ValidateLibraryPanelSpec(data); len(errs) > 0 {
			if mode == metav1.FieldValidationWarn {
				warning.AddWarning(ctx, "", errs.ToAggregate().Error())
			} else {
				return nil, apierrors.NewInvalid(dashv1beta1.LibraryPanelResourceInfo.GroupVersionKind().GroupKind(), beta.Name, errs)
			}
		}
	}
	alpha, err := libraryelements.LibraryPanelToV0Alpha1(&normalized)
	if err != nil {
		return nil, apierrors.NewBadRequest(err.Error())
	}
	return alpha, nil
}

func validateLibraryPanelStorageFields(spec dashv1beta1.LibraryPanelSpec) field.ErrorList {
	var errs field.ErrorList
	path := field.NewPath("spec")
	if spec.Title == "" {
		errs = append(errs, field.Required(path.Child("title"), "library panel title must not be empty"))
	}
	panelPath := path.Child("panel")
	if spec.Panel == nil {
		return append(errs, field.Required(panelPath, "panel must be an object"))
	}
	if panelType, ok := spec.Panel["type"].(string); !ok || panelType == "" {
		errs = append(errs, field.Invalid(panelPath.Child("type"), field.OmitValueType{}, "must be a nonempty string"))
	}
	// Alpha storage does not represent these fields. Reject them in all modes
	// instead of accepting a write that silently discards them.
	for _, key := range []string{"id", "libraryPanel"} {
		if _, ok := spec.Panel[key]; ok {
			errs = append(errs, field.Forbidden(panelPath.Child(key), "not supported by library panel storage"))
		}
	}
	errs = append(errs, unrepresentableFields(spec.Panel["gridPos"], panelPath.Child("gridPos"), "x", "y", "w", "h")...)
	checkDatasource := func(value any, path *field.Path) {
		errs = append(errs, unrepresentableFields(value, path, "uid", "type", "apiVersion")...)
	}
	checkDatasource(spec.Panel["datasource"], panelPath.Child("datasource"))
	targets, _ := spec.Panel["targets"].([]any)
	for i, target := range targets {
		query, _ := target.(map[string]any)
		checkDatasource(query["datasource"], panelPath.Child("targets").Index(i).Child("datasource"))
	}
	return errs
}

// Alpha uses typed grid and datasource structs. Accepting other nested fields
// would acknowledge a successful write and silently drop them on the next read.
func unrepresentableFields(value any, path *field.Path, supported ...string) field.ErrorList {
	obj, _ := value.(map[string]any)
	var unknown []string
	for key := range obj {
		if !slices.Contains(supported, key) {
			unknown = append(unknown, key)
		}
	}
	slices.Sort(unknown)
	errs := make(field.ErrorList, 0, len(unknown))
	for _, key := range unknown {
		errs = append(errs, field.Forbidden(path.Child(key), "not supported by library panel storage"))
	}
	return errs
}

func libraryPanelBetaResult(obj runtime.Object, err error) (runtime.Object, error) {
	if err != nil || obj == nil {
		return obj, err
	}
	switch in := obj.(type) {
	case *dashv0.LibraryPanel:
		return libraryelements.LibraryPanelToV1Beta1(in)
	case *dashv0.LibraryPanelList:
		out := &dashv1beta1.LibraryPanelList{
			TypeMeta: metav1.TypeMeta{APIVersion: dashv1beta1.APIVERSION, Kind: "LibraryPanelList"},
			ListMeta: *in.ListMeta.DeepCopy(),
			Items:    make([]dashv1beta1.LibraryPanel, len(in.Items)),
		}
		for i := range in.Items {
			item, err := libraryelements.LibraryPanelToV1Beta1(&in.Items[i])
			if err != nil {
				return nil, err
			}
			out.Items[i] = *item
		}
		return out, nil
	case *metav1.Status:
		return in, nil
	default:
		return nil, fmt.Errorf("expected alpha library panel result, got %T", obj)
	}
}

type libraryPanelBetaWatchStorage struct {
	*libraryPanelBetaStorage
	watcher rest.Watcher
}

func (s *libraryPanelBetaWatchStorage) Watch(ctx context.Context, opts *metainternalversion.ListOptions) (watch.Interface, error) {
	stream, err := s.watcher.Watch(ctx, opts)
	if err != nil {
		return nil, err
	}
	return watch.Filter(stream, func(event watch.Event) (watch.Event, bool) {
		obj, err := libraryPanelBetaResult(event.Object, nil)
		if err != nil {
			return watch.Event{Type: watch.Error, Object: &apierrors.NewInternalError(err).ErrStatus}, true
		}
		return watch.Event{Type: event.Type, Object: obj}, true
	}), nil
}
