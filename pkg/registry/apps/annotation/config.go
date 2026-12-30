package annotation

import (
	"time"

	"github.com/spf13/pflag"

	"github.com/grafana/grafana/pkg/services/annotations"
	"github.com/grafana/grafana/pkg/setting"
)

const (
	// cleanupInterval is how often the background cleanup runs
	cleanupInterval = 24 * time.Hour
	// defaultRetentionTTL is the default retention period for annotations.
	// 0 disables cleanup and retention-based write validation; a positive
	// value opts in to both.
	defaultRetentionTTL = 0
	// defaultMaxScopeCount caps how many scopes can be attached to a single
	// annotation. 0 means no scopes are allowed.
	defaultMaxScopeCount = 5
	// defaultFolderCacheTTL is how long a resolved dashboard->folder mapping is cached.
	defaultFolderCacheTTL = 30 * time.Second
)

// Config holds the store backend configuration for the annotation app.
type Config struct {
	StoreBackend string

	// General lifecycle configuration
	RetentionTTL time.Duration
	// MaxAge bounds how far in the past an annotation's time may be on write.
	// If unset, the retention TTL is used as the maximum age (if one is set).
	MaxAge time.Duration

	// gRPC store configuration
	GRPCAddress       string
	GRPCUseTLS        bool
	GRPCTLSCAFile     string
	GRPCTLSSkipVerify bool

	// Postgres store configuration
	PostgresConnectionString string
	PostgresMaxConnections   int
	PostgresMaxIdleConns     int
	PostgresConnMaxLifetime  time.Duration
	PostgresTagCacheTTL      time.Duration
	PostgresTagCacheSize     int

	// EnableLegacyID controls whether a grafana.app/legacyID label is generated
	// for new annotations and persisted in the store.
	EnableLegacyID bool

	// MaxScopeCount caps how many scopes can be attached to a single
	// annotation. 0 means no scopes are allowed. Negative values are
	// rejected by the settings loader.
	MaxScopeCount int

	// FolderCacheEnabled controls whether resolved dashboard->folder mappings are cached.
	FolderCacheEnabled bool
	// FolderCacheTTL is how long a resolved dashboard->folder mapping is cached.
	FolderCacheTTL time.Duration

	// CleanupSettings configures annotation pruning for the SQL backend's LifecycleManager.
	// Zero value (all limits unset) disables cleanup. Not used by memory or gRPC backends.
	CleanupSettings annotations.CleanupSettings
}

