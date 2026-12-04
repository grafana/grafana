package nats

import (
	"testing"

	ghmock "github.com/migueleliasweb/go-github-mock/src/mock"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/tests/apis/provisioning/common"
	"github.com/grafana/grafana/pkg/tests/testinfra"
)

// Both controllers reconcile a Connection created after startup. WithNATS puts
// the next periodic LIST ten minutes out.
func TestIntegrationProvisioningNATS_ConnectionReconciledOverNATS(t *testing.T) {
	t.Run("legacy", func(t *testing.T) {
		reconcileConnection(t, sharedHelper(t), "nats-connection")
	})

	t.Run("sdk", func(t *testing.T) {
		helper := common.RunGrafana(t, common.WithNATS(), func(opts *testinfra.GrafanaOpts) {
			opts.EnableFeatureToggles = append(opts.EnableFeatureToggles, featuremgmt.FlagAppPlatformSdkNatsInformers)
		})
		helper.GetEnv().GithubRepoFactory.Client = ghmock.NewMockedHTTPClient()

		// Workers start after the SDK's initial LIST. Once they reconcile the
		// first Connection, the second is created after that LIST has completed.
		reconcileConnection(t, helper, "sdk-bus-warmup")
		reconcileConnection(t, helper, "sdk-bus-connection")
	})
}

func reconcileConnection(t *testing.T, helper *common.ProvisioningTestHelper, name string) {
	t.Helper()
	created := helper.CreateNamedGithubConnection(t, name)
	helper.WaitForHealthyConnection(t, created.GetName())
}
