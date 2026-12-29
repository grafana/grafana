package appsettings

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
)

func TestSubresourceMetricsRegistersWithEachRegistry(t *testing.T) {
	// The metrics are shared by the package's tests.
	appSubresourceRequests.Reset()
	appSubresourceRequestDuration.Reset()
	first, second := prometheus.NewRegistry(), prometheus.NewRegistry()
	registerSubresourceMetrics(first)
	registerSubresourceMetrics(second)
	registerSubresourceMetrics(first)
	newSubresourceMetric("resources", "metrics-test-app").Record()

	for _, reg := range []*prometheus.Registry{first, second} {
		count, err := testutil.GatherAndCount(reg,
			"grafana_app_apiserver_subresource_requests_total",
			"grafana_app_apiserver_subresource_request_duration_seconds")
		require.NoError(t, err)
		require.Equal(t, 2, count)
	}
}
