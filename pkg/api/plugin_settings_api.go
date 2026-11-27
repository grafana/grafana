package api

import (
	"context"
	"encoding/json"
	"net/http"
	"path"
	"strings"

	authnlib "github.com/grafana/authlib/authn"
	"github.com/open-feature/go-sdk/openfeature"

	pluginsv0alpha1 "github.com/grafana/grafana/apps/plugins/pkg/apis/plugins/v0alpha1"
	"github.com/grafana/grafana/apps/plugins/pkg/app/meta"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	legacyplugins "github.com/grafana/grafana/pkg/legacyapi/plugins"
	"github.com/grafana/grafana/pkg/router"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginaccesscontrol"
	"github.com/grafana/grafana/pkg/web"
)

// appSettingsAPIHandler serves the legacy settings, health, resources or proxy endpoint of an
// app plugin from the app settings API, when that API serves app plugin
// settings and appplugins.rewriteLegacyAPIs is enabled for the request. It
// writes nothing otherwise, or for other plugins, so the legacy handlers after
// it answer.
func (hs *HTTPServer) appSettingsAPIHandler(sub legacyplugins.Subresource) web.Handler {
	h := hs.appSettingsAPI()
	if h == nil || (sub == legacyplugins.Proxy && !startupFlag(featuremgmt.FlagApppluginsHandleProxyRequests)) {
		return func(*contextmodel.ReqContext) {}
	}
	return func(c *contextmodel.ReqContext) {
		ctx := c.Req.Context()
		if !rewriteLegacyAppAPIs(ctx) {
			return
		}
		pluginID := web.Params(c.Req)[":pluginId"]
		p, ok := hs.pluginStore.Plugin(ctx, pluginID)
		if !ok || !p.IsApp() {
			return
		}
		call := legacyplugins.Call{PluginID: pluginID, Subresource: sub}
		if sub == legacyplugins.Resources || sub == legacyplugins.Proxy {
			call.Path = web.Params(c.Req)["*"]
		}
		h.Serve(c.Resp, c.Req, hs.namespacer(c.GetOrgID()), call)
		if sub == legacyplugins.Settings && c.Req.Method == http.MethodPost && c.Resp.Status() == http.StatusOK {
			hs.pluginContextProvider.InvalidateSettingsCache(ctx, pluginID)
		}
	}
}

// appSettingsAPI answers requests from the app settings API, or is nil when
// the router does not serve app plugin settings. The API server serves the
// requests through the router, which serves the settings of every local app
// plugin.
func (hs *HTTPServer) appSettingsAPI() *legacyplugins.Handler {
	if !hs.appSettingsServedByAPI() {
		return nil
	}
	return &legacyplugins.Handler{
		API:                  http.HandlerFunc(hs.clientConfigProvider.DirectlyServeHTTP),
		SettingsWriteChecker: pluginaccesscontrol.NewSettingsWriteChecker(hs.AccessControl),
		SettingsWriteAPI: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			caller, err := identity.GetRequester(r.Context())
			if err != nil {
				http.Error(w, "Missing request identity", http.StatusUnauthorized)
				return
			}
			ctx := identity.WithOriginalIdentityUID(r.Context(), caller.GetUID())
			ctx = identity.WithServiceIdentityContext(ctx, caller.GetOrgID(), func(service *identity.StaticRequester) {
				service.Namespace = hs.namespacer(caller.GetOrgID())
				pluginID, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/apis/"), "/")
				service.AccessTokenClaims = &authnlib.Claims[authnlib.AccessTokenClaims]{Rest: authnlib.AccessTokenClaims{
					Permissions: []string{pluginID + "/app:get", pluginID + "/app:create", pluginID + "/app:update", pluginID + "/app:delete"},
				}}
				scope := pluginaccesscontrol.ScopeProvider.GetResourceScope(pluginID)
				service.Permissions = map[int64]map[string][]string{caller.GetOrgID(): {
					pluginaccesscontrol.ActionAppAccess: {scope},
					pluginaccesscontrol.ActionWrite:     {scope},
					pluginaccesscontrol.ActionInstall:   {},
				}}
			})
			hs.clientConfigProvider.DirectlyServeHTTP(w, r.WithContext(ctx))
		}),
		MetadataFallback: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			plugin, ok := hs.pluginStore.Plugin(r.Context(), path.Base(r.URL.Path))
			if !ok {
				http.Error(w, "Plugin not found", http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(&pluginsv0alpha1.Meta{
				Spec: meta.PluginStorePluginToMeta(plugin, hs.pluginAssets.ModuleHash(r.Context(), plugin)),
			})
		}),
		MetadataAPI: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			caller, err := identity.GetRequester(r.Context())
			if err != nil {
				http.Error(w, "Missing request identity", http.StatusUnauthorized)
				return
			}
			// Legacy plugin metadata reads do not require plugins.metas:read.
			ctx := identity.WithServiceIdentityContext(r.Context(), caller.GetOrgID(), func(service *identity.StaticRequester) {
				service.Namespace = hs.namespacer(caller.GetOrgID())
			})
			hs.clientConfigProvider.DirectlyServeHTTP(w, r.WithContext(ctx))
		}),
	}
}

func rewriteLegacyAppAPIs(ctx context.Context) bool {
	return openfeature.NewDefaultClient().Boolean(ctx, featuremgmt.FlagApppluginsRewriteLegacyAPIs, false, openfeature.EvaluationContextFromContext(ctx))
}

// appSettingsServedByAPI reports whether the router serves app plugin settings.
// Use the router's enablement rules, including the standalone target exclusion.
func (hs *HTTPServer) appSettingsServedByAPI() bool {
	return hs.clientConfigProvider != nil && router.MiddlewareEnabled(hs.Cfg, hs.Features) &&
		startupFlag(featuremgmt.FlagApppluginsRegisterAPIServer)
}

// startupFlag evaluates without request targeting, like the router at startup.
func startupFlag(flag string) bool {
	ctx := context.Background()
	return openfeature.NewDefaultClient().Boolean(ctx, flag, false, openfeature.EvaluationContextFromContext(ctx))
}
