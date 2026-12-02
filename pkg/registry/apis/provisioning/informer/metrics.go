package informer

import (
	"sync"

	sdkmetrics "github.com/grafana/grafana-app-sdk/metrics"
	"github.com/grafana/grafana-app-sdk/operator"
	"github.com/prometheus/client_golang/prometheus"

	usresource "github.com/grafana/grafana/pkg/storage/unified/resource"
)

// metricsNamespace prefixes every collector this package builds, so the app-sdk's series stay findable alongside
// the rest of provisioning's.
const metricsNamespace = "grafana_provisioning"

// Metrics are the collectors a process's informers report on. Delivery is shared by every shape — bus, periodic and
// the apiserver-backed watch — so a kind keeps its series when its source changes.
type Metrics struct {
	Delivery *operator.InformerDeliveryMetrics
}

// NewMetrics builds the informers' collectors under this repository's prefix, registering as it builds. Building a
// second set on the same registry reuses the collectors already there rather than failing.
func NewMetrics(reg prometheus.Registerer) Metrics {
	// Unified storage embeds the write's timestamp in the resource version, which is what dates a change for the
	// delivery latency histograms and turns a version difference into a lag in seconds.
	return Metrics{Delivery: operator.NewInformerDeliveryMetrics(operator.InformerDeliveryMetricsConfig{
		MetricsConfig:       sdkmetrics.Config{Namespace: metricsNamespace},
		Registerer:          reg,
		ResourceVersionTime: usresource.ResourceVersionTime,
	})}
}

// NewFreshnessMetrics builds the read-freshness collectors, which only a bus-backed source reports on: an apiserver
// watch keeps a cache current, so there is no cross-replica read visibility to measure.
func NewFreshnessMetrics(reg prometheus.Registerer) *operator.FreshnessMetrics {
	return operator.NewFreshnessMetrics(operator.FreshnessMetricsConfig{
		MetricsConfig:       sdkmetrics.Config{Namespace: metricsNamespace},
		Registerer:          reg,
		ResourceVersionTime: usresource.ResourceVersionTime,
	})
}

// ControllerMetrics are the collectors shared by every controller's delta source in a process. They register on
// first Get, so a process that runs no controller registers nothing.
type ControllerMetrics struct {
	reg       prometheus.Registerer
	once      sync.Once
	metrics   Metrics
	freshness *operator.FreshnessMetrics
}

func NewControllerMetrics(reg prometheus.Registerer) *ControllerMetrics {
	return &ControllerMetrics{reg: reg}
}

func (m *ControllerMetrics) Get() (Metrics, *operator.FreshnessMetrics) {
	m.once.Do(func() {
		m.metrics = NewMetrics(m.reg)
		m.freshness = NewFreshnessMetrics(m.reg)
	})
	return m.metrics, m.freshness
}
