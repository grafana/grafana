package resource

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource/lease"
)

// callerSuppliedFields lists the options NewKVBackendOptions does not set, and
// why. A field that is neither set nor listed here fails the test below, so
// adding an option forces a decision about where its value comes from.
var callerSuppliedFields = map[string]string{
	"KvStore":                   "the store itself; chosen by the wiring",
	"Reg":                       "metrics registry owned by the caller",
	"Log":                       "logger owned by the caller",
	"DBKeepAlive":               "reference to the caller's database provider",
	"ReconcileKeyPaths":         "SQL history repair injected only by the SQL backend wiring",
	"GCGate":                    "shared with the caller's startup sequencing",
	"UseChannelNotifier":        "derived from high-availability detection, not from a single setting",
	"EventPublisher":            "NATS publisher injected by the caller",
	"WatchNotificationMetadata": "set together with EventPublisher by the caller",
	"WatchInvalidator":          "shared watch invalidation injected by the caller",
	"EventSubscriber":           "NATS subscriber injected by the caller",
	"EnableNatsNotifier":        "set together with EventSubscriber by the caller",
	"EnableNatsNotifierShadow":  "set together with EventSubscriber by the caller",
	"EmbeddingDeleter":          "vector backend injected by the caller",
	// Derived from cfg.Target rather than a setting of its own, and false for a
	// process that runs everything, so the non-zero walk cannot check it.
	// TestNewKVBackendOptionsDisableStorageServices covers it instead.
	"DisableStorageServices": "derived from cfg.Target, and false when this process runs the storage server",

	"WatchOptions.BufferSize":          "no setting; defaulted in WatchOptions.normalize",
	"WatchOptions.MinBackoff":          "no setting; defaulted in WatchOptions.normalize",
	"WatchOptions.MaxBackoff":          "no setting; defaulted in WatchOptions.normalize",
	"WatchOptions.SettlePerCollection": "false for KV: its RVs are global and KV watches advance bookmarks from other collections, so events settle in global RV order",
	"WatchOptions.CaptureReady":        "per-watch startup signal set by each watch caller, not a backend option",
	"WatchOptions.Invalidate":          "per-watch invalidation set by each watch caller, not a backend option",
	"WatchOptions.OnLate":              "no setting; the backend counts late notifications unless the caller sets it",

	"TenantWatcherConfig.ResyncInterval": "no setting; defaulted by the tenant watcher",
	"TenantWatcherConfig.RetryMaxDelay":  "no setting; defaulted by the tenant watcher",
}

func TestNewKVBackendOptionsSetsEveryConfigDerivedField(t *testing.T) {
	opts := NewKVBackendOptions(fullyPopulatedCfg())

	requirePopulated(t, reflect.ValueOf(opts), "")
}

func requirePopulated(t *testing.T, v reflect.Value, path string) {
	t.Helper()

	typ := v.Type()
	for i := range typ.NumField() {
		field := typ.Field(i)
		if !field.IsExported() {
			continue
		}

		fieldPath := field.Name
		if path != "" {
			fieldPath = path + "." + field.Name
		}
		if _, ok := callerSuppliedFields[fieldPath]; ok {
			continue
		}

		value := v.Field(i)
		require.Falsef(t, value.IsZero(),
			"%s is zero: either populate it in NewKVBackendOptions or add it to callerSuppliedFields with a reason",
			fieldPath)

		switch value.Kind() {
		case reflect.Struct:
			requirePopulated(t, value, fieldPath)
		case reflect.Pointer:
			if value.Elem().Kind() == reflect.Struct {
				requirePopulated(t, value.Elem(), fieldPath)
			}
		default:
			// Anything else is a leaf, and the non-zero check above is all there is to do.
		}
	}
}

