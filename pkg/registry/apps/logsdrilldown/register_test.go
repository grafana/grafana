package logsdrilldown

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientrest "k8s.io/client-go/rest"
	"k8s.io/kube-openapi/pkg/validation/spec"

	"github.com/grafana/grafana/apps/logsdrilldown/pkg/apis/logsdrilldown/v1alpha1"
	"github.com/grafana/grafana/apps/logsdrilldown/pkg/apis/logsdrilldown/v1beta1"
	"github.com/grafana/grafana/apps/logsdrilldown/pkg/apis/manifestdata"
	appsdkapiserver "github.com/grafana/grafana/pkg/apiserver/appsdk"
	"github.com/grafana/grafana/pkg/setting"
)

func TestKindsCoverTheManifest(t *testing.T) {
	var want []string
	for _, v := range manifestdata.LocalManifest().ManifestData.Versions {
		for _, k := range v.Kinds {
			want = append(want, v.Name+"/"+k.Kind)
		}
	}
	got := make([]string, 0, len(want))
	for _, k := range Kinds() {
		got = append(got, k.Version()+"/"+k.Kind())
	}
	assert.ElementsMatch(t, want, got)
}

// TestAppInstallerServesV3Types checks that the embedded API server installs
// the app from its v3 manifest and kinds.
func TestAppInstallerServesV3Types(t *testing.T) {
	installer, err := RegisterAppInstaller(setting.NewCfg(), nil)
	require.NoError(t, err)
	scheme := appsdkapiserver.NewDefaultScheme()
	require.NoError(t, installer.AddToScheme(scheme))
	require.NoError(t, installer.InitializeApp(clientrest.Config{}))
	_, err = installer.App()
	assert.ErrorIs(t, err, appsdkapiserver.ErrNoAppSDKApp, "the post-start hook has no runner to start")

	for gvk, want := range map[schema.GroupVersionKind]runtime.Object{
		v1alpha1.LogsDrilldownKind().GroupVersionKind():                                                     &v1alpha1.LogsDrilldown{},
		v1alpha1.LogsDrilldownDefaultsKind().GroupVersionKind():                                             &v1alpha1.LogsDrilldownDefaults{},
		v1beta1.LogsDrilldownDefaultColumnsKind().GroupVersionKind():                                        &v1beta1.LogsDrilldownDefaultColumns{},
		v1beta1.LogsDrilldownDefaultLabelsKind().GroupVersionKind():                                         &v1beta1.LogsDrilldownDefaultLabels{},
		{Group: v1beta1.APIGroup, Version: runtime.APIVersionInternal, Kind: "LogsDrilldownDefaultColumns"}: &v1beta1.LogsDrilldownDefaultColumns{},
	} {
		obj, err := scheme.New(gvk)
		require.NoError(t, err, gvk)
		assert.IsType(t, want, obj, gvk)
	}

	defs := installer.GetOpenAPIDefinitions(func(path string) spec.Ref { return spec.MustCreateRef("#/definitions/" + path) })
	assert.Contains(t, defs, "com.github.grafana.grafana.apps.logsdrilldown.pkg.apis.logsdrilldown.v1beta1.LogsDrilldownDefaultColumns")
}
