package provisioning

import (
	"github.com/prometheus/client_golang/prometheus"

	informer "github.com/grafana/grafana/pkg/registry/apis/provisioning/informer"
)

// InformerMetrics are shared with the provisioning operators, which run the
// same controllers outside Grafana.
type InformerMetrics struct {
	*informer.ControllerMetrics
}

func ProvideInformerMetrics(reg prometheus.Registerer) *InformerMetrics {
	return &InformerMetrics{informer.NewControllerMetrics(reg)}
}
