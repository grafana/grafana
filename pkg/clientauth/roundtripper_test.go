package clientauth

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/grafana/authlib/authn"
	"github.com/stretchr/testify/require"
)

type fakeExchanger struct {
	resp   *authn.TokenExchangeResponse
	err    error
	gotReq *authn.TokenExchangeRequest
}

func (f *fakeExchanger) Exchange(_ context.Context, req authn.TokenExchangeRequest) (*authn.TokenExchangeResponse, error) {
	f.gotReq = &req
	return f.resp, f.err
}

// roundTripperFunc allows building a stub transport inline
type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTokenExchangeRoundTripper_SetsAccessTokenHeader(t *testing.T) {
	exchanger := &fakeExchanger{resp: &authn.TokenExchangeResponse{Token: "test-token-123"}}

	var capturedHeader string
	transport := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		capturedHeader = r.Header.Get("X-Access-Token")
		rr := httptest.NewRecorder()
		rr.WriteHeader(http.StatusOK)
		return rr.Result(), nil
	})

	rt := newTokenExchangeRoundTripperWithStrategies(exchanger, transport, NewStaticNamespaceProvider("test-namespace"), NewStaticAudienceProvider("test-audience"))
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.org", nil)

	resp, err := rt.RoundTrip(req)
	require.NoError(t, err)
	if resp != nil {
		_ = resp.Body.Close()
	}

	// Clean up response
	_ = resp.Body.Close()

	require.Equal(t, "Bearer test-token-123", capturedHeader)
}

func TestTokenExchangeRoundTripper_PropagatesExchangeError(t *testing.T) {
	expectedErr := errors.New("token exchange failed")
	exchanger := &fakeExchanger{err: expectedErr}

	transport := roundTripperFunc(func(_ *http.Request) (*http.Response, error) {
		t.Fatal("transport should not be called on exchange error")
		return nil, nil
	})

	rt := newTokenExchangeRoundTripperWithStrategies(exchanger, transport, NewStaticNamespaceProvider("test-namespace"), NewStaticAudienceProvider("test-audience"))
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.org", nil)

	resp, err := rt.RoundTrip(req)
	require.Error(t, err)
	if resp != nil {
		_ = resp.Body.Close()
	}
	require.ErrorContains(t, err, "failed to exchange token")
	require.ErrorIs(t, err, expectedErr)
}

func TestTokenExchangeRoundTripper_SendsCorrectAudienceAndNamespace(t *testing.T) {
	tests := []struct {
		name              string
		audience          string
		namespace         string
		expectedAudiences []string
		expectedNamespace string
	}{
		{
			name:              "single audience with wildcard namespace",
			audience:          "folder.grafana.app",
			namespace:         "*",
			expectedAudiences: []string{"folder.grafana.app"},
			expectedNamespace: "*",
		},
		{
			name:              "different audience with wildcard namespace",
			audience:          "dashboard.grafana.app",
			namespace:         "*",
			expectedAudiences: []string{"dashboard.grafana.app"},
			expectedNamespace: "*",
		},
		{
			name:              "audience with specific namespace",
			audience:          "test-audience",
			namespace:         "test-namespace",
			expectedAudiences: []string{"test-audience"},
			expectedNamespace: "test-namespace",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exchanger := &fakeExchanger{resp: &authn.TokenExchangeResponse{Token: "token"}}
			transport := roundTripperFunc(func(_ *http.Request) (*http.Response, error) {
				rr := httptest.NewRecorder()
				rr.WriteHeader(http.StatusOK)
				return rr.Result(), nil
			})

			rt := newTokenExchangeRoundTripperWithStrategies(exchanger, transport, NewStaticNamespaceProvider(tt.namespace), NewStaticAudienceProvider(tt.audience))
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.org", nil)

			resp, err := rt.RoundTrip(req)
			require.NoError(t, err)
			if resp != nil {
				_ = resp.Body.Close()
			}

			require.NotNil(t, exchanger.gotReq)
			require.Equal(t, tt.expectedAudiences, exchanger.gotReq.Audiences)
			require.Equal(t, tt.expectedNamespace, exchanger.gotReq.Namespace)
		})
	}
}

