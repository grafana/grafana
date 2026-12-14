package setting

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/util/osutil"
	"gopkg.in/ini.v1"
)

func (cfg *Cfg) readVectorAllowedReadServices() error {
	policies, err := parseVectorServiceMap(cfg.Raw.Section("unified_storage").Key("vector_allowed_read_services").String(), "vector_allowed_read_services")
	if err != nil {
		return err
	}
	cfg.VectorAllowedReadServices = policies
	return nil
}

func (cfg *Cfg) readVectorSharedExternalCollections() error {
	policies, err := parseVectorServiceMap(cfg.Raw.Section("unified_storage").Key("vector_shared_external_collections").String(), "vector_shared_external_collections")
	if err != nil {
		return err
	}
	cfg.VectorSharedExternalCollections = policies
	return nil
}

func parseVectorServiceMap(value, setting string) (map[string][]string, error) {
	raw := strings.TrimSpace(value)
	if raw == "" {
		return nil, nil
	}
	var policies map[string][]string
	if err := json.Unmarshal([]byte(raw), &policies); err != nil {
		return nil, fmt.Errorf("unified_storage.%s: parse JSON object: %w", setting, err)
	}
	if policies == nil {
		return nil, fmt.Errorf("unified_storage.%s: expected JSON object", setting)
	}
	if err := validateVectorServiceMap(policies, setting); err != nil {
		return nil, err
	}
	return policies, nil
}

func validateVectorServiceMap(policies map[string][]string, setting string) error {
	for key, identities := range policies {
		group, resource, ok := strings.Cut(key, "/")
		if !ok || group == "" || resource == "" || strings.Contains(resource, "/") || strings.IndexFunc(key, unicode.IsSpace) >= 0 || strings.ContainsAny(key, "*?") {
			return fmt.Errorf("unified_storage.%s: invalid collection %q", setting, key)
		}
		if len(identities) == 0 {
			return fmt.Errorf("unified_storage.%s: collection %q requires a nonempty identity list", setting, key)
		}
		for _, identity := range identities {
			if identity == "" || strings.TrimSpace(identity) != identity {
				return fmt.Errorf("unified_storage.%s: collection %q has an empty or invalid identity", setting, key)
			}
		}
	}
	return nil
}

// knownUnifiedStorageKeys maps uppercased env-var-style key suffixes to their
// actual camelCase ini key names used in [unified_storage.*] sections.
var knownUnifiedStorageKeys = map[string]string{
	"DUALWRITERMODE":  "dualWriterMode",
	"ENABLEMIGRATION": "enableMigration",
}

const (
	PlaylistResource          = "playlists.playlist.grafana.app"
	FolderResource            = "folders.folder.grafana.app"
	DashboardResource         = "dashboards.dashboard.grafana.app"
	ShortURLResource          = "shorturls.shorturl.grafana.app"
	SnapshotResource          = "snapshots.dashboard.grafana.app"
	LibraryPanelResource      = "librarypanels.dashboard.grafana.app"
	StarsResource             = "stars.collections.grafana.app"
	PreferencesResource       = "preferences.preferences.grafana.app"
	DataSourceResources       = "datasources.datasource.grafana.app" // All datasources
	AppPluginSettingsResource = "app.plugins.grafana.app"            // All app plugin settings
	QueryCacheConfigResource  = "querycacheconfigs.querycaching.grafana.app"
	minimumKVLeaseTTL         = 10 * time.Second
	maximumKVLeaseTTL         = 10 * time.Minute
)

// MigratedUnifiedResources maps resources to a boolean indicating if migration is enabled by default
var MigratedUnifiedResources = map[string]bool{
	PlaylistResource:          true,  // Only Mode5!
	FolderResource:            true,  // Only Mode5!
	DashboardResource:         true,  // Only Mode5!
	ShortURLResource:          true,  // Only Mode5!
	SnapshotResource:          false, // Requires kubernetesSnapshots to be enabled by default
	LibraryPanelResource:      false, // Explicit migration opt-in; legacy storage remains the default
	StarsResource:             true,  // Only Mode5!
	PreferencesResource:       true,  // Only Mode5!
	DataSourceResources:       false,
	AppPluginSettingsResource: false,
	QueryCacheConfigResource:  false,
}

