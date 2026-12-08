package router

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/endpoints/request"
)

type admitCall struct {
	group, verb, namespace, source string
}

// fakeAdmission refuses every request with err when it is set, and otherwise
// admits it, recording each outcome unless noDone.
type fakeAdmission struct {
	err    error
	noDone bool

	mu      sync.Mutex
	calls   []admitCall
	results []AdmissionResult
}

func (a *fakeAdmission) Admit(_ *http.Request, info *request.RequestInfo, source string) (func(AdmissionResult), error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls = append(a.calls, admitCall{info.APIGroup, info.Verb, info.Namespace, source})
	if a.err != nil {
		return nil, a.err
	}
	if a.noDone {
		return nil, nil
	}
	return func(result AdmissionResult) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.results = append(a.results, result)
	}, nil
}

func admissionService(t *testing.T, upstream string, admission Admission) *Service {
	t.Helper()
	svc := metricsService(t, "test-app", upstream)
	svc.router.admission = admission
	return svc
}

func countingUpstream(t *testing.T, status int) (string, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(status)
	}))
	t.Cleanup(upstream.Close)
	return upstream.URL, &calls
}

func serveInstrumented(svc *Service, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	svc.metrics.instrumentRequest(svc.router, rec, newAuthenticatedRequest(http.MethodGet, target, nil))
	return rec
}

func TestAdmissionRefusalNeverReachesTheBackend(t *testing.T) {
	upstream, calls := countingUpstream(t, http.StatusOK)
	admission := &fakeAdmission{err: errors.New("limited")}
	svc := admissionService(t, upstream, admission)

	// More refusals than the breaker would take as failures before opening.
	for range 10 {
		rec := serveInstrumented(svc, "/apis/test-app/v1/namespaces/ns/things")
		require.Equal(t, http.StatusTooManyRequests, rec.Code)
		require.Equal(t, "1", rec.Header().Get("Retry-After"))
	}
	require.Zero(t, calls.Load())
	require.Equal(t, uint64(10), requestCount(t, svc, "test-app", "list", routeNotAdmitted, "429"))
	require.Zero(t, testutil.ToFloat64(svc.metrics.requests.WithLabelValues("test-app", "list", routeBackend, "429")))
	entry := (*svc.router.snapshot.Load())["test-app"]
	require.Zero(t, entry.breaker.Counts().Requests, "a refusal says nothing about the backend")

	require.Equal(t, admitCall{"test-app", "list", "ns", entry.source}, admission.calls[0])
	require.Empty(t, admission.results, "a refused request has no outcome")
}

func TestAdmissionRefusalWritesAStatusError(t *testing.T) {
	upstream, _ := countingUpstream(t, http.StatusOK)
	svc := admissionService(t, upstream, &fakeAdmission{err: &apierrors.StatusError{ErrStatus: metav1.Status{
		Status:  metav1.StatusFailure,
		Code:    http.StatusServiceUnavailable,
		Reason:  metav1.StatusReasonServiceUnavailable,
		Message: "shedding load",
		Details: &metav1.StatusDetails{RetryAfterSeconds: 7},
	}}})

	rec := serveInstrumented(svc, "/apis/test-app/v1/namespaces/ns/things")
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	require.Equal(t, "7", rec.Header().Get("Retry-After"))
	require.Contains(t, rec.Body.String(), "shedding load")
	require.Equal(t, uint64(1), requestCount(t, svc, "test-app", "list", routeNotAdmitted, "503"))
}

func TestAdmissionDoneGetsTheOutcome(t *testing.T) {
	t.Run("the backend's status", func(t *testing.T) {
		upstream, calls := countingUpstream(t, http.StatusTeapot)
		admission := &fakeAdmission{}
		svc := admissionService(t, upstream, admission)

		rec := serveInstrumented(svc, "/apis/test-app/v1/namespaces/ns/things")
		require.Equal(t, http.StatusTeapot, rec.Code)
		require.Equal(t, int32(1), calls.Load())
		require.Equal(t, []AdmissionResult{{Status: http.StatusTeapot}}, admission.results)
	})

	t.Run("the backend's failure", func(t *testing.T) {
		admission := &fakeAdmission{}
		svc := admissionService(t, "http://127.0.0.1:1", admission)

		rec := serveInstrumented(svc, "/apis/test-app/v1/namespaces/ns/things")
		require.Equal(t, http.StatusBadGateway, rec.Code)
		require.Equal(t, []AdmissionResult{{Status: http.StatusBadGateway, Failure: failureTransport}}, admission.results)
	})

	t.Run("a panic", func(t *testing.T) {
		admission := &fakeAdmission{}
		svc := withGroupHandler("test-app", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic(http.ErrAbortHandler)
		}))
		svc.admission = admission

		require.PanicsWithValue(t, http.ErrAbortHandler, func() {
			svc.HandleFunc(httptest.NewRecorder(), newAuthenticatedRequest(http.MethodGet, "/apis/test-app/v1/namespaces/ns/things", nil))
		})
		require.Equal(t, []AdmissionResult{{Status: http.StatusInternalServerError}}, admission.results)
	})

	t.Run("no done", func(t *testing.T) {
		upstream, calls := countingUpstream(t, http.StatusOK)
		admission := &fakeAdmission{noDone: true}
		svc := admissionService(t, upstream, admission)

		require.Equal(t, http.StatusOK, serveInstrumented(svc, "/apis/test-app/v1/namespaces/ns/things").Code)
		require.Equal(t, int32(1), calls.Load())
		require.Len(t, admission.calls, 1)
	})
}

// Only requests for a group's backend are asked: the router answers the rest
// itself.
func TestAdmissionIsNotAskedForRouterAnswers(t *testing.T) {
	upstream, _ := countingUpstream(t, http.StatusOK)
	admission := &fakeAdmission{err: errors.New("limited")}
	svc := admissionService(t, upstream, admission)

	require.Equal(t, http.StatusOK, serveInstrumented(svc, "/apis").Code)
	require.Equal(t, http.StatusNotFound, serveInstrumented(svc, "/apis/other-app/v1/namespaces/ns/things").Code)
	require.Empty(t, admission.calls)
}
