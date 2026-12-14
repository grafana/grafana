package setting

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/ini.v1"
)

func TestIndexCacheTTLIdleOnlyConfig(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value string
		want  bool
	}{
		{name: "default"},
		{name: "disabled", value: "false"},
		{name: "enabled", value: "true", want: true},
		{name: "malformed", value: "idle"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := NewCfg()
			if tc.value != "" {
				cfg.Raw.Section("unified_storage").Key("index_cache_ttl_idle_only").SetValue(tc.value)
			}
			cfg.setUnifiedStorageConfig()
			require.Equal(t, tc.want, cfg.IndexCacheTTLIdleOnly)
			require.Equal(t, 10*time.Minute, cfg.IndexCacheTTL)
		})
	}
}

func TestIndexCacheTTLIdleOnlyLoadsCustomINI(t *testing.T) {
	t.Setenv("GF_UNIFIED_STORAGE_INDEX_CACHE_TTL_IDLE_ONLY", "")
	path := filepath.Join(t.TempDir(), "custom.ini")
	require.NoError(t, os.WriteFile(path, []byte("[unified_storage]\nindex_cache_ttl = 4h\nindex_cache_ttl_idle_only = true\n"), 0o600))
	cfg := NewCfg()
	require.NoError(t, cfg.Load(CommandLineArgs{HomePath: "../../", Config: path}))
	require.True(t, cfg.IndexCacheTTLIdleOnly)
	require.Equal(t, 4*time.Hour, cfg.IndexCacheTTL)

	t.Setenv("GF_UNIFIED_STORAGE_INDEX_CACHE_TTL_IDLE_ONLY", "false")
	cfg = NewCfg()
	require.NoError(t, cfg.Load(CommandLineArgs{HomePath: "../../", Config: path}))
	require.False(t, cfg.IndexCacheTTLIdleOnly)
}

func TestRerankHedgeDelayConfig(t *testing.T) {
	t.Setenv("GF_VECTOR_RERANKER_HEDGE_DELAY", "")
	for _, tc := range []struct {
		name, configured string
		setKey           bool
		want             time.Duration
	}{
		{name: "omitted", want: 500 * time.Millisecond},
		{name: "empty", setKey: true, want: 500 * time.Millisecond},
		{name: "malformed", configured: "later", want: 500 * time.Millisecond},
		{name: "positive", configured: "750ms", want: 750 * time.Millisecond},
		{name: "zero", configured: "0s"},
		{name: "negative", configured: "-1s", want: -time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := NewCfg()
			if tc.setKey || tc.configured != "" {
				cfg.Raw.Section("vector_reranker").Key("hedge_delay").SetValue(tc.configured)
			}
			cfg.setUnifiedStorageConfig()
			require.Equal(t, tc.want, cfg.RerankHedgeDelay)
		})
	}
}

func TestRerankHedgeDelayLoadsCustomINI(t *testing.T) {
	t.Setenv("GF_VECTOR_RERANKER_HEDGE_DELAY", "")
	path := filepath.Join(t.TempDir(), "custom.ini")
	require.NoError(t, os.WriteFile(path, []byte("[vector_reranker]\nhedge_delay = 750ms\n"), 0o600))
	cfg := NewCfg()
	require.NoError(t, cfg.Load(CommandLineArgs{HomePath: "../../", Config: path}))
	require.Equal(t, 750*time.Millisecond, cfg.RerankHedgeDelay)

	t.Run("environment wins over custom configuration", func(t *testing.T) {
		t.Setenv("GF_VECTOR_RERANKER_HEDGE_DELAY", "250ms")
		cfg := NewCfg()
		require.NoError(t, cfg.Load(CommandLineArgs{HomePath: "../../", Config: path}))
		require.Equal(t, 250*time.Millisecond, cfg.RerankHedgeDelay)
	})

	t.Run("command line wins over environment", func(t *testing.T) {
		t.Setenv("GF_VECTOR_RERANKER_HEDGE_DELAY", "250ms")
		cfg := NewCfg()
		require.NoError(t, cfg.Load(CommandLineArgs{
			HomePath: "../../", Config: path,
			Args: []string{"cfg:vector_reranker.hedge_delay=900ms"},
		}))
		require.Equal(t, 900*time.Millisecond, cfg.RerankHedgeDelay)
	})
}

func TestRerankHedgeDelayExpandsEnvironmentValue(t *testing.T) {
	t.Setenv("GF_VECTOR_RERANKER_HEDGE_DELAY", "")
	t.Setenv("RERANK_DELAY_VALUE", "850ms")
	path := filepath.Join(t.TempDir(), "custom.ini")
	require.NoError(t, os.WriteFile(path, []byte("[vector_reranker]\nhedge_delay = $__env{RERANK_DELAY_VALUE}\n"), 0o600))
	cfg := NewCfg()
	require.NoError(t, cfg.Load(CommandLineArgs{HomePath: "../../", Config: path}))
	require.Equal(t, 850*time.Millisecond, cfg.RerankHedgeDelay)
}

func TestRerankHedgeDelayEnvironmentAddsKeyToExistingSection(t *testing.T) {
	t.Setenv("GF_VECTOR_RERANKER_HEDGE_DELAY", "750ms")
	path := filepath.Join(t.TempDir(), "custom.ini")
	require.NoError(t, os.WriteFile(path, []byte("[vector_reranker]\nprovider = vertex\n"), 0o600))
	cfg := NewCfg()
	require.NoError(t, cfg.Load(CommandLineArgs{HomePath: "../../", Config: path}))
	require.Equal(t, 750*time.Millisecond, cfg.RerankHedgeDelay)
}

func TestUnifiedStorageQuotaResources(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		enforced, logged, loggedEnv string
		wantEnforced, wantLogged    []string
	}{
		{name: "empty by default"},
		{
			name:         "independent comma-separated lists",
			enforced:     " dashboard.grafana.app/dashboards, folder.grafana.app/folders ",
			logged:       " playlist.grafana.app/playlists, , plugins.grafana.app/plugins, ",
			wantEnforced: []string{"dashboard.grafana.app/dashboards", "folder.grafana.app/folders"},
			wantLogged:   []string{"playlist.grafana.app/playlists", "plugins.grafana.app/plugins"},
		},
		{
			name:         "environment overrides the log-only list",
			enforced:     "dashboard.grafana.app/dashboards",
			logged:       "plugins.grafana.app/plugins",
			loggedEnv:    "playlist.grafana.app/playlists, folder.grafana.app/folders",
			wantEnforced: []string{"dashboard.grafana.app/dashboards"},
			wantLogged:   []string{"playlist.grafana.app/playlists", "folder.grafana.app/folders"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := NewCfg()
			section := cfg.Raw.Section("unified_storage")
			section.Key("enforce_quotas_resources").SetValue(tc.enforced)
			section.Key("log_quotas_resources").SetValue(tc.logged)
			if tc.loggedEnv != "" {
				t.Setenv("GF_UNIFIED_STORAGE_LOG_QUOTAS_RESOURCES", tc.loggedEnv)
			}
			cfg.setUnifiedStorageConfig()
			require.Equal(t, tc.wantEnforced, cfg.EnforcedQuotaResources)
			require.Equal(t, tc.wantLogged, cfg.LoggedQuotaResources)
		})
	}
}

