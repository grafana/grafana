package nats

import (
	"context"
	"encoding/base64"
	"net/http"
	"testing"

	ghmock "github.com/migueleliasweb/go-github-mock/src/mock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/apis/provisioning/common"
	"github.com/grafana/grafana/pkg/tests/testinfra"
)

// TestIntegrationProvisioningNATS_ConnectionReconciledOverNATS proves the
// connection controller is driven by a live NATS notification: a created
// Connection is reconciled to healthy (WaitForHealthyConnection) with the
// re-list pushed to 10m, so the reconcile can only be the live ADDED
// notification.
func TestIntegrationProvisioningNATS_ConnectionReconciledOverNATS(t *testing.T) {
	helper := sharedHelper(t)
	privateKeyBase64 := base64.StdEncoding.EncodeToString([]byte(common.TestGithubPrivateKeyPEM))

	const connName = "nats-connection"
	conn := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "provisioning.grafana.app/v0alpha1",
		"kind":       "Connection",
		"metadata": map[string]any{
			"name":      connName,
			"namespace": "default",
		},
		"spec": map[string]any{
			"title": "NATS Test Connection",
			"type":  provisioning.GitHubRepositoryType,
			"github": map[string]any{
				"appID":          "12345",
				"installationID": "67890",
			},
		},
		"secure": map[string]any{
			"privateKey": map[string]any{
				"create": privateKeyBase64,
			},
		},
	}}

	created, err := helper.CreateGithubConnection(t, conn)
	require.NoError(t, err, "failed to create connection")
	t.Cleanup(func() {
		cleanupCtx := context.WithoutCancel(t.Context())
		_ = helper.Connections.Resource.Delete(cleanupCtx, created.GetName(), metav1.DeleteOptions{})
	})

	helper.WaitForHealthyConnection(t, created.GetName())
}

func TestIntegrationProvisioningNATS_SDKConnectionPilot(t *testing.T) {
	helper := common.RunGrafana(t, common.WithNATS(), func(opts *testinfra.GrafanaOpts) {
		opts.EnableFeatureToggles = append(opts.EnableFeatureToggles, featuremgmt.FlagAppPlatformSdkNatsInformers)
	})
	helper.GetEnv().GithubRepoFactory.Client = ghmock.NewMockedHTTPClient()

	scrape := func(collect *assert.CollectT) string {
		response := apis.DoRequest(helper.K8sTestHelper, apis.RequestParams{
			Method: http.MethodGet, Path: "/metrics", User: helper.Org1.Admin,
		}, &metav1.Status{})
		assert.Equal(collect, http.StatusOK, response.Response.StatusCode)
		return string(response.Body)
	}
	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		metrics := scrape(collect)
		assert.Contains(collect, metrics, `grafana_provisioning_informer_bus_ready_subscriptions{group="provisioning.grafana.app",kind="Connection",version="v0alpha1"} 1`)
		assert.Contains(collect, metrics, `grafana_provisioning_informer_list_attempts_total{group="provisioning.grafana.app",kind="Connection",outcome="success",version="v0alpha1"} 1`)
	}, liveDeliveryWait, liveDeliveryTick, "the SDK subscription and initial LIST must be ready before creating the connection")

	connection := helper.CreateNamedGithubConnection(t, "sdk-bus-connection")
	helper.WaitForHealthyConnection(t, connection.GetName())
	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		assert.Contains(collect, scrape(collect), `grafana_provisioning_informer_event_delivery_latency_seconds_count{group="provisioning.grafana.app",kind="Connection",source="live",version="v0alpha1"}`)
	}, liveDeliveryWait, liveDeliveryTick, "the SDK informer must record live NATS delivery latency")
}
