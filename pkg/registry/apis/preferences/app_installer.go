package preferences

import (
	"github.com/grafana/grafana-plugin-sdk-go/v3/plugin"
	"github.com/grafana/grafana-plugin-sdk-go/v3/resource"
	"github.com/grafana/grafana-plugin-sdk-go/v3/resourceclient"

	"github.com/grafana/grafana/apps/preferences/pkg/apis/manifestdata"
	prefsv1 "github.com/grafana/grafana/apps/preferences/pkg/apis/preferences/v1"
	prefsv1alpha1 "github.com/grafana/grafana/apps/preferences/pkg/apis/preferences/v1alpha1"
	preferencesapp "github.com/grafana/grafana/apps/preferences/pkg/app"
	"github.com/grafana/grafana/pkg/apiserver/appsdk"
	"github.com/grafana/grafana/pkg/registry/apis/dashboard/home"
	pref "github.com/grafana/grafana/pkg/services/preference"
	"github.com/grafana/grafana/pkg/setting"
)

// NewAppInstaller returns the installer of the preferences core app, with the
// defaults it merges and the themes it accepts taken from cfg. Without that
// config the app has no defaults to merge, and accepts any theme.
func NewAppInstaller(cfg *setting.Cfg) (appsdk.PluginHandlersInstaller, error) {
	config := &preferencesapp.Config{
		Defaults:          DefaultSpec(cfg),
		HomeDashboardName: home.DASHBOARD_NAME,
		IsValidTheme:      pref.IsValidThemeID,
	}
	kinds := []resource.Kind{prefsv1.PreferencesKind(), prefsv1alpha1.PreferencesKind()}
	installer, err := appsdk.NewV3AppInstaller(manifestdata.Group(), kinds, func(api resourceclient.APIClient) (plugin.Handlers, error) {
		return preferencesapp.New(api, config)
	})
	if err != nil {
		return nil, err
	}
	return installer, nil
}
