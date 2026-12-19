package appsdk

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/admission"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/resource"
)

// admitter runs an app's admission control.
type admitter interface {
	// mutate returns the object to store in place of a.GetObject(), or nil to
	// store it as it is.
	mutate(ctx context.Context, a admission.Attributes) (runtime.Object, error)
	validate(ctx context.Context, a admission.Attributes) error
}

type appAdmission struct {
	// admitterGetter returns nil while the app is not initialized.
	admitterGetter   func() admitter
	manifestData     app.ManifestData
	perKindAdmission map[string]app.AdmissionCapabilities
}

// newAppAdmission runs admission with an app-sdk App.
func newAppAdmission(md app.ManifestData, appGetter func() app.App) *appAdmission {
	return newAdmission(md, func() admitter {
		if appGetter == nil {
			return nil
		}
		a := appGetter()
		if a == nil {
			return nil
		}
		return appSDKAdmitter{app: a}
	})
}

func newAdmission(md app.ManifestData, admitterGetter func() admitter) *appAdmission {
	adm := appAdmission{
		admitterGetter:   admitterGetter,
		manifestData:     md,
		perKindAdmission: make(map[string]app.AdmissionCapabilities),
	}
	for _, v := range md.Versions {
		for _, k := range v.Kinds {
			if k.Admission != nil {
				if !k.Admission.SupportsAnyValidation() && !k.Admission.SupportsAnyMutation() {
					continue
				}
				adm.perKindAdmission[admissionKindKey(md.Group, v.Name, k.Kind)] = *k.Admission
			}
		}
	}
	return &adm
}

var _ admission.MutationInterface = (*appAdmission)(nil)
var _ admission.ValidationInterface = (*appAdmission)(nil)

func (ad *appAdmission) Admit(ctx context.Context, a admission.Attributes, _ admission.ObjectInterfaces) error {
	adInfo := ad.getAdmissionInfo(a.GetKind())
	if adInfo == nil || !adInfo.SupportsAnyMutation() {
		return nil
	}

	action, err := admissionAction(a.GetOperation())
	if err != nil {
		return admission.NewForbidden(a, err)
	}
	if !supportsOperation(adInfo.Mutation.Operations, action) {
		return nil
	}

	// Checked only after the kind and operation filters: every app's admission runs in one chain
	// against all requests, so an app that is still initializing must not reject other apps' writes.
	adm := ad.admitterGetter()
	if adm == nil {
		return admission.NewForbidden(a, errors.New("app is not initialized"))
	}

	updated, err := adm.mutate(ctx, a)
	if err != nil {
		return err
	}

	obj := a.GetObject()
	if obj != nil && updated != nil {
		reflect.ValueOf(obj).Elem().Set(reflect.ValueOf(updated).Elem())
	}
	return nil
}

func (ad *appAdmission) Validate(ctx context.Context, a admission.Attributes, _ admission.ObjectInterfaces) error {
	adInfo := ad.getAdmissionInfo(a.GetKind())
	if adInfo == nil || !adInfo.SupportsAnyValidation() {
		return nil
	}

	action, err := admissionAction(a.GetOperation())
	if err != nil {
		return admission.NewForbidden(a, err)
	}
	if !supportsOperation(adInfo.Validation.Operations, action) {
		return nil
	}

	adm := ad.admitterGetter()
	if adm == nil {
		return admission.NewForbidden(a, errors.New("app is not initialized"))
	}
	return adm.validate(ctx, a)
}

func supportsOperation(ops []app.AdmissionOperation, action resource.AdmissionAction) bool {
	for _, val := range ops {
		if string(val) == string(action) || val == app.AdmissionOperationAny {
			return true
		}
	}
	return false
}

// appSDKAdmitter runs admission with an app-sdk App.
type appSDKAdmitter struct {
	app app.App
}

func (s appSDKAdmitter) mutate(ctx context.Context, a admission.Attributes) (runtime.Object, error) {
	req, err := translateAdmissionAttributes(a)
	if err != nil {
		return nil, admission.NewForbidden(a, err)
	}
	res, err := s.app.Mutate(ctx, req)
	if err != nil {
		if errors.Is(err, app.ErrNotImplemented) {
			return nil, nil
		}
		return nil, admissionError(a, err)
	}
	if res == nil || res.UpdatedObject == nil {
		return nil, nil
	}
	return res.UpdatedObject, nil
}

func (s appSDKAdmitter) validate(ctx context.Context, a admission.Attributes) error {
	req, err := translateAdmissionAttributes(a)
	if err != nil {
		return admission.NewForbidden(a, err)
	}
	err = s.app.Validate(ctx, req)
	if err != nil {
		if errors.Is(err, app.ErrNotImplemented) {
			return nil
		}
		return admissionError(a, err)
	}
	return nil
}