func TestVectorAllowedReadServicesConfig(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		want        map[string][]string
		invalid     bool
	}{
		{name: "unset"},
		{name: "empty map", value: `{}`, want: map[string][]string{}},
		{name: "preconfigured collection", value: `{"assistant.inframemories.ext.grafana.app/inframemories":["assistant"]}`, want: map[string][]string{"assistant.inframemories.ext.grafana.app/inframemories": {"assistant"}}},
		{name: "custom resource name", value: `{"g/custom_resource":["assistant"]}`, want: map[string][]string{"g/custom_resource": {"assistant"}}},
		{name: "null", value: `null`, invalid: true},
		{name: "malformed JSON", value: `{"g/r":`, invalid: true},
		{name: "missing group", value: `{"/r":["assistant"]}`, invalid: true},
		{name: "extra slash", value: `{"g/r/other":["assistant"]}`, invalid: true},
		{name: "wildcard", value: `{"g/*":["assistant"]}`, invalid: true},
		{name: "interior whitespace", value: `{"g/custom resource":["assistant"]}`, invalid: true},
		{name: "empty services", value: `{"g/r":[]}`, invalid: true},
		{name: "empty identity", value: `{"g/r":[""]}`, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.value != "" {
				t.Setenv("GF_UNIFIED_STORAGE_VECTOR_ALLOWED_READ_SERVICES", tc.value)
			}
			cfg := NewCfg()
			err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
			if tc.invalid {
				require.ErrorContains(t, err, "vector_allowed_read_services")
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, cfg.VectorAllowedReadServices)
		})
	}
}

func TestSharedVectorPublisherConfigLoads(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		want        map[string][]string
		invalid     bool
	}{
		{name: "unset"},
		{name: "empty object", value: `{}`, want: map[string][]string{}},
		{name: "two collections", value: `{"docs.example.com/articles":["docs-publisher"],"support.example.com/articles":["support-publisher"]}`, want: map[string][]string{"docs.example.com/articles": {"docs-publisher"}, "support.example.com/articles": {"support-publisher"}}},
		{name: "null", value: `null`, invalid: true},
		{name: "malformed JSON", value: `{"g/r":`, invalid: true},
		{name: "wrong type", value: `[]`, invalid: true},
		{name: "invalid key", value: `{"g/r/other":["publisher"]}`, invalid: true},
		{name: "empty publisher list", value: `{"g/r":[]}`, invalid: true},
		{name: "empty publisher", value: `{"g/r":[""]}`, invalid: true},
		{name: "padded publisher", value: `{"g/r":[" publisher "]}`, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.value != "" {
				t.Setenv("GF_UNIFIED_STORAGE_VECTOR_SHARED_EXTERNAL_COLLECTIONS", tc.value)
			}
			cfg := NewCfg()
			err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
			if tc.invalid {
				require.ErrorContains(t, err, "vector_shared_external_collections")
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, cfg.VectorSharedExternalCollections)
		})
	}
}

func TestBlobGarbageCollectionDefaultsAndOverrides(t *testing.T) {
	cfg := NewCfg()
	cfg.setUnifiedStorageConfig()
	require.False(t, cfg.BlobGarbageCollectionEnabled)
	require.True(t, cfg.BlobGarbageCollectionDryRun)

	cfg.Raw.Section("unified_storage").Key("blob_garbage_collection_enabled").SetValue("true")
	cfg.Raw.Section("unified_storage").Key("blob_garbage_collection_dry_run").SetValue("false")
	cfg.setUnifiedStorageConfig()
	require.True(t, cfg.BlobGarbageCollectionEnabled)
	require.False(t, cfg.BlobGarbageCollectionDryRun)
}

func TestResourceVersionMaxWait(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value string
		want  time.Duration
	}{
		{name: "default", want: time.Second},
		{name: "custom", value: "100ms", want: 100 * time.Millisecond},
		{name: "backend default", value: "0s"},
		{name: "disabled", value: "-1s", want: -time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := NewCfg()
			if tc.value != "" {
				cfg.Raw.Section("unified_storage").Key("resource_version_max_wait").SetValue(tc.value)
			}
			cfg.setUnifiedStorageConfig()
			require.Equal(t, tc.want, cfg.ResourceVersionMaxWait)
		})
	}
}

func TestKVLeaseTTLBounds(t *testing.T) {
	for _, tc := range []struct {
		name       string
		configured time.Duration
		expected   time.Duration
	}{
		{name: "backend default", configured: 0, expected: 0},
		{name: "below minimum", configured: 9 * time.Second, expected: 10 * time.Second},
		{name: "at minimum", configured: 10 * time.Second, expected: 10 * time.Second},
		{name: "above minimum", configured: 11 * time.Second, expected: 11 * time.Second},
		{name: "at maximum", configured: 10 * time.Minute, expected: 10 * time.Minute},
		{name: "above maximum", configured: 11 * time.Minute, expected: 10 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := NewCfg()
			err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
			assert.NoError(t, err)
			cfg.Raw.Section("unified_storage").Key("kv_lease_ttl").SetValue(tc.configured.String())

			cfg.setUnifiedStorageConfig()

			assert.Equal(t, tc.expected, cfg.KVLeaseTTL)
		})
	}
}

func TestSeededWatchesEnabled(t *testing.T) {
	for _, tc := range []struct {
		name       string
		configured string
		env        string
		want       bool
	}{
		{name: "default off"},
		{name: "enabled", configured: "true", want: true},
		{name: "disabled", configured: "false"},
		{name: "environment enables", configured: "false", env: "true", want: true},
		{name: "environment disables", configured: "true", env: "false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := NewCfg()
			if tc.configured != "" {
				cfg.Raw.Section("unified_storage").Key("seeded_watches_enabled").SetValue(tc.configured)
			}
			if tc.env != "" {
				t.Setenv("GF_UNIFIED_STORAGE_SEEDED_WATCHES_ENABLED", tc.env)
			}
			cfg.setUnifiedStorageConfig()
			require.Equal(t, tc.want, cfg.SeededWatchesEnabled)
		})
	}
}

