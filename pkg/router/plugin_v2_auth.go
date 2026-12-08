package router

import (
	"context"
	"errors"
	"fmt"

	authnlib "github.com/grafana/authlib/authn"
	authlib "github.com/grafana/authlib/types"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/clientmiddleware"
)

const accessTokenHeader = clientmiddleware.AccessTokenHeaderName

// newV2AuthenticationMiddleware authenticates v2 calls to a plugin the way
// v3 calls are (see v3.WithAuthentication): each request carries an access
// token exchanged for the caller, with the plugin ID as its audience, scoped to
// the request's namespace. Missing caller credentials fail the request, except
// for Grafana's own service identity, which uses the service token. A nil
// exchanger leaves requests unauthenticated, as for v3.
//
// Both the cloud loader and the local (single-tenant) loader use it. In the
// local loader it wraps Grafana's plugin client, whose core middleware then
// keeps the token as the request's only identity (see
// clientmiddleware.WithExchangedAccessToken).
func newV2AuthenticationMiddleware(pluginID string, exchanger authnlib.TokenExchanger) backend.HandlerMiddleware {
	return backend.HandlerMiddlewareFunc(func(next backend.Handler) backend.Handler {
		if exchanger == nil {
			return next
		}
		return &v2AuthenticationHandler{
			BaseHandler: backend.NewBaseHandler(next),
			pluginID:    pluginID,
			exchanger:   exchanger,
		}
	})
}

type v2AuthenticationHandler struct {
	backend.BaseHandler
	pluginID  string
	exchanger authnlib.TokenExchanger
}

func (h *v2AuthenticationHandler) CheckHealth(ctx context.Context, req *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
	if req != nil {
		var err error
		if ctx, err = h.authenticate(ctx, req.PluginContext.Namespace, req); err != nil {
			return nil, err
		}
	}
	return h.BaseHandler.CheckHealth(ctx, req)
}

func (h *v2AuthenticationHandler) CallResource(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	if req != nil {
		var err error
		if ctx, err = h.authenticate(ctx, req.PluginContext.Namespace, req); err != nil {
			return err
		}
	}
	return h.BaseHandler.CallResource(ctx, req, sender)
}

// audiences returns the API group being requested, from the request info in
// ctx, and the plugin ID when it differs: a plugin accepts tokens for either.
func audiences(ctx context.Context, pluginID string) []string {
	if info, ok := request.RequestInfoFrom(ctx); ok && info.APIGroup != "" && info.APIGroup != pluginID {
		return []string{info.APIGroup, pluginID}
	}
	return []string{pluginID}
}

// authenticate sets the exchanged token on the request's headers, replacing any
// the caller sent. The returned context is marked (see
// clientmiddleware.WithExchangedAccessToken), so the plugin client middleware
// below keeps the token as the request's only identity: in single-tenant
// Grafana, the client's ForwardID middleware would otherwise also send the
// caller's ID token.
func (h *v2AuthenticationHandler) authenticate(ctx context.Context, namespace string, req backend.ForwardHTTPHeaders) (context.Context, error) {
	caller, ok := authlib.AuthInfoFrom(ctx)
	if !ok || caller == nil {
		return ctx, errors.New("plugin token exchange: caller auth info is required")
	}
	// An empty subject token requests Grafana's own service token.
	subjectToken := ""
	if !identity.IsServiceIdentity(ctx) {
		// Prefer the access token to preserve an existing delegation chain.
		subjectToken = caller.GetAccessToken()
		if subjectToken == "" {
			subjectToken = caller.GetIDToken()
		}
		if subjectToken == "" {
			return ctx, errors.New("plugin token exchange: caller access or ID token is required")
		}
	}
	if caller.GetNamespace() == "" {
		return ctx, errors.New("plugin token exchange: caller namespace is required")
	}
	if namespace == "" {
		namespace = caller.GetNamespace()
	} else if !authlib.NamespaceMatches(caller.GetNamespace(), namespace) {
		return ctx, errors.New("plugin token exchange: caller namespace does not cover the requested namespace")
	}
	rsp, err := h.exchanger.Exchange(ctx, authnlib.TokenExchangeRequest{
		Namespace:    namespace,
		Audiences:    audiences(ctx, h.pluginID),
		SubjectToken: subjectToken,
	})
	if err != nil {
		return ctx, fmt.Errorf("plugin token exchange: %w", err)
	}
	if rsp == nil || rsp.Token == "" {
		return ctx, errors.New("plugin token exchange: empty access token")
	}
	req.SetHTTPHeader(accessTokenHeader, rsp.Token)

	return clientmiddleware.WithExchangedAccessToken(ctx), nil
}

// settingsClient wraps a plugin's v2 client for the settings API in
// middleware. A frontend-only app has no client, and gets one that answers
// every call as not implemented.
func settingsClient(client plugins.Client, middleware []backend.HandlerMiddleware) (plugins.Client, error) {
	if client == nil {
		// Frontend-only apps can serve settings and proxy routes without a v2 backend.
		client = &backend.Handlers{
			CheckHealthHandler: backend.CheckHealthHandlerFunc(func(context.Context, *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
				return nil, plugins.ErrMethodNotImplemented
			}),
			CallResourceHandler: backend.CallResourceHandlerFunc(func(context.Context, *backend.CallResourceRequest, backend.CallResourceResponseSender) error {
				return plugins.ErrMethodNotImplemented
			}),
		}
	}
	return backend.HandlerFromMiddlewares(client, middleware...)
}
