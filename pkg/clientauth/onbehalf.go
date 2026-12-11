package clientauth

import (
	"context"
	"fmt"
	"net/http"

	authnlib "github.com/grafana/authlib/authn"
	utilnet "k8s.io/apimachinery/pkg/util/net"
	"k8s.io/client-go/transport"
)

type onBehalfOfKey struct{}

// WithOnBehalfOf marks the requests made with ctx to be made as subject, through a transport from
// NewOnBehalfOfTransportWrapper.
func WithOnBehalfOf(ctx context.Context, subject *authnlib.TokenExchangeSubject) context.Context {
	return context.WithValue(ctx, onBehalfOfKey{}, subject)
}

// OnBehalfOfFrom returns the subject WithOnBehalfOf attached to ctx, if any.
func OnBehalfOfFrom(ctx context.Context) *authnlib.TokenExchangeSubject {
	subject, _ := ctx.Value(onBehalfOfKey{}).(*authnlib.TokenExchangeSubject)
	return subject
}

// NewOnBehalfOfTransportWrapper behaves as NewStaticTokenExchangeTransportWrapper, except that a request
// made with WithOnBehalfOf exchanges for a token that authenticates as its subject. The signer scopes
// such a token to the subject's namespace and rejects a wildcard, so that namespace replaces the static one.
func NewOnBehalfOfTransportWrapper(exchanger authnlib.TokenExchanger, audience, namespace string) transport.WrapperFunc {
	static := NewStaticTokenExchangeTransportWrapper(exchanger, audience, namespace)
	return func(next http.RoundTripper) http.RoundTripper {
		return &onBehalfOfRoundTripper{exchanger: exchanger, next: next, static: static(next), audience: audience}
	}
}

type onBehalfOfRoundTripper struct {
	exchanger authnlib.TokenExchanger
	next      http.RoundTripper
	static    http.RoundTripper
	audience  string
}

func (t *onBehalfOfRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	subject := OnBehalfOfFrom(req.Context())
	if subject == nil {
		return t.static.RoundTrip(req)
	}

	resp, err := t.exchanger.Exchange(req.Context(), authnlib.TokenExchangeRequest{
		Audiences: []string{t.audience},
		Namespace: subject.Namespace,
		Subject:   subject,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to exchange token on behalf of %s: %w", subject.Sub, err)
	}

	// RoundTrippers must not mutate the request they are given.
	req = utilnet.CloneRequest(req)
	req.Header.Set("X-Access-Token", "Bearer "+resp.Token)
	return t.next.RoundTrip(req)
}
