package apis

import (
	"fmt"
	"net/http"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/version"
	"k8s.io/client-go/kubernetes"

	datasource "github.com/grafana/grafana/pkg/apis/datasource/v0alpha1"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/tests/testsuite"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

func TestIntegrationOpenAPIs(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	h := NewK8sTestHelper(t, testinfra.GrafanaOpts{
		AppModeProduction:           false, // required for experimental APIs
		RBACSingleOrganization:      true,  // required for the Users API
		EnableGlobalSearch:          true,  // the search that spans resource types
		EnableGlobalHybridSearch:    true,
		EnableAnnotationAppPlatform: true,
		EnableFeatureToggles: []string{
			featuremgmt.FlagQueryService,                         // Query Library
			featuremgmt.FlagGrafanaAPIServerWithExperimentalAPIs, // library panels in v0
			featuremgmt.FlagQueryServiceWithConnections,
			featuremgmt.FlagDatasourceUseNewCRUDAPIs,
			featuremgmt.FlagDatasourcesApiServerEnableResourceEndpoint,
			// featuremgmt.FlagDatasourcesQueryTypes,
			featuremgmt.FlagDatasourcesLoadOpenAPI,
			featuremgmt.FlagKubernetesCorrelations,
			featuremgmt.FlagKubernetesLogsDrilldown,
			featuremgmt.FlagKubernetesTeamsApi,
			featuremgmt.FlagKubernetesUsersApi,
			featuremgmt.FlagAuthzUserPermissions,
			featuremgmt.FlagKubernetesServiceAccountsApi,
			featuremgmt.FlagKubernetesServiceAccountTokensApi,
			featuremgmt.FlagDatasourcesApiServerEnableHealthEndpoint,
			featuremgmt.FlagGrafanaDashboardGlobalVariables,
			featuremgmt.FlagGrafanaDashboardPreferences,
			featuremgmt.FlagDashboardNotebooks,
			featuremgmt.FlagProvisioningV1Beta2API,
		},
	})

	t.Run("check valid version response", func(t *testing.T) {
		client, err := kubernetes.NewForConfig(h.NewAdminRestConfig())
		require.NoError(t, err)

		info, err := client.ServerVersion()
		require.NoError(t, err)
		require.Equal(t, runtime.Version(), info.GoVersion)
		require.Equal(t, "1", info.Major)
		require.Equal(t, "37", info.Minor)

		// Make sure the gitVersion is parsable
		v, err := version.Parse(info.GitVersion)
		require.NoError(t, err)
		require.Equal(t, info.Major, fmt.Sprintf("%d", v.Major()))
		require.Equal(t, info.Minor, fmt.Sprintf("%d", v.Minor()))

		// Check the v3 path resolves properly
		// NOTE: fetching the v2 schema sometimes returns a 503 in our test infrastructure
		// Removing the explicit `OneOf` properties from InlineSecureValue in:
		// https://github.com/grafana/grafana/blob/main/pkg/apimachinery/apis/common/v0alpha1/secure_values.go#L78
		// will consistently support V2, however kubectl and everything else continues to work
		disco := h.NewDiscoveryClient()
		paths, err := disco.OpenAPIV3().Paths()

		require.NoError(t, err, "requesting OpenAPI v3")
		require.NotEmpty(t, paths, "has registered paths")
	})

	t.Run("query service version discovery accepts both groups", func(t *testing.T) {
		for _, group := range []string{datasource.GROUP, "query.grafana.app"} {
			res := DoRequest(h, RequestParams{
				User: h.Org1.Admin,
				Path: "/apis/" + group + "/" + datasource.VERSION,
			}, &metav1.APIResourceList{})
			require.Equal(t, http.StatusOK, res.Response.StatusCode, string(res.Body))
			require.Equal(t, datasource.SchemeGroupVersion.String(), res.Result.GroupVersion)
		}
	})

	dir := "openapi_snapshots"

	var groups = []schema.GroupVersion{{
		Group:   "dashboard.grafana.app",
		Version: "v0alpha1",
	}, {
		Group:   "dashboard.grafana.app",
		Version: "v1beta1",
	}, {
		Group:   "dashboard.grafana.app",
		Version: "v2alpha1",
	}, {
		Group:   "dashboard.grafana.app",
		Version: "v2beta1",
	}, {
		Group:   "dashboard.grafana.app",
		Version: "v2",
	}, {
		Group:   "folder.grafana.app",
		Version: "v1beta1",
	}, {
		Group:   "folder.grafana.app",
		Version: "v1",
	}, {
		Group:   "provisioning.grafana.app",
		Version: "v0alpha1",
	}, {
		Group:   "provisioning.grafana.app",
		Version: "v1beta1",
	}, {
		Group:   "provisioning.grafana.app",
		Version: "v1beta2",
	}, {
		Group:   "iam.grafana.app",
		Version: "v0alpha1",
	}, {
		Group:   "datasource.grafana.app",
		Version: "v0alpha1",
	}, {
		Group:   "advisor.grafana.app",
		Version: "v0alpha1",
	}, {
		Group:   "playlist.grafana.app",
		Version: "v0alpha1",
	}, {
		Group:   "playlist.grafana.app",
		Version: "v1",
	}, {
		Group:   "preferences.grafana.app",
		Version: "v1alpha1",
	}, {
		Group:   "preferences.grafana.app",
		Version: "v1",
	}, {
		Group:   "collections.grafana.app",
		Version: "v1alpha1",
	}, {
		Group:   "notifications.alerting.grafana.app",
		Version: "v0alpha1",
	}, {
		Group:   "notifications.alerting.grafana.app",
		Version: "v1beta1",
	}, {
		Group:   "rules.alerting.grafana.app",
		Version: "v0alpha1",
	}, {
		Group:   "rules.alerting.grafana.app",
		Version: "v1beta1",
	}, {
		Group:   "historian.alerting.grafana.app",
		Version: "v0alpha1",
	}, {
		Group:   "correlations.grafana.app",
		Version: "v0alpha1",
	}, {
		Group:   "shorturl.grafana.app",
		Version: "v1beta1",
	}, {
		Group:   "grafana-testdata-datasource.datasource.grafana.app",
		Version: "v0alpha1",
	}, {
		Group:   "logsdrilldown.grafana.app",
		Version: "v1beta1",
	}, {
		Group:   "quotas.grafana.app",
		Version: "v0alpha1",
	}, {
		Group:   "plugins.grafana.app",
		Version: "v0alpha1",
	}, {
		Group:   "search.grafana.app",
		Version: "v0alpha1",
	}, {
		Group:   "annotation.grafana.app",
		Version: "v0alpha1",
	}, {
		Group:   "annotation.grafana.app",
		Version: "v1beta1",
	}}
	for _, gv := range groups {
		VerifyOpenAPISnapshots(t, dir, gv, h)
	}
}
