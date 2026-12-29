package dashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metainternalversion "k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/conversion"
	"k8s.io/apimachinery/pkg/runtime"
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
	alpha, err := betaWriteToAlpha(ctx, obj, opts.FieldValidation, nil)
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
	var previous map[string]any
	if stored, ok := beta.(*dashv1beta1.LibraryPanel); ok && stored.Name != "" {
		previous = stored.Spec.Panel
		// A patch transformer may mutate its input; keep the validation baseline immutable.
		beta = stored.DeepCopyObject()
	}
	updated, err := i.UpdatedObjectInfo.UpdatedObject(ctx, beta)
	if err != nil {
		return nil, err
	}
	return betaWriteToAlpha(ctx, updated, i.fieldValidation, previous)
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

func betaWriteToAlpha(ctx context.Context, obj runtime.Object, mode string, previous map[string]any) (runtime.Object, error) {
	// The legacy SQL store does not invoke the admission validation callbacks.
	// Validate before either backend can persist the converted object.
	beta, ok := obj.(*dashv1beta1.LibraryPanel)
	if !ok {
		return nil, fmt.Errorf("expected beta library panel, got %T", obj)
	}
	if errs := libraryelements.ValidateLibraryPanelStorageFields(beta.Spec); len(errs) > 0 {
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
		// Warn reports the whole payload, including existing legacy mismatches.
		if mode == metav1.FieldValidationWarn {
			previous = nil
		}
		if errs := dashv1.ValidateLibraryPanelSpecUpdate(data, previous); len(errs) > 0 {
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
	// Unlike watch.Filter, the forwarder must be able to stop mid-send when
	// the HTTP handler disconnects without draining the last event.
	result := make(chan watch.Event)
	proxy := watch.NewProxyWatcher(result)
	go func() {
		defer close(result)
		defer stream.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-proxy.StopChan():
				return
			case event, ok := <-stream.ResultChan():
				if !ok {
					return
				}
				obj, err := libraryPanelBetaResult(event.Object, nil)
				if err != nil {
					event = watch.Event{Type: watch.Error, Object: &apierrors.NewInternalError(err).ErrStatus}
				} else {
					event.Object = obj
				}
				select {
				case <-ctx.Done():
					return
				case <-proxy.StopChan():
					return
				case result <- event:
				}
			}
		}
	}()
	return proxy, nil
}