func TestTokenExchangeRoundTripper_DoesNotMutateOriginalRequest(t *testing.T) {
	exchanger := &fakeExchanger{resp: &authn.TokenExchangeResponse{Token: "token"}}
	transport := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		rr := httptest.NewRecorder()
		rr.WriteHeader(http.StatusOK)
		return rr.Result(), nil
	})

	rt := newTokenExchangeRoundTripperWithStrategies(exchanger, transport, NewStaticNamespaceProvider("namespace"), NewStaticAudienceProvider("audience"))
	originalReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.org", nil)

	// Ensure original request has no X-Access-Token header
	originalReq.Header.Set("X-Custom-Header", "original-value")
	require.Empty(t, originalReq.Header.Get("X-Access-Token"))

	resp, err := rt.RoundTrip(originalReq)
	require.NoError(t, err)
	_ = resp.Body.Close()

	// Original request should not have been mutated
	require.Empty(t, originalReq.Header.Get("X-Access-Token"))
	require.Equal(t, "original-value", originalReq.Header.Get("X-Custom-Header"))
}

func TestTokenExchangeRoundTripper_PropagatesTransportError(t *testing.T) {
	exchanger := &fakeExchanger{resp: &authn.TokenExchangeResponse{Token: "token"}}
	expectedErr := errors.New("transport error")
	transport := roundTripperFunc(func(_ *http.Request) (*http.Response, error) {
		return nil, expectedErr
	})

	rt := newTokenExchangeRoundTripperWithStrategies(exchanger, transport, NewStaticNamespaceProvider("namespace"), NewStaticAudienceProvider("audience"))
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.org", nil)

	resp, err := rt.RoundTrip(req)
	require.Error(t, err)
	if resp != nil {
		_ = resp.Body.Close()
	}
	require.ErrorIs(t, err, expectedErr)
}

func TestNewTokenExchangeTransportWrapper(t *testing.T) {
	exchanger := &fakeExchanger{resp: &authn.TokenExchangeResponse{Token: "wrapped-token"}}

	var capturedHeader string
	baseTransport := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		capturedHeader = r.Header.Get("X-Access-Token")
		rr := httptest.NewRecorder()
		rr.WriteHeader(http.StatusOK)
		return rr.Result(), nil
	})

	wrapper := NewStaticTokenExchangeTransportWrapper(exchanger, "test-audience", "test-namespace")
	wrappedTransport := wrapper(baseTransport)

	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.org", nil)
	resp, err := wrappedTransport.RoundTrip(req)
	require.NoError(t, err)
	_ = resp.Body.Close()

	require.Equal(t, "Bearer wrapped-token", capturedHeader)
	require.NotNil(t, exchanger.gotReq)
	require.Equal(t, []string{"test-audience"}, exchanger.gotReq.Audiences)
	require.Equal(t, "test-namespace", exchanger.gotReq.Namespace)
}

func TestNewStaticTokenExchangeAuthorizationTransportWrapper(t *testing.T) {
	exchanger := &fakeExchanger{resp: &authn.TokenExchangeResponse{Token: "wrapped-token"}}

	var authorization, accessToken string
	baseTransport := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		authorization = r.Header.Get("Authorization")
		accessToken = r.Header.Get("X-Access-Token")
		rr := httptest.NewRecorder()
		rr.WriteHeader(http.StatusOK)
		return rr.Result(), nil
	})

	wrapper := NewStaticTokenExchangeAuthorizationTransportWrapper(exchanger, "test-audience", "test-namespace")
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.org", nil)
	resp, err := wrapper(baseTransport).RoundTrip(req)
	require.NoError(t, err)
	_ = resp.Body.Close()

	// The exchanged token must go in Authorization, not X-Access-Token, for
	// apiservers that authenticate a standard bearer token.
	require.Equal(t, "Bearer wrapped-token", authorization)
	require.Empty(t, accessToken)
	require.NotNil(t, exchanger.gotReq)
	require.Equal(t, []string{"test-audience"}, exchanger.gotReq.Audiences)
	require.Equal(t, "test-namespace", exchanger.gotReq.Namespace)
}