func TestSeededWatchesDefault(t *testing.T) {
	for _, tc := range []struct {
		name        string
		storageType string
		kv          bool
		nats        bool
		notifier    bool
		configured  string
		want        bool
	}{
		{name: "kv with the notifier", kv: true, nats: true, notifier: true, want: true},
		{name: "kv over grpc with the notifier", storageType: "unified-kv-grpc", nats: true, notifier: true, want: true},
		{name: "kv with the notifier off", kv: true, nats: true},
		{name: "kv with nats disabled", kv: true, notifier: true},
		{name: "legacy sql with the notifier", nats: true, notifier: true},
		{name: "file with the notifier", storageType: "file", kv: true, nats: true, notifier: true},
		{name: "remote storage with the notifier", storageType: "unified-grpc", kv: true, nats: true, notifier: true},
		{name: "explicit off wins on kv with the notifier", kv: true, nats: true, notifier: true, configured: "false"},
		{name: "explicit on wins on legacy sql", configured: "true", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := NewCfg()
			if tc.storageType != "" {
				cfg.Raw.Section("grafana-apiserver").Key("storage_type").SetValue(tc.storageType)
			}
			section := cfg.Raw.Section("unified_storage")
			section.Key("enable_sqlkv_backend").SetValue(strconv.FormatBool(tc.kv))
			// Empty is what conf/defaults.ini ships.
			section.Key("seeded_watches_enabled").SetValue(tc.configured)
			cfg.NATS.Enabled = tc.nats
			cfg.NATS.Notifier = tc.notifier

			cfg.setUnifiedStorageConfig()

			require.Equal(t, tc.want, cfg.SeededWatchesEnabled)
		})
	}
}

func TestKeyPathReconciliationEnabled(t *testing.T) {
	for _, tc := range []struct {
		name       string
		configured string
		env        string
		want       bool
	}{
		{name: "default on", want: true},
		{name: "enabled", configured: "true", want: true},
		{name: "disabled", configured: "false"},
		{name: "environment enables", configured: "false", env: "true", want: true},
		{name: "environment disables", configured: "true", env: "false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := NewCfg()
			if tc.configured != "" {
				cfg.Raw.Section("unified_storage").Key("key_path_reconciliation_enabled").SetValue(tc.configured)
			}
			if tc.env != "" {
				t.Setenv("GF_UNIFIED_STORAGE_KEY_PATH_RECONCILIATION_ENABLED", tc.env)
			}
			cfg.setUnifiedStorageConfig()
			require.Equal(t, tc.want, cfg.KeyPathReconciliationEnabled)
		})
	}
}

func TestSearchPostRankAuthzExactCountThreshold(t *testing.T) {
	for _, tc := range []struct {
		name       string
		configured string
		env        string
		want       int
	}{
		{name: "default off"},
		{name: "disabled", configured: "0"},
		{name: "enabled", configured: "100", want: 100},
		{name: "negative disables", configured: "-1"},
		{name: "invalid disables", configured: "invalid"},
		{name: "environment override", configured: "0", env: "1000", want: 1000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := NewCfg()
			if tc.configured != "" {
				cfg.Raw.Section("unified_storage").Key("search_post_rank_authz_exact_count_threshold").SetValue(tc.configured)
			}
			if tc.env != "" {
				t.Setenv("GF_UNIFIED_STORAGE_SEARCH_POST_RANK_AUTHZ_EXACT_COUNT_THRESHOLD", tc.env)
			}
			cfg.setUnifiedStorageConfig()
			require.Equal(t, tc.want, cfg.SearchPostRankAuthzExactCountThreshold)
		})
	}
}

func TestGlobalSearchIndexStartupBuild(t *testing.T) {
	for _, tc := range []struct {
		name       string
		configured string
		env        string
		want       bool
	}{
		{name: "default off"},
		{name: "enabled", configured: "true", want: true},
		{name: "disabled", configured: "false"},
		{name: "environment enables", configured: "false", env: "true", want: true},
		{name: "environment disables", configured: "true", env: "false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := NewCfg()
			if tc.configured != "" {
				cfg.Raw.Section("unified_storage").Key("global_search_index_startup_build").SetValue(tc.configured)
			}
			if tc.env != "" {
				t.Setenv("GF_UNIFIED_STORAGE_GLOBAL_SEARCH_INDEX_STARTUP_BUILD", tc.env)
			}
			cfg.setUnifiedStorageConfig()
			require.Equal(t, tc.want, cfg.GlobalSearchIndexStartupBuild)
		})
	}
}

func TestSearchClientForwardAuthEnabled(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value string
		env   bool
		want  bool
	}{
		{name: "default"},
		{name: "enabled", value: "true", want: true},
		{name: "disabled", value: "false"},
		{name: "environment override", value: "false", env: true, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := NewCfg()
			require.NoError(t, cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"}))
			if tc.value != "" {
				cfg.Raw.Section("unified_storage").Key("search_client_forward_auth_enabled").SetValue(tc.value)
			}
			if tc.env {
				t.Setenv("GF_UNIFIED_STORAGE_SEARCH_CLIENT_FORWARD_AUTH_ENABLED", "true")
			}
			cfg.setUnifiedStorageConfig()
			require.Equal(t, tc.want, cfg.SearchClientForwardAuthEnabled)
		})
	}
}

