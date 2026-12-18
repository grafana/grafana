package metrics

import (
	"errors"

	"github.com/prometheus/client_golang/prometheus"
)

const (
	namespace = "advisor_app"
)

// Values of the reason label on MongoDBVersionQueryErrorsTotal.
const (
	MongoDBVersionReasonQueryFailed = "query_failed"
	MongoDBVersionReasonUnparseable = "unparseable"
	// The data source's configuration prevents the query, so it isn't attempted or fails by design.
	MongoDBVersionReasonUnsupported = "unsupported"
)

var (
	// CheckProcessingTotal counts check processing outcomes by operation, status, and check_type.
	CheckProcessingTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "check_processing_total",
			Help:      "Total number of check processing operations by operation, status, and check type",
		},
		[]string{"operation", "status", "check_type"},
	)

	// CheckProcessingDurationSeconds is the duration of check processing operations.
	CheckProcessingDurationSeconds = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "check_processing_duration_seconds",
			Help:      "Duration of check processing operations in seconds",
			Buckets:   prometheus.DefBuckets,
		},
		[]string{"operation", "check_type"},
	)

	// CheckRegistrationTotal counts register check types endpoint outcomes.
	CheckRegistrationTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "check_registration_total",
			Help:      "Total number of check type registration operations",
		},
		[]string{"status"},
	)

	// OrgIDErrorsTotal counts errors resolving org ID from namespace.
	OrgIDErrorsTotal = prometheus.NewCounter(
		prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "org_id_errors_total",
			Help:      "Total number of errors resolving org ID from namespace",
		},
	)

	// StepPanicsTotal counts panics recovered in step execution.
	StepPanicsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "step_panics_total",
			Help:      "Total number of panics recovered in check step execution",
		},
		[]string{"step_id"},
	)

	// CheckItemsTotal counts the items analyzed by successfully processed checks, by check type.
	CheckItemsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "check_items_total",
			Help:      "Total number of items analyzed by successfully processed checks, by check type",
		},
		[]string{"check_type"},
	)

	// CheckFailuresTotal counts the failures reported by successfully processed checks, by check type and step.
	CheckFailuresTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "check_failures_total",
			Help:      "Total number of failures reported by successfully processed checks, by check type and step",
		},
		[]string{"check_type", "step_id"},
	)

	// MongoDBVersionQueryErrorsTotal counts MongoDB data sources whose server version could not be
	// determined, by reason. These are also reported as check failures, so this counter is what
	// separates "could not check" from "confirmed old version".
	MongoDBVersionQueryErrorsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "datasource_mongodb_version_query_errors_total",
			Help:      "Total number of MongoDB data sources whose server version could not be determined, by reason",
		},
		[]string{"reason"},
	)

	// MTSchedulerDiscoveriesTotal counts cluster-wide namespace discovery attempts by the MT scheduler.
	MTSchedulerDiscoveriesTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "mt_scheduler_discoveries_total",
			Help:      "Total cluster-wide namespace discovery attempts by the MT scheduler",
		},
		[]string{"status"},
	)

	// MTSchedulerDiscoveryDurationSeconds is the duration of MT scheduler namespace discovery.
	MTSchedulerDiscoveryDurationSeconds = prometheus.NewHistogram(
		prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "mt_scheduler_discovery_duration_seconds",
			Help:      "Duration of MT scheduler namespace discovery in seconds",
			Buckets:   prometheus.DefBuckets,
		},
	)

	// MTSchedulerNamespacesDiscovered is the number of namespaces from the most recent successful MT discovery.
	MTSchedulerNamespacesDiscovered = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Namespace: namespace,
			Name:      "mt_scheduler_namespaces_discovered",
			Help:      "Number of namespaces discovered in the most recent successful MT discovery",
		},
	)

	// MTSchedulerNamespaceTicksTotal counts per-namespace tick outcomes in the MT scheduler.
	MTSchedulerNamespaceTicksTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "mt_scheduler_namespace_ticks_total",
			Help:      "Total per-namespace tick outcomes in the MT scheduler",
		},
		[]string{"result"},
	)

	// MTSchedulerNamespaceTickDurationSeconds is the duration of per-namespace MT scheduler ticks that performed work.
	MTSchedulerNamespaceTickDurationSeconds = prometheus.NewHistogram(
		prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "mt_scheduler_namespace_tick_duration_seconds",
			Help:      "Duration of per-namespace MT scheduler ticks that performed work",
			Buckets:   prometheus.DefBuckets,
		},
	)

	// MTSchedulerIsLeader is 1 while this replica holds the MT scheduler leader lease, 0 otherwise.
	// Only set when leader election is enabled.
	MTSchedulerIsLeader = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Namespace: namespace,
			Name:      "mt_scheduler_is_leader",
			Help:      "1 while this replica holds the MT scheduler leader lease, 0 otherwise",
		},
	)
)

// MustRegister registers all metrics with the given registerer. No-op if registerer is nil.
func MustRegister(registerer prometheus.Registerer) {
	if registerer == nil {
		return
	}
	metricsToRegister := []prometheus.Collector{
		CheckProcessingTotal,
		CheckProcessingDurationSeconds,
		CheckRegistrationTotal,
		OrgIDErrorsTotal,
		StepPanicsTotal,
		CheckItemsTotal,
		CheckFailuresTotal,
		MongoDBVersionQueryErrorsTotal,
		MTSchedulerDiscoveriesTotal,
		MTSchedulerDiscoveryDurationSeconds,
		MTSchedulerNamespacesDiscovered,
		MTSchedulerNamespaceTicksTotal,
		MTSchedulerNamespaceTickDurationSeconds,
		MTSchedulerIsLeader,
	}
	for _, metric := range metricsToRegister {
		if err := registerer.Register(metric); err != nil {
			if _, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); ok {
				continue
			}
			panic(err)
		}
	}
}
