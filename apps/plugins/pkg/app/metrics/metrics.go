package metrics

import (
	"errors"

	"github.com/prometheus/client_golang/prometheus"
)

const (
	namespace = "plugins_app"
)

var (
	// Plugin registration metrics
	RegistrationOperationsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "plugin_registration_operations_total",
			Help:      "Total number of plugin registration operations",
		},
		[]string{"operation", "status"},
	)

	RegistrationDurationSeconds = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "plugin_registration_duration_seconds",
			Help:      "Duration of plugin registration operations in seconds",
			Buckets:   prometheus.DefBuckets,
		},
		[]string{"operation"},
	)

	// Meta cache metrics
	MetaCacheLookupTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "meta_cache_lookup_total",
			Help:      "Total number of cache lookups for plugin metadata",
		},
		[]string{"result"}, // "hit" or "miss"
	)

	MetaCacheSize = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Namespace: namespace,
			Name:      "meta_cache_size",
			Help:      "Current number of entries in the metadata cache",
		},
	)

	MetaCacheEvictionsTotal = prometheus.NewCounter(
		prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "meta_cache_evictions_total",
			Help:      "Total number of cache evictions due to expiration",
		},
	)

	// Meta fetch metrics
	MetaFetchDurationSeconds = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "meta_fetch_duration_seconds",
			Help:      "Duration of metadata fetch operations from providers in seconds",
			Buckets:   prometheus.DefBuckets,
		},
		[]string{"provider", "status"}, // provider: "catalog", etc; status: "success", "error", "not_found"
	)

	MetaFetchErrorsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "meta_fetch_errors_total",
			Help:      "Total number of metadata fetch errors by provider, error type and originating service identity.",
		},
		[]string{"provider", "error_type", "origin_caller"}, // origin_caller: innermost service identity of the request, or "unknown"
	)

	// Meta request metrics
	MetaRequestsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "meta_requests_total",
			Help:      "Total number of metadata requests by plugin ID, version and calling service identity",
		},
		[]string{"plugin_id", "version", "caller"},
	)

	// APIRequestsTotal counts inbound plugins API requests by caller. The built-in
	// apiserver_request_total has no caller dimension. Status codes are left to that metric.
	APIRequestsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "api_requests_total",
			Help:      "Total number of plugins API requests by resource, verb and calling service identity",
		},
		[]string{"resource", "verb", "caller"}, // caller: immediate service identity from the access token, or "unknown"
	)

	MetaResolutionsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "meta_resolutions_total",
			Help:      "Total number of successful plugin metadata resolutions by provider and plugin ID, including cache hits",
		},
		[]string{"provider", "plugin_id"},
	)

	// StorageHookStepDurationSeconds times each storage call the plugin storage
	// hooks make while reconciling child and dependency plugins. Child and
	// dependency writes go back through the plugin store, so their duration
	// includes any hooks those writes trigger.
	StorageHookStepDurationSeconds = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "plugins_app_storage_hook_step_duration_seconds",
			Help:    "Duration of storage calls made by plugin storage hooks, by reconcile step",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"step"},
	)

	MetaResolutionFailuresTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "meta_resolution_failures_total",
			Help:      "Total number of per-plugin metadata resolution failures across all providers",
		},
		[]string{"plugin_id", "reason"}, // reason: "not_found" or "error"
	)
)

func MustRegister(registerer prometheus.Registerer) {
	metricsToRegister := []prometheus.Collector{
		RegistrationOperationsTotal,
		RegistrationDurationSeconds,
		MetaCacheLookupTotal,
		MetaCacheSize,
		MetaCacheEvictionsTotal,
		MetaFetchDurationSeconds,
		MetaFetchErrorsTotal,
		MetaRequestsTotal,
		MetaResolutionsTotal,
		MetaResolutionFailuresTotal,
		APIRequestsTotal,
		StorageHookStepDurationSeconds,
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