func TestCfg_setUnifiedStorageConfig(t *testing.T) {
	t.Run("read unified_storage configs", func(t *testing.T) {
		cfg := NewCfg()
		err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
		assert.NoError(t, err)

		setSectionKey := func(sectionName, key, value string) {
			section := cfg.Raw.Section(sectionName) // Gets existing or creates new
			_, err := section.NewKey(key, value)
			assert.NoError(t, err)
		}

		setMigratedResourceKey := func(key, value string) {
			for migratedResource := range MigratedUnifiedResources {
				setSectionKey("unified_storage."+migratedResource, key, value)
			}
		}

		validateMigratedResources := func(optIn bool) {
			for migratedResource, enabled := range MigratedUnifiedResources {
				resourceCfg, exists := cfg.UnifiedStorage[migratedResource]

				isEnabled := enabled
				if optIn {
					isEnabled = true
				}

				if !isEnabled {
					if exists {
						assert.Equal(t, rest.DualWriterMode(1), resourceCfg.DualWriterMode, migratedResource)
					}
					continue
				}
				assert.Equal(t, exists, true, migratedResource)

				assert.Equal(t, UnifiedStorageConfig{
					DualWriterMode:  5,
					EnableMigration: isEnabled,
				}, resourceCfg, migratedResource)
			}
		}

		setMigratedResourceKey("dualWriterMode", "1") // migrated resources enabled by default will change to 5 in setUnifiedStorageConfig

		setSectionKey("unified_storage.resource.not_migrated.grafana.app", "dualWriterMode", "2")

		// Add unified_storage section for index settings
		setSectionKey("unified_storage", "index_min_count", "5")

		cfg.setUnifiedStorageConfig()

		value, exists := cfg.UnifiedStorage["resource.not_migrated.grafana.app"]

		assert.Equal(t, exists, true)
		assert.Equal(t, value, UnifiedStorageConfig{
			DualWriterMode:         2,
			AutoMigrationThreshold: 0,
		})

		validateMigratedResources(false)

		setMigratedResourceKey("enableMigration", "true") // will be changed to 5 in setUnifiedStorageConfig

		cfg.setUnifiedStorageConfig()

		validateMigratedResources(true)

		// Test that index settings are correctly parsed
		assert.Equal(t, 5, cfg.IndexMinCount)
	})

	t.Run("authorize_before_fetch_enabled", func(t *testing.T) {
		cfg := NewCfg()
		err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
		assert.NoError(t, err)
		cfg.setUnifiedStorageConfig()
		assert.False(t, cfg.AuthorizeBeforeFetchEnabled)

		cfg.Raw.Section("unified_storage").Key("authorize_before_fetch_enabled").SetValue("true")
		cfg.setUnifiedStorageConfig()
		assert.True(t, cfg.AuthorizeBeforeFetchEnabled)
	})

	t.Run("search_ring_extend_replica_set", func(t *testing.T) {
		setSectionKey := func(cfg *Cfg, value string) {
			section := cfg.Raw.Section("unified_storage")
			_, err := section.NewKey("search_ring_extend_replica_set", value)
			assert.NoError(t, err)
		}

		t.Run("defaults to true", func(t *testing.T) {
			cfg := NewCfg()
			err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
			assert.NoError(t, err)
			cfg.setUnifiedStorageConfig()
			assert.True(t, cfg.SearchRingExtendReplicaSet)
		})

		t.Run("reads configured value", func(t *testing.T) {
			cfg := NewCfg()
			err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
			assert.NoError(t, err)
			setSectionKey(cfg, "false")
			cfg.setUnifiedStorageConfig()
			assert.False(t, cfg.SearchRingExtendReplicaSet)
		})
	})

	t.Run("search_inject_failures_percent", func(t *testing.T) {
		setSectionKey := func(cfg *Cfg, key, value string) {
			section := cfg.Raw.Section("unified_storage")
			_, err := section.NewKey(key, value)
			assert.NoError(t, err)
		}

		t.Run("defaults to 0", func(t *testing.T) {
			cfg := NewCfg()
			err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
			assert.NoError(t, err)
			cfg.setUnifiedStorageConfig()
			assert.Equal(t, 0, cfg.SearchInjectFailuresPercent)
		})

		t.Run("reads configured value", func(t *testing.T) {
			cfg := NewCfg()
			err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
			assert.NoError(t, err)
			setSectionKey(cfg, "search_inject_failures_percent", "50")
			cfg.setUnifiedStorageConfig()
			assert.Equal(t, 50, cfg.SearchInjectFailuresPercent)
		})

		t.Run("clamps negative to 0", func(t *testing.T) {
			cfg := NewCfg()
			err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
			assert.NoError(t, err)
			setSectionKey(cfg, "search_inject_failures_percent", "-10")
			cfg.setUnifiedStorageConfig()
			assert.Equal(t, 0, cfg.SearchInjectFailuresPercent)
		})

		t.Run("clamps over 100 to 100", func(t *testing.T) {
			cfg := NewCfg()
			err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
			assert.NoError(t, err)
			setSectionKey(cfg, "search_inject_failures_percent", "200")
			cfg.setUnifiedStorageConfig()
			assert.Equal(t, 100, cfg.SearchInjectFailuresPercent)
		})
	})

	t.Run("search_post_rank_authz", func(t *testing.T) {
		setSectionKey := func(cfg *Cfg, key, value string) {
			section := cfg.Raw.Section("unified_storage")
			_, err := section.NewKey(key, value)
			assert.NoError(t, err)
		}

		t.Run("defaults to zero tunables", func(t *testing.T) {
			cfg := NewCfg()
			err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
			assert.NoError(t, err)
			cfg.setUnifiedStorageConfig()
			assert.Equal(t, 0, cfg.SearchPostRankAuthzOverFetchFactor)
			assert.Equal(t, 0, cfg.SearchPostRankAuthzMaxWindow)
			assert.Equal(t, 0, cfg.SearchPostRankAuthzMaxCandidates)
			assert.Equal(t, 0, cfg.SearchPostRankAuthzFacetSampleSize)
		})

		t.Run("reads configured values", func(t *testing.T) {
			cfg := NewCfg()
			err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
			assert.NoError(t, err)
			setSectionKey(cfg, "search_post_rank_authz_over_fetch_factor", "20")
			setSectionKey(cfg, "search_post_rank_authz_max_window", "5000")
			setSectionKey(cfg, "search_post_rank_authz_max_candidates", "12345")
			setSectionKey(cfg, "search_post_rank_authz_facet_sample_size", "8000")
			cfg.setUnifiedStorageConfig()
			assert.Equal(t, 20, cfg.SearchPostRankAuthzOverFetchFactor)
			assert.Equal(t, 5000, cfg.SearchPostRankAuthzMaxWindow)
			assert.Equal(t, 12345, cfg.SearchPostRankAuthzMaxCandidates)
			assert.Equal(t, 8000, cfg.SearchPostRankAuthzFacetSampleSize)
		})
	})

	t.Run("env vars create unified_storage resource sections without ini file", func(t *testing.T) {
		// Set env vars for a resource that has NO ini section defined.
		t.Setenv("GF_UNIFIED_STORAGE_DASHBOARDS_DASHBOARD_GRAFANA_APP_DUALWRITERMODE", "3")
		t.Setenv("GF_UNIFIED_STORAGE_DASHBOARDS_DASHBOARD_GRAFANA_APP_ENABLEMIGRATION", "false")

		cfg := NewCfg()
		err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
		assert.NoError(t, err)

		cfg.setUnifiedStorageConfig()

		value, exists := cfg.UnifiedStorage[DashboardResource]
		assert.True(t, exists, "dashboards.dashboard.grafana.app should exist from env var")
		// Note: enforceMigrationToUnifiedConfigs may override dualWriterMode to 5
		// for migrated resources. We test the enableMigration was correctly parsed as false.
		assert.Equal(t, false, value.EnableMigration)
	})

	t.Run("env vars work for unknown resource names", func(t *testing.T) {
		// A resource not in MigratedUnifiedResources, configured purely via env vars.
		t.Setenv("GF_UNIFIED_STORAGE_WIDGETS_WIDGET_CUSTOM_IO_DUALWRITERMODE", "2")

		cfg := NewCfg()
		err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
		assert.NoError(t, err)

		cfg.setUnifiedStorageConfig()

		value, exists := cfg.UnifiedStorage["widgets.widget.custom.io"]
		assert.True(t, exists, "widgets.widget.custom.io should exist from env var")
		assert.Equal(t, rest.DualWriterMode(2), value.DualWriterMode)
	})

	t.Run("env vars populate bare [unified_storage] section keys", func(t *testing.T) {
		// These env vars target keys in the bare [unified_storage] section
		// that are not pre-defined in defaults.ini.
		t.Setenv("GF_UNIFIED_STORAGE_MIGRATION_CACHE_SIZE_KB", "2000000")
		t.Setenv("GF_UNIFIED_STORAGE_MIGRATION_PARQUET_BUFFER", "true")
		t.Setenv("GF_UNIFIED_STORAGE_INDEX_WORKERS", "3")

		cfg := NewCfg()
		err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
		assert.NoError(t, err)

		cfg.setUnifiedStorageConfig()

		assert.Equal(t, 2000000, cfg.MigrationCacheSizeKB)
		assert.True(t, cfg.MigrationParquetBuffer)
		assert.Equal(t, 3, cfg.IndexWorkers)
	})

	t.Run("authorization defaults preserve allowlist behavior", func(t *testing.T) {
		cfg := NewCfg()
		err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
		assert.NoError(t, err)

		cfg.setUnifiedStorageConfig()

		assert.False(t, cfg.UnifiedStorageAuthzExemptionEnabled)
		assert.Empty(t, cfg.UnifiedStorageAuthzExemptResources)
	})

	t.Run("authorization config reads INI controls", func(t *testing.T) {
		cfg := NewCfg()
		err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
		assert.NoError(t, err)
		section := cfg.Raw.Section("unified_storage")
		section.Key("authz_exemption_enabled").SetValue("true")
		section.Key("authz_exempt_resources").SetValue(" example.grafana.app/widgets,querycaching.grafana.app/querycacheconfigs, ")

		cfg.setUnifiedStorageConfig()

		assert.True(t, cfg.UnifiedStorageAuthzExemptionEnabled)
		assert.Equal(t, []string{
			"example.grafana.app/widgets",
			"querycaching.grafana.app/querycacheconfigs",
		}, cfg.UnifiedStorageAuthzExemptResources)
	})

	t.Run("authorization config supports unified storage env overrides", func(t *testing.T) {
		t.Setenv("GF_UNIFIED_STORAGE_AUTHZ_EXEMPTION_ENABLED", "true")
		t.Setenv("GF_UNIFIED_STORAGE_AUTHZ_EXEMPT_RESOURCES", "example.grafana.app/widgets,querycaching.grafana.app/querycacheconfigs")

		cfg := NewCfg()
		err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
		assert.NoError(t, err)

		cfg.setUnifiedStorageConfig()

		assert.True(t, cfg.UnifiedStorageAuthzExemptionEnabled)
		assert.Equal(t, []string{
			"example.grafana.app/widgets",
			"querycaching.grafana.app/querycacheconfigs",
		}, cfg.UnifiedStorageAuthzExemptResources)
	})

	t.Run("chunked writes config defaults", func(t *testing.T) {
		cfg := NewCfg()
		err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
		assert.NoError(t, err)

		cfg.setUnifiedStorageConfig()

		assert.False(t, cfg.MigrationChunkedWrites)
		assert.Equal(t, int64(256*1024*1024), cfg.MigrationChunkMaxBytes)
	})

	t.Run("chunked writes config from env vars", func(t *testing.T) {
		t.Setenv("GF_UNIFIED_STORAGE_MIGRATION_CHUNKED_WRITES", "true")
		t.Setenv("GF_UNIFIED_STORAGE_MIGRATION_CHUNK_MAX_BYTES", "134217728")

		cfg := NewCfg()
		err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
		assert.NoError(t, err)

		cfg.setUnifiedStorageConfig()

		assert.True(t, cfg.MigrationChunkedWrites)
		assert.Equal(t, int64(134217728), cfg.MigrationChunkMaxBytes)
	})

	t.Run("migration statement timeout is kept within the Postgres range", func(t *testing.T) {
		for _, tc := range []struct {
			value string
			want  time.Duration
		}{
			{"", 0},
			{"15m", 15 * time.Minute},
			{"1000h", math.MaxInt32 * time.Millisecond},
			{"500us", time.Millisecond},
			{"-5s", 0},
		} {
			t.Run(tc.value, func(t *testing.T) {
				t.Setenv("GF_UNIFIED_STORAGE_MIGRATION_STATEMENT_TIMEOUT", tc.value)
				cfg := NewCfg()
				err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
				assert.NoError(t, err)

				cfg.setUnifiedStorageConfig()

				assert.Equal(t, tc.want, cfg.MigrationStatementTimeout)
			})
		}
	})

	t.Run("vector_embedder bedrock config", func(t *testing.T) {
		setSectionKey := func(cfg *Cfg, key, value string) {
			section := cfg.Raw.Section("vector_embedder")
			_, err := section.NewKey(key, value)
			assert.NoError(t, err)
		}

		t.Run("applies defaults", func(t *testing.T) {
			cfg := NewCfg()
			err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
			assert.NoError(t, err)
			cfg.setUnifiedStorageConfig()
			assert.Equal(t, 50, cfg.BedrockBatchSize)
			assert.Equal(t, 5, cfg.BedrockMaxAttempts)
		})

		t.Run("reads configured values independent of vertex_batch_size", func(t *testing.T) {
			cfg := NewCfg()
			err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
			assert.NoError(t, err)
			setSectionKey(cfg, "vertex_batch_size", "33")
			setSectionKey(cfg, "bedrock_batch_size", "7")
			setSectionKey(cfg, "bedrock_max_attempts", "15")
			cfg.setUnifiedStorageConfig()
			// Guards a regression where bedrock used vertex_batch_size.
			assert.Equal(t, 7, cfg.BedrockBatchSize)
			assert.Equal(t, 15, cfg.BedrockMaxAttempts)
		})
	})

	t.Run("read unified_storage configs with defaults", func(t *testing.T) {
		cfg := NewCfg()
		err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
		assert.NoError(t, err)

		// Don't add any custom index settings, test defaults
		cfg.setUnifiedStorageConfig()

		// Test that default index settings are applied
		assert.Equal(t, 1, cfg.IndexMinCount)
	})
}

