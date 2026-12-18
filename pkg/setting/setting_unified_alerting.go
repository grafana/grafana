package setting

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"gopkg.in/ini.v1"

	dstls "github.com/grafana/dskit/crypto/tls"
	"github.com/grafana/grafana-plugin-sdk-go/backend/gtime"

	alertingCluster "github.com/grafana/alerting/cluster"
	alertingNotify "github.com/grafana/alerting/notify"
	"github.com/grafana/alerting/receivers/schema"

	"github.com/grafana/grafana/pkg/util"
)

const (
	alertmanagerDefaultClusterAddr        = "0.0.0.0:9094"
	alertmanagerDefaultPeerTimeout        = 15 * time.Second
	alertmanagerDefaultGossipInterval     = alertingCluster.DefaultGossipInterval
	alertmanagerDefaultReconnectTimeout   = alertingCluster.DefaultReconnectTimeout
	alertmanagerDefaultPushPullInterval   = alertingCluster.DefaultPushPullInterval
	alertmanagerDefaultConfigPollInterval = time.Minute
	AlertBroadcastDefaultQueueSize        = 200
	alertmanagerRedisDefaultMaxConns      = 5
	// To start, the alertmanager needs at least one route defined.
	// TODO: we should move this to Grafana settings and define this as the default.
	alertmanagerDefaultConfiguration = `{
	"alertmanager_config": {
		"route": {
			"receiver": "empty",
			"group_by": ["grafana_folder", "alertname"]
		},
		"receivers": [{
			"name": "empty"
		}]
	}
}
`
	// DefaultDeletedRuleRetention is exported so callers that construct a RuleStore outside the
	// normal ini-driven Cfg path (e.g. a standalone folder apiserver's cascade delete) can default
	// to the same retention as a standard deployment instead of duplicating the literal.
	DefaultDeletedRuleRetention             = 30 * 24 * time.Hour
	alertingDefaultInitializationTimeout    = 30 * time.Second
	evaluatorDefaultEvaluationTimeout       = 30 * time.Second
	remoteAlertmanagerDefaultTimeout        = 30 * time.Second
	schedulerDefaultAdminConfigPollInterval = time.Minute
	schedulerDefaultRuleStatusSyncInterval  = time.Minute
	schedulerDefaultExecuteAlerts           = true
	schedulerDefaultMaxAttempts             = 3
	schedulerDefaultInitialRetryDelay       = 1 * time.Second
	schedulerDefaultMaxRetryDelay           = 4 * time.Second
	schedulerDefaultRandomizationFactor     = 0.1
	schedulerDefaultLegacyMinInterval       = 1
	screenshotsDefaultCapture               = false
	screenshotsDefaultCaptureTimeout        = 10 * time.Second
	screenshotsMaxCaptureTimeout            = 30 * time.Second
	screenshotsDefaultMaxConcurrent         = 5
	screenshotsDefaultUploadImageStorage    = false
	// SchedulerBaseInterval base interval of the scheduler. Controls how often the scheduler fetches database for new changes as well as schedules evaluation of a rule
	// changing this value is discouraged because this could cause existing alert definition
	// with intervals that are not exactly divided by this number not to be evaluated
	SchedulerBaseInterval = 10 * time.Second
	// DefaultRuleEvaluationInterval indicates a default interval of for how long a rule should be evaluated to change state from Pending to Alerting
	DefaultRuleEvaluationInterval          = SchedulerBaseInterval * 6 // == 60 seconds
	stateHistoryDefaultEnabled             = true
	stateHistoryBackendLoki                = "loki"
	stateHistoryBackendMultiple            = "multiple"
	notificationHistoryDefaultEnabled      = false
	lokiDefaultMaxQueryLength              = 721 * time.Hour // 30d1h, matches the default value in Loki
	defaultRecordingRequestTimeout         = 10 * time.Second
	lokiDefaultMaxQuerySize                = 65536 // 64kb
	defaultHistorianPrometheusWriteTimeout = 10 * time.Second
	defaultHistorianPrometheusMetricName   = "GRAFANA_ALERTS"
	// Below this, a large recording rule degenerates into roughly one request per series.
	recordingRulesMinWriteBatchSize = 65536 // 64kb
	// Fan-out is per rule evaluation and multiplies with the number of rules
	// evaluating at once, so keep it well under the default idle connection pool (100).
	recordingRulesMaxWriteConcurrency = 32
)

var (
	errHARedisBothClusterAndSentinel     = fmt.Errorf("'ha_redis_cluster_mode_enabled' and 'ha_redis_sentinel_mode_enabled' are mutually exclusive")
	errHARedisSentinelMasterNameRequired = fmt.Errorf("'ha_redis_sentinel_master_name' is required when 'ha_redis_sentinel_mode_enabled' is true")
)