func TestNewKVBackendOptionsDisableStorageServices(t *testing.T) {
	// Garbage collection refuses a zero interval, so a backend that starts it
	// fails to build. That is what makes "did it start" observable here without
	// waiting on the loop.
	buildBackend := func(t *testing.T, target ...string) error {
		cfg := setting.NewCfg()
		cfg.Target = target
		cfg.EnableGarbageCollection = true
		cfg.GarbageCollectionMaxAge = time.Hour

		opts := NewKVBackendOptions(cfg)
		opts.KvStore = setupBadgerKV(t)
		backend, err := NewKVStorageBackend(opts)
		if err == nil {
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 30*time.Second)
				defer cancel()
				_ = backend.Stop(ctx)
			})
		}
		return err
	}

	t.Run("collection starts where the storage server runs", func(t *testing.T) {
		require.ErrorContains(t, buildBackend(t, "storage-server"), "garbage collection")
	})

	// Otherwise every replica of a process that only reads collects, and
	// collection deletes.
	t.Run("and not where it does not", func(t *testing.T) {
		require.NoError(t, buildBackend(t, "core"))
	})
}

// The walk above only checks for non-zero, so it cannot catch two settings
// swapped between options. These assertions can.
func TestNewKVBackendOptionsValues(t *testing.T) {
	cfg := setting.NewCfg()
	cfg.MaxFileIndexAge = 1 * time.Minute
	cfg.EventRetentionPeriod = 2 * time.Minute
	cfg.EventPruningInterval = 3 * time.Minute
	cfg.SearchLookback = 4 * time.Minute
	cfg.NotifierSettleDelay = 5 * time.Minute
	cfg.DashboardVersionsToKeep = 7
	cfg.EnableGarbageCollection = true
	cfg.GarbageCollectionDryRun = true
	cfg.BlobGarbageCollectionEnabled = true
	cfg.BlobGarbageCollectionDryRun = true
	cfg.GarbageCollectionInterval = 6 * time.Minute
	cfg.GarbageCollectionBatchSize = 8
	cfg.GarbageCollectionBatchWait = 7 * time.Minute
	cfg.GarbageCollectionMaxAge = 8 * time.Minute
	cfg.DashboardsGarbageCollectionMaxAge = 9 * time.Minute
	cfg.KVLeaseTTL = 9 * time.Minute
	cfg.KVLeaseMode = "dual"

	opts := NewKVBackendOptions(cfg)

	require.Equal(t, 1*time.Minute, opts.LastImportTimeMaxAge)
	require.Equal(t, 2*time.Minute, opts.EventRetentionPeriod)
	require.Equal(t, 3*time.Minute, opts.EventPruningInterval)
	require.Equal(t, 4*time.Minute, opts.SearchLookback)
	require.Equal(t, WatchOptions{SettleDelay: 5 * time.Minute}, opts.WatchOptions)
	require.Equal(t, 7, opts.DashboardVersionsToKeep)
	require.NotEmpty(t, opts.Holder)
	require.Equal(t, 9*time.Minute, opts.LeaseTTL)
	require.Equal(t, lease.ModeDual, opts.LeaseMode)
	require.Equal(t, GarbageCollectionConfig{
		Enabled:          true,
		DryRun:           true,
		BlobEnabled:      true,
		BlobDryRun:       true,
		Interval:         6 * time.Minute,
		BatchSize:        8,
		BatchWait:        7 * time.Minute,
		MaxAge:           8 * time.Minute,
		DashboardsMaxAge: 9 * time.Minute,
	}, opts.GarbageCollection)
}

// fullyPopulatedCfg sets every scalar setting to a non-zero value, so an option
// that comes out zero was not read from the config at all.
func fullyPopulatedCfg() *setting.Cfg {
	cfg := setting.NewCfg()

	v := reflect.ValueOf(cfg).Elem()
	for i := range v.NumField() {
		field := v.Field(i)
		if !field.CanSet() {
			continue
		}
		switch field.Kind() {
		case reflect.Bool:
			field.SetBool(true)
		case reflect.String:
			field.SetString("populated")
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			field.SetInt(int64(i + 1))
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			field.SetUint(uint64(i + 1))
		case reflect.Float32, reflect.Float64:
			field.SetFloat(float64(i + 1))
		default:
			// Only scalars: nothing reads a config field of another kind into the options.
		}
	}

	// The tenant watcher reads these from an ini section rather than a field,
	// and drops the insecure-TLS flag outside development.
	cfg.Env = setting.Dev
	grpcSection := cfg.SectionWithEnvOverrides("grpc_client_authentication")
	grpcSection.Key("token").SetValue("token")
	grpcSection.Key("token_exchange_url").SetValue("https://example.com/token-exchange")

	return cfg
}