// applyUnifiedStorageEnvOverrides scans environment variables matching
// GF_UNIFIED_STORAGE_<resource>_<key> and creates the corresponding ini
// sections and keys. This allows users to configure unified_storage resource
// sections purely via environment variables without pre-defining them in an
// ini file.
//
// Storage configs in the ini file look like:
//
//	[unified_storage.{resource}.{group}]
//	<field> = <value>
//
// For example:
//
//	[unified_storage.playlists.playlist.grafana.app]
//	dualWriterMode = 2
//
// Kubernetes resource names (e.g., "dashboards.dashboard.grafana.app") never
// contain underscores — only dots and lowercase alphanumerics — so every
// underscore in the resource portion of the env var name maps unambiguously
// back to a dot. The key names are matched from a known list
// ([knownUnifiedStorageKeys]) to preserve their original camelCase.
//
// Env vars that do not match a known camelCase resource suffix are treated
// as keys on the bare [unified_storage] section (lowercased snake_case),
// e.g. GF_UNIFIED_STORAGE_MIGRATION_CACHE_SIZE_KB → migration_cache_size_kb.
func (cfg *Cfg) applyUnifiedStorageEnvOverrides() {
	envPrefix := EnvSectionPrefix("unified_storage")

	for _, env := range os.Environ() {
		if !strings.HasPrefix(env, envPrefix) {
			continue
		}
		before, after, ok := strings.Cut(env, "=")
		if !ok {
			continue
		}
		envKey := before
		envValue := after
		if envValue == "" {
			continue
		}

		remainder := envKey[len(envPrefix):]

		// Try to match a known key suffix. The key is always the last component
		// after the final underscore that matches a known key name.
		matched := false
		for envKeySuffix, iniKeyName := range knownUnifiedStorageKeys {
			suffix := "_" + envKeySuffix
			if !strings.HasSuffix(remainder, suffix) {
				continue
			}
			resourceEnv := remainder[:len(remainder)-len(suffix)]
			if resourceEnv == "" {
				continue
			}
			// Reconstruct the resource name: lowercase with underscores → dots.
			resourceName := strings.ToLower(strings.ReplaceAll(resourceEnv, "_", "."))
			sectionName := "unified_storage." + resourceName
			cfg.Raw.Section(sectionName).Key(iniKeyName).SetValue(envValue)
			cfg.appliedEnvOverrides = append(cfg.appliedEnvOverrides,
				fmt.Sprintf("%s=%s", envKey, RedactedValue(envKey, envValue)))
			matched = true
			break
		}
		if matched {
			continue
		}

		// Fallback: bare [unified_storage] section key (lowercased snake_case).
		keyName := strings.ToLower(remainder)
		if keyName == "" {
			continue
		}
		cfg.Raw.Section("unified_storage").Key(keyName).SetValue(envValue)
		cfg.appliedEnvOverrides = append(cfg.appliedEnvOverrides,
			fmt.Sprintf("%s=%s", envKey, RedactedValue(envKey, envValue)))
	}
}