func TestTokenExchangeRoundTripperWithStrategies(t *testing.T) {
	tests := []struct {
		name              string
		namespaceProvider NamespaceProvider
		audienceProvider  AudienceProvider
		expectedNamespace string
		expectedAudiences []string
		expectedHeader    string
	}{
		{
			name:              "static providers with bearer prefix",
			namespaceProvider: NewStaticNamespaceProvider("*"),
			audienceProvider:  NewStaticAudienceProvider("folder.grafana.app"),
			expectedNamespace: "*",
			expectedAudiences: []string{"folder.grafana.app"},
			expectedHeader:    "Bearer test-token",
		},
		{
			name:              "multiple audiences",
			namespaceProvider: NewStaticNamespaceProvider("*"),
			audienceProvider:  NewStaticAudienceProvider("audience1", "audience2"),
			expectedNamespace: "*",
			expectedAudiences: []string{"audience1", "audience2"},
			expectedHeader:    "Bearer test-token",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exchanger := &fakeExchanger{resp: &authn.TokenExchangeResponse{Token: "test-token"}}

			var capturedHeader string
			transport := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
				capturedHeader = r.Header.Get("X-Access-Token")
				rr := httptest.NewRecorder()
				rr.WriteHeader(http.StatusOK)
				return rr.Result(), nil
			})

			rt := newTokenExchangeRoundTripperWithStrategies(
				exchanger,
				transport,
				tt.namespaceProvider,
				tt.audienceProvider,
			)

			req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.org", nil)
			resp, err := rt.RoundTrip(req)
			require.NoError(t, err)
			if resp != nil {
				_ = resp.Body.Close()
			}

			require.Equal(t, tt.expectedHeader, capturedHeader)
			require.NotNil(t, exchanger.gotReq)
			require.Equal(t, tt.expectedAudiences, exchanger.gotReq.Audiences)
			require.Equal(t, tt.expectedNamespace, exchanger.gotReq.Namespace)
		})
	}
}

func TestOnBehalfOfTransport(t *testing.T) {
	send := func(t *testing.T, ctx context.Context, exchanger *fakeExchanger) (*http.Request, error) {
		t.Helper()
		var sent *http.Request
		rt := NewOnBehalfOfTransportWrapper(exchanger, "folder.grafana.app", "*")(roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			sent = r
			return httptest.NewRecorder().Result(), nil
		}))
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, "http://example.org/x", nil)
		require.NoError(t, err)
		resp, err := rt.RoundTrip(req)
		if resp != nil {
			_ = resp.Body.Close()
		}
		require.Empty(t, req.Header.Get("X-Access-Token"), "the caller's request must not be mutated")
		return sent, err
	}

	t.Run("asserts the subject in the subject's namespace instead of the static one", func(t *testing.T) {
		exchanger := &fakeExchanger{resp: &authn.TokenExchangeResponse{Token: "tok"}}
		subject := &authn.TokenExchangeSubject{Sub: "user:42", Identifier: "user-uid", Type: "user", Namespace: "stacks-1"}

		sent, err := send(t, WithOnBehalfOf(t.Context(), subject), exchanger)
		require.NoError(t, err)
		require.Equal(t, subject, exchanger.gotReq.Subject)
		require.Equal(t, "stacks-1", exchanger.gotReq.Namespace)
		require.Equal(t, []string{"folder.grafana.app"}, exchanger.gotReq.Audiences)
		require.Equal(t, "Bearer tok", sent.Header.Get("X-Access-Token"))
	})

	t.Run("without a subject the exchange is the service's own", func(t *testing.T) {
		exchanger := &fakeExchanger{resp: &authn.TokenExchangeResponse{Token: "tok"}}

		sent, err := send(t, t.Context(), exchanger)
		require.NoError(t, err)
		require.Nil(t, exchanger.gotReq.Subject)
		require.Equal(t, "*", exchanger.gotReq.Namespace)
		require.Equal(t, "Bearer tok", sent.Header.Get("X-Access-Token"))
	})

	t.Run("a failed exchange closes the request body", func(t *testing.T) {
		body := &closeRecorder{Reader: strings.NewReader("{}")}
		rt := NewOnBehalfOfTransportWrapper(&fakeExchanger{err: errors.New("signer refused")}, "folder.grafana.app", "*")(roundTripperFunc(func(*http.Request) (*http.Response, error) {
			t.Fatal("the request must not be sent")
			return nil, nil
		}))
		req, err := http.NewRequestWithContext(WithOnBehalfOf(t.Context(), &authn.TokenExchangeSubject{Sub: "user:42", Namespace: "stacks-1"}), http.MethodDelete, "http://example.org/x", body)
		require.NoError(t, err)
		resp, err := rt.RoundTrip(req)
		if resp != nil {
			_ = resp.Body.Close()
		}
		require.Error(t, err)
		require.True(t, body.closed, "a RoundTripper must close the body even when it fails")
	})

	t.Run("a failed exchange fails the request instead of sending the service token", func(t *testing.T) {
		boom := errors.New("signer refused")
		exchanger := &fakeExchanger{err: boom}
		subject := &authn.TokenExchangeSubject{Sub: "user:42", Namespace: "stacks-1"}

		sent, err := send(t, WithOnBehalfOf(t.Context(), subject), exchanger)
		require.ErrorIs(t, err, boom)
		require.Nil(t, sent)
	})
}

type closeRecorder struct {
	io.Reader
	closed bool
}

func (c *closeRecorder) Close() error {
	c.closed = true
	return nil
}