func TestApplyMigrationEnforcements(t *testing.T) {
	newCfg := func(t *testing.T) *Cfg {
		t.Helper()
		cfg := NewCfg()
		err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
		assert.NoError(t, err)
		cfg.UnifiedStorage = make(map[string]UnifiedStorageConfig)
		return cfg
	}

	enableMigrations := func(cfg *Cfg) {
		cfg.Target = []string{"all"}
		// storage_type defaults to "unified", no need to set it
	}

	disableMigrations := func(cfg *Cfg) {
		cfg.Target = []string{"backend"}
	}

	t.Run("enforces EnableSearch when migrations run and search is disabled", func(t *testing.T) {
		cfg := newCfg(t)
		enableMigrations(cfg)
		cfg.EnableSearch = false

		cfg.applyMigrationEnforcements()

		assert.True(t, cfg.EnableSearch)
	})

	t.Run("keeps EnableSearch true when migrations run", func(t *testing.T) {
		cfg := newCfg(t)
		enableMigrations(cfg)
		cfg.EnableSearch = true

		cfg.applyMigrationEnforcements()

		assert.True(t, cfg.EnableSearch)
	})

	t.Run("enforces mode 5 for default-enabled migrated resources", func(t *testing.T) {
		cfg := newCfg(t)
		enableMigrations(cfg)

		cfg.applyMigrationEnforcements()

		for resource, enabledByDefault := range MigratedUnifiedResources {
			if !enabledByDefault {
				continue
			}
			resourceCfg, exists := cfg.UnifiedStorage[resource]
			assert.True(t, exists, resource)
			assert.Equal(t, rest.DualWriterMode(5), resourceCfg.DualWriterMode, resource)
			assert.True(t, resourceCfg.EnableMigration, resource)
		}
	})

	t.Run("skips resources with migration explicitly disabled", func(t *testing.T) {
		cfg := newCfg(t)
		enableMigrations(cfg)
		cfg.UnifiedStorage[DashboardResource] = UnifiedStorageConfig{
			DualWriterMode:  1,
			EnableMigration: false,
		}

		cfg.applyMigrationEnforcements()

		resourceCfg := cfg.UnifiedStorage[DashboardResource]
		assert.Equal(t, rest.DualWriterMode(1), resourceCfg.DualWriterMode)
		assert.False(t, resourceCfg.EnableMigration)
	})

	t.Run("disables local search when migrations disabled and shouldProxySearchRemotely", func(t *testing.T) {
		cfg := newCfg(t)
		disableMigrations(cfg)
		cfg.EnableSearch = true
		cfg.Raw.Section("grafana-apiserver").Key("search_server_address").SetValue("localhost:10000")

		cfg.applyMigrationEnforcements()

		assert.False(t, cfg.EnableSearch)
	})

	t.Run("keeps local search on search-server target even with search_server_address set", func(t *testing.T) {
		cfg := newCfg(t)
		disableMigrations(cfg)
		cfg.Target = []string{"search-server"}
		cfg.EnableSearch = true
		cfg.Raw.Section("grafana-apiserver").Key("search_server_address").SetValue("localhost:10000")

		cfg.applyMigrationEnforcements()

		assert.True(t, cfg.EnableSearch)
	})

	t.Run("disables local search on storage-server target with search_server_address set", func(t *testing.T) {
		cfg := newCfg(t)
		disableMigrations(cfg)
		cfg.Target = []string{"storage-server"}
		cfg.EnableSearch = true
		cfg.Raw.Section("grafana-apiserver").Key("search_server_address").SetValue("localhost:10000")

		cfg.applyMigrationEnforcements()

		assert.False(t, cfg.EnableSearch)
	})

	t.Run("keeps local search when migrations disabled and no search_server_address", func(t *testing.T) {
		cfg := newCfg(t)
		disableMigrations(cfg)
		cfg.EnableSearch = true

		cfg.applyMigrationEnforcements()

		assert.True(t, cfg.EnableSearch)
	})
}