// read storage configs from ini file. They look like:
// [unified_storage.<group>.<resource>]
// <field> = <value>
// e.g.
// [unified_storage.playlists.playlist.grafana.app]
// dualWriterMode = 2
func (cfg *Cfg) setUnifiedStorageConfig() {
	// Pre-create sections from GF_UNIFIED_STORAGE_* env vars so that
	// resource sections can be configured purely via environment variables.
	cfg.applyUnifiedStorageEnvOverrides()

	storageConfig := make(map[string]UnifiedStorageConfig)
	sections := cfg.Raw.Sections()
	for _, section := range sections {
		sectionName := section.Name()
		if !strings.HasPrefix(sectionName, "unified_storage.") {
			continue
		}
		// the resource name is the part after the first dot
		resourceName := strings.SplitAfterN(sectionName, ".", 2)[1]

		// The resource specific settings do not apply
		if MigratedUnifiedResources[resourceName] {
			cfg.Logger.Warn("Unified storage config has no effect for fully migrated resources", "resource", resourceName)
		}

		// parse dualWriter modes from the section
		dualWriterMode := section.Key("dualWriterMode").MustInt(0)

		// The app settings wildcard selects a writer mode and has no resource to migrate.
		enableMigration := MigratedUnifiedResources[resourceName]
		if resourceName != AppPluginSettingsWildcard && section.HasKey("enableMigration") {
			enableMigration = section.Key("enableMigration").MustBool(MigratedUnifiedResources[resourceName])
		}

		storageConfig[resourceName] = UnifiedStorageConfig{
			DualWriterMode:  rest.DualWriterMode(dualWriterMode),
			EnableMigration: enableMigration,
		}
	}
	cfg.UnifiedStorage = storageConfig

	// Set indexer config for unified storage
	section := cfg.Raw.Section("unified_storage")
	cfg.UnifiedStorageClusterSlug = strings.TrimSpace(section.Key("cluster_slug").String())
	cfg.MigrationCacheSizeKB = section.Key("migration_cache_size_kb").MustInt(1000000)
	cfg.MigrationParquetBuffer = section.Key("migration_parquet_buffer").MustBool(false)
	cfg.MigrationChunkedWrites = section.Key("migration_chunked_writes").MustBool(false)
	cfg.MigrationChunkMaxBytes = section.Key("migration_chunk_max_bytes").MustInt64(256 * 1024 * 1024)
	cfg.MigrationStatementTimeout = postgresStatementTimeout(section.Key("migration_statement_timeout").MustDuration(0))
	cfg.DisableLegacyTableRename = section.Key("disable_legacy_table_rename").MustBool(false)
	cfg.RenameWaitDeadline = section.Key("rename_wait_deadline").MustDuration(time.Minute)
	cfg.UnifiedStorageAuthzExemptionEnabled = section.Key("authz_exemption_enabled").MustBool(false)
	cfg.UnifiedStorageAuthzExemptResources = parseCommaSeparatedList(section.Key("authz_exempt_resources").String())
	cfg.HybridSearchDefaultResources = parseCommaSeparatedList(section.Key("hybrid_search_default_resources").String())
	cfg.SearchInjectFailuresPercent = section.Key("search_inject_failures_percent").MustInt(0)
	if cfg.SearchInjectFailuresPercent < 0 {
		cfg.SearchInjectFailuresPercent = 0
	} else if cfg.SearchInjectFailuresPercent > 100 {
		cfg.SearchInjectFailuresPercent = 100
	}
	cfg.EnableSearch = section.Key("enable_search").MustBool(true)
	cfg.ExternalSearchAdapterAddress = strings.TrimSpace(section.Key("external_search_adapter_address").String())
	// Zero values keep the search.PostRankAuthzConfig.effective() defaults.
	cfg.SearchPostRankAuthzOverFetchFactor = section.Key("search_post_rank_authz_over_fetch_factor").MustInt(0)
	cfg.SearchPostRankAuthzMaxWindow = section.Key("search_post_rank_authz_max_window").MustInt(0)
	cfg.SearchPostRankAuthzMaxCandidates = section.Key("search_post_rank_authz_max_candidates").MustInt(0)
	cfg.SearchPostRankAuthzFacetSampleSize = section.Key("search_post_rank_authz_facet_sample_size").MustInt(0)
	cfg.SearchPostRankAuthzExactCountThreshold = max(0, section.Key("search_post_rank_authz_exact_count_threshold").MustInt(0))
	cfg.EnableVectorBackend = section.Key("vector_backend").MustBool(false)
	cfg.EnableVectorStore = section.Key("vector_store_enabled").MustBool(false)
	cfg.VectorAllowedInternalCollections = section.Key("vector_allowed_internal_collections").Strings(",")
	if len(cfg.VectorAllowedInternalCollections) == 0 {
		cfg.VectorAllowedInternalCollections = []string{"dashboard.grafana.app/dashboards"}
	}
	cfg.VectorAllowedExternalCollections = section.Key("vector_allowed_external_collections").Strings(",")
	cfg.VectorAllowedWriteServices = section.Key("vector_allowed_write_services").Strings(",")
	cfg.VectorIndexingEnabled = section.Key("vector_indexing_enabled").MustBool(false)
	cfg.VectorBackfillPageSize = section.Key("vector_backfill_page_size").MustInt(0)
	cfg.VectorReconcilerInterval = section.Key("vector_reconciler_interval").MustDuration(time.Minute)
	// Full aggregate scan of the embeddings table; hourly by default, zero disables.
	cfg.VectorEmbeddingCountInterval = section.Key("vector_embedding_count_interval").MustDuration(time.Hour)
	cfg.applyMigrationEnforcements()
	cfg.EnableSearchClient = section.Key("enable_search_client").MustBool(false)
	cfg.SearchClientForwardAuthEnabled = section.Key("search_client_forward_auth_enabled").MustBool(false)
	cfg.MaxPageSizeBytes = section.Key("max_page_size_bytes").MustInt(0)
	cfg.AuthorizeBeforeFetchEnabled = section.Key("authorize_before_fetch_enabled").MustBool(false)
	cfg.IndexPath = section.Key("index_path").String()
	cfg.IndexWorkers = section.Key("index_workers").MustInt(10)
	cfg.IndexRebuildWorkers = section.Key("index_rebuild_workers").MustInt(5)
	cfg.EnableSharding = section.Key("enable_sharding").MustBool(false)
	cfg.QOSEnabled = section.Key("qos_enabled").MustBool(false)
	cfg.QOSNumberWorker = section.Key("qos_num_worker").MustInt(16)
	cfg.QOSMaxSizePerTenant = section.Key("qos_max_size_per_tenant").MustInt(1000)
	cfg.QOSMaxConcurrentPerTenant = section.Key("qos_max_concurrent_per_tenant").MustInt(0)
	cfg.MemberlistBindAddr = section.Key("memberlist_bind_addr").String()
	cfg.MemberlistAdvertiseAddr = section.Key("memberlist_advertise_addr").String()
	cfg.MemberlistAdvertisePort = section.Key("memberlist_advertise_port").MustInt(7946)
	cfg.MemberlistJoinMember = section.Key("memberlist_join_member").String()
	cfg.MemberlistClusterLabel = section.Key("memberlist_cluster_label").String()
	cfg.MemberlistClusterLabelVerificationDisabled = section.Key("memberlist_cluster_label_verification_disabled").MustBool(false)
	cfg.SearchRingReplicationFactor = section.Key("search_ring_replication_factor").MustInt(1)
	cfg.SearchRingExtendReplicaSet = section.Key("search_ring_extend_replica_set").MustBool(true)
	cfg.InstanceID = section.Key("instance_id").String()
	cfg.IndexFileThreshold = section.Key("index_file_threshold").MustInt(10)
	cfg.IndexMinCount = section.Key("index_min_count").MustInt(1)
	// default to 24 hours because usage insights summarizes the data every 24 hours
	cfg.IndexRebuildInterval = section.Key("index_rebuild_interval").MustDuration(24 * time.Hour)
	cfg.IndexCacheTTL = section.Key("index_cache_ttl").MustDuration(10 * time.Minute)
	cfg.IndexCacheTTLIdleOnly = section.Key("index_cache_ttl_idle_only").MustBool(false)
	cfg.IndexMinUpdateInterval = section.Key("index_min_update_interval").MustDuration(0)
	cfg.IndexModificationCacheTTL = section.Key("index_modification_cache_ttl").MustDuration(0)
	// Off by default: this builds a global index per namespace, holding the
	// dashboards and folders already covered by their own indexes.
	cfg.GlobalSearchIndexEnabled = section.Key("global_search_index_enabled").MustBool(false)
	cfg.GlobalSearchIndexStartupBuild = section.Key("global_search_index_startup_build").MustBool(false)
	// Well under the 24h a closed index's files stay on disk
	// (disk_index_cleanup_unopened_grace_period), so the next search can still reopen them.
	cfg.GlobalSearchIndexIdleTimeout = section.Key("global_search_index_idle_timeout").MustDuration(6 * time.Hour)
	cfg.SprinklesApiServer = section.Key("sprinkles_api_server").String()
	cfg.SprinklesApiServerPageLimit = section.Key("sprinkles_api_server_page_limit").MustInt(10000)
	cfg.CACertPath = section.Key("ca_cert_path").String()
	cfg.HttpsSkipVerify = section.Key("https_skip_verify").MustBool(false)
	cfg.ResourceServerJoinRingTimeout = section.Key("resource_server_join_ring_timeout").MustDuration(10 * time.Second)

	// quotas/limits config
	cfg.OverridesFilePath = section.Key("overrides_path").String()
	cfg.OverridesReloadInterval = section.Key("overrides_reload_period").MustDuration(30 * time.Second)
	cfg.EnforcedQuotaResources = parseCommaSeparatedList(section.Key("enforce_quotas_resources").MustString(""))
	cfg.LoggedQuotaResources = parseCommaSeparatedList(section.Key("log_quotas_resources").MustString(""))
	cfg.QuotasErrorMessageSupportInfo = section.Key("quotas_error_message_support_info").MustString("Please contact your administrator to increase it.")

	// tenant watcher
	cfg.TenantApiServerAddress = section.Key("tenant_api_server_address").String()
	cfg.TenantWatcherAllowInsecureTLS = section.Key("tenant_watcher_allow_insecure_tls").MustBool(false)
	cfg.TenantWatcherCAFile = section.Key("tenant_watcher_ca_file").String()
	cfg.TenantWatcherUsePolling = section.Key("tenant_watcher_use_polling").MustBool(false)
	cfg.TenantWatcherPollInterval = section.Key("tenant_watcher_poll_interval").MustDuration(1 * time.Hour)

	// search manifest watcher
	cfg.ManifestApiServerAddress = section.Key("manifest_api_server_address").String()
	cfg.ManifestDiscoveryAddress = section.Key("manifest_discovery_url").String()
	cfg.ManifestDiscoveryAudience = section.Key("manifest_discovery_audience").String()
	cfg.ManifestWatcherAllowInsecureTLS = section.Key("manifest_watcher_allow_insecure_tls").MustBool(false)
	cfg.ManifestWatcherCAFile = section.Key("manifest_watcher_ca_file").String()
	cfg.ManifestWatcherPollInterval = section.Key("manifest_watcher_poll_interval").MustDuration(1 * time.Hour)

	// tenant deleter
	cfg.EnableTenantDeleter = section.Key("tenant_deleter_enabled").MustBool(false)
	cfg.TenantDeleterDryRun = section.Key("tenant_deleter_dry_run").MustBool(true)
	cfg.TenantDeleterInterval = section.Key("tenant_deleter_interval").MustDuration(1 * time.Hour)

	// garbage collection
	cfg.EnableGarbageCollection = section.Key("garbage_collection_enabled").MustBool(true)
	cfg.GarbageCollectionDryRun = section.Key("garbage_collection_dry_run").MustBool(false)
	cfg.BlobGarbageCollectionEnabled = section.Key("blob_garbage_collection_enabled").MustBool(false)
	cfg.BlobGarbageCollectionDryRun = section.Key("blob_garbage_collection_dry_run").MustBool(true)
	cfg.GarbageCollectionInterval = section.Key("garbage_collection_interval").MustDuration(15 * time.Minute)
	cfg.GarbageCollectionBatchSize = section.Key("garbage_collection_batch_size").MustInt(100)
	cfg.GarbageCollectionBatchWait = section.Key("garbage_collection_batch_wait").MustDuration(1 * time.Second)
	cfg.GarbageCollectionMaxAge = section.Key("garbage_collection_max_age").MustDuration(7 * 24 * time.Hour)
	cfg.DashboardsGarbageCollectionMaxAge = section.Key("dashboards_garbage_collection_max_age").MustDuration(365 * 24 * time.Hour)

	cfg.EventRetentionPeriod = section.Key("event_retention_period").MustDuration(1 * time.Hour)
	cfg.EventPruningInterval = section.Key("event_pruning_interval").MustDuration(5 * time.Minute)
	cfg.SearchLookback = section.Key("search_lookback").MustDuration(1 * time.Second)
	// Unset leaves each notifier its own default: 100ms for legacy SQL watches
	// fed from NATS, 3s otherwise.
	cfg.NotifierSettleDelay = section.Key("notifier_settle_delay").MustDuration(0)
	cfg.ResourceVersionBatchTransactionTimeout = section.Key("resource_version_batch_transaction_timeout").MustDuration(5 * time.Second)
	cfg.ResourceVersionMaxWait = section.Key("resource_version_max_wait").MustDuration(time.Second)

	// TTL for caching statusReader results in the dynamic dualwrite service. 0 = no expiration.
	cfg.StorageModeCacheTTL = section.Key("storage_mode_cache_ttl").MustDuration(5 * time.Second)

	// use sqlkv (resource/sqlkv) instead of the sql backend (sql/backend) as the StorageServer
	cfg.EnableSQLKVBackend = section.Key("enable_sqlkv_backend").MustBool(false)
	// Seeding needs the global write order only the KV backend has. It defaults
	// on only with the NATS notifier, the combination Grafana Cloud runs.
	cfg.explicitWatchSettings.seededWatches = explicitlySet(section, "seeded_watches_enabled")
	cfg.SeededWatchesEnabled = section.Key("seeded_watches_enabled").
		MustBool(cfg.localStorageBackend() == localStorageBackendKV && cfg.NATSNotifierActive())
	for _, ignored := range cfg.ignoredWatchSettings() {
		cfg.Logger.Warn("Watch setting has no effect", "setting", ignored.setting, "reason", ignored.reason)
	}
	cfg.KeyPathReconciliationEnabled = section.Key("key_path_reconciliation_enabled").MustBool(true)
	// TTL for per-resource write leases; 0 uses the backend default (10s).
	cfg.KVLeaseTTL = section.Key("kv_lease_ttl").MustDuration(0)
	if cfg.KVLeaseTTL > 0 && cfg.KVLeaseTTL < minimumKVLeaseTTL {
		cfg.Logger.Warn("kv_lease_ttl is below the minimum, overriding", "configured", cfg.KVLeaseTTL, "minimum", minimumKVLeaseTTL)
		cfg.KVLeaseTTL = minimumKVLeaseTTL
	} else if cfg.KVLeaseTTL > maximumKVLeaseTTL {
		cfg.Logger.Warn("kv_lease_ttl is above the maximum, overriding", "configured", cfg.KVLeaseTTL, "maximum", maximumKVLeaseTTL)
		cfg.KVLeaseTTL = maximumKVLeaseTTL
	}

	cfg.MaxFileIndexAge = section.Key("max_file_index_age").MustDuration(0)
	cfg.MinFileIndexBuildVersion = section.Key("min_file_index_build_version").MustString("")

	// Index snapshot settings
	cfg.IndexSnapshotEnabled = section.Key("index_snapshot_enabled").MustBool(false)
	cfg.IndexSnapshotKVChunkConcurrency = section.Key("index_snapshot_kv_chunk_concurrency").MustInt(1)
	cfg.IndexSnapshotKVChunkSizeMiB = section.Key("index_snapshot_kv_chunk_size_mib").MustInt(0)
	cfg.IndexSnapshotThreshold = section.Key("index_snapshot_threshold").MustInt(5000)
	if cfg.IndexSnapshotThreshold < cfg.IndexFileThreshold {
		cfg.Logger.Warn("index_snapshot_threshold is smaller than index_file_threshold, overriding", "configured", cfg.IndexSnapshotThreshold, "index_file_threshold", cfg.IndexFileThreshold)
		cfg.IndexSnapshotThreshold = cfg.IndexFileThreshold
	}
	cfg.IndexSnapshotMaxAge = section.Key("index_snapshot_max_age").MustDuration(7 * 24 * time.Hour)
	if cfg.IndexSnapshotMaxAge < cfg.MaxFileIndexAge {
		cfg.Logger.Warn("index_snapshot_max_age is smaller than max_file_index_age, overriding", "configured", cfg.IndexSnapshotMaxAge, "max_file_index_age", cfg.MaxFileIndexAge)
		cfg.IndexSnapshotMaxAge = cfg.MaxFileIndexAge
	}
	cfg.IndexSnapshotCleanupGracePeriod = section.Key("index_snapshot_cleanup_grace_period").MustDuration(30 * time.Minute)

	// Periodic on-disk cleanup of leftover bleve index folders.
	// disk_index_cleanup_interval = 0 disables the loop (default).
	cfg.DiskIndexCleanupInterval = section.Key("disk_index_cleanup_interval").MustDuration(0)
	cfg.DiskIndexCleanupGracePeriod = section.Key("disk_index_cleanup_grace_period").MustDuration(time.Hour)
	// disk_index_cleanup_unopened_grace_period only applies to the newest on-disk
	// index for a resource this pod owns but has not opened in this process.
	// Keeping it longer lets a later BuildIndex for that resource reuse the
	// existing index instead of rebuilding from scratch.
	cfg.DiskIndexCleanupUnopenedGracePeriod = section.Key("disk_index_cleanup_unopened_grace_period").MustDuration(24 * time.Hour)

	// Vector storage (separate pgvector database)
	vectorSection := cfg.Raw.Section("database_vector")
	cfg.VectorDBHost = vectorSection.Key("db_host").String()
	cfg.VectorDBPort = vectorSection.Key("db_port").MustString("5432")
	cfg.VectorDBName = vectorSection.Key("db_name").String()
	cfg.VectorDBUser = vectorSection.Key("db_user").String()
	cfg.VectorDBPassword = vectorSection.Key("db_password").String()
	cfg.VectorDBSSLMode = vectorSection.Key("db_sslmode").MustString("disable")
	cfg.VectorPromotionThreshold = vectorSection.Key("promotion_threshold").MustInt(10000)
	cfg.VectorPromoterInterval = vectorSection.Key("promoter_interval").MustDuration(0) // zero means disabled

	// Per-tenant query-embedding cache + rate limit.
	cfg.VectorQueryCacheEnabled = vectorSection.Key("query_cache_enabled").MustBool(true)
	cfg.VectorQueryCacheMaxPerTenant = vectorSection.Key("query_cache_max_per_tenant").MustInt(1000)
	cfg.VectorRateLimitEnabled = vectorSection.Key("rate_limit_enabled").MustBool(true)
	cfg.VectorRateLimitPerTenant = vectorSection.Key("rate_limit_per_tenant").MustInt(60)
	cfg.VectorRateLimitWindow = vectorSection.Key("rate_limit_window").MustDuration(time.Minute)

	// Embedding provider for the VectorSearch RPC. Empty = disabled (RPC
	// returns Unimplemented). When set, the matching provider's connection
	// fields must also be configured.
	embedSection := cfg.Raw.Section("vector_embedder")
	cfg.EmbeddingProvider = embedSection.Key("provider").String()
	cfg.VertexProjectID = embedSection.Key("vertex_project_id").String()
	cfg.VertexLocation = embedSection.Key("vertex_location").MustString("us-central1")
	cfg.VertexModel = embedSection.Key("vertex_model").MustString("gemini-embedding-001")
	cfg.VertexDimensions = embedSection.Key("vertex_dimensions").MustInt(768)
	cfg.VertexBatchSize = embedSection.Key("vertex_batch_size").MustInt(50)
	cfg.BedrockRegion = embedSection.Key("bedrock_region").MustString("us-east-1")
	cfg.BedrockModel = embedSection.Key("bedrock_model").MustString("cohere.embed-v4:0")
	cfg.BedrockDimensions = embedSection.Key("bedrock_dimensions").MustInt(1024)
	cfg.BedrockBatchSize = embedSection.Key("bedrock_batch_size").MustInt(50)
	cfg.BedrockMaxAttempts = embedSection.Key("bedrock_max_attempts").MustInt(5)
	cfg.AzureEndpoint = embedSection.Key("azure_endpoint").String()
	cfg.AzureDeployment = embedSection.Key("azure_deployment").MustString("text-embedding-3-small")
	cfg.AzureAPIVersion = embedSection.Key("azure_api_version").MustString("2024-02-01")
	cfg.AzureDimensions = embedSection.Key("azure_dimensions").MustInt(1024)
	cfg.AzureBatchSize = embedSection.Key("azure_batch_size").MustInt(50)

	// Rerank provider for the HybridSearch RPC. Empty = disabled (results
	// keep their RRF ordering and min_relevance is a no-op). When set, the
	// matching provider's connection fields must also be configured.
	rerankSection := cfg.Raw.Section("vector_reranker")
	cfg.RerankProvider = rerankSection.Key("provider").String()
	cfg.RerankVertexProjectID = rerankSection.Key("vertex_project_id").String()
	cfg.RerankVertexLocation = rerankSection.Key("vertex_location").MustString("global")
	cfg.RerankVertexModel = rerankSection.Key("vertex_model").MustString("semantic-ranker-fast-004")
	cfg.RerankBedrockRegion = rerankSection.Key("bedrock_region").MustString("us-east-1")
	cfg.RerankBedrockModel = rerankSection.Key("bedrock_model").MustString("cohere.rerank-v3-5:0")
	cfg.RerankHedgeDelay = rerankSection.Key("hedge_delay").MustDuration(500 * time.Millisecond)
}

