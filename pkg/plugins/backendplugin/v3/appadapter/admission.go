package appadapter

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/resource"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
)

// Make sure AdmissionAdapter implements the service interface. This is important to
// do since otherwise we will only get a not implemented error response from
// the plugin at runtime.
var _ pluginproto.AdmissionServiceServer = (*AdmissionAdapter)(nil)

// AdmissionAdapter implements the v3 admission service in terms of an app-sdk
// App.
//
// Experimental: Plugin protocol v3 is a work in progress and may change or be
// removed without notice.
type AdmissionAdapter struct {
	pluginproto.UnimplementedAdmissionServiceServer

	app app.App
}

// NewAdmissionAdapter returns a [pluginproto.AdmissionServiceServer] backed by a.
func NewAdmissionAdapter(a app.App) *AdmissionAdapter {
	return &AdmissionAdapter{app: a}
}

// AdmissionReview implements [pluginproto.AdmissionServiceServer] by translating
// the request into an app.AdmissionRequest and delegating to the app-sdk
// App's Validate and Mutate.
func (a *AdmissionAdapter) AdmissionReview(ctx context.Context, req *pluginproto.AdmissionReviewRequest) (*pluginproto.AdmissionReviewResponse, error) {
	gvk := req.GetKind()
	kind, ok := findManagedKind(a.app, gvk.GetGroup(), gvk.GetVersion(), gvk.GetKind())
	if !ok {
		return unmanagedKindResponse(a.app, gvk), nil
	}

	obj, err := decodeObject(kind, req.GetObjectBytes())
	if err != nil {
		return admissionErrorResponse(err), nil
	}
	oldObj, err := decodeObject(kind, req.GetOldObjectBytes())
	if err != nil {
		return admissionErrorResponse(err), nil
	}

	admissionReq := &app.AdmissionRequest{
		Action:    admissionAction(req.GetOperation()),
		Kind:      gvk.GetKind(),
		Group:     gvk.GetGroup(),
		Version:   gvk.GetVersion(),
		Object:    obj,
		OldObject: oldObj,
	}

	rsp := &pluginproto.AdmissionReviewResponse{}
	rsp.SetAllowed(true)

	// Mutate first, so that validation sees the object as it will be stored.
	mutated, err := a.app.Mutate(ctx, admissionReq)
	if err != nil && !errors.Is(err, app.ErrNotImplemented) {
		return admissionErrorResponse(err), nil
	}
	if mutated != nil && mutated.UpdatedObject != nil {
		objectBytes, err := encodeObject(kind, mutated.UpdatedObject)
		if err != nil {
			return admissionErrorResponse(err), nil
		}
		admissionReq.Object = mutated.UpdatedObject
		rsp.SetObjectBytes(objectBytes)
	}

	if err := a.app.Validate(ctx, admissionReq); err != nil && !errors.Is(err, app.ErrNotImplemented) {
		return admissionErrorResponse(err), nil
	}

	return rsp, nil
}

// findManagedKind looks up the resource.Kind managed by a that matches the
// given group, version, and kind.
func findManagedKind(a app.App, group, version, kind string) (resource.Kind, bool) {
	for _, k := range a.ManagedKinds() {
		if k.Group() == group && k.Version() == version && k.Kind() == kind {
			return k, true
		}
	}
	return resource.Kind{}, false
}

// decodeObject decodes raw into a resource.Object using kind's JSON codec.
// It returns nil if raw is empty.
func decodeObject(kind resource.Kind, raw []byte) (resource.Object, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	return kind.Read(bytes.NewReader(raw), resource.KindEncodingJSON)
}

// encodeObject encodes obj using kind's JSON codec.
func encodeObject(kind resource.Kind, obj resource.Object) ([]byte, error) {
	var buf bytes.Buffer
	if err := kind.Write(obj, &buf, resource.KindEncodingJSON); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// admissionAction maps the v3 wire operation to a resource.AdmissionAction.
func admissionAction(op pluginproto.AdmissionReviewRequest_Operation) resource.AdmissionAction {
	switch op {
	case pluginproto.AdmissionReviewRequest_OPERATION_CREATE:
		return resource.AdmissionActionCreate
	case pluginproto.AdmissionReviewRequest_OPERATION_UPDATE:
		return resource.AdmissionActionUpdate
	case pluginproto.AdmissionReviewRequest_OPERATION_DELETE:
		return resource.AdmissionActionDelete
	default:
		return ""
	}
}

// admissionErrorResponse builds a denying AdmissionReviewResponse carrying
// err's message as the failure status.
func admissionErrorResponse(err error) *pluginproto.AdmissionReviewResponse {
	rsp := &pluginproto.AdmissionReviewResponse{}
	rsp.SetAllowed(false)
	rsp.SetError(toStatusResult(err))
	return rsp
}

// unmanagedKindResponse builds a denying AdmissionReviewResponse for a kind the
// App does not manage. The host only sends an admission request when the
// manifest declares a validation or mutation hook for the kind, so this
// mismatch is a misconfiguration: the response lists the kinds the App does
// manage to make that easier to spot.
func unmanagedKindResponse(a app.App, gvk *pluginproto.GroupVersionKind) *pluginproto.AdmissionReviewResponse {
	managed := a.ManagedKinds()
	kinds := make([]string, len(managed))
	for i, k := range managed {
		kinds[i] = k.GroupVersionKind().String()
	}

	causes := []*pluginproto.StatusCause{
		newStatusCause("the manifest requires mutation/validation, but the kind is not managed by this plugin"),
		newStatusCause(fmt.Sprintf("managed kinds: %v", kinds)),
	}

	details := &pluginproto.StatusDetails{}
	details.SetGroup(gvk.GetGroup())
	details.SetKind(gvk.GetKind())
	details.SetCauses(causes)

	status := &pluginproto.StatusResult{}
	status.SetStatus("Failure")
	status.SetReason(string(metav1.StatusReasonServiceUnavailable))
	status.SetCode(http.StatusServiceUnavailable)
	status.SetMessage(fmt.Sprintf("no managed kind for %s/%s %s", gvk.GetGroup(), gvk.GetVersion(), gvk.GetKind()))
	status.SetDetails(details)

	rsp := &pluginproto.AdmissionReviewResponse{}
	rsp.SetAllowed(false)
	rsp.SetError(status)
	return rsp
}

func newStatusCause(reason string) *pluginproto.StatusCause {
	cause := &pluginproto.StatusCause{}
	cause.SetReason(reason)
	return cause
}