type UnifiedAlertingSettings struct {
	AdminConfigPollInterval                   time.Duration
	AlertmanagerConfigPollInterval            time.Duration
	AlertmanagerMaxSilenceSizeBytes           int
	AlertmanagerMaxSilencesCount              int
	HAListenAddr                              string
	HAAdvertiseAddr                           string
	HAPeers                                   []string
	HAPeerTimeout                             time.Duration
	HAGossipInterval                          time.Duration
	HAReconnectTimeout                        time.Duration
	HAPushPullInterval                        time.Duration
	HALabel                                   string
	HARedisClusterModeEnabled                 bool
	HARedisSentinelModeEnabled                bool
	HARedisSentinelMasterName                 string
	HARedisSentinelUsername                   string
	HARedisSentinelPassword                   string
	HARedisAddr                               string
	HARedisPeerName                           string
	HARedisPrefix                             string
	HARedisUsername                           string
	HARedisPassword                           string
	HARedisDB                                 int
	HARedisMaxConns                           int
	HARedisTLSEnabled                         bool
	HARedisTLSConfig                          dstls.ClientConfig
	HASingleNodeEvaluation                    bool
	HASingleEvaluationAlertBroadcastQueueSize int
	HASingleNodeEvaluationHandoverTimeout     time.Duration
	InitializationTimeout                     time.Duration
	MaxAttempts                               int64
	InitialRetryDelay                         time.Duration
	MaxRetryDelay                             time.Duration
	RandomizationFactor                       float64
	MinInterval                               time.Duration
	EvaluationTimeout                         time.Duration
	EvaluationResultLimit                     int
	DisableJitter                             bool
	ExecuteAlerts                             bool
	DefaultConfiguration                      string
	Enabled                                   *bool                               // determines whether unified alerting is enabled. If it is nil then user did not define it and therefore its value will be determined during migration. Services should not use it directly.
	AllowedIntegrations                       map[schema.IntegrationType]struct{} // nil means all allowed
	DisabledOrgs                              map[int64]struct{}
	ValidateTemplateExternalURL               bool // reject templates that append a '/'-prefixed path to ExternalURL
	// BaseInterval interval of time the scheduler updates the rules and evaluates rules.
	// Only for internal use and not user configuration.
	BaseInterval time.Duration
	// DefaultRuleEvaluationInterval default interval between evaluations of a rule.
	DefaultRuleEvaluationInterval time.Duration
	Screenshots                   UnifiedAlertingScreenshotSettings
	ReservedLabels                UnifiedAlertingReservedLabelSettings
	StateHistory                  UnifiedAlertingStateHistorySettings
	NotificationHistory           UnifiedAlertingNotificationHistorySettings
	RemoteAlertmanager            RemoteAlertmanagerSettings
	RecordingRules                RecordingRuleSettings
	PrometheusConversion          UnifiedAlertingPrometheusConversionSettings

	// MaxStateSaveConcurrency controls the number of goroutines (per rule) that can save alert state in parallel.
	MaxStateSaveConcurrency        int
	StatePeriodicSaveInterval      time.Duration
	StatePeriodicSaveBatchSize     int
	StatePeriodicSaveJitterEnabled bool
	RuleStatusSyncInterval         time.Duration
	RulesPerRuleGroupLimit         int64

	// Retention period for Alertmanager notification log entries.
	NotificationLogRetention time.Duration

	// Duration for which a resolved alert state transition will continue to be sent to the Alertmanager.
	ResolvedAlertRetention time.Duration

	// RuleVersionRecordLimit defines the limit of how many alert rule versions
	// should be stored in the database for each alert_rule in an organization including the current one.
	// 0 value means no limit
	RuleVersionRecordLimit int

	// DeletedRuleRetention defines the maximum duration to retain deleted alerting rules before permanent removal.
	DeletedRuleRetention time.Duration

	// AlertmanagerMaxTemplateOutputSize specifies the maximum allowed size for rendered template output in bytes.
	AlertmanagerMaxTemplateOutputSize int64

	// AlertmanagerMaxConfigSize specifies the maximum allowed size of the stored Alertmanager configuration in bytes. 0 means no limit. Only applied when [remote.alertmanager] is enabled.
	AlertmanagerMaxConfigSize int64

	BacktestingMaxEvaluations int

	IgnorePendingForNoDataAndError bool

	// LimitEmailToOrgMembers restricts email contact point recipients to users that belong to the organization (including disabled users).
	// Applied only during contact point configuration (Create/Update), not at notification send time.
	LimitEmailToOrgMembers bool

	// ExternalAlertmanagerUID is the operator-level override for the Mimir/Cortex Alertmanager
	// datasource UID to sync into Grafana. When non-empty, it applies to all orgs and
	// overrides any per-org value stored in the database.
	// Configured via the [unified_alerting] ini key "external_alertmanager_uid" or the
	// GF_UNIFIED_ALERTING_EXTERNAL_ALERTMANAGER_UID environment variable.
	ExternalAlertmanagerUID string

	// ExternalRulerUID is the operator-level override for the Mimir Prometheus
	// (ruler) datasource UID to sync alert rules from into Grafana. When non-empty, it
	// applies to all orgs and overrides any per-org value stored on the AlertingConfig
	// resource.
	// Configured via the [unified_alerting] ini key "external_ruler_uid" or the
	// GF_UNIFIED_ALERTING_EXTERNAL_RULER_UID environment variable.
	ExternalRulerUID string

	// FolderLabelFullSyncInterval is how often the folder label syncer walks every folder to correct
	// any drift in the folder rule labels, on top of the pass it makes at startup.
	// Configured via the [unified_alerting] ini key "folder_label_full_sync_interval" or the
	// GF_UNIFIED_ALERTING_FOLDER_LABEL_FULL_SYNC_INTERVAL environment variable.
	FolderLabelFullSyncInterval time.Duration
}

type RecordingRuleSettings struct {
	Enabled              bool
	CustomHeaders        map[string]string
	Timeout              time.Duration
	DefaultDatasourceUID string
	// MaxWriteBatchSize splits a write larger than this many (estimated) bytes
	// into several requests. 0 never splits.
	MaxWriteBatchSize int
	// MaxWriteConcurrency bounds how many split requests run in parallel.
	// Ignored if MaxWriteBatchSize is 0. 0 defaults to 1 (sequential).
	MaxWriteConcurrency int
	// MaxTrackedSeries caps the series remembered for stale markers across all recording rules.
	// 0 means no limit.
	MaxTrackedSeries int64
}

