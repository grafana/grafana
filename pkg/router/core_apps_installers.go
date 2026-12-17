package router

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/grafana/authlib/authn"
	"github.com/open-feature/go-sdk/openfeature"
	"k8s.io/client-go/rest"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/k8s"
	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-plugin-sdk-go/v3/auth"
	"github.com/grafana/grafana-plugin-sdk-go/v3/grafanaclient"
	"github.com/grafana/grafana-plugin-sdk-go/v3/plugin"
	"github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
	"github.com/grafana/grafana-plugin-sdk-go/v3/resourceclient"
	collectionsapp "github.com/grafana/grafana/apps/collections/pkg/app"
	collectionsmanifest "github.com/grafana/grafana/apps/collections/pkg/v3apis/manifestdata"
	preferencesapp "github.com/grafana/grafana/apps/preferences/pkg/app"
	preferencesmanifest "github.com/grafana/grafana/apps/preferences/pkg/v3apis/manifestdata"
	userstoragemanifest "github.com/grafana/grafana/apps/userstorage/pkg/v3apis/manifestdata"
	"github.com/grafana/grafana/pkg/apiserver/appsdk"
	v3 "github.com/grafana/grafana/pkg/plugins/backendplugin/v3"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/v3/appadapter"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/registry/apis/dashboard/home"
	prefsapi "github.com/grafana/grafana/pkg/registry/apis/preferences"
	"github.com/grafana/grafana/pkg/registry/apps/playlist"
	"github.com/grafana/grafana/pkg/services/accesscontrol/manifestroles"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginauth"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginauth/tokenexchange"
	pref "github.com/grafana/grafana/pkg/services/preference"
	"github.com/grafana/grafana/pkg/setting"
)

// CoreAppProviders returns the grafana-app-sdk core apps the router serves
// in-process. The v3 core apps are in v3CoreApps.
func CoreAppProviders(_ *setting.Cfg) []app.Provider {
	return []app.Provider{
		playlist.NewProvider(),
	}
}

// registerCoreAPIs reports whether the router serves the core apps' groups.
// Like settingsEnabled, it is evaluated through OpenFeature, so a remote
// provider can turn it on without a [feature_toggles] entry, and it is read
// once, at startup.
func registerCoreAPIs() bool {
	ctx := context.Background()
	return openfeature.NewDefaultClient().Boolean(ctx, featuremgmt.FlagRouterRegisterCoreAPIs, false, openfeature.TransactionContext(ctx))
}

// coreAppsFromInstallers builds a core app for each installer and for the
// v3CoreApps. They call Grafana's API like an external app plugin does: through
// the local token exchange, as the caller. An app that cannot be served is
// skipped with a warning, so one bad app does not leave the others unserved.
func coreAppsFromInstallers(ctx context.Context, installers []appsdk.AppInstaller, cfg *setting.Cfg, pluginAuth *pluginauth.Config) ([]CoreApp, error) {
	if !pluginAuth.LocalTokens() || pluginAuth.LocalAPIURL() == "" {
		return nil, fmt.Errorf("%s needs Grafana to sign plugin tokens itself, and a local API URL to reach", featuremgmt.FlagRouterRegisterCoreAPIs)
	}

	log := logging.FromContext(ctx)

	apps := make([]CoreApp, 0, len(installers))
	for _, installer := range installers {
		if installer == nil || installer.ManifestData() == nil {
			continue
		}
		var coreApp CoreApp
		var err error
		if v3Installer, ok := installer.(appadapter.V3Installer); ok {
			coreApp, err = newCoreAppFromHandlers(v3Installer.V3App(), cfg, pluginAuth)
		} else {
			coreApp, err = newCoreAppFromInstaller(installer, pluginAuth)
		}
		if err != nil {
			log.Warn("router: skipping core app installer", "group", installer.ManifestData().Group, "err", err)
			continue
		}
		apps = append(apps, coreApp)
	}
	for _, v3App := range v3CoreApps(cfg) {
		coreApp, err := newCoreAppFromHandlers(v3App, cfg, pluginAuth)
		if err != nil {
			log.Warn("router: skipping core app", "group", v3App.Manifest.ManifestData.Group, "err", err)
			continue
		}
		apps = append(apps, coreApp)
	}
	return apps, nil
}

