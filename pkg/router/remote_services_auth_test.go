package router

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	authnlib "github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

func TestRemoteServiceAudience(t *testing.T) {
	for group, want := range map[string]string{
		"foo.plugins.grafana.com":     "*.plugins.grafana.com",
		"prom.datasource.grafana.app": "*.datasource.grafana.app",
		"mimir.ext.grafana.com":       "*.ext.grafana.com",
		"widgets.ext.grafana.app":     "apiextensions.k8s.io",
		"folder.grafana.app":          "folder.grafana.app",
		"datasource.grafana.app":      "*.datasource.grafana.app",
		// Suffixes match whole labels only.
		"pertenantdatasource.grafana.app": "pertenantdatasource.grafana.app",
		"next.grafana.app":                "next.grafana.app",
		"context.grafana.com":             "context.grafana.com",
	} {
		require.Equal(t, want, remoteServiceAudience(group), group)
	}
}

// signedRequest is what a remote service received from the signer.
type signedRequest struct {
	header http.Header
}

func TestRemoteServiceSigner(t *testing.T) {
	const stack = "stacks-1"
	user := &identity.StaticRequester{Type: types.TypeUser, UserUID: "u", OrgID: 1, Namespace: stack, IDToken: "id", AccessToken: "at"}
	expiry := remoteResourceTokenExpiry
	for _, tc := range []struct {
		name      string
		method    string
		path      string
		requester func(context.Context) context.Context
		want      *authnlib.TokenExchangeRequest // nil when the request is refused
		status    int                            // the refusal's status
	}{
		{
			name: "user, namespaced", path: "/apis/folder.grafana.app/v1/namespaces/stacks-1/folders",
			want: &authnlib.TokenExchangeRequest{Namespace: stack, Audiences: []string{"folder.grafana.app"}, SubjectToken: "id", ExpiresIn: &expiry},
		},
		{
			name: "user, cluster-scoped read", path: "/apis/mimir.ext.grafana.com/v1alpha1/rules?watch=true",
			want: &authnlib.TokenExchangeRequest{Namespace: stack, Audiences: []string{"*.ext.grafana.com"}, SubjectToken: "id", ExpiresIn: &expiry},
		},
		{
			name: "user, cluster-scoped write", method: http.MethodPost, path: "/apis/mimir.ext.grafana.com/v1alpha1/rules",
			status: http.StatusForbidden,
		},
		{
			name: "user without an ID token", path: "/apis/folder.grafana.app/v1/namespaces/stacks-1/folders",
			requester: func(ctx context.Context) context.Context {
				return identity.WithRequester(ctx, &identity.StaticRequester{Type: types.TypeUser, UserUID: "u", OrgID: 1, Namespace: stack})
			},
			status: http.StatusUnauthorized,
		},
		{
			name: "service identity, stack namespace", path: "/apis/folder.grafana.app/v1/namespaces/stacks-1/folders",
			requester: func(ctx context.Context) context.Context { return identity.WithServiceIdentityContext(ctx, 1) },
			want:      &authnlib.TokenExchangeRequest{Namespace: stack, Audiences: []string{"folder.grafana.app"}, ExpiresIn: &expiry},
		},
		{
			name: "service identity, other namespace", path: "/apis/folder.grafana.app/v1/namespaces/stacks-2/folders",
			requester: func(ctx context.Context) context.Context { return identity.WithServiceIdentityContext(ctx, 1) },
			status:    http.StatusForbidden,
		},
		{
			name: "group discovery", path: "/apis/folder.grafana.app/v1",
			want: &authnlib.TokenExchangeRequest{Namespace: stack, Audiences: []string{"cloudAppPlatformDiscovery"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			method := tc.method
			if method == "" {
				method = http.MethodGet
			}
			req := httptest.NewRequest(method, tc.path, nil)
			req.Header.Set("X-Grafana-Id", "id")
			req.Header.Set(accessTokenHeader, "Bearer at")
			req.Header.Set("Authorization", "Bearer at")
			ctx := identity.WithRequester(req.Context(), user)
			if tc.requester != nil {
				ctx = tc.requester(req.Context())
			}
			info, err := utils.NewRequestInfo(req)
			require.NoError(t, err)
			req = req.WithContext(request.WithRequestInfo(ctx, info))

			exchanger := &recordingExchanger{}
			var got *signedRequest
			next := fallbackRoundTripper(func(r *http.Request) (*http.Response, error) {
				got = &signedRequest{header: r.Header}
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
			})
			rsp, err := newRemoteServiceSigner(exchanger, stack, defaultRemoteServicesAudience, "Authorization")(next).RoundTrip(req)
			if rsp != nil {
				require.NoError(t, rsp.Body.Close())
			}

			if tc.want == nil {
				var local *localProxyError
				require.ErrorAs(t, err, &local)
				require.EqualValues(t, tc.status, local.status.Status().Code)
				require.Empty(t, local.reason, "a refused request is not a failure")
				require.Nil(t, got, "a refused request must not reach the backend")
				require.Empty(t, exchanger.reqs)
				return
			}
			require.NoError(t, err)
			require.Equal(t, []authnlib.TokenExchangeRequest{*tc.want}, exchanger.reqs)
			require.Equal(t, "Bearer exchanged", got.header.Get("Authorization"))
			require.Empty(t, got.header.Get("X-Grafana-Id"))
			require.Empty(t, got.header.Get(accessTokenHeader))
			require.Equal(t, "Bearer at", req.Header.Get("Authorization"), "the caller's request must not be modified")
		})
	}
}

// For the MT router, the signer exchanges the same token and sends it in
// X-Access-Token, the header the router authenticates, and no Authorization.
func TestRemoteServiceSignerForTheRouter(t *testing.T) {
	const stack = "stacks-1"
	user := &identity.StaticRequester{Type: types.TypeUser, UserUID: "u", OrgID: 1, Namespace: stack, IDToken: "id", AccessToken: "at"}
	expiry := remoteResourceTokenExpiry
	for _, tc := range []struct {
		name, path string
		want       authnlib.TokenExchangeRequest
	}{
		{
			name: "resource", path: "/apis/pathfinderbackend.ext.grafana.app/v1alpha1/namespaces/stacks-1/backend/health",
			want: authnlib.TokenExchangeRequest{Namespace: stack, Audiences: []string{"apiextensions.k8s.io"}, SubjectToken: "id", ExpiresIn: &expiry},
		},
		{
			name: "group discovery", path: "/apis/pathfinderbackend.ext.grafana.app/v1alpha1",
			want: authnlib.TokenExchangeRequest{Namespace: stack, Audiences: []string{defaultRemoteServicesRouterAudience}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Header.Set("X-Grafana-Id", "id")
			req.Header.Set(accessTokenHeader, "Bearer at")
			req.Header.Set("Authorization", "Bearer at")
			info, err := utils.NewRequestInfo(req)
			require.NoError(t, err)
			req = req.WithContext(request.WithRequestInfo(identity.WithRequester(req.Context(), user), info))

			exchanger := &recordingExchanger{}
			var got http.Header
			next := fallbackRoundTripper(func(r *http.Request) (*http.Response, error) {
				got = r.Header
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
			})
			rsp, err := newRemoteServiceSigner(exchanger, stack, defaultRemoteServicesRouterAudience, accessTokenHeader)(next).RoundTrip(req)
			require.NoError(t, err)
			require.NoError(t, rsp.Body.Close())

			require.Equal(t, []authnlib.TokenExchangeRequest{tc.want}, exchanger.reqs)
			require.Equal(t, "Bearer exchanged", got.Get(accessTokenHeader))
			require.Empty(t, got.Get("Authorization"), "the caller's Authorization must not reach the MT router")
			require.Empty(t, got.Get("X-Grafana-Id"))
			require.Equal(t, "Bearer at", req.Header.Get(accessTokenHeader), "the caller's request must not be modified")
		})
	}
}

// Through the router: a request the signer refuses, or can't sign, gets the
// signer's status, never reaches the remote service, and doesn't count
// against its breaker.
func TestRemoteServiceSignerFailuresSkipTheBreaker(t *testing.T) {
	const group = "folder.grafana.app"
	for _, tc := range []struct {
		name       string
		method     string
		exchange   error
		status     int
		retryAfter string
	}{
		{name: "exchange fails", method: http.MethodGet, exchange: errors.New("signer down"), status: http.StatusServiceUnavailable, retryAfter: "1"},
		{name: "cluster-scoped write", method: http.MethodPost, status: http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sent := 0
			remote := fallbackRoundTripper(func(r *http.Request) (*http.Response, error) {
				sent++
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
			})
			base, err := url.Parse("https://mt.invalid")
			require.NoError(t, err)
			signer := newRemoteServiceSigner(&recordingExchanger{err: tc.exchange}, "stacks-1", defaultRemoteServicesAudience, "Authorization")
			backend, err := newAggregateBackend("remote_mt", metav1.APIGroup{
				Name:     group,
				Versions: []metav1.GroupVersionForDiscovery{{GroupVersion: group + "/v1", Version: "v1"}},
			}, base, signer(remote))
			require.NoError(t, err)
			router := NewGrafanaRouter(&mutableLoader{backends: []Backend{backend}}, nil)
			require.NoError(t, router.reconcile(t.Context()))

			path := "/apis/" + group + "/v1/namespaces/stacks-1/folders"
			if tc.method == http.MethodPost {
				path = "/apis/" + group + "/v1/folders"
			}
			req := newRequestAs(tc.method, path, &identity.StaticRequester{
				Type: types.TypeUser, UserUID: "u", OrgID: 1, Namespace: "stacks-1", IDToken: "id",
			})
			rec := httptest.NewRecorder()
			router.HandleFunc(rec, req)

			require.Equal(t, tc.status, rec.Code)
			require.Equal(t, tc.retryAfter, rec.Header().Get("Retry-After"))
			var status metav1.Status
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &status))
			require.EqualValues(t, tc.status, status.Code)
			require.Zero(t, sent)
			// Excluded, not a success: a success would reset the failure count
			// and could close a half-open breaker.
			counts := router.served[group].breaker.Counts()
			require.Zero(t, counts.TotalFailures)
			require.Zero(t, counts.TotalSuccesses)
			require.EqualValues(t, 1, counts.TotalExclusions)
		})
	}
}

func TestRemoteServiceFailureReason(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/apis/g/v1", nil)
	refused := remoteForbidden(&request.RequestInfo{APIGroup: "g"}, errors.New("no"))
	require.Empty(t, failureReason(req, refused))
	require.ErrorIs(t, breakerOutcome(req, http.StatusForbidden, &backendCall{proxyErr: refused}), errNotSent)

	unsigned := &localProxyError{status: apierrors.NewServiceUnavailable("signer down"), reason: failureAuth}
	require.Equal(t, failureAuth, failureReason(req, unsigned))
	require.ErrorIs(t, breakerOutcome(req, http.StatusServiceUnavailable, &backendCall{proxyErr: unsigned}), errNotSent)
}
