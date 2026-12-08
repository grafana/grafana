package router

import (
	"errors"
	"net/http"
	"strconv"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/util/errhttp"
)

// Admission decides whether a request may run on its group's backend, such as
// for rate limits, concurrency limits or load shedding. The router asks it
// after authenticating the request and finding the group's backend, and before
// the group's breaker, so a refusal never counts against the backend. Requests
// the router answers itself, such as discovery, are not asked.
//
// Admit returns an error to refuse the request. A *apierrors.StatusError is
// written as the response, with a Retry-After header when its details have
// RetryAfterSeconds; any other error is answered with 429. Otherwise done,
// when not nil, is called once when the request has finished, watches
// included, with its outcome. A limiter that holds a slot for the request
// frees it there.
type Admission interface {
	Admit(req *http.Request, info *request.RequestInfo, source string) (done func(AdmissionResult), err error)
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

// admit asks the router's Admission whether req may run. When it may, admit
// returns serve, wrapped to report the request's outcome to the Admission when
// it asks for it. When it may not, admit has answered req.
func (r *GrafanaRouter) admit(w http.ResponseWriter, req *http.Request, info *request.RequestInfo, source string, serve func(http.ResponseWriter, *http.Request)) (_ func(http.ResponseWriter, *http.Request), ok bool) {
	if r.admission == nil {
		return serve, true
	}
	done, err := r.admission.Admit(req, info, source)
	if err != nil {
		serveNotAdmitted(w, req, err)
		return nil, false
	}
	if done == nil {
		return serve, true
	}
	return func(w http.ResponseWriter, req *http.Request) {
		rec := newStatusRecorder(w)
		// Deferred, so a slot is freed when the handler panics, as ReverseProxy
		// does when a body copy fails.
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
	}, true
}

// serveNotAdmitted answers a request the Admission refused. The router had
// already routed it to its backend, so its route is replaced.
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