func TestParseCommaSeparatedList(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected []string
	}{
		{name: "empty string", input: "", expected: nil},
		{name: "single value", input: "dashboard.grafana.app/dashboards", expected: []string{"dashboard.grafana.app/dashboards"}},
		{name: "multiple values", input: "dashboard.grafana.app/dashboards,folder.grafana.app/folders", expected: []string{"dashboard.grafana.app/dashboards", "folder.grafana.app/folders"}},
		{name: "with whitespace", input: " dashboard.grafana.app/dashboards , folder.grafana.app/folders ", expected: []string{"dashboard.grafana.app/dashboards", "folder.grafana.app/folders"}},
		{name: "trailing comma", input: "dashboard.grafana.app/dashboards,", expected: []string{"dashboard.grafana.app/dashboards"}},
		{name: "only commas", input: ",,", expected: []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, parseCommaSeparatedList(tt.input))
		})
	}
}

func TestIsTargetEligibleForMigrations(t *testing.T) {
	tests := []struct {
		name     string
		targets  []string
		expected bool
	}{
		{name: "all target", targets: []string{"all"}, expected: true},
		{name: "core target", targets: []string{"core"}, expected: true},
		{name: "all among multiple targets", targets: []string{"storage-server", "all"}, expected: true},
		{name: "core among multiple targets", targets: []string{"storage-server", "core"}, expected: true},
		{name: "storage-server only", targets: []string{"storage-server"}, expected: false},
		{name: "empty targets", targets: []string{}, expected: false},
		{name: "other target", targets: []string{"search-server-distributor"}, expected: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, isTargetEligibleForMigrations(tt.targets))
		})
	}
}