func (c *Config) AddFlags(flags *pflag.FlagSet) {
	// TODO: add cleanup flags when the SQL backend is supported in MT.
	flags.StringVar(&c.StoreBackend, "annotation.store-backend", "memory", "Annotation store backend: memory, grpc (deprecated), postgres, legacy-sql")
	flags.BoolVar(&c.EnableLegacyID, "annotation.enable-legacy-id", false, "Generate and persist grafana.app/legacyID labels for legacy API compatibility")

	// General lifecycle flags
	flags.DurationVar(&c.RetentionTTL, "annotation.retention-ttl", defaultRetentionTTL, "Retention TTL for annotations (old data will be cleaned up)")
	flags.DurationVar(&c.MaxAge, "annotation.max-age", 0, "Maximum age of an annotation's time on write (0 falls back to the retention TTL)")

	flags.IntVar(&c.MaxScopeCount, "annotation.max-scope-count", defaultMaxScopeCount, "Maximum number of scopes that can be attached to a single annotation")

	flags.BoolVar(&c.FolderCacheEnabled, "annotation.folder-cache-enabled", true, "Cache resolved dashboard->folder mappings on the annotation authz read path")
	flags.DurationVar(&c.FolderCacheTTL, "annotation.folder-cache-ttl", defaultFolderCacheTTL, "TTL for cached dashboard->folder mappings")

	// gRPC flags
	flags.StringVar(&c.GRPCAddress, "annotation.grpc-address", "", "gRPC server address for the annotation store")
	flags.BoolVar(&c.GRPCUseTLS, "annotation.grpc-use-tls", false, "Enable TLS for the annotation gRPC connection")
	flags.StringVar(&c.GRPCTLSCAFile, "annotation.grpc-tls-ca-file", "", "CA certificate file for the annotation gRPC connection")
	flags.BoolVar(&c.GRPCTLSSkipVerify, "annotation.grpc-tls-skip-verify", false, "Skip TLS verification for the annotation gRPC connection (insecure)")
	for _, name := range []string{"annotation.grpc-address", "annotation.grpc-use-tls", "annotation.grpc-tls-ca-file", "annotation.grpc-tls-skip-verify"} {
		_ = flags.MarkDeprecated(name, "the grpc annotation store backend will be removed in a future release")
	}

	// Postgres flags
	flags.StringVar(&c.PostgresConnectionString, "annotation.postgres-connection-string", "", "PostgreSQL connection string for annotation store")
	flags.IntVar(&c.PostgresMaxConnections, "annotation.postgres-max-connections", defaultMaxConnections, "Maximum number of connections in the Postgres pool")
	flags.IntVar(&c.PostgresMaxIdleConns, "annotation.postgres-max-idle-conns", defaultMaxIdleConns, "Maximum number of idle connections in the Postgres pool")
	flags.DurationVar(&c.PostgresConnMaxLifetime, "annotation.postgres-conn-max-lifetime", defaultConnMaxLifetime, "Maximum lifetime of a connection in the Postgres pool")
	flags.DurationVar(&c.PostgresTagCacheTTL, "annotation.postgres-tag-cache-ttl", defaultTagCacheTTL, "TTL for tag query cache")
	flags.IntVar(&c.PostgresTagCacheSize, "annotation.postgres-tag-cache-size", defaultTagCacheSize, "Size of the tag query cache")
}

func newConfigFromSettings(cfg *setting.Cfg) Config {
	return Config{
		StoreBackend:   cfg.AnnotationAppPlatform.StoreBackend,
		RetentionTTL:   cfg.AnnotationAppPlatform.RetentionTTL,
		MaxAge:         cfg.AnnotationAppPlatform.MaxAge,
		EnableLegacyID: cfg.AnnotationAppPlatform.EnableLegacyID,
		MaxScopeCount:  cfg.AnnotationAppPlatform.MaxScopeCount,

		FolderCacheEnabled: cfg.AnnotationAppPlatform.FolderCacheEnabled,
		FolderCacheTTL:     cfg.AnnotationAppPlatform.FolderCacheTTL,

		GRPCAddress:       cfg.AnnotationAppPlatform.GRPCAddress,
		GRPCUseTLS:        cfg.AnnotationAppPlatform.GRPCUseTLS,
		GRPCTLSCAFile:     cfg.AnnotationAppPlatform.GRPCTLSCAFile,
		GRPCTLSSkipVerify: cfg.AnnotationAppPlatform.GRPCTLSSkipVerify,

		PostgresConnectionString: cfg.AnnotationAppPlatform.PostgresConnectionString,
		PostgresMaxConnections:   cfg.AnnotationAppPlatform.PostgresMaxConnections,
		PostgresMaxIdleConns:     cfg.AnnotationAppPlatform.PostgresMaxIdleConns,
		PostgresConnMaxLifetime:  cfg.AnnotationAppPlatform.PostgresConnMaxLifetime,
		PostgresTagCacheTTL:      cfg.AnnotationAppPlatform.PostgresTagCacheTTL,
		PostgresTagCacheSize:     cfg.AnnotationAppPlatform.PostgresTagCacheSize,

		CleanupSettings: annotations.CleanupSettings{
			Alerting:  cfg.AlertingAnnotationCleanupSetting,
			API:       cfg.APIAnnotationCleanupSettings,
			Dashboard: cfg.DashboardAnnotationCleanupSettings,
		},
	}
}
