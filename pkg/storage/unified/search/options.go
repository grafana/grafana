package search

import (
	"os"
	"path/filepath"
	"time"

	"github.com/Masterminds/semver/v3"

	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

// Default values for index snapshot settings that are not exposed in config.
// These can be overridden in tests via SearchOptions fields.
const (
	// DefaultSnapshotMinDocChanges is the minimum number of document changes
	// since the last snapshot before a new upload is triggered.
	DefaultSnapshotMinDocChanges = 1000
	// DefaultSnapshotUploadInterval is the minimum time between snapshot uploads.
	DefaultSnapshotUploadInterval = 1 * time.Hour
	// DefaultSnapshotCleanupInterval is how often old snapshots are cleaned up.
	DefaultSnapshotCleanupInterval = 6 * time.Hour
	// DefaultSnapshotLockTTL is the TTL for the distributed lock used during upload/cleanup.
	DefaultSnapshotLockTTL = 3 * time.Minute
	// DefaultSnapshotCleanupGracePeriod is the time a newly uploaded snapshot must
	// have existed before its predecessor in the same Grafana-version group is
	// considered eligible for cleanup. Gives in-flight downloads time to converge
	// on the new snapshot before its predecessor disappears.
	DefaultSnapshotCleanupGracePeriod = 30 * time.Minute
)

// NewSearchOptions builds the SearchOptions used by the resource server.
// snapshotStore is optional: index snapshots are only uploaded and
// downloaded when it is non-nil and cfg.IndexSnapshotEnabled is set.
func NewSearchOptions(
	cfg *setting.Cfg,
	docs resource.DocumentBuilderSupplier,
	indexMetrics *resource.BleveIndexMetrics,
	ownsIndexFn func(key resource.NamespacedResource) (bool, error),
	snapshotStore RemoteIndexStore,
) (resource.SearchOptions, error) {
	hybridSearchConfig := resource.NewHybridSearchConfigRegistry(resource.AppManifests())
	var embeddingConfig *resource.EmbeddingConfigRegistry
	if cfg.EnableSearch || cfg.VectorIndexingEnabled {
		embeddingConfig = resource.NewEmbeddingConfigRegistry(resource.AppManifests())
	}

	// Built here rather than inside the search branch below, because a server that
	// delegates search to another process still decides which selectors it can push
	// into an index, and that decision reads these declarations.
	manifests := resource.MergeManifestsByKind(resource.AppManifests())
	selectableFields, searchFieldsHashes, searchFieldsProviders, err := resource.SearchFieldsForManifests(manifests...)
	if err != nil {
		return resource.SearchOptions{}, err
	}
	// Without a document supplier (some tests) the index has nothing to map, so
	// leave out the mappings and their hashes; the selectable fields stay.
	if docs == nil {
		searchFieldsHashes, searchFieldsProviders = nil, nil
	}
	// One registry holds selectable fields, hashes, and providers, shared by the
	// index backend and the search server so a future live-manifest source can
	// swap them consistently.
	searchFields := resource.NewSearchFieldsRegistry(selectableFields, searchFieldsHashes, searchFieldsProviders)

	if cfg.EnableSearch {
		root := cfg.IndexPath
		if root == "" {
			root = filepath.Join(cfg.DataPath, "unified-search", "bleve")
		}
		err := os.MkdirAll(root, 0o750)
		if err != nil {
			return resource.SearchOptions{}, err
		}

		var minVersion *semver.Version
		if cfg.MinFileIndexBuildVersion != "" {
			v, err := semver.NewVersion(cfg.MinFileIndexBuildVersion)
			if err != nil {
				cfg.Logger.Error("Failed to parse min_file_index_build_version, ignoring it.", "version", cfg.MinFileIndexBuildVersion, "err", err)
			} else {
				minVersion = v
			}
		}

		var buildVersion *semver.Version
		if cfg.BuildVersion != "" {
			v, err := semver.NewVersion(cfg.BuildVersion)
			if err != nil {
				cfg.Logger.Error("Failed to parse build_version, ignoring it.", "version", cfg.BuildVersion, "err", err)
			} else {
				buildVersion = v
			}
		}

		snapshot := buildSnapshotOptions(cfg, minVersion, snapshotStore)
		postRank := PostRankAuthzConfig{
			OverFetchFactor:     cfg.SearchPostRankAuthzOverFetchFactor,
			MaxWindow:           cfg.SearchPostRankAuthzMaxWindow,
			MaxCandidates:       cfg.SearchPostRankAuthzMaxCandidates,
			FacetSampleSize:     cfg.SearchPostRankAuthzFacetSampleSize,
			ExactCountThreshold: cfg.SearchPostRankAuthzExactCountThreshold,
		}

		bleve, err := NewBleveBackend(BleveOptions{
			Root:                           root,
			FileThreshold:                  int64(cfg.IndexFileThreshold), // fewer than X items will use a memory index
			IndexCacheTTL:                  cfg.IndexCacheTTL,
			IndexCacheTTLIdleOnly:          cfg.IndexCacheTTLIdleOnly,
			GlobalIndexIdleTimeout:         cfg.GlobalSearchIndexIdleTimeout,
			BuildVersion:                   cfg.BuildVersion,
			OwnsIndex:                      ownsIndexFn,
			IndexMinUpdateInterval:         cfg.IndexMinUpdateInterval,
			SearchFields:                   searchFields,
			Snapshot:                       snapshot,
			DiskCleanupInterval:            cfg.DiskIndexCleanupInterval,
			DiskCleanupGracePeriod:         cfg.DiskIndexCleanupGracePeriod,
			DiskCleanupUnopenedGracePeriod: cfg.DiskIndexCleanupUnopenedGracePeriod,
			PostRankAuthz:                  postRank,
			// From the garbage collection settings, so trash and storage cannot
			// disagree about what is expired.
			TrashRetention: TrashRetentionConfig{
				// Dry run counts what it would remove and deletes nothing, so trash
				// stays restorable and this stays off.
				Enabled:          cfg.EnableGarbageCollection && !cfg.GarbageCollectionDryRun,
				MaxAge:           cfg.GarbageCollectionMaxAge,
				DashboardsMaxAge: cfg.DashboardsGarbageCollectionMaxAge,
			},
		}, indexMetrics)

		if err != nil {
			return resource.SearchOptions{}, err
		}

		var backend resource.SearchBackend = bleve
		if cfg.ExternalSearchAdapterAddress != "" {
			backend, err = newExternalSearchBackend(bleve, cfg.ExternalSearchAdapterAddress, searchFields, postRank, indexMetrics)
			if err != nil {
				bleve.Stop()
				return resource.SearchOptions{}, err
			}
		}

		return resource.SearchOptions{
			Backend:                   backend,
			Resources:                 docs,
			InitWorkerThreads:         cfg.IndexWorkers,
			IndexRebuildWorkers:       cfg.IndexRebuildWorkers,
			InitMinCount:              cfg.IndexMinCount,
			DashboardIndexMaxAge:      cfg.IndexRebuildInterval,
			MaxIndexAge:               cfg.MaxFileIndexAge,
			MinBuildVersion:           minVersion,
			BuildVersion:              buildVersion,
			IndexMinUpdateInterval:    cfg.IndexMinUpdateInterval,
			IndexModificationCacheTTL: cfg.IndexModificationCacheTTL,
			InjectFailuresPercent:     cfg.SearchInjectFailuresPercent,
			GlobalIndexEnabled:        cfg.GlobalSearchIndexEnabled,
			GlobalIndexStartupBuild:   cfg.GlobalSearchIndexStartupBuild,
			GlobalIndexIdleTimeout:    cfg.GlobalSearchIndexIdleTimeout,

			IndexSnapshotEnabled:            cfg.IndexSnapshotEnabled,
			IndexSnapshotThreshold:          cfg.IndexSnapshotThreshold,
			IndexSnapshotMaxAge:             cfg.IndexSnapshotMaxAge,
			IndexSnapshotMinDocChanges:      DefaultSnapshotMinDocChanges,
			IndexSnapshotUploadInterval:     DefaultSnapshotUploadInterval,
			IndexSnapshotLockTTL:            DefaultSnapshotLockTTL,
			IndexSnapshotCleanupInterval:    DefaultSnapshotCleanupInterval,
			IndexSnapshotCleanupGracePeriod: cleanupGracePeriodOrDefault(cfg.IndexSnapshotCleanupGracePeriod),
			SearchFields:                    searchFields,
			EmbeddingConfig:                 embeddingConfig,
			HybridSearchConfig:              hybridSearchConfig,
			GlobalSearchCoverage:            resource.NewGlobalSearchCoverageRegistry(resource.AppManifests()),
			AllowedReadServices:             cfg.VectorAllowedReadServices,
		}, nil
	}
	return resource.SearchOptions{
		EmbeddingConfig:     embeddingConfig,
		SearchFields:        searchFields,
		HybridSearchConfig:  hybridSearchConfig,
		AllowedReadServices: cfg.VectorAllowedReadServices,
		// it is used for search after write and throttles index updates
		IndexMinUpdateInterval:    cfg.IndexMinUpdateInterval,
		IndexModificationCacheTTL: cfg.IndexModificationCacheTTL,
		MaxIndexAge:               cfg.MaxFileIndexAge,
	}, nil
}

// buildSnapshotOptions builds a SnapshotOptions from cfg. Returns a zero
// SnapshotOptions (Store==nil) when snapshots are disabled or no store is
// given, so the backend skips all snapshot work.
func buildSnapshotOptions(cfg *setting.Cfg, minBuildVersion *semver.Version, store RemoteIndexStore) SnapshotOptions {
	if !cfg.IndexSnapshotEnabled || store == nil {
		return SnapshotOptions{}
	}

	return SnapshotOptions{
		Store:              store,
		MinDocCount:        int64(cfg.IndexSnapshotThreshold),
		MaxIndexAge:        cfg.IndexSnapshotMaxAge,
		MinBuildVersion:    minBuildVersion,
		UploadInterval:     DefaultSnapshotUploadInterval,
		MinDocChanges:      DefaultSnapshotMinDocChanges,
		CleanupGracePeriod: cleanupGracePeriodOrDefault(cfg.IndexSnapshotCleanupGracePeriod),
		CleanupInterval:    DefaultSnapshotCleanupInterval,
	}
}

// cleanupGracePeriodOrDefault returns d if positive, otherwise the default.
// Lets a zero value in setting.Cfg fall back to the documented default rather
// than disabling the grace window entirely.
func cleanupGracePeriodOrDefault(d time.Duration) time.Duration {
	if d <= 0 {
		return DefaultSnapshotCleanupGracePeriod
	}
	return d
}