func TestVectorAllowedCollections(t *testing.T) {
	t.Run("defaults: dashboards internal, no external", func(t *testing.T) {
		cfg := NewCfg()
		err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
		assert.NoError(t, err)
		cfg.setUnifiedStorageConfig()

		assert.Equal(t, []string{"dashboard.grafana.app/dashboards"}, cfg.VectorAllowedInternalCollections)
		assert.Empty(t, cfg.VectorAllowedExternalCollections)
		assert.Empty(t, cfg.VectorSharedExternalCollections)
	})

	t.Run("explicit lists are parsed as CSV", func(t *testing.T) {
		cfg := NewCfg()
		err := cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"})
		assert.NoError(t, err)
		section := cfg.Raw.Section("unified_storage")
		_, err = section.NewKey("vector_allowed_internal_collections", "dashboard.grafana.app/dashboards, folder.grafana.app/folders")
		assert.NoError(t, err)
		_, err = section.NewKey("vector_allowed_external_collections", "ext.example.com/my-things")
		assert.NoError(t, err)
		_, err = section.NewKey("vector_shared_external_collections", `{"docs.example.com/articles":["publisher"]}`)
		assert.NoError(t, err)
		cfg.setUnifiedStorageConfig()
		assert.NoError(t, cfg.readVectorSharedExternalCollections())

		assert.Equal(t, []string{"dashboard.grafana.app/dashboards", "folder.grafana.app/folders"}, cfg.VectorAllowedInternalCollections)
		assert.Equal(t, []string{"ext.example.com/my-things"}, cfg.VectorAllowedExternalCollections)
		assert.Equal(t, map[string][]string{"docs.example.com/articles": {"publisher"}}, cfg.VectorSharedExternalCollections)
	})
}

func TestSharedVectorCollectionConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name               string
		internal, external []string
		shared             map[string][]string
		wantErr            string
	}{
		{name: "disabled"},
		{name: "two publishers", shared: map[string][]string{"g/r": {"one", "two"}}},
		{name: "missing publisher", shared: map[string][]string{"g/r": {}}, wantErr: "identity"},
		{name: "blank publisher", shared: map[string][]string{"g/r": {" "}}, wantErr: "identity"},
		{name: "invalid key", shared: map[string][]string{"g/r/other": {"one"}}, wantErr: "invalid"},
		{name: "external overlap", external: []string{"g/r"}, shared: map[string][]string{"g/r": {"one"}}, wantErr: "overlap"},
		{name: "internal overlap", internal: []string{"g/r"}, shared: map[string][]string{"g/r": {"one"}}, wantErr: "overlap"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &Cfg{VectorAllowedInternalCollections: tc.internal, VectorAllowedExternalCollections: tc.external, VectorSharedExternalCollections: tc.shared}
			err := cfg.ValidateSharedVectorConfig()
			if tc.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.wantErr)
			}
		})
	}
}

func TestStorageServicesEnabled(t *testing.T) {
	for _, tc := range []struct {
		target []string
		want   bool
	}{
		{target: nil, want: true},
		{target: []string{"all"}, want: true},
		{target: []string{"storage-server"}, want: true},
		{target: []string{"core", "storage-server"}, want: true},
		{target: []string{"core"}, want: false},
		{target: []string{"search-server"}, want: false},
	} {
		t.Run(strings.Join(tc.target, ","), func(t *testing.T) {
			cfg := NewCfg()
			cfg.Target = tc.target

			assert.Equal(t, tc.want, cfg.StorageServicesEnabled())
		})
	}
}

func TestQOSMaxConcurrentPerTenant(t *testing.T) {
	for _, tc := range []struct {
		name, iniValue, envValue string
		want                     int
	}{
		{name: "default disabled"},
		{name: "explicit disabled", iniValue: "0"},
		{name: "enabled", iniValue: "4", want: 4},
		{name: "environment override", envValue: "4", want: 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.envValue != "" {
				t.Setenv("GF_UNIFIED_STORAGE_QOS_MAX_CONCURRENT_PER_TENANT", tc.envValue)
			}
			cfg := NewCfg()
			if tc.iniValue != "" {
				cfg.Raw.Section("unified_storage").Key("qos_max_concurrent_per_tenant").SetValue(tc.iniValue)
			}
			cfg.setUnifiedStorageConfig()
			require.Equal(t, tc.want, cfg.QOSMaxConcurrentPerTenant)
		})
	}
}

