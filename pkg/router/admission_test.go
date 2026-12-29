package router

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/grafana/authlib/types"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
)

type admitCall struct {
	group, verb, namespace, source string
}

// fakeAdmission refuses every request with err when it is set, and otherwise
// admits it, recording each outcome unless noDone.
type fakeAdmission struct {
	err    error
	noDone bool

	mu        sync.Mutex
	calls     []admitCall
	results   []AdmissionResult
	authInfos []types.AuthInfo
}

func (a *fakeAdmission) Admit(_ *http.Request, info *request.RequestInfo, authInfo types.AuthInfo, source string) (func(AdmissionResult), error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls = append(a.calls, admitCall{info.APIGroup, info.Verb, info.Namespace, source})
	a.authInfos = append(a.authInfos, authInfo)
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

func TestAdmissionReusesAuthenticatedIdentity(t *testing.T) {
	for _, kind := range []types.IdentityType{types.TypeUser, types.TypeServiceAccount, types.TypeAccessPolicy} {
		for _, trusted := range []bool{true, false} {
			name := string(kind) + "/token"
			if trusted {
				name = string(kind) + "/middleware"
			}
			t.Run(name, func(t *testing.T) {
				requester := &identity.StaticRequester{Type: kind, UserUID: "caller", Namespace: "stacks-1"}
				authCalls := 0
				r := NewGrafanaRouter(stubLoader{}, tokenAuthenticatorFunc(func(_ context.Context, token string) (identity.Requester, error) {
					authCalls++
					require.Equal(t, "test-token", token)
					return requester, nil
				}))
				admission := &fakeAdmission{err: errors.New("limited")}
				r.admission = admission
				for _, path := range []string{"/apis", "/apis/example/v1/namespaces/stacks-1/things", "/openapi/v3", "/openapi/v3/apis/example/v1"} {
					req := httptest.NewRequest(http.MethodGet, path, nil)
					req.Header.Set(accessTokenHeader, "test-token")
					if trusted {
						req = req.WithContext(identity.WithRequester(req.Context(), requester))
					}
					rec := httptest.NewRecorder()
					handle, _ := r.handlerFor(path)
					handle(rec, req)
					require.Equal(t, http.StatusTooManyRequests, rec.Code)
				}
				require.Len(t, admission.authInfos, 4)
				for _, info := range admission.authInfos {
					require.Same(t, requester, info)
					require.Equal(t, kind, info.GetIdentityType())
				}
				if trusted {
					require.Zero(t, authCalls)
				} else {
					require.Equal(t, 4, authCalls)
				}
			})
		}
	}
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
	require.Equal(t, uint64(10), requestCount(t, svc, "test-app", "list", routeNotAdmitted, "429", "user"))
	require.Zero(t, testutil.ToFloat64(svc.metrics.requests.WithLabelValues("test-app", "list", routeBackend, "429", "user")))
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
	require.Equal(t, uint64(1), requestCount(t, svc, "test-app", "list", routeNotAdmitted, "503", "user"))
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

func TestAdmissionCoversDiscoveryAndFallback(t *testing.T) {
	for _, path := range []string{
		"/apis", "/apis/test-app", "/apis/test-app/v1",
		"/apis/discovery/v1alpha2/manifests", "/apis/discovery/v1alpha2/status",
		"/openapi/v3", "/openapi/v3/apis/test-app/v1",
		"/openapi/v3/apis/discovery/v1alpha2",
		"/apis/other-app/v1/namespaces/ns/things",
		"/openapi/v3/apis/other-app/v1",
	} {
		t.Run(path, func(t *testing.T) {
			upstream, calls := countingUpstream(t, http.StatusOK)
			admission := &fakeAdmission{err: errors.New("limited")}
			svc := admissionService(t, upstream, admission)
			var fallbackCalls int
			svc.router.unregisteredGroupHandler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				fallbackCalls++
				w.WriteHeader(http.StatusNoContent)
			})

			rec := serveInstrumented(svc, path)
			require.Equal(t, http.StatusTooManyRequests, rec.Code)
			require.Zero(t, calls.Load())
			require.Zero(t, fallbackCalls)
			require.Len(t, admission.calls, 1)
			require.Empty(t, admission.results)

			admission.err = nil
			rec = serveInstrumented(svc, path)
			require.NotEqual(t, http.StatusTooManyRequests, rec.Code)
			require.Len(t, admission.calls, 2, "internal discovery fetches are not admitted again")
			require.Equal(t, []AdmissionResult{{Status: rec.Code}}, admission.results)
			if admission.calls[0].group == "other-app" {
				require.Equal(t, "fallback", admission.calls[0].source)
				require.Equal(t, 1, fallbackCalls)
			}
		})
	}
}

func TestAdmissionCoversUnknownGroups(t *testing.T) {
	router := NewGrafanaRouter(nil, nil)
	admission := &fakeAdmission{}
	router.admission = admission
	rec := httptest.NewRecorder()
	router.HandleFunc(rec, newAuthenticatedRequest(http.MethodGet, "/apis/missing/v1/things", nil))
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Equal(t, []admitCall{{"missing", "list", "", ""}}, admission.calls)
	require.Equal(t, []AdmissionResult{{Status: http.StatusNotFound}}, admission.results)
}

