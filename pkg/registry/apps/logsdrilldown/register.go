package logsdrilldown

import (
	"k8s.io/apiserver/pkg/authorization/authorizer"
	restclient "k8s.io/client-go/rest"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/grafana/grafana/apps/logsdrilldown/pkg/apis"
	logsdrilldownv1alpha1 "github.com/grafana/grafana/apps/logsdrilldown/pkg/apis/logsdrilldown/v1alpha1"
	logsdrilldownv1beta1 "github.com/grafana/grafana/apps/logsdrilldown/pkg/apis/logsdrilldown/v1beta1"
	v3manifestdata "github.com/grafana/grafana/apps/logsdrilldown/pkg/v3apis/manifestdata"
	appsdkapiserver "github.com/grafana/grafana/pkg/apiserver/appsdk"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/v3/appadapter"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
)

var (
	_ appsdkapiserver.AppInstaller = (*LogsDrilldownAppInstaller)(nil)
	_ appadapter.V3Installer       = (*LogsDrilldownAppInstaller)(nil)
)

type LogsDrilldownAppInstaller struct {
	appsdkapiserver.AppInstaller
	cfg *setting.Cfg
}

func (l *LogsDrilldownAppInstaller) GetAuthorizer() authorizer.Authorizer {
	return GetAuthorizer()
}

// V3App is the logs drilldown app for grafana-plugin-sdk-go/v3. Its kinds need
// no code of their own, so it is the manifest alone.
func (l *LogsDrilldownAppInstaller) V3App() appadapter.V3App {
	return appadapter.V3App{Manifest: v3manifestdata.LocalManifest()}
}

func RegisterAppInstaller(
	cfg *setting.Cfg,
	features featuremgmt.FeatureToggles,
) (*LogsDrilldownAppInstaller, error) {
	installer := &LogsDrilldownAppInstaller{
		cfg: cfg,
	}
	kinds := []resource.Kind{
		logsdrilldownv1alpha1.LogsDrilldownKind(),
		logsdrilldownv1alpha1.LogsDrilldownDefaultsKind(),
		logsdrilldownv1beta1.LogsDrilldownDefaultColumnsKind(),
		logsdrilldownv1beta1.LogsDrilldownDefaultLabelsKind(),
	}
	provider := appadapter.NewProvider(apis.LocalManifest(), nil, installer.V3App(), kinds)

	appConfig := app.Config{
		KubeConfig:   restclient.Config{}, // this will be overridden by the installer's InitializeApp method
		ManifestData: *apis.LocalManifest().ManifestData,
	}
	i, err := appsdkapiserver.NewDefaultAppInstaller(provider, appConfig, apis.NewGoTypeAssociator())
	if err != nil {
		return nil, err
	}
	installer.AppInstaller = i

	return installer, nil
}