// v3CoreApps are the core apps written with grafana-plugin-sdk-go/v3 handlers
// that have no installer: the embedded API server serves their groups itself.
// Installers of v3 apps implement appadapter.V3Installer instead.
func v3CoreApps(cfg *setting.Cfg) []appadapter.V3App {
	return []appadapter.V3App{
		// collections serves stars.
		{Manifest: collectionsmanifest.LocalManifest(), Handlers: collectionsapp.New},
		// preferences validates preferences and merges the caller's over the
		// configured defaults.
		{Manifest: preferencesmanifest.LocalManifest(), Handlers: func(api resourceclient.APIClient) (plugin.Handlers, error) {
			config, err := preferencesConfig(cfg)
			if err != nil {
				return plugin.Handlers{}, err
			}
			return preferencesapp.New(api, config)
		}},
		// userstorage serves per-user key/value storage. The router decides access
		// from the name, so the app has no code of its own.
		{Manifest: userstoragemanifest.LocalManifest()},
	}
}

// preferencesConfig is the preferences app's configuration: the defaults from
// cfg, and the themes Grafana has. The embedded API server's preferences
// builder has the same defaults, in the grafana-app-sdk types; the JSON of the
// two is the same.
func preferencesConfig(cfg *setting.Cfg) (*preferencesapp.Config, error) {
	raw, err := json.Marshal(prefsapi.DefaultSpec(cfg))
	if err != nil {
		return nil, err
	}
	config := &preferencesapp.Config{HomeDashboardName: home.DASHBOARD_NAME, IsValidTheme: pref.IsValidThemeID}
	if err := json.Unmarshal(raw, &config.Defaults); err != nil {
		return nil, fmt.Errorf("reading the default preferences: %w", err)
	}
	return config, nil
}

// coreAppPluginID names the identity a core app is called with, from its API
// group: playlist.grafana.app is grafana-playlist-app.
func coreAppPluginID(group string) string {
	name, _, _ := strings.Cut(group, ".")
	return "grafana-" + name + "-app"
}

// routerManifest is a copy of a generated manifest as the router serves it: the
// deprecated routes moved to the OpenAPI paths, as when it is loaded from JSON.
// The copy leaves the shared generated manifest as it is.
// The generated manifest may also be grafana-plugin-sdk-go/v3's, which has the
// same JSON form.
func routerManifest(generated any) (*app.ManifestData, error) {
	raw, err := json.Marshal(generated)
	if err != nil {
		return nil, err
	}
	manifest := &app.ManifestData{}
	if err := json.Unmarshal(raw, manifest); err != nil {
		return nil, err
	}
	definition.MigrateDeprecatedRoutes(manifest)
	return manifest, nil
}

// ownAccessActions are what a core app may do with the kinds of its own group.
// A list or watch needs get, as the router's authorizer checks.
var ownAccessActions = []app.KindPermissionAction{"get", "create", "update", "delete"}

// withOwnAccessKinds returns a copy of manifest that also requests access to
// the kinds of its own group. The local token exchange grants an app its own
// group only when that group is a plugin group (*.ext.grafana.app); a core
// app's group must be requested as an access kind, or its own reflectors are
// forbidden from listing its kinds. The copy is for issuing the app's token:
// the manifest the router serves is left as it is.
func withOwnAccessKinds(manifest *app.ManifestData) *app.ManifestData {
	out := *manifest
	perms := app.Permissions{}
	if manifest.ExtraPermissions != nil {
		perms.AccessKinds = slices.Clone(manifest.ExtraPermissions.AccessKinds)
		perms.DelegatedAccessKinds = slices.Clone(manifest.ExtraPermissions.DelegatedAccessKinds)
	}
	for _, resource := range slices.Sorted(maps.Values(manifestroles.ResourceNames(manifest))) {
		if slices.ContainsFunc(perms.AccessKinds, func(k app.KindPermission) bool {
			return k.Group == manifest.Group && k.Resource == resource
		}) {
			continue // the manifest asks for it itself
		}
		perms.AccessKinds = append(perms.AccessKinds, app.KindPermission{
			Group: manifest.Group, Resource: resource, Actions: slices.Clone(ownAccessActions),
		})
	}
	out.ExtraPermissions = &perms
	return &out
}

// tokenExchangeAudiences returns the audiences of a core app's API tokens: its
// own group, grafana, and the groups of the kinds it asks to access.
func tokenExchangeAudiences(manifest *app.ManifestData) []string {
	audiences := []string{manifest.Group, "grafana"}
	if manifest.ExtraPermissions != nil {
		for _, kinds := range [][]app.KindPermission{manifest.ExtraPermissions.AccessKinds, manifest.ExtraPermissions.DelegatedAccessKinds} {
			for _, kind := range kinds {
				if !slices.Contains(audiences, kind.Group) {
					audiences = append(audiences, kind.Group)
				}
			}
		}
	}
	return audiences
}

