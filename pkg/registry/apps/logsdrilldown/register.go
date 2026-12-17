package logsdrilldown

import (
	"k8s.io/apiserver/pkg/authorization/authorizer"

	v3resource "github.com/grafana/grafana-plugin-sdk-go/v3/resource"

	"github.com/grafana/grafana/apps/logsdrilldown/pkg/apis/logsdrilldown/v1alpha1"
	"github.com/grafana/grafana/apps/logsdrilldown/pkg/apis/logsdrilldown/v1beta1"
	"github.com/grafana/grafana/apps/logsdrilldown/pkg/apis/manifestdata"
	appsdkapiserver "github.com/grafana/grafana/pkg/apiserver/appsdk"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
)

var (
	_ appsdkapiserver.AppInstaller = (*LogsDrilldownAppInstaller)(nil)
)

type LogsDrilldownAppInstaller struct {
	appsdkapiserver.AppInstaller
	cfg *setting.Cfg
}

func (l *LogsDrilldownAppInstaller) GetAuthorizer() authorizer.Authorizer {
	return GetAuthorizer()
}

// Kinds returns the app's kinds in every version its manifest lists.
func Kinds() []v3resource.Kind {
	return []v3resource.Kind{
		v1alpha1.LogsDrilldownKind(),
		v1alpha1.LogsDrilldownDefaultsKind(),
		v1beta1.LogsDrilldownDefaultColumnsKind(),
		v1beta1.LogsDrilldownDefaultLabelsKind(),
	}
}

// RegisterAppInstaller installs the app from its grafana-plugin-sdk-go/v3
// manifest and kinds. The app has no handlers: the embedded API server stores
// its kinds.
func RegisterAppInstaller(
	cfg *setting.Cfg,
	features featuremgmt.FeatureToggles,
) (*LogsDrilldownAppInstaller, error) {
	i, err := appsdkapiserver.NewV3AppInstaller(manifestdata.LocalManifest(), Kinds(), nil)
	if err != nil {
		return nil, err
	}
	return &LogsDrilldownAppInstaller{AppInstaller: i, cfg: cfg}, nil
}
