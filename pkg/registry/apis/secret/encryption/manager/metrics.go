package manager

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/grafana/grafana/pkg/infra/metrics"
	"github.com/grafana/grafana/pkg/infra/metrics/metricutil"
)

const (
	OpEncrypt = "encrypt"
	OpDecrypt = "decrypt"
	subsystem = "encryption_manager"
)

// TODO: Add timing metrics after the encryption module cleanup
var (
	opsCounter = metricutil.NewCounterVecStartingAtZero(
		prometheus.CounterOpts{
			Namespace: metrics.ExporterName,
			Subsystem: subsystem,
			Name:      "encryption_ops_total",
			Help:      "A counter for encryption operations",
		},
		[]string{"success", "operation"},
		map[string][]string{
			"success":   {"true", "false"},
			"operation": {OpEncrypt, OpDecrypt},
		},
	)
	cacheReadsCounter = newCacheReadsCounter()
	cacheReadsByID    = newCacheReadCounters(cacheReadsCounter, "byId")
	cacheReadsByLabel = newCacheReadCounters(cacheReadsCounter, "byLabel")
)

func newCacheReadsCounter() *prometheus.CounterVec {
	return prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metrics.ExporterName,
			Subsystem: subsystem,
			Name:      "encryption_cache_reads_total",
			Help:      "Encryption cache reads by lookup method and result. Entries removed before lookup count as absent.",
		},
		[]string{"hit", "method", "result"},
	)
}

type cacheReadCounters struct {
	hit, absent, expired, namespaceMismatch prometheus.Counter
}

// Bind only valid hit/result combinations and expose them before the first lookup.
func newCacheReadCounters(counter *prometheus.CounterVec, method string) *cacheReadCounters {
	return &cacheReadCounters{
		hit:               counter.WithLabelValues("true", method, "hit"),
		absent:            counter.WithLabelValues("false", method, "absent"),
		expired:           counter.WithLabelValues("false", method, "expired"),
		namespaceMismatch: counter.WithLabelValues("false", method, "namespace_mismatch"),
	}
}

func init() {
	prometheus.MustRegister(
		opsCounter,
		cacheReadsCounter,
	)
}
