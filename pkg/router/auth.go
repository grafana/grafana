package router

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/grafana/authlib/types"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/authn"
	"github.com/grafana/grafana/pkg/util/errhttp"
)

// authenticate trusts Grafana middleware authentication and verifies tokens for standalone requests.
func (r *GrafanaRouter) authenticate(w http.ResponseWriter, req *http.Request) (*http.Request, identity.Requester) {
	info, _ := identity.GetRequester(req.Context())
	if info != nil {
		return req, info
	}

	ctx, span := routerTracer().Start(routerTraceContext(req), "router.authenticate")
	defer span.End()

	var err error
	errorType := "authentication_failure"
	switch token := requestAccessToken(req); {
	case token == "":
		err = apierrors.NewUnauthorized("missing access token")
		errorType = "missing_token"
	case r.authn == nil:
		err = apierrors.NewUnauthorized("token authenticator is not configured")
	default:
		if requestAuth, ok := r.authn.(authn.RequestTokenAuthenticator); ok {
			info, err = requestAuth.AuthenticateTokenForRequest(ctx, token, req)
		} else {
			info, err = r.authn.AuthenticateToken(ctx, token)
		}
		if err == nil && info == nil {
			err = apierrors.NewUnauthorized("token has no requester")
		}
		if apierrors.IsUnauthorized(err) {
			errorType = "invalid_token"
		}
	}
	if err != nil {
		if errors.Is(context.Cause(req.Context()), errRouterShuttingDown) {
			serveShuttingDown(w, req)
			return nil, nil
		}
		setRoute(req, routeUnauthenticated)
		span.SetAttributes(semconv.ErrorTypeKey.String(errorType))
		span.SetStatus(codes.Error, "")
		_ = errhttp.Write(ctx, err, w)
		return nil, nil
	}

	setCaller(req, info)
	// Not ctx: its span has ended, and must not parent the rest of the request.
	return req.WithContext(identity.WithRequester(req.Context(), info)), info
}

// requestAccessToken returns the token a standalone request authenticates with: X-Access-Token,
// which the gateway sets, or else an Authorization bearer token, which is all a client such as a
// kubeconfig can send. The authenticator verifies either one the same way.
func requestAccessToken(req *http.Request) string {
	if token := req.Header.Get(accessTokenHeader); token != "" {
		return token
	}
	scheme, token, ok := strings.Cut(req.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}

// TokenAuthentication changes how the standalone router authenticates a token. An edition uses it
// to accept a credential it turns into a signed access token first, such as a Grafana Cloud access
// policy token. It wraps next, the router's own authenticator, which verifies signed access tokens;
// the requester it returns is what backends get credentials from (setRequesterCredentials).
type TokenAuthentication interface {
	WrapTokenAuthenticator(next authn.RequestTokenAuthenticator) authn.TokenAuthenticator
}

// WrapTokenAuthenticator replaces the standalone router's token authenticator with the one auth
// wraps around it. Call it before the router serves. A router without one, as inside Grafana,
// where Grafana's middleware authenticates requests, is left unchanged, as it is for a nil auth.
func (r *GrafanaRouter) WrapTokenAuthenticator(auth TokenAuthentication) {
	if auth == nil || r.authn == nil {
		return
	}
	next, ok := r.authn.(authn.RequestTokenAuthenticator)
	if !ok {
		next = requestTokenAuthenticator{r.authn}
	}
	r.authn = auth.WrapTokenAuthenticator(next)
}

// requestTokenAuthenticator adapts a TokenAuthenticator that ignores the request.
type requestTokenAuthenticator struct {
	authn.TokenAuthenticator
}

func (a requestTokenAuthenticator) AuthenticateTokenForRequest(ctx context.Context, token string, _ *http.Request) (identity.Requester, error) {
	return a.AuthenticateToken(ctx, token)
}

// authorizeNamespace refuses a request for ns, the namespace its path names,
// when its requester may not use it, before any backend sees it: Grafana admins may name any
// namespace, and everyone else only their own, or any with "*". Backends
// still authorize everything else.
func authorizeNamespace(w http.ResponseWriter, req *http.Request, ns string) bool {
	if ns == "" {
		return true
	}

	ctx := req.Context()
	requester, err := identity.GetRequester(ctx)
	if err != nil || requester == nil {
		setRoute(req, routeUnauthenticated)
		_ = errhttp.Write(ctx, apierrors.NewUnauthorized("missing requester"), w)
		return false
	}

	if requester.GetIsGrafanaAdmin() || types.NamespaceMatches(requester.GetNamespace(), ns) {
		return true
	}
	setRoute(req, routeForbidden)
	_ = errhttp.Write(req.Context(), apierrors.NewForbidden(
		schema.GroupResource{}, "",
		fmt.Errorf("the requester's namespace is not %q", ns),
	), w)
	return false
}
