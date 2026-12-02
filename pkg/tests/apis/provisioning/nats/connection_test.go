package nats

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	ghmock "github.com/migueleliasweb/go-github-mock/src/mock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/apis/provisioning/common"
	"github.com/grafana/grafana/pkg/tests/testinfra"
)

// Both controllers reconcile a Connection created after startup. WithNATS puts
// the next LIST ten minutes out, and the SDK case also checks live delivery.
func TestIntegrationProvisioningNATS_ConnectionReconciledOverNATS(t *testing.T) {
	t.Run("legacy", func(t *testing.T) {
		reconcileConnection(t, sharedHelper(t), "nats-connection")
	})

	t.Run("sdk", func(t *testing.T) {
		helper := common.RunGrafana(t, common.WithNATS(), func(opts *testinfra.GrafanaOpts) {
			opts.EnableFeatureToggles = append(opts.EnableFeatureToggles, featuremgmt.FlagAppPlatformSdkNatsInformers)
		})
		helper.GetEnv().GithubRepoFactory.Client = ghmock.NewMockedHTTPClient()

		const (
			prefix   = "grafana_provisioning_informer_"
			ready    = prefix + `bus_ready_subscriptions{group="provisioning.grafana.app",kind="Connection",version="v0alpha1"}`
			requests = prefix + `list_requests_total{group="provisioning.grafana.app",kind="Connection",version="v0alpha1"}`
			failures = prefix + `list_errors_total{group="provisioning.grafana.app",kind="Connection",version="v0alpha1"}`
			keys     = prefix + `list_identity_projections_total{group="provisioning.grafana.app",kind="Connection",projection="keys",version="v0alpha1"}`
			adds     = prefix + `event_deliveries_total{action="add",group="provisioning.grafana.app",kind="Connection",source="live",version="v0alpha1"}`
			latency  = prefix + `event_delivery_latency_seconds_count{group="provisioning.grafana.app",kind="Connection",source="live",version="v0alpha1"}`
		)
		require.EventuallyWithT(t, func(collect *assert.CollectT) {
			samples := scrapeConnectionMetrics(helper, collect)
			assert.EqualValues(collect, 1, samples[ready])
			assert.EqualValues(collect, 1, samples[requests])
			assert.Contains(collect, samples, failures)
			assert.Zero(collect, samples[failures])
			assert.EqualValues(collect, 1, samples[keys], "the SDK must use unified storage's keys projection")
		}, liveDeliveryWait, liveDeliveryTick, "the SDK subscription and initial LIST must be ready before creating the connection")

		reconcileConnection(t, helper, "sdk-bus-connection")

		require.EventuallyWithT(t, func(collect *assert.CollectT) {
			samples := scrapeConnectionMetrics(helper, collect)
			assert.Positive(collect, samples[adds], "the SDK informer must deliver the live add")
			assert.Positive(collect, samples[latency], "the SDK informer must record live delivery latency")
			assert.EqualValues(collect, 1, samples[requests], "the live event must reconcile without another LIST")
		}, liveDeliveryWait, liveDeliveryTick)
	})
}

func reconcileConnection(t *testing.T, helper *common.ProvisioningTestHelper, name string) {
	t.Helper()
	created := helper.CreateNamedGithubConnection(t, name)
	helper.WaitForHealthyConnection(t, created.GetName())
}

func scrapeConnectionMetrics(helper *common.ProvisioningTestHelper, collect *assert.CollectT) map[string]float64 {
	response := apis.DoRequest(helper.K8sTestHelper, apis.RequestParams{
		Method: http.MethodGet, Path: "/metrics", User: helper.Org1.Admin,
	}, &metav1.Status{})
	assert.Equal(collect, http.StatusOK, response.Response.StatusCode)

	samples := make(map[string]float64)
	for line := range strings.Lines(string(response.Body)) {
		if !strings.HasPrefix(line, "grafana_provisioning_informer_") {
			continue
		}
		name, value, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		number, err := strconv.ParseFloat(value, 64)
		if assert.NoError(collect, err) {
			samples[name] = number
		}
	}
	return samples
}