func TestIgnoredWatchSettings(t *testing.T) {
	const (
		sql    = "[unified_storage]\nenable_sqlkv_backend = false\n"
		kv     = "[unified_storage]\nenable_sqlkv_backend = true\n"
		file   = "[grafana-apiserver]\nstorage_type = file\n"
		remote = "[grafana-apiserver]\nstorage_type = unified-grpc\n"
		// Empty values are what conf/defaults.ini ships.
		shippedDefaults = "[nats]\nnotifier =\nnotifier_watch_max_age =\n[unified_storage]\nseeded_watches_enabled =\n"
	)
	notifierIgnored := func(reason string) ignoredWatchSetting {
		return ignoredWatchSetting{setting: "[nats] notifier", reason: reason}
	}
	maxAgeIgnored := func(reason string) ignoredWatchSetting {
		return ignoredWatchSetting{setting: "[nats] notifier_watch_max_age", reason: reason}
	}
	seededIgnored := ignoredWatchSetting{setting: "[unified_storage] seeded_watches_enabled", reason: "the legacy SQL backend cannot seed watches"}

	for _, tc := range []struct {
		name string
		raw  []string
		want []ignoredWatchSetting
	}{
		{name: "defaults with nats disabled", raw: []string{shippedDefaults, sql}},
		{name: "defaults with nats on legacy sql", raw: []string{shippedDefaults, sql, "[nats]\nenabled = true\n"}},
		{name: "defaults with nats on kv", raw: []string{shippedDefaults, kv, "[nats]\nenabled = true\n"}},
		{name: "defaults with nats on file", raw: []string{shippedDefaults, file, "[nats]\nenabled = true\n"}},
		{name: "notifier on legacy sql", raw: []string{sql, "[nats]\nenabled = true\nnotifier = true\n"}},
		{
			name: "notifier with nats disabled",
			raw:  []string{sql, "[nats]\nnotifier = true\n"},
			want: []ignoredWatchSetting{notifierIgnored("NATS is disabled")},
		},
		{
			name: "notifier on file",
			raw:  []string{file, "[nats]\nenabled = true\nnotifier = true\n"},
			want: []ignoredWatchSetting{notifierIgnored("the file storage backend does not use NATS")},
		},
		{name: "notifier off is never ignored", raw: []string{sql, "[nats]\nnotifier = false\n"}},
		{
			name: "max age with the notifier off",
			raw:  []string{kv, "[nats]\nenabled = true\nnotifier = false\nnotifier_watch_max_age = 5m\n"},
			want: []ignoredWatchSetting{maxAgeIgnored("the NATS notifier is off")},
		},
		{
			name: "max age with nats disabled",
			raw:  []string{kv, "[nats]\nnotifier_watch_max_age = 5m\n"},
			want: []ignoredWatchSetting{maxAgeIgnored("NATS is disabled")},
		},
		{name: "max age with the notifier on", raw: []string{kv, "[nats]\nenabled = true\nnotifier_watch_max_age = 5m\n"}},
		{name: "zero max age is never ignored", raw: []string{kv, "[nats]\nnotifier_watch_max_age = 0\n"}},
		{
			name: "seeded watches on legacy sql",
			raw:  []string{sql, "[unified_storage]\nseeded_watches_enabled = true\n"},
			want: []ignoredWatchSetting{seededIgnored},
		},
		{name: "seeded watches on kv without the notifier", raw: []string{kv, "[unified_storage]\nseeded_watches_enabled = true\n"}},
		{name: "seeded watches off on legacy sql", raw: []string{sql, "[unified_storage]\nseeded_watches_enabled = false\n"}},
		{
			name: "everything on legacy sql with nats disabled",
			raw:  []string{sql, "[nats]\nnotifier = true\nnotifier_watch_max_age = 5m\n[unified_storage]\nseeded_watches_enabled = true\n"},
			want: []ignoredWatchSetting{notifierIgnored("NATS is disabled"), maxAgeIgnored("NATS is disabled"), seededIgnored},
		},
		{
			name: "remote storage reads its own settings",
			raw:  []string{remote, "[nats]\nnotifier = true\nnotifier_watch_max_age = 5m\n[unified_storage]\nseeded_watches_enabled = true\n"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := NewCfg()
			sources := make([]any, 0, len(tc.raw))
			for _, raw := range tc.raw {
				sources = append(sources, []byte(raw))
			}
			f, err := ini.Load(sources[0], sources[1:]...)
			require.NoError(t, err)
			cfg.Raw = f
			require.NoError(t, readNATSSettings(cfg))
			cfg.setUnifiedStorageConfig()

			require.Equal(t, tc.want, cfg.ignoredWatchSettings())
		})
	}
}

func TestUnifiedStorageConfigResolvesAppPluginSettingsWildcard(t *testing.T) {
	cfg := &Cfg{UnifiedStorage: map[string]UnifiedStorageConfig{
		AppPluginSettingsWildcard:          {DualWriterMode: 1},
		"app.explicit-app":                 {DualWriterMode: 3},
		"dashboards.dashboard.grafana.app": {DualWriterMode: 5},
	}}

	require.EqualValues(t, 1, cfg.UnifiedStorageConfig("app.wildcard-app").DualWriterMode, "a plugin without its own entry takes the wildcard")
	require.EqualValues(t, 3, cfg.UnifiedStorageConfig("app.explicit-app").DualWriterMode, "an explicit entry wins over the wildcard")
	require.EqualValues(t, 5, cfg.UnifiedStorageConfig("dashboards.dashboard.grafana.app").DualWriterMode)
	require.Zero(t, cfg.UnifiedStorageConfig("playlists.playlist.grafana.app").DualWriterMode, "the wildcard only applies to app plugin settings")
	require.Zero(t, cfg.UnifiedStorageConfig("app.not-a-plugin").DualWriterMode, "the wildcard only matches *-app")
	require.Empty(t, cfg.UnifiedStorage["app.wildcard-app"], "resolving must not write to the shared map")
}

func TestUnifiedStorageConfigSharedAppSettings(t *testing.T) {
	cfg := NewCfg()
	require.NoError(t, cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"}))
	cfg.Raw.Section("unified_storage.app.plugins.grafana.app").Key("dualWriterMode").SetValue("2")
	cfg.Raw.Section("unified_storage.app.*-app").Key("dualWriterMode").SetValue("5")
	cfg.Raw.Section("unified_storage.app.explicit-app").Key("dualWriterMode").SetValue("0")
	cfg.setUnifiedStorageConfig()

	require.Equal(t, rest.Mode2, cfg.UnifiedStorageConfig("app.late-app").DualWriterMode)
	require.NotContains(t, cfg.UnifiedStorage, "app.late-app")
	require.Equal(t, rest.Mode2, cfg.UnifiedStorageConfig("app.grafana-example").DualWriterMode)
	require.NotContains(t, cfg.UnifiedStorage, "app.grafana-example")
	require.Equal(t, rest.Mode0, cfg.UnifiedStorageConfig("app.example").DualWriterMode)
	require.Equal(t, rest.Mode0, cfg.UnifiedStorageConfig("app.example-plugin.ext.grafana.app").DualWriterMode)
	require.Equal(t, rest.Mode2, cfg.UnifiedStorageConfig("app.explicit-app").DualWriterMode)
	require.Equal(t, rest.Mode0, cfg.UnifiedStorage["app.explicit-app"].DualWriterMode, "lookups must not mutate the shared map")
	require.Equal(t, rest.Mode0, cfg.UnifiedStorageConfig("app.other.grafana.app").DualWriterMode)
	require.Equal(t, rest.Mode0, cfg.UnifiedStorageConfig("other.late-app").DualWriterMode)
}

func TestUnifiedStorageConfigAppWildcardIgnoresMigration(t *testing.T) {
	cfg := NewCfg()
	require.NoError(t, cfg.Load(CommandLineArgs{HomePath: "../../", Config: "../../conf/defaults.ini"}))
	wildcard := cfg.Raw.Section("unified_storage.app.*-app")
	wildcard.Key("dualWriterMode").SetValue("2")
	wildcard.Key("enableMigration").SetValue("true")
	cfg.setUnifiedStorageConfig()

	want := UnifiedStorageConfig{DualWriterMode: rest.Mode2}
	require.Equal(t, want, cfg.UnifiedStorage[AppPluginSettingsWildcard])
	require.Equal(t, want, cfg.UnifiedStorageConfig("app.example-app"))
	require.NotContains(t, cfg.UnifiedStorage, AppPluginSettingsResource)
}
