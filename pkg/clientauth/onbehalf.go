package clientauth

import (
	"context"
	"net/http"

	authnlib "github.com/grafana/authlib/authn"
	"k8s.io/client-go/transport"
)

type onBehalfOfKey struct{}

// WithOnBehalfOf marks the requests made with ctx to be made as subject, through a transport from
// NewOnBehalfOfTransportWrapper. Every runner operator's REST clients use that transport, so a context
// carrying a subject must stay with the call that should act as them.
func WithOnBehalfOf(ctx context.Context, subject *authnlib.TokenExchangeSubject) context.Context {
	return context.WithValue(ctx, onBehalfOfKey{}, subject)
}

// OnBehalfOfFrom returns the subject WithOnBehalfOf attached to ctx, if any.
func OnBehalfOfFrom(ctx context.Context) *authnlib.TokenExchangeSubject {
	subject, _ := ctx.Value(onBehalfOfKey{}).(*authnlib.TokenExchangeSubject)
	return subject
}

// NewOnBehalfOfTransportWrapper behaves as NewStaticTokenExchangeTransportWrapper, except that a request
// made with WithOnBehalfOf exchanges for a token that authenticates as its subject.
func NewOnBehalfOfTransportWrapper(exchanger authnlib.TokenExchanger, audience, namespace string) transport.WrapperFunc {
	return func(rt http.RoundTripper) http.RoundTripper {
		t := newTokenExchangeRoundTripperWithStrategies(exchanger, rt, NewStaticNamespaceProvider(namespace), NewStaticAudienceProvider(audience))
		t.onBehalfOf = true
		return t
	}
}