func (cfg *Cfg) ValidateSharedVectorConfig() error {
	if err := validateVectorServiceMap(cfg.VectorSharedExternalCollections, "vector_shared_external_collections"); err != nil {
		return err
	}
	legacy := make(map[string]struct{}, len(cfg.VectorAllowedInternalCollections)+len(cfg.VectorAllowedExternalCollections))
	for _, name := range append(append([]string{}, cfg.VectorAllowedInternalCollections...), cfg.VectorAllowedExternalCollections...) {
		legacy[strings.TrimSpace(name)] = struct{}{}
	}
	for name := range cfg.VectorSharedExternalCollections {
		if _, ok := legacy[name]; ok {
			return fmt.Errorf("shared vector collection %q overlaps legacy enrollment", name)
		}
	}
	return nil
}

// applyMigrationEnforcements enforces unified storage migration configs when migrations should run,
// or disables local search when a remote search server is configured.
func (cfg *Cfg) applyMigrationEnforcements() {
	if !cfg.ShouldRunMigrations() {
		cfg.Logger.Info("Unified migration configs enforcement disabled", "storage_type", cfg.UnifiedStorageType(), "target", cfg.Target)
		if cfg.shouldProxySearchRemotely() {
			cfg.EnableSearch = false
		}
		return
	}

	cfg.Logger.Info("Unified migration configs enforced", "storage_type", cfg.UnifiedStorageType(), "target", cfg.Target)

	section := cfg.Raw.Section("unified_storage")
	if !cfg.EnableSearch {
		cfg.Logger.Info("Enforcing enable_search for unified storage")
		section.Key("enable_search").SetValue("true")
		cfg.EnableSearch = true
	}
	for resource, enabledByDefault := range MigratedUnifiedResources {
		resourceCfg, ok := cfg.UnifiedStorage[resource]
		if ok {
			if !resourceCfg.EnableMigration {
				cfg.Logger.Info("Resource migration disabled", "resource", resource)
				continue
			}
			cfg.Logger.Info("Overriding unified storage config for migrated resource", "resource", resource, "old_config", resourceCfg)
		} else if !enabledByDefault {
			continue
		}
		cfg.Logger.Info("Enforcing mode 5 for resource in unified storage", "resource", resource)
		cfg.UnifiedStorage[resource] = UnifiedStorageConfig{
			DualWriterMode:         5,
			EnableMigration:        true,
			AutoMigrationThreshold: resourceCfg.AutoMigrationThreshold,
		}
	}
}

