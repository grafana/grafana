package sdk

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/resourcewatch"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/apis/provisioning/common"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/tests/testsuite"
)

func TestMain(m *testing.M) { testsuite.Run(m) }

// Run in its own test process so the SDK and legacy Grafana instances have
// independent SQL stores and OpenFeature providers.
func TestIntegrationProvisioningNATSSDK_ConnectionReconciledOverNATS(t *testing.T) {
	helper := common.RunGrafana(t, common.WithNATS(), func(opts *testinfra.GrafanaOpts) {
		opts.EnableFeatureToggles = append(opts.EnableFeatureToggles, featuremgmt.FlagAppPlatformSdkNatsInformers)
	})
	env := helper.GetEnv()
	nc := testinfra.ConnectNATS(t, &env)
	subject := resourcewatch.Subject(provisioning.ConnectionResourceInfo.GroupVersionResource(), helper.Namespace)
	// A probe for a key absent from storage can only reach the controller via
	// NATS. The controller starts its workers after the initial LIST.
	probe, err := proto.Marshal(&resourcepb.WatchNotification{
		Type: resourcepb.WatchNotification_MODIFIED, Namespace: helper.Namespace, Name: "sdk-bus-readiness-probe",
		ResourceVersion: resource.ToSnowflakeRV(time.Now().Add(time.Minute).UnixMicro()),
	})
	require.NoError(t, err)
	var before map[string]float64
	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		if assert.NoError(collect, nc.Publish(subject, probe)) {
			before = scrapeConnectionSources(t, helper)
			assert.Positive(collect, before["live"], "the SDK must process the live readiness probe")
		}
	}, common.WaitTimeoutDefault, common.WaitIntervalDefault)

	created := helper.CreateNamedGithubConnection(t, "sdk-bus-connection")
	helper.WaitForHealthyConnection(t, created.GetName())
	after := scrapeConnectionSources(t, helper)
	assert.Greater(t, after["live"], before["live"], "the Connection must be processed from a live notification")
	assert.Equal(t, before["initial"], after["initial"])
	assert.Equal(t, before["relist"], after["relist"], "a catch-up LIST must not account for the successful reconcile")
}

func scrapeConnectionSources(t *testing.T, helper *common.ProvisioningTestHelper) map[string]float64 {
	t.Helper()
	rsp := apis.DoRequest(helper.K8sTestHelper, apis.RequestParams{
		Method: http.MethodGet, Path: "/metrics", User: helper.Org1.Admin,
	}, &metav1.Status{})
	require.Equal(t, http.StatusOK, rsp.Response.StatusCode)
	const prefix = `grafana_provisioning_events_processed_total{resource="connections",source="`
	counts := make(map[string]float64)
	for line := range strings.Lines(string(rsp.Body)) {
		labelsAndValue, ok := strings.CutPrefix(line, prefix)
		if !ok {
			continue
		}
		source, value, ok := strings.Cut(labelsAndValue, `"} `)
		require.True(t, ok)
		count, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		require.NoError(t, err)
		counts[source] = count
	}
	return counts
}