// DefaultMaxTrackedSeries is about 1.2 to 1.5 GiB of memory, estimated from profiles of the stale marker series set.
const DefaultMaxTrackedSeries = 1_000_000

// RemoteAlertmanagerSettings contains the configuration needed
// to disable the internal Alertmanager and use an external one instead.
type RemoteAlertmanagerSettings struct {
	Enabled  bool
	URL      string
	TenantID string
	Password string
	Timeout  time.Duration
}

type UnifiedAlertingScreenshotSettings struct {
	IncludeAlertHistory        bool
	Capture                    bool
	CaptureTimeout             time.Duration
	MaxConcurrentScreenshots   int64
	UploadExternalImageStorage bool
}

type UnifiedAlertingReservedLabelSettings struct {
	DisabledLabels map[string]struct{}
}

// UnifiedAlertingPrometheusConversionSettings contains configuration for converting Prometheus rules to Grafana format
type UnifiedAlertingPrometheusConversionSettings struct {
	// RuleQueryOffset defines a time offset to apply to rule queries during conversion from Prometheus to Grafana format
	RuleQueryOffset time.Duration
	// DefaultDatasourceUID is the default datasource UID to use when converting Prometheus rules if not specified via header
	DefaultDatasourceUID string
	// MaxRequestBodyBytes is the maximum allowed request body size in bytes for Prometheus conversion API POST endpoints.
	// 0 means no limit.
	MaxRequestBodyBytes int64
}

type UnifiedAlertingLokiSettings struct {
	LokiRemoteURL string
	LokiReadURL   string
	LokiWriteURL  string
	LokiTenantID  string
	// LokiBasicAuthUsername and LokiBasicAuthPassword are used for basic auth
	// if one of them is set.
	LokiBasicAuthPassword string
	LokiBasicAuthUsername string
	LokiMaxQueryLength    time.Duration
	LokiMaxQuerySize      int
	ExternalLabels        map[string]string
}

type UnifiedAlertingStateHistorySettings struct {
	Enabled                       bool
	Backend                       string
	LokiSettings                  UnifiedAlertingLokiSettings
	PrometheusMetricName          string
	PrometheusTargetDatasourceUID string
	PrometheusWriteTimeout        time.Duration
	MultiPrimary                  string
	MultiSecondaries              []string
	ExternalLabels                map[string]string
}

type UnifiedAlertingNotificationHistorySettings struct {
	Enabled      bool
	LokiSettings UnifiedAlertingLokiSettings
	// LokiInjectUser sends the stack ID of the caller's namespace to Loki as the
	// basic auth username, for gateways that tell tenants apart by it.
	LokiInjectUser bool
}

// IsEnabled returns true if UnifiedAlertingSettings.Enabled is either nil or true.
// It hides the implementation details of the Enabled and simplifies its usage.
func (u *UnifiedAlertingSettings) IsEnabled() bool {
	return u.Enabled == nil || *u.Enabled
}

// QueriesServedByLoki returns true if state history read queries are served by Loki, either as the
// only backend or as the primary of the "multiple" backend. Loki is the only backend that can answer
// queries which are not scoped to a single alert rule.
func (u *UnifiedAlertingStateHistorySettings) QueriesServedByLoki() bool {
	if !u.Enabled {
		return false
	}
	if isStateHistoryBackend(u.Backend, stateHistoryBackendMultiple) {
		return isStateHistoryBackend(u.MultiPrimary, stateHistoryBackendLoki)
	}
	return isStateHistoryBackend(u.Backend, stateHistoryBackendLoki)
}

// HasAlertStateMetrics returns true if a Prometheus data source is set for the alert state metrics.
// The alert activity page reads them from there. The backend setting is not checked on purpose: on
// Grafana Cloud a separate ruler service writes these metrics, while this Grafana only writes to Loki.
func (u *UnifiedAlertingStateHistorySettings) HasAlertStateMetrics() bool {
	return u.Enabled && u.PrometheusTargetDatasourceUID != ""
}

// isStateHistoryBackend normalizes the configured value the same way historian.ParseBackendType does.
// That function cannot be reused here because the historian package imports this one.
func isStateHistoryBackend(value, backend string) bool {
	return strings.EqualFold(strings.TrimSpace(value), backend)
}

// IsReservedLabelDisabled returns true if UnifiedAlertingReservedLabelSettings.DisabledLabels contains the given reserved label.
func (u *UnifiedAlertingReservedLabelSettings) IsReservedLabelDisabled(label string) bool {
	_, ok := u.DisabledLabels[label]
	return ok
}

// readUnifiedAlertingEnabledSettings reads the settings for unified alerting.
// It returns a non-nil bool and a nil error when unified alerting is enabled either
// because it has been enabled in the settings or by default. It returns nil and
// a non-nil error both unified alerting and legacy alerting are enabled at the same time.
func (cfg *Cfg) readUnifiedAlertingEnabledSetting(section *ini.Section) (*bool, error) {
	// At present an invalid value is considered the same as no value. This means that a
	// spelling mistake in the string "false" could enable unified alerting rather
	// than disable it. This issue can be found here
	if section.Key("enabled").Value() == "" {
		return new(true), nil
	}
	unifiedAlerting, err := section.Key("enabled").Bool()
	if err != nil {
		return nil, fmt.Errorf("invalid value %s, should be either true or false", section.Key("enabled"))
	}
	return &unifiedAlerting, nil
}

