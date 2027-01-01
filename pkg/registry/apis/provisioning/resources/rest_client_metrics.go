package resources

import (
	"context"

	"github.com/prometheus/client_golang/prometheus"
	clientmetrics "k8s.io/client-go/tools/metrics"
)

// RegisterRESTClientMetrics counts every request of the client-go clients in the process, by status
// code, method and host. client-go keeps only the first registration of a process, so call it only
// in a process that runs Git Sync alone: a standalone provisioning operator or the provisioning API
// server.
func RegisterRESTClientMetrics(reg prometheus.Registerer) {
	requests := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "grafana_provisioning_rest_client_requests_total",
		Help: "Requests of the client-go clients in a Git Sync process, by status code, method and host. The code is <error> when no response arrived.",
	}, []string{"code", "method", "host"})
	if err := reg.Register(requests); err != nil {
		return
	}
	clientmetrics.Register(clientmetrics.RegisterOpts{RequestResult: restClientResults{requests}})
}

type restClientResults struct {
	requests *prometheus.CounterVec
}

func (r restClientResults) Increment(_ context.Context, code, method, host string) {
	r.requests.WithLabelValues(code, method, host).Inc()
}
