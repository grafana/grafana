package appadapter

import (
	"errors"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/grafana/grafana-app-sdk/resource"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v4/genproto/v3/plugin"
)

// toStatusResult converts err into a [pluginproto.StatusResult]. Errors which
// implement [apierrors.APIStatus] (such as those returned by the k8s
// apimachinery error helpers) keep their reason, code, and details so that
// callers get a structured failure rather than an opaque message. Errors which
// implement [resource.AdmissionError] keep their code and reason, as they do
// when the SDK serves admission as a webhook.
func toStatusResult(err error) *pluginproto.StatusResult {
	r := &pluginproto.StatusResult{}
	r.SetStatus("Failure")

	var apiStatus apierrors.APIStatus
	if !errors.As(err, &apiStatus) {
		r.SetMessage(err.Error())
		if admissionErr, ok := errors.AsType[resource.AdmissionError](err); ok {
			r.SetCode(int32(admissionErr.StatusCode())) //nolint:gosec
			r.SetReason(admissionErr.Reason())
		}
		return r
	}

	status := apiStatus.Status()
	r.SetStatus(status.Status)
	r.SetMessage(status.Message)
	r.SetReason(string(status.Reason))
	r.SetCode(status.Code)
	if status.Details != nil {
		details := &pluginproto.StatusDetails{}
		details.SetName(status.Details.Name)
		details.SetGroup(status.Details.Group)
		details.SetKind(status.Details.Kind)
		details.SetUid(string(status.Details.UID))
		details.SetRetryAfterSeconds(status.Details.RetryAfterSeconds)

		causes := make([]*pluginproto.StatusCause, len(status.Details.Causes))
		for i, statusCause := range status.Details.Causes {
			cause := &pluginproto.StatusCause{}
			cause.SetReason(string(statusCause.Type))
			cause.SetMessage(statusCause.Message)
			cause.SetField(statusCause.Field)
			causes[i] = cause
		}
		details.SetCauses(causes)
		r.SetDetails(details)
	}
	return r
}
