package router

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/grafana/authlib/types"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/util/errhttp"
)

// Admission decides whether an authenticated request may run, such as for
// rate limits, concurrency limits or load shedding. It covers the /apis and
// /openapi/v3 trees, including discovery, cache hits, custom APIs, fallback and
// unknown groups. Authentication, namespace, visibility and watch-permission
// checks run first. Refusals never reach a backend or its breaker.
//
// info describes the incoming request; OpenAPI requests are non-resource
// requests with their group and version, when present. authInfo is the
// authenticated requester, never nil; its GetIdentityType tells users, service
// accounts and access policies apart. source is the registered backend's
// source, "custom-apis" for namespace-defined groups, "fallback" for
// unregistered groups served by the loader's Fallback, or empty for router
// discovery and unknown groups. Callers choose the group, so it must not become
// an unbounded metric label. The discovery fetches the router makes for a
// request are part of that request, and are not admitted again.
//
// Admit returns an error to refuse the request. A *apierrors.StatusError is
// written as the response, with a Retry-After header when its details have
// RetryAfterSeconds; any other error is answered with 429. Otherwise done,
// when not nil, is called once when the request has finished, watches
// included, with its outcome. A limiter that holds a slot for the request
// frees it there.
type Admission interface {
	Admit(req *http.Request, info *request.RequestInfo, authInfo types.AuthInfo, source string) (done func(AdmissionResult), err error)
}

// AdmissionResult is how an admitted request finished.
type AdmissionResult struct {
	// Status is the response's status code.
	Status int
	// Failure is why the request's backend failed, as labeled on
	// grafana_router_backend_failures_total, or empty.
	Failure string
}

// ProvideNoAdmission is the Admission of builds without one: OSS. Every
// request is admitted.
func ProvideNoAdmission() Admission { return nil }

// serveAdmitted keeps admission around the whole response, so cache hits and
// discovery fan-out count once and watches hold their slots until they end.
func (r *GrafanaRouter) serveAdmitted(w http.ResponseWriter, req *http.Request, info *request.RequestInfo, authInfo types.AuthInfo, serve http.HandlerFunc) {
	if r.admission == nil {
		serve(w, req)
		return
	}
	done, err := r.admission.Admit(req, info, authInfo, r.admissionSource(info.APIGroup))
	if err != nil {
		serveNotAdmitted(w, req, err)
		return
	}
	if done == nil {
		serve(w, req)
		return
	}
	rec := newStatusRecorder(w)
	// A proxy may panic while copying a body; the request must still release
	// its slot, without swallowing the panic.
	returned := false
	defer func() {
		result := AdmissionResult{Status: rec.status}
		if !returned && !rec.wroteHeader {
			result.Status = http.StatusInternalServerError
		}
		if outcome := outcomeOf(req); outcome != nil {
			result.Failure = outcome.failure
		}
		done(result)
	}()
	serve(rec.writer(), req)
	returned = true
}

// admissionSource is the source Admit is given for group.
func (r *GrafanaRouter) admissionSource(group string) string {
	if group == "" || group == discoveryGroup {
		return ""
	}
	if _, ok := r.customAPI(group); ok {
		return sourceCustomAPIs
	}
	if entry, ok := (*r.snapshot.Load())[group]; ok {
		return entry.source
	}
	if r.unregisteredGroupHandler != nil {
		return "fallback"
	}
	return ""
}

// serveNotAdmitted records a refusal before any dispatch or backend work.
func serveNotAdmitted(w http.ResponseWriter, req *http.Request, err error) {
	if outcome := outcomeOf(req); outcome != nil {
		outcome.route = routeNotAdmitted
	}
	var status *apierrors.StatusError
	if !errors.As(err, &status) {
		status = apierrors.NewTooManyRequests("too many requests, retry later", 1)
	}
	if details := status.Status().Details; details != nil && details.RetryAfterSeconds > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(details.RetryAfterSeconds)))
	}
	_ = errhttp.Write(req.Context(), status, w)
}