func isTargetEligibleForMigrations(targets []string) bool {
	return slices.Contains(targets, "all") || slices.Contains(targets, "core")
}

// shouldProxySearchRemotely reports whether local search should be disabled in
// favor of a remote search server. This is true when a search_server_address is
// configured and the current target is not a dedicated search-server (which
// needs local indexing to serve search RPCs).
func (cfg *Cfg) shouldProxySearchRemotely() bool {
	apiserverCfg := cfg.SectionWithEnvOverrides("grafana-apiserver")
	return apiserverCfg.Key("search_server_address").MustString("") != "" &&
		!slices.Contains(cfg.Target, "search-server")
}

// StorageServicesEnabled reports whether this process should run the unified
// storage background jobs that write, such as garbage collection and event
// pruning. Only the process that runs the storage server may run them,
// otherwise every replica would delete data on its own. A process with no
// module targets, or with the "all" target, does everything itself.
func (cfg *Cfg) StorageServicesEnabled() bool {
	return len(cfg.Target) == 0 ||
		slices.Contains(cfg.Target, "all") ||
		slices.Contains(cfg.Target, "storage-server")
}

// ShouldRunMigrations reports whether data migrations to unified storage should run.
func (cfg *Cfg) ShouldRunMigrations() bool {
	return cfg.UnifiedStorageType() == "unified" &&
		isTargetEligibleForMigrations(cfg.Target)
}