// admissionError converts an error returned by an app's Validate or Mutate into the error returned to the apiserver.
// Errors which already carry a kubernetes status (such as those created by apierrors.NewInvalid) are returned
// with that status intact, and errors which implement resource.AdmissionError keep their status code and reason.
// All other errors are returned as a 403 Forbidden.
func admissionError(a admission.Attributes, err error) error {
	var apiStatus apierrors.APIStatus
	if errors.As(err, &apiStatus) {
		return &apierrors.StatusError{ErrStatus: apiStatus.Status()}
	}
	if admErr, ok := errors.AsType[resource.AdmissionError](err); ok {
		return &apierrors.StatusError{ErrStatus: metav1.Status{
			Status:  metav1.StatusFailure,
			Code:    int32(admErr.StatusCode()), //nolint:gosec // HTTP status codes fit in an int32
			Reason:  metav1.StatusReason(admErr.Reason()),
			Message: err.Error(),
		}}
	}
	return admission.NewForbidden(a, err)
}

func (ad *appAdmission) Handles(op admission.Operation) bool {
	if len(ad.perKindAdmission) == 0 {
		return false
	}
	for _, adm := range ad.perKindAdmission {
		var action app.AdmissionOperation
		switch op {
		case admission.Create:
			action = app.AdmissionOperationCreate
		case admission.Update:
			action = app.AdmissionOperationUpdate
		case admission.Delete:
			action = app.AdmissionOperationDelete
		case admission.Connect:
			action = app.AdmissionOperationConnect
		default:
			return false
		}
		if adm.SupportsAnyValidation() && (slices.Contains(adm.Validation.Operations, action) || slices.Contains(adm.Validation.Operations, app.AdmissionOperationAny)) {
			return true
		}
		if adm.SupportsAnyMutation() && (slices.Contains(adm.Mutation.Operations, action) || slices.Contains(adm.Mutation.Operations, app.AdmissionOperationAny)) {
			return true
		}
	}
	return false
}

func (ad *appAdmission) getAdmissionInfo(gvk schema.GroupVersionKind) *app.AdmissionCapabilities {
	if adm, ok := ad.perKindAdmission[admissionKindKey(gvk.Group, gvk.Version, gvk.Kind)]; ok {
		return &adm
	}
	return nil
}

// admissionKindKey builds the perKindAdmission map key for a group/version/kind. The group must be
// included: appAdmission instances from every installed app are chained together into one
// admission.Interface (see appinstaller.RegisterAdmission in Grafana core) and run against every
// request regardless of which app it targets, so a group-less "version/kind" key lets two unrelated
// apps whose kinds happen to share a Kind name and version (e.g. two apps both defining "Example"
// v1alpha1) collide and answer admission requests for each other's objects.
func admissionKindKey(group, version, kind string) string {
	return fmt.Sprintf("%s/%s/%s", group, version, kind)
}

func admissionAction(op admission.Operation) (resource.AdmissionAction, error) {
	switch op {
	case admission.Create:
		return resource.AdmissionActionCreate, nil
	case admission.Update:
		return resource.AdmissionActionUpdate, nil
	case admission.Delete:
		return resource.AdmissionActionDelete, nil
	case admission.Connect:
		return resource.AdmissionActionConnect, nil
	default:
		return "", fmt.Errorf("unknown admission operation: %v", op)
	}
}

func translateAdmissionAttributes(a admission.Attributes) (*app.AdmissionRequest, error) {
	if a == nil {
		return nil, errors.New("admission.Attributes cannot be nil")
	}

	action, err := admissionAction(a.GetOperation())
	if err != nil {
		return nil, err
	}

	var (
		obj    resource.Object
		oldObj resource.Object
		ok     bool
	)

	if a.GetObject() != nil {
		obj, ok = a.GetObject().(resource.Object)
		if !ok {
			return nil, admission.NewForbidden(a, errors.New("object is not a resource.Object"))
		}
	}

	if a.GetOldObject() != nil {
		oldObj, ok = a.GetOldObject().(resource.Object)
		if !ok {
			return nil, admission.NewForbidden(a, errors.New("oldObject is not a resource.Object"))
		}
	}

	userInfo := resource.AdmissionUserInfo{}
	// a.GetUserInfo() is nil for anonymous auth
	if a.GetUserInfo() != nil {
		extra := make(map[string]any)
		for k, v := range a.GetUserInfo().GetExtra() {
			extra[k] = any(v)
		}
		userInfo.UID = a.GetUserInfo().GetUID()
		userInfo.Username = a.GetUserInfo().GetName()
		userInfo.Groups = a.GetUserInfo().GetGroups()
		userInfo.Extra = extra
	}

	req := app.AdmissionRequest{
		Action:    action,
		Kind:      a.GetKind().Kind,
		Group:     a.GetKind().Group,
		Version:   a.GetKind().Version,
		UserInfo:  userInfo,
		Object:    obj,
		OldObject: oldObj,
	}

	return &req, nil
}