// newCoreAppFromInstaller initializes the installer's app-sdk app with
// credentials to call Grafana's API as the caller, and serves it from an
// in-process client. An app the embedded API server initialized first keeps
// that configuration.
func newCoreAppFromInstaller(installer appsdk.AppInstaller, pluginAuth *pluginauth.Config) (CoreApp, error) {
	manifest, err := routerManifest(installer.ManifestData())
	if err != nil {
		return CoreApp{}, err
	}
	pluginID := coreAppPluginID(manifest.Group)
	kubeConfig, err := coreAppKubeConfig(pluginID, manifest, pluginAuth)
	if err != nil {
		return CoreApp{}, err
	}
	if err := installer.InitializeApp(*kubeConfig); err != nil && !errors.Is(err, appsdk.ErrAppAlreadyInitialized) {
		return CoreApp{}, fmt.Errorf("%s: %w", pluginID, err)
	}
	a, err := installer.App()
	if err != nil {
		return CoreApp{}, fmt.Errorf("%s: %w", pluginID, err)
	}
	return serveCoreApp(pluginID, manifest, appadapter.Handlers(a))
}

// newCoreAppFromHandlers gives a v3 app a client for Grafana's API that acts
// as the caller, and serves its handlers from an in-process client.
func newCoreAppFromHandlers(a appadapter.V3App, cfg *setting.Cfg, pluginAuth *pluginauth.Config) (CoreApp, error) {
	manifest, err := routerManifest(a.Manifest.ManifestData)
	if err != nil {
		return CoreApp{}, err
	}
	pluginID := coreAppPluginID(manifest.Group)
	if a.Handlers == nil {
		return serveCoreApp(pluginID, manifest, plugin.Handlers{})
	}
	// The client a plugin process uses. Its tokens are signed in this process,
	// under the policy the local token exchange applies to a plugin process.
	policyManifest := withOwnAccessKinds(manifest)
	exchanger, err := v3.NewLocalPolicyExchanger(tokenexchange.PolicyFor(pluginID, cfg.ExtJWTAuth.Audiences, policyManifest))
	if err != nil {
		return CoreApp{}, fmt.Errorf("%s: %w", pluginID, err)
	}
	api, err := grafanaclient.New(
		grafanaclient.WithBaseURL(pluginAuth.LocalAPIURL()),
		grafanaclient.WithAudiences(tokenExchangeAudiences(policyManifest)...),
		grafanaclient.WithTokenExchanger(exchanger),
	)
	if err != nil {
		return CoreApp{}, fmt.Errorf("%s: %w", pluginID, err)
	}
	handlers, err := a.Handlers(api)
	if err != nil {
		return CoreApp{}, fmt.Errorf("%s: %w", pluginID, err)
	}
	return serveCoreApp(pluginID, manifest, handlers)
}

// coreAppKubeConfig issues the core app's access policy token, and returns
// the configuration that calls Grafana's API with it.
func coreAppKubeConfig(pluginID string, manifest *app.ManifestData, pluginAuth *pluginauth.Config) (*rest.Config, error) {
	policyManifest := withOwnAccessKinds(manifest)
	token, err := v3.IssueLocalAccessPolicyToken(pluginID, policyManifest)
	if err != nil {
		return nil, err
	}
	apiURL := pluginAuth.LocalAPIURL()
	kubeConfig, err := k8s.NewTokenExchangeRestConfig(
		k8s.TokenExchangeCredentials{Token: token, TokenExchangeURL: apiURL + pluginauth.TokenExchangePath},
		k8s.RemoteServiceTarget{Host: apiURL, Audiences: tokenExchangeAudiences(policyManifest)},
	)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pluginID, err)
	}
	return kubeConfig, nil
}

// serveCoreApp serves handlers from an in-process client that accepts the
// tokens Grafana issues for the app.
func serveCoreApp(pluginID string, manifest *app.ManifestData, handlers plugin.Handlers) (CoreApp, error) {
	keys, err := v3.LocalKeyRetriever()
	if err != nil {
		return CoreApp{}, err
	}
	opts := grpcplugin.ServiceOptions{PluginID: pluginID, Authentication: auth.Settings{
		Authenticator: authn.NewAccessTokenAuthenticator(authn.NewAccessTokenVerifier(
			authn.VerifierConfig{AllowedAudiences: []string{pluginID, manifest.Group}}, keys)),
	}}
	client, _, err := grpcplugin.NewInProcessClient(handlers, opts) // lives as long as the process
	if err != nil {
		return CoreApp{}, fmt.Errorf("%s: %w", pluginID, err)
	}
	return CoreApp{PluginID: pluginID, Manifest: manifest, Client: client}, nil
}
