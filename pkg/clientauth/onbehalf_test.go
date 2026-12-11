package clientauth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	authnlib "github.com/grafana/authlib/authn"
	"github.com/stretchr/testify/require"
)

type recordingExchanger struct {
	got *authnlib.TokenExchangeRequest
}

func (e *recordingExchanger) Exchange(_ context.Context, req authnlib.TokenExchangeRequest) (*authnlib.TokenExchangeResponse, error) {
	e.got = &req
	return &authnlib.TokenExchangeResponse{Token: "tok"}, nil
}

func TestOnBehalfOfTransport(t *testing.T) {
	send := func(t *testing.T, ctx context.Context) (*authnlib.TokenExchangeRequest, *http.Request) {
		t.Helper()
		exchanger := &recordingExchanger{}
		var sent *http.Request
		rt := NewOnBehalfOfTransportWrapper(exchanger, "folder.grafana.app", "*")(roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			sent = r
			rec := httptest.NewRecorder()
			return rec.Result(), nil
		}))
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, "http://example.org/x", nil)
		require.NoError(t, err)
		resp, err := rt.RoundTrip(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
		require.Empty(t, req.Header.Get("X-Access-Token"), "the caller's request must not be mutated")
		return exchanger.got, sent
	}

	t.Run("asserts the user in the user's namespace instead of the static one", func(t *testing.T) {
		subject := &authnlib.TokenExchangeSubject{Sub: "user:42", Identifier: "user-uid", Type: "user", Namespace: "stacks-1"}

		got, sent := send(t, WithOnBehalfOf(context.Background(), subject))

		require.Equal(t, subject, got.Subject)
		require.Equal(t, "stacks-1", got.Namespace)
		require.Equal(t, []string{"folder.grafana.app"}, got.Audiences)
		require.Equal(t, "Bearer tok", sent.Header.Get("X-Access-Token"))
	})

	t.Run("without a user the exchange is the service's own", func(t *testing.T) {
		got, sent := send(t, context.Background())

		require.Nil(t, got.Subject)
		require.Equal(t, "*", got.Namespace)
		require.Equal(t, "Bearer tok", sent.Header.Get("X-Access-Token"))
	})
}