func TestAdmissionCoversOpenAPICacheHits(t *testing.T) {
	upstream, calls := countingUpstream(t, http.StatusOK)
	admission := &fakeAdmission{}
	svc := admissionService(t, upstream, admission)
	path := "/openapi/v3/apis/test-app/v1"
	first := serveInstrumented(svc, path)
	require.Equal(t, http.StatusOK, first.Code)
	require.NotEmpty(t, first.Header().Get("ETag"))

	req := newAuthenticatedRequest(http.MethodGet, path, nil)
	req.Header.Set("If-None-Match", first.Header().Get("ETag"))
	rec := httptest.NewRecorder()
	svc.metrics.instrumentRequest(svc.router, rec, req)
	require.Equal(t, http.StatusNotModified, rec.Code)
	require.Equal(t, int32(1), calls.Load())
	require.Len(t, admission.calls, 2)
	require.Equal(t, "test-app", admission.calls[1].group)
	require.Equal(t, "get", admission.calls[1].verb)
	require.Equal(t, []AdmissionResult{{Status: http.StatusOK}, {Status: http.StatusNotModified}}, admission.results)

	admission.err = errors.New("limited")
	require.Equal(t, http.StatusTooManyRequests, serveInstrumented(svc, path).Code)
	require.Equal(t, int32(1), calls.Load(), "cached responses must still pass admission")
}

func TestAdmissionCoversCustomAPIsBeforeLoading(t *testing.T) {
	for _, path := range []string{nsPath, nsPath + "/namespaces/stacks-1/widgets", "/openapi/v3/apis/" + nsGroup + "/v1"} {
		t.Run(path, func(t *testing.T) {
			f := newNSFixture(t, CustomAPILimits{})
			admission := &fakeAdmission{err: errors.New("limited")}
			f.router.admission = admission
			require.Equal(t, http.StatusTooManyRequests, f.serve(newRequestAs(http.MethodGet, path, userIn1)).Code)
			require.Zero(t, f.apis.readsOf("stacks-1"))
			require.Zero(t, f.backend.loads.Load())
			require.Len(t, admission.calls, 1)
			require.Equal(t, sourceCustomAPIs, admission.calls[0].source)

			admission.err = nil
			require.Equal(t, http.StatusOK, f.serve(newRequestAs(http.MethodGet, path, userIn1)).Code)
			require.Equal(t, int64(1), f.backend.loads.Load())
			require.Len(t, admission.calls, 2)
			require.Equal(t, []AdmissionResult{{Status: http.StatusOK}}, admission.results)
		})
	}
}

func TestAdmissionPreservesRequestChecks(t *testing.T) {
	f := newNSFixture(t, CustomAPILimits{})
	f.router.watchAuthorizer = authorizer.AuthorizerFunc(func(context.Context, authorizer.Attributes) (authorizer.Decision, string, error) {
		return authorizer.DecisionDeny, "watch denied", nil
	})
	require.NoError(t, f.router.SetGroupVisibility([]string{publicGroup}, nil))
	admission := &fakeAdmission{err: errors.New("limited")}
	f.router.admission = admission
	for _, tc := range []struct {
		req    *http.Request
		status int
	}{
		{httptest.NewRequest(http.MethodGet, "/apis", nil), http.StatusUnauthorized},
		{newRequestAs(http.MethodGet, "/apis/g/v1/namespaces/stacks-2/things", userIn1), http.StatusForbidden},
		{newAuthenticatedRequest(http.MethodGet, "/apis/g//v1", nil), http.StatusBadRequest},
		{newRequestAs(http.MethodGet, "/apis/"+publicGroup, userIn1), http.StatusNotFound},
		{newRequestAs(http.MethodGet, "/openapi/v3/apis/"+publicGroup+"/v1", userIn1), http.StatusNotFound},
		{newRequestAs(http.MethodGet, nsPath, userIn2), http.StatusNotFound},
		{newRequestAs(http.MethodGet, "/openapi/v3/apis/"+nsGroup+"/v1", userIn2), http.StatusNotFound},
		{newRequestAs(http.MethodGet, nsPath+"/widgets", userIn1), http.StatusNotFound},
		{newRequestAs(http.MethodGet, nsPath+"/namespaces/stacks-1/widgets?watch=true", userIn1), http.StatusForbidden},
	} {
		t.Run(tc.req.URL.String(), func(t *testing.T) {
			require.Equal(t, tc.status, f.serve(tc.req).Code)
		})
	}
	require.Empty(t, admission.calls)
	require.Zero(t, f.apis.readsOf("stacks-1"))
}

func TestAdmissionWatchCompletion(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		t.Run(map[bool]string{false: "registered", true: "fallback"}[fallback], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				admission := &fakeAdmission{}
				started := make(chan struct{})
				handler := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					w.WriteHeader(http.StatusOK)
					require.NoError(t, http.NewResponseController(w).Flush())
					close(started)
					<-req.Context().Done()
				})
				router := withGroupHandler("test-app", handler)
				if fallback {
					router = NewGrafanaRouter(nil, nil)
					router.unregisteredGroupHandler = handler
				}
				router.admission = admission
				req := newRequestAs(http.MethodGet, "/apis/test-app/v1/namespaces/stacks-1/things?watch=true", policyWildcard)
				ctx, cancel := context.WithCancel(req.Context())
				defer cancel()
				finished := make(chan struct{})
				go func() {
					defer close(finished)
					router.HandleFunc(httptest.NewRecorder(), req.WithContext(ctx))
				}()
				<-started
				synctest.Wait()
				require.Len(t, admission.calls, 1)
				require.Empty(t, admission.results, "streaming headers must not release the admission slot")
				cancel()
				<-finished
				require.Equal(t, []AdmissionResult{{Status: http.StatusOK}}, admission.results)
			})
		})
	}
}
