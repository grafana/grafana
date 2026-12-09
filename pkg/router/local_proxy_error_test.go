package router

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
)

// A request a backend's round tripper fails or refuses with
// NewLocalProxyError gets the error's status, never reaches the backend, and
// doesn't count against its breaker.
func TestLocalProxyErrorsSkipTheBreaker(t *testing.T) {
	const group = "folder.grafana.app"
	for _, tc := range []struct {
		name       string
		err        error
		status     int
		retryAfter string
	}{
		{name: "router failed", err: NewLocalProxyError(apierrors.NewServiceUnavailable("signer down"), FailureAuth), status: http.StatusServiceUnavailable, retryAfter: "1"},
		{name: "router refused", err: NewLocalProxyError(apierrors.NewForbidden(schema.GroupResource{Group: group, Resource: "folders"}, "", errors.New("no")), ""), status: http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refuse := fallbackRoundTripper(func(*http.Request) (*http.Response, error) {
				return nil, tc.err
			})
			base, err := url.Parse("https://backend.invalid")
			require.NoError(t, err)
			backend, err := newAggregateBackend("backend", metav1.APIGroup{
				Name:     group,
				Versions: []metav1.GroupVersionForDiscovery{{GroupVersion: group + "/v1", Version: "v1"}},
			}, base, refuse)
			require.NoError(t, err)
			router := NewGrafanaRouter(&mutableLoader{backends: []Backend{backend}}, nil)
			require.NoError(t, router.reconcile(t.Context()))

			req := newRequestAs(http.MethodGet, "/apis/"+group+"/v1/namespaces/stacks-1/folders", &identity.StaticRequester{
				Type: types.TypeUser, UserUID: "u", OrgID: 1, Namespace: "stacks-1", IDToken: "id",
			})
			rec := httptest.NewRecorder()
			router.HandleFunc(rec, req)

			require.Equal(t, tc.status, rec.Code)
			require.Equal(t, tc.retryAfter, rec.Header().Get("Retry-After"))
			var status metav1.Status
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &status))
			require.EqualValues(t, tc.status, status.Code)
			// Excluded, not a success: a success would reset the failure count
			// and could close a half-open breaker.
			counts := router.served[group].breaker.Counts()
			require.Zero(t, counts.TotalFailures)
			require.Zero(t, counts.TotalSuccesses)
			require.EqualValues(t, 1, counts.TotalExclusions)
		})
	}
}

// A local proxy error's reason labels the failure; a refusal has none.
func TestLocalProxyErrorFailureReason(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/apis/g/v1", nil)
	refused := NewLocalProxyError(apierrors.NewForbidden(schema.GroupResource{Group: "g"}, "", errors.New("no")), "")
	require.Empty(t, failureReason(req, refused))
	require.ErrorIs(t, breakerOutcome(req, http.StatusForbidden, &backendCall{proxyErr: refused}), errNotSent)

	unsigned := NewLocalProxyError(apierrors.NewServiceUnavailable("signer down"), FailureAuth)
	require.Equal(t, FailureAuth, failureReason(req, unsigned))
	require.ErrorIs(t, breakerOutcome(req, http.StatusServiceUnavailable, &backendCall{proxyErr: unsigned}), errNotSent)
}