func parseCommaSeparatedList(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

// UnifiedStorageType returns the configured storage type without creating or mutating keys.
// Precedence: env > ini > default ("unified").
// Used to decide unified storage behavior early without side effects.
func (cfg *Cfg) UnifiedStorageType() string {
	const (
		grafanaAPIServerSectionName = "grafana-apiserver"
		storageTypeKeyName          = "storage_type"
		defaultStorageType          = "unified"
	)
	if envStorageType := (osutil.RealEnv{}).Getenv(EnvKey(grafanaAPIServerSectionName, storageTypeKeyName)); envStorageType != "" {
		return envStorageType
	}
	if cfg.Raw.Section(grafanaAPIServerSectionName).HasKey(storageTypeKeyName) {
		return cfg.Raw.Section(grafanaAPIServerSectionName).Key(storageTypeKeyName).Value()
	}
	return defaultStorageType
}

// localStorageBackend is the storage backend this process runs for unified storage.
type localStorageBackend int

const (
	// localStorageBackendNone: unified-grpc talks to a storage server that runs
	// elsewhere and reads its own settings.
	localStorageBackendNone localStorageBackend = iota
	// localStorageBackendFile is the badger file store, which takes no NATS options.
	localStorageBackendFile
	// localStorageBackendSQL is the legacy SQL backend.
	localStorageBackendSQL
	// localStorageBackendKV is the KV backend, over SQL or over gRPC.
	localStorageBackendKV
)

// localStorageBackend mirrors how the storage backend is picked from storage_type
// and enable_sqlkv_backend.
func (cfg *Cfg) localStorageBackend() localStorageBackend {
	switch cfg.UnifiedStorageType() {
	case "unified-grpc":
		return localStorageBackendNone
	case "file":
		return localStorageBackendFile
	case "unified-kv-grpc":
		return localStorageBackendKV
	}
	if cfg.EnableSQLKVBackend {
		return localStorageBackendKV
	}
	return localStorageBackendSQL
}

// NATSNotifierActive reports whether the local storage backend feeds watches
// from the NATS bus rather than polling the database.
func (cfg *Cfg) NATSNotifierActive() bool {
	if !cfg.NATS.Enabled || !cfg.NATS.Notifier {
		return false
	}
	switch cfg.localStorageBackend() {
	case localStorageBackendSQL, localStorageBackendKV:
		return true
	default:
		return false
	}
}

type explicitWatchSettings struct {
	notifier            bool
	notifierWatchMaxAge bool
	seededWatches       bool
}

type ignoredWatchSetting struct {
	setting string
	reason  string
}

// ignoredWatchSettings lists the watch settings that are set explicitly but
// that the local storage backend does not use, so a misconfiguration shows up
// at startup instead of as watches that quietly behave differently. Defaults
// never show up here: they already follow the backend.
func (cfg *Cfg) ignoredWatchSettings() []ignoredWatchSetting {
	backend := cfg.localStorageBackend()
	if backend == localStorageBackendNone {
		return nil
	}
	natsActive := cfg.NATSNotifierActive()
	notifierReason := "the NATS notifier is off"
	switch {
	case !cfg.NATS.Enabled:
		notifierReason = "NATS is disabled"
	case backend == localStorageBackendFile:
		notifierReason = "the file storage backend does not use NATS"
	}

	explicit := cfg.explicitWatchSettings
	var ignored []ignoredWatchSetting
	if explicit.notifier && cfg.NATS.Notifier && !natsActive {
		ignored = append(ignored, ignoredWatchSetting{setting: "[nats] notifier", reason: notifierReason})
	}
	if explicit.notifierWatchMaxAge && cfg.NATS.NotifierWatchMaxAge > 0 && !natsActive {
		ignored = append(ignored, ignoredWatchSetting{setting: "[nats] notifier_watch_max_age", reason: notifierReason})
	}
	if explicit.seededWatches && cfg.SeededWatchesEnabled && backend == localStorageBackendSQL {
		ignored = append(ignored, ignoredWatchSetting{setting: "[unified_storage] seeded_watches_enabled", reason: "the legacy SQL backend cannot seed watches"})
	}
	return ignored
}

// explicitlySet reports whether key has a value: conf/defaults.ini ships some
// keys empty so that their defaults can depend on other settings.
func explicitlySet(section *ini.Section, key string) bool {
	return section.HasKey(key) && strings.TrimSpace(section.Key(key).String()) != ""
}

const (
	AppPluginSettingsResource = "app.plugins.grafana.app"
	AppPluginSettingsWildcard = "app.*-app"
)

// ResolveAppSettingsStorageConfig gives the shared mode precedence over every
// plugin. Migration settings belong to the shared resource alone.
func ResolveAppSettingsStorageConfig(configs map[string]UnifiedStorageConfig, key string) (UnifiedStorageConfig, bool) {
	if shared, ok := configs[AppPluginSettingsResource]; ok {
		return UnifiedStorageConfig{DualWriterMode: shared.DualWriterMode}, true
	}
	if specific, ok := configs[key]; ok {
		return specific, true
	}
	wildcard, ok := configs[AppPluginSettingsWildcard]
	return UnifiedStorageConfig{DualWriterMode: wildcard.DualWriterMode}, ok
}

// UnifiedStorageConfig resolves app settings on read because plugins can load
// after startup, when the shared map is already in use.
func (cfg *Cfg) UnifiedStorageConfig(resource string) UnifiedStorageConfig {
	id, ok := strings.CutPrefix(resource, "app.")
	if !ok || !strings.Contains(id, "-") || strings.Contains(id, ".") || resource == AppPluginSettingsWildcard {
		return cfg.UnifiedStorage[resource]
	}
	// The router also accepts IDs without an -app suffix. Only the legacy
	// wildcard requires that suffix for plugins loaded after startup.
	if _, shared := cfg.UnifiedStorage[AppPluginSettingsResource]; !shared && !strings.HasSuffix(id, "-app") {
		return cfg.UnifiedStorage[resource]
	}
	config, _ := ResolveAppSettingsStorageConfig(cfg.UnifiedStorage, resource)
	return config
}

// EnableMode5 enables migration and sets mode 5 for a resource.
func (cfg *Cfg) EnableMode5(resource string) {
	if cfg.UnifiedStorage == nil {
		cfg.UnifiedStorage = make(map[string]UnifiedStorageConfig)
	}
	config := cfg.UnifiedStorage[resource]
	config.DualWriterMode = rest.Mode5
	config.EnableMigration = true
	cfg.UnifiedStorage[resource] = config
}

// postgresStatementTimeout keeps a positive timeout within what Postgres accepts: whole milliseconds up
// to 2147483647. A larger value fails the SET at migration startup, and a sub-millisecond one would
// become 0, which disables the timeout.
func postgresStatementTimeout(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	return min(max(d, time.Millisecond), math.MaxInt32*time.Millisecond)
}