// ReadUnifiedAlertingSettings reads both the `unified_alerting` and `alerting` sections of the configuration while preferring configuration the `alerting` section.
// It first reads the `unified_alerting` section, then looks for non-defaults on the `alerting` section and prefers those.
//
// nolint: gocyclo
func (cfg *Cfg) ReadUnifiedAlertingSettings(iniFile *ini.File) error {
	var err error
	uaCfg := UnifiedAlertingSettings{}
	ua := iniFile.Section("unified_alerting")
	uaCfg.Enabled, err = cfg.readUnifiedAlertingEnabledSetting(ua)
	if err != nil {
		return fmt.Errorf("failed to read unified alerting enabled setting: %w", err)
	}

	integrationsStr := valueAsString(ua, "allowed_integrations", "")
	if integrationsStr != "" {
		uaCfg.AllowedIntegrations = make(map[schema.IntegrationType]struct{})
		for _, integration := range util.SplitString(integrationsStr) {
			iType, err := alertingNotify.IntegrationTypeFromString(integration)
			if err != nil {
				return err
			}
			uaCfg.AllowedIntegrations[iType] = struct{}{}
		}
	}

	uaCfg.ValidateTemplateExternalURL = ua.Key("validate_template_external_url").MustBool(false)

	uaCfg.DisabledOrgs = make(map[int64]struct{})
	orgsStr := valueAsString(ua, "disabled_orgs", "")
	for _, org := range util.SplitString(orgsStr) {
		orgID, err := strconv.ParseInt(org, 10, 64)
		if err != nil {
			return err
		}
		uaCfg.DisabledOrgs[orgID] = struct{}{}
	}

	uaCfg.InitializationTimeout, err = gtime.ParseDuration(valueAsString(ua, "initialization_timeout", (alertingDefaultInitializationTimeout).String()))
	if err != nil {
		return err
	}

	uaCfg.AdminConfigPollInterval, err = gtime.ParseDuration(valueAsString(ua, "admin_config_poll_interval", (schedulerDefaultAdminConfigPollInterval).String()))
	if err != nil {
		return err
	}
	uaCfg.AlertmanagerConfigPollInterval, err = gtime.ParseDuration(valueAsString(ua, "alertmanager_config_poll_interval", (alertmanagerDefaultConfigPollInterval).String()))
	if err != nil {
		return err
	}
	uaCfg.AlertmanagerMaxSilenceSizeBytes = ua.Key("alertmanager_max_silence_size_bytes").MustInt(0)
	uaCfg.AlertmanagerMaxSilencesCount = ua.Key("alertmanager_max_silences_count").MustInt(0)
	uaCfg.HAPeerTimeout, err = gtime.ParseDuration(valueAsString(ua, "ha_peer_timeout", (alertmanagerDefaultPeerTimeout).String()))
	if err != nil {
		return err
	}
	uaCfg.HAGossipInterval, err = gtime.ParseDuration(valueAsString(ua, "ha_gossip_interval", (alertmanagerDefaultGossipInterval).String()))
	if err != nil {
		return err
	}
	uaCfg.HAReconnectTimeout, err = gtime.ParseDuration(valueAsString(ua, "ha_reconnect_timeout", (alertmanagerDefaultReconnectTimeout).String()))
	if err != nil {
		return err
	}
	uaCfg.HAPushPullInterval, err = gtime.ParseDuration(valueAsString(ua, "ha_push_pull_interval", (alertmanagerDefaultPushPullInterval).String()))
	if err != nil {
		return err
	}
	uaCfg.HAListenAddr = ua.Key("ha_listen_address").MustString(alertmanagerDefaultClusterAddr)
	uaCfg.HAAdvertiseAddr = ua.Key("ha_advertise_address").MustString("")
	uaCfg.HALabel = ua.Key("ha_label").MustString("")
	uaCfg.HARedisClusterModeEnabled = ua.Key("ha_redis_cluster_mode_enabled").MustBool(false)
	uaCfg.HARedisSentinelModeEnabled = ua.Key("ha_redis_sentinel_mode_enabled").MustBool(false)
	if uaCfg.HARedisClusterModeEnabled && uaCfg.HARedisSentinelModeEnabled {
		return errHARedisBothClusterAndSentinel
	}
	uaCfg.HARedisSentinelMasterName = ua.Key("ha_redis_sentinel_master_name").MustString("")
	if uaCfg.HARedisSentinelModeEnabled && uaCfg.HARedisSentinelMasterName == "" {
		return errHARedisSentinelMasterNameRequired
	}
	uaCfg.HARedisSentinelUsername = ua.Key("ha_redis_sentinel_username").MustString("")
	uaCfg.HARedisSentinelPassword = ua.Key("ha_redis_sentinel_password").MustString("")
	uaCfg.HARedisAddr = ua.Key("ha_redis_address").MustString("")
	uaCfg.HARedisPeerName = ua.Key("ha_redis_peer_name").MustString("")
	uaCfg.HARedisPrefix = ua.Key("ha_redis_prefix").MustString("")
	uaCfg.HARedisUsername = ua.Key("ha_redis_username").MustString("")
	uaCfg.HARedisPassword = ua.Key("ha_redis_password").MustString("")
	uaCfg.HARedisDB = ua.Key("ha_redis_db").MustInt(0)
	uaCfg.HARedisMaxConns = ua.Key("ha_redis_max_conns").MustInt(alertmanagerRedisDefaultMaxConns)
	peers := ua.Key("ha_peers").MustString("")
	uaCfg.HAPeers = make([]string, 0)
	if peers != "" {
		for peer := range strings.SplitSeq(peers, ",") {
			peer = strings.TrimSpace(peer)
			uaCfg.HAPeers = append(uaCfg.HAPeers, peer)
		}
	}
	uaCfg.HARedisTLSEnabled = ua.Key("ha_redis_tls_enabled").MustBool(false)
	uaCfg.HARedisTLSConfig.CertPath = ua.Key("ha_redis_tls_cert_path").MustString("")
	uaCfg.HARedisTLSConfig.KeyPath = ua.Key("ha_redis_tls_key_path").MustString("")
	uaCfg.HARedisTLSConfig.CAPath = ua.Key("ha_redis_tls_ca_path").MustString("")
	uaCfg.HARedisTLSConfig.ServerName = ua.Key("ha_redis_tls_server_name").MustString("")
	uaCfg.HARedisTLSConfig.InsecureSkipVerify = ua.Key("ha_redis_tls_insecure_skip_verify").MustBool(false)
	uaCfg.HARedisTLSConfig.CipherSuites = ua.Key("ha_redis_tls_cipher_suites").MustString("")
	uaCfg.HARedisTLSConfig.MinVersion = ua.Key("ha_redis_tls_min_version").MustString("")
	uaCfg.HASingleNodeEvaluation = ua.Key("ha_single_node_evaluation").MustBool(false)
	uaCfg.HASingleEvaluationAlertBroadcastQueueSize = ua.Key("ha_single_evaluation_alert_broadcast_queue_size").MustInt(AlertBroadcastDefaultQueueSize)
	uaCfg.HASingleNodeEvaluationHandoverTimeout, err = gtime.ParseDuration(valueAsString(ua, "ha_single_node_evaluation_handover_timeout", "0s"))
	if err != nil {
		return err
	}
	if uaCfg.HASingleNodeEvaluationHandoverTimeout < 0 {
		return fmt.Errorf("ha_single_node_evaluation_handover_timeout must not be negative, got %s", uaCfg.HASingleNodeEvaluationHandoverTimeout)
	}

	// TODO load from ini file
	uaCfg.DefaultConfiguration = alertmanagerDefaultConfiguration

	alerting := iniFile.Section("alerting")

	uaExecuteAlerts := ua.Key("execute_alerts").MustBool(schedulerDefaultExecuteAlerts)
	if uaExecuteAlerts { // unified option equals the default (true)
		legacyExecuteAlerts := alerting.Key("execute_alerts").MustBool(schedulerDefaultExecuteAlerts)
		if !legacyExecuteAlerts {
			cfg.Logger.Warn("falling back to legacy setting of 'execute_alerts'; please use the configuration option in the `unified_alerting` section if Grafana 8 alerts are enabled.")
		}
		uaExecuteAlerts = legacyExecuteAlerts
	}
	uaCfg.ExecuteAlerts = uaExecuteAlerts

	// if the unified alerting options equal the defaults, apply the respective legacy one
	uaEvaluationTimeout, err := gtime.ParseDuration(valueAsString(ua, "evaluation_timeout", evaluatorDefaultEvaluationTimeout.String()))
	if err != nil || uaEvaluationTimeout == evaluatorDefaultEvaluationTimeout { // unified option is invalid duration or equals the default
		legaceEvaluationTimeout := time.Duration(alerting.Key("evaluation_timeout_seconds").MustInt64(int64(evaluatorDefaultEvaluationTimeout.Seconds()))) * time.Second
		if legaceEvaluationTimeout != evaluatorDefaultEvaluationTimeout {
			cfg.Logger.Warn("falling back to legacy setting of 'evaluation_timeout_seconds'; please use the configuration option in the `unified_alerting` section if Grafana 8 alerts are enabled.")
		}
		uaEvaluationTimeout = legaceEvaluationTimeout
	}
	uaCfg.EvaluationTimeout = uaEvaluationTimeout

	uaCfg.MaxAttempts = ua.Key("max_attempts").MustInt64(schedulerDefaultMaxAttempts)

	uaInitialRetryDelay, err := gtime.ParseDuration(valueAsString(ua, "initial_retry_delay", schedulerDefaultInitialRetryDelay.String()))
	if err != nil {
		cfg.Logger.Warn("failed to parse setting 'initial_retry_delay' as duration, falling back to the default value", "error", err, "default", schedulerDefaultInitialRetryDelay)
		uaInitialRetryDelay = schedulerDefaultInitialRetryDelay
	}
	uaCfg.InitialRetryDelay = uaInitialRetryDelay

	uaMaxRetryDelay, err := gtime.ParseDuration(valueAsString(ua, "max_retry_delay", schedulerDefaultMaxRetryDelay.String()))
	if err != nil {
		cfg.Logger.Warn("failed to parse setting 'max_retry_delay' as duration, falling back to the default value", "error", err, "default", schedulerDefaultMaxRetryDelay)
		uaMaxRetryDelay = schedulerDefaultMaxRetryDelay
	}
	uaCfg.MaxRetryDelay = uaMaxRetryDelay

	uaRandomizationFactor := ua.Key("randomization_factor").MustFloat64(schedulerDefaultRandomizationFactor)
	if uaRandomizationFactor < 0 || uaRandomizationFactor > 1 {
		cfg.Logger.Warn("randomization_factor must be between 0 and 1, falling back to the default value", "value", uaRandomizationFactor, "default", schedulerDefaultRandomizationFactor)
		uaRandomizationFactor = schedulerDefaultRandomizationFactor
	}
	uaCfg.RandomizationFactor = uaRandomizationFactor

	uaCfg.BaseInterval = SchedulerBaseInterval

	// TODO: This was promoted from a feature toggle and is now the default behavior.
	// We can consider removing the knob entirely in a release after 10.4.
	uaCfg.DisableJitter = ua.Key("disable_jitter").MustBool(false)

	// The base interval of the scheduler for evaluating alerts.
	// 1. It is used by the internal scheduler's timer to tick at this interval.
	// 2. to spread evaluations of rules that need to be evaluated at the current tick T. In other words, the evaluation of rules at the tick T will be evenly spread in the interval from T to T+scheduler_tick_interval.
	//    For example, if there are 100 rules that need to be evaluated at tick T, and the base interval is 10s, rules will be evaluated every 100ms.
	// 3. It increases delay between rule updates and state reset.
	// NOTE:
	// 1. All alert rule intervals should be times of this interval. Otherwise, the rules will not be evaluated. It is not recommended to set it lower than 10s or odd numbers. Recommended: 10s, 30s, 1m
	// 2. The increasing of the interval will affect how slow alert rule updates will reset the state, and therefore reset notification. Higher the interval - slower propagation of the changes.
	baseInterval, err := gtime.ParseDuration(valueAsString(ua, "scheduler_tick_interval", SchedulerBaseInterval.String()))
	if cfg.IsFeatureToggleEnabled("configurableSchedulerTick") { // use literal to avoid cycle imports
		if err != nil {
			return fmt.Errorf("failed to parse setting 'scheduler_tick_interval' as duration: %w", err)
		}
		if baseInterval != SchedulerBaseInterval {
			cfg.Logger.Warn("Scheduler tick interval is changed to non-default", "interval", baseInterval, "default", SchedulerBaseInterval)
		}
		uaCfg.BaseInterval = baseInterval
	} else if baseInterval != SchedulerBaseInterval {
		cfg.Logger.Warn("Scheduler tick interval is changed to non-default but the feature flag is not enabled. Using default.", "interval", baseInterval, "default", SchedulerBaseInterval)
	}

	uaMinInterval, err := gtime.ParseDuration(valueAsString(ua, "min_interval", uaCfg.BaseInterval.String()))
	if err != nil || uaMinInterval == uaCfg.BaseInterval { // unified option is invalid duration or equals the default
		// if the legacy option is invalid, fallback to 10 (unified alerting min interval default)
		legacyMinInterval := time.Duration(alerting.Key("min_interval_seconds").MustInt64(int64(uaCfg.BaseInterval.Seconds()))) * time.Second
		if legacyMinInterval > uaCfg.BaseInterval {
			cfg.Logger.Warn("falling back to legacy setting of 'min_interval_seconds'; please use the configuration option in the `unified_alerting` section if Grafana 8 alerts are enabled.")
			uaMinInterval = legacyMinInterval
		} else {
			// if legacy interval is smaller than the base interval, adjust it to the base interval
			uaMinInterval = uaCfg.BaseInterval
		}
	}

	if uaMinInterval < uaCfg.BaseInterval {
		return fmt.Errorf("value of setting 'min_interval' should be greater than the base interval (%v)", uaCfg.BaseInterval)
	}
	if uaMinInterval%uaCfg.BaseInterval != 0 {
		return fmt.Errorf("value of setting 'min_interval' should be times of base interval (%v)", uaCfg.BaseInterval)
	}
	uaCfg.MinInterval = uaMinInterval

	uaCfg.DefaultRuleEvaluationInterval = max(uaMinInterval, DefaultRuleEvaluationInterval)

	quotas := iniFile.Section("quota")
	uaCfg.RulesPerRuleGroupLimit = quotas.Key("alerting_rule_group_rules").MustInt64(100)
	uaCfg.EvaluationResultLimit = quotas.Key("alerting_rule_evaluation_results").MustInt(-1)

	remoteAlertmanager := iniFile.Section("remote.alertmanager")
	uaCfgRemoteAM := RemoteAlertmanagerSettings{
		Enabled:  remoteAlertmanager.Key("enabled").MustBool(false),
		URL:      remoteAlertmanager.Key("url").MustString(""),
		TenantID: remoteAlertmanager.Key("tenant").MustString(""),
		Password: remoteAlertmanager.Key("password").MustString(""),
	}
	uaCfgRemoteAM.Timeout, err = gtime.ParseDuration(valueAsString(remoteAlertmanager, "timeout", (remoteAlertmanagerDefaultTimeout).String()))
	if err != nil {
		return err
	}

	uaCfg.RemoteAlertmanager = uaCfgRemoteAM

	screenshots := iniFile.Section("unified_alerting.screenshots")
	uaCfgScreenshots := uaCfg.Screenshots

	uaCfgScreenshots.Capture = screenshots.Key("capture").MustBool(screenshotsDefaultCapture)
	uaCfgScreenshots.IncludeAlertHistory = screenshots.Key("include_alert_history").MustBool(true)

	captureTimeout := screenshots.Key("capture_timeout").MustDuration(screenshotsDefaultCaptureTimeout)
	if captureTimeout > screenshotsMaxCaptureTimeout {
		return fmt.Errorf("value of setting 'capture_timeout' cannot exceed %s", screenshotsMaxCaptureTimeout)
	}
	uaCfgScreenshots.CaptureTimeout = captureTimeout

	uaCfgScreenshots.MaxConcurrentScreenshots = screenshots.Key("max_concurrent_screenshots").MustInt64(screenshotsDefaultMaxConcurrent)
	uaCfgScreenshots.UploadExternalImageStorage = screenshots.Key("upload_external_image_storage").MustBool(screenshotsDefaultUploadImageStorage)
	uaCfg.Screenshots = uaCfgScreenshots

	reservedLabels := iniFile.Section("unified_alerting.reserved_labels")
	uaCfgReservedLabels := UnifiedAlertingReservedLabelSettings{
		DisabledLabels: make(map[string]struct{}),
	}
	for _, label := range util.SplitString(reservedLabels.Key("disabled_labels").MustString("")) {
		uaCfgReservedLabels.DisabledLabels[label] = struct{}{}
	}
	uaCfg.ReservedLabels = uaCfgReservedLabels

	stateHistory := iniFile.Section("unified_alerting.state_history")
	stateHistoryLabels := iniFile.Section("unified_alerting.state_history.external_labels")
	uaCfgStateHistory := UnifiedAlertingStateHistorySettings{
		Enabled: stateHistory.Key("enabled").MustBool(stateHistoryDefaultEnabled),
		Backend: stateHistory.Key("backend").MustString("annotations"),
		LokiSettings: UnifiedAlertingLokiSettings{
			LokiRemoteURL:         stateHistory.Key("loki_remote_url").MustString(""),
			LokiReadURL:           stateHistory.Key("loki_remote_read_url").MustString(""),
			LokiWriteURL:          stateHistory.Key("loki_remote_write_url").MustString(""),
			LokiTenantID:          stateHistory.Key("loki_tenant_id").MustString(""),
			LokiBasicAuthUsername: stateHistory.Key("loki_basic_auth_username").MustString(""),
			LokiBasicAuthPassword: stateHistory.Key("loki_basic_auth_password").MustString(""),
			LokiMaxQueryLength:    stateHistory.Key("loki_max_query_length").MustDuration(lokiDefaultMaxQueryLength),
			LokiMaxQuerySize:      stateHistory.Key("loki_max_query_size").MustInt(lokiDefaultMaxQuerySize),
		},
		MultiPrimary:                  stateHistory.Key("primary").MustString(""),
		MultiSecondaries:              splitTrim(stateHistory.Key("secondaries").MustString(""), ","),
		PrometheusMetricName:          stateHistory.Key("prometheus_metric_name").MustString(defaultHistorianPrometheusMetricName),
		PrometheusTargetDatasourceUID: stateHistory.Key("prometheus_target_datasource_uid").MustString(""),
		PrometheusWriteTimeout:        stateHistory.Key("prometheus_write_timeout").MustDuration(defaultHistorianPrometheusWriteTimeout),
		ExternalLabels:                stateHistoryLabels.KeysHash(),
	}
	uaCfg.StateHistory = uaCfgStateHistory

	notificationHistory := iniFile.Section("unified_alerting.notification_history")
	notificationHistoryLabels := iniFile.Section("unified_alerting.notification_history.external_labels")
	uaCfgNotificationHistory := UnifiedAlertingNotificationHistorySettings{
		Enabled: notificationHistory.Key("enabled").MustBool(notificationHistoryDefaultEnabled),
		LokiSettings: UnifiedAlertingLokiSettings{
			LokiRemoteURL:         notificationHistory.Key("loki_remote_url").MustString(""),
			LokiReadURL:           notificationHistory.Key("loki_remote_read_url").MustString(""),
			LokiWriteURL:          notificationHistory.Key("loki_remote_write_url").MustString(""),
			LokiTenantID:          notificationHistory.Key("loki_tenant_id").MustString(""),
			LokiBasicAuthUsername: notificationHistory.Key("loki_basic_auth_username").MustString(""),
			LokiBasicAuthPassword: notificationHistory.Key("loki_basic_auth_password").MustString(""),
			LokiMaxQueryLength:    notificationHistory.Key("loki_max_query_length").MustDuration(lokiDefaultMaxQueryLength),
			LokiMaxQuerySize:      notificationHistory.Key("loki_max_query_size").MustInt(lokiDefaultMaxQuerySize),
			ExternalLabels:        notificationHistoryLabels.KeysHash(),
		},
		LokiInjectUser: notificationHistory.Key("loki_inject_user").MustBool(false),
	}
	uaCfg.NotificationHistory = uaCfgNotificationHistory

	prometheusConversion := iniFile.Section("unified_alerting.prometheus_conversion")
	uaCfg.PrometheusConversion = UnifiedAlertingPrometheusConversionSettings{
		RuleQueryOffset:      prometheusConversion.Key("rule_query_offset").MustDuration(time.Minute),
		DefaultDatasourceUID: prometheusConversion.Key("default_datasource_uid").MustString(""),
		MaxRequestBodyBytes:  prometheusConversion.Key("max_request_body_bytes").MustInt64(52428800),
	}
	if uaCfg.PrometheusConversion.MaxRequestBodyBytes < 0 {
		return fmt.Errorf("setting 'max_request_body_bytes' is invalid, only 0 or a positive integer are allowed")
	}

	rr := iniFile.Section("recording_rules")
	uaCfgRecordingRules := RecordingRuleSettings{
		Enabled:              rr.Key("enabled").MustBool(true),
		Timeout:              rr.Key("timeout").MustDuration(defaultRecordingRequestTimeout),
		DefaultDatasourceUID: rr.Key("default_datasource_uid").MustString(""),
		MaxWriteBatchSize:    rr.Key("max_write_batch_size").MustInt(0),
		MaxWriteConcurrency:  rr.Key("max_write_concurrency").MustInt(0),

		MaxTrackedSeries: rr.Key("max_tracked_series").MustInt64(DefaultMaxTrackedSeries),
	}
	if uaCfgRecordingRules.MaxTrackedSeries < 0 {
		return fmt.Errorf("setting 'max_tracked_series' is invalid, only 0 or a positive integer are allowed")
	}
	if bs := uaCfgRecordingRules.MaxWriteBatchSize; bs != 0 && bs < recordingRulesMinWriteBatchSize {
		return fmt.Errorf("setting 'max_write_batch_size' is invalid, only 0 or a value of at least %d bytes is allowed", recordingRulesMinWriteBatchSize)
	}
	if c := uaCfgRecordingRules.MaxWriteConcurrency; c < 0 || c > recordingRulesMaxWriteConcurrency {
		return fmt.Errorf("setting 'max_write_concurrency' is invalid, only values between 0 and %d are allowed", recordingRulesMaxWriteConcurrency)
	}

	rrHeaders := iniFile.Section("recording_rules.custom_headers")
	rrHeadersKeys := rrHeaders.Keys()
	uaCfgRecordingRules.CustomHeaders = make(map[string]string, len(rrHeadersKeys))
	for _, key := range rrHeadersKeys {
		uaCfgRecordingRules.CustomHeaders[key.Name()] = key.Value()
	}

	uaCfg.RecordingRules = uaCfgRecordingRules

	uaCfg.MaxStateSaveConcurrency = ua.Key("max_state_save_concurrency").MustInt(1)

	uaCfg.StatePeriodicSaveInterval, err = gtime.ParseDuration(valueAsString(ua, "state_periodic_save_interval", (time.Minute * 5).String()))
	if err != nil {
		return err
	}

	uaCfg.StatePeriodicSaveBatchSize = ua.Key("state_periodic_save_batch_size").MustInt(1)

	uaCfg.StatePeriodicSaveJitterEnabled = ua.Key("state_periodic_save_jitter_enabled").MustBool(false)

	uaCfg.NotificationLogRetention, err = gtime.ParseDuration(valueAsString(ua, "notification_log_retention", (5 * 24 * time.Hour).String()))
	if err != nil {
		return err
	}

	uaCfg.ResolvedAlertRetention, err = gtime.ParseDuration(valueAsString(ua, "resolved_alert_retention", (15 * time.Minute).String()))
	if err != nil {
		return err
	}

	uaCfg.RuleVersionRecordLimit = ua.Key("rule_version_record_limit").MustInt(0)
	if uaCfg.RuleVersionRecordLimit < 0 {
		return fmt.Errorf("setting 'rule_version_record_limit' is invalid, only 0 or a positive integer are allowed")
	}

	uaCfg.RuleStatusSyncInterval = ua.Key("rule_status_sync_interval").MustDuration(schedulerDefaultRuleStatusSyncInterval)
	if uaCfg.RuleStatusSyncInterval <= 0 {
		return fmt.Errorf("setting 'rule_status_sync_interval' is invalid, only a positive duration is allowed")
	}

	uaCfg.DeletedRuleRetention = ua.Key("deleted_rule_retention").MustDuration(DefaultDeletedRuleRetention)
	if uaCfg.DeletedRuleRetention < 0 {
		return fmt.Errorf("setting 'deleted_rule_retention' is invalid, only 0 or a positive duration are allowed")
	}

	uaCfg.AlertmanagerMaxTemplateOutputSize = ua.Key("alertmanager_max_template_output_bytes").MustInt64(10485760)
	if uaCfg.AlertmanagerMaxTemplateOutputSize < 0 {
		return fmt.Errorf("setting 'alertmanager_max_template_output_bytes' is invalid, only 0 or a positive integer are allowed")
	}

	uaCfg.AlertmanagerMaxConfigSize = ua.Key("alertmanager_max_config_size_bytes").MustInt64(0)
	if uaCfg.AlertmanagerMaxConfigSize < 0 {
		return fmt.Errorf("setting 'alertmanager_max_config_size_bytes' is invalid, only 0 or a positive integer are allowed")
	}
	if !uaCfg.RemoteAlertmanager.Enabled {
		uaCfg.AlertmanagerMaxConfigSize = 0
	}

	uaCfg.BacktestingMaxEvaluations = ua.Key("backtesting_max_evaluations").MustInt(100)
	if uaCfg.BacktestingMaxEvaluations < 0 {
		uaCfg.BacktestingMaxEvaluations = 100
	}

	uaCfg.LimitEmailToOrgMembers = ua.Key("limit_email_to_org_members").MustBool(false)
	uaCfg.ExternalAlertmanagerUID = ua.Key("external_alertmanager_uid").MustString("")
	uaCfg.ExternalRulerUID = ua.Key("external_ruler_uid").MustString("")

	uaCfg.FolderLabelFullSyncInterval = ua.Key("folder_label_full_sync_interval").MustDuration(10 * time.Minute)
	if uaCfg.FolderLabelFullSyncInterval <= 0 {
		return fmt.Errorf("setting 'folder_label_full_sync_interval' is invalid, only a positive duration is allowed")
	}

	cfg.UnifiedAlerting = uaCfg
	return nil
}

func GetAlertmanagerDefaultConfiguration() string {
	return alertmanagerDefaultConfiguration
}

func splitTrim(s string, sep string) []string {
	spl := strings.Split(s, sep)
	for i := range spl {
		spl[i] = strings.TrimSpace(spl[i])
	}
	return spl
}
