# Unified storage data migrations

At startup, Grafana checks the migration log and runs enabled migrations that haven't completed. Each migration copies and validates one organization at a time, then records one success for the whole migration.

## Resources

| Resource | Group | Legacy tables | Migrated by default |
|---|---|---|---|
| Folders | `folder.grafana.app` | `dashboard`, `dashboard_version`, `dashboard_provisioning` | yes |
| Dashboards | `dashboard.grafana.app` | `dashboard`, `dashboard_version`, `dashboard_provisioning` | yes |
| Playlists | `playlist.grafana.app` | `playlist`, `playlist_item` | yes |
| Snapshots | `dashboard.grafana.app` | `dashboard_snapshot` | no |
| Short URLs | `shorturl.grafana.app` | `short_url` | yes |
| Stars | `collections.grafana.app` | `star`, `user` | yes |
| Preferences | `preferences.grafana.app` | `preferences`, `user`, `team` | yes |
| Library panels | `dashboard.grafana.app` | `library_element`, `user` | no |
| App plugin settings | `plugins.grafana.app` | `plugin_setting` | no |
| Datasources | `datasource.grafana.app` | `data_source` | no |
| Query cache configs | `querycaching.grafana.app` | `data_source_cache`, `data_source` | no |

Defaults come from `MigratedUnifiedResources` in [setting_unified_storage.go](../../../setting/setting_unified_storage.go)
and can be overridden per resource with `enableMigration`.

## Architecture

```mermaid
flowchart TD
    subgraph teams["Owned by resource teams"]
        REG["migration_registrar.go<br/><i>returns MigrationDefinition</i>"]
        MF["migrator/<br/><i>MigratorFunc reading legacy SQL</i>"]
    end

    REG --> RG["MigrationRegistry"]
    RG --> SVC["UnifiedStorageMigrationService<br/><i>startup entry point</i>"]
    SVC --> RUN["MigrationRunner<br/><i>per-organization execution</i>"]

    RUN --> LOCK["MigrationTableLocker"]
    RUN --> UM["UnifiedMigrator"]
    RUN --> VAL["Validators"]
    RUN --> REN["MigrationTableRenamer"]

    MF -.-> UM
    UM --> US[("Unified storage<br/>BulkProcess + RebuildIndexes")]
    VAL --> US
    LOCK --> SQL[("Legacy SQL")]
    REN --> SQL

    RG --> SR["MigrationStatusReader<br/><i>legacy / dual-write / unified</i>"]
    LOG[("unifiedstorage_migration_log")] --> SR
    RUN --> LOG

    classDef store fill:#e8f0fe,stroke:#4285f4,color:#1a1a1a
    class US,SQL,LOG store
```

### Components

- [registry.go](registry.go) — `MigrationDefinition`, `ResourceInfo`, `MigratorFunc`, `Validator`, and the thread-safe `MigrationRegistry`
- [service.go](service.go) — `UnifiedStorageMigrationServiceImpl`, the Wire-provided startup entry point
- [resource_migration.go](resource_migration.go) — `MigrationRunner` (per-org logic) and `ResourceMigration` (SQL migration wrapper)
- [resources.go](resources.go) — registration into the SQL migrator and `enableMigration` resolution
- [migrator.go](migrator.go) — `UnifiedMigrator`: BulkProcess streaming and index rebuilds with backoff
- [validator.go](validator.go) — `CountValidator` and `FolderTreeValidator`
- [table_locker.go](table_locker.go) / [table_renamer.go](table_renamer.go) — locking legacy tables during migration and renaming them afterwards
- [status_reader.go](status_reader.go) — resolves the storage mode for a resource from the migration log plus config, with caching
- [contract/migrations.go](contract/migrations.go) — `StorageMode` and the interfaces consumers depend on, kept separate to avoid import cycles

### Registrars

Each resource team owns its migration definition and the function that reads its legacy data.

| Package | Factory |
|---|---|
| [pkg/registry/apis/dashboard](../../../registry/apis/dashboard/migration_registrar.go) | `FoldersDashboardsMigration`, `LibraryPanelsMigration` |
| [pkg/registry/apis/dashboard/snapshot](../../../registry/apis/dashboard/snapshot/migration_registrar.go) | `SnapshotMigration` |
| [pkg/registry/apis/datasource](../../../registry/apis/datasource/migration_registrar.go) | `DataSourceMigration` |
| [pkg/registry/apis/collections](../../../registry/apis/collections/migration_registrar.go) | `StarsMigration` |
| [pkg/registry/apis/preferences](../../../registry/apis/preferences/migration_registrar.go) | `PreferencesMigration` |
| [pkg/registry/apps/playlist](../../../registry/apps/playlist/migration_registrar.go) | `PlaylistMigration` |
| [pkg/registry/apps/shorturl](../../../registry/apps/shorturl/migration_registrar.go) | `ShortURLMigration` |
| [pkg/registry/apps/querycaching](../../../registry/apps/querycaching/migration_registrar.go) | `QueryCacheConfigMigration` |
| [pkg/services/pluginsintegration/pluginroute/appsettings](../../../services/pluginsintegration/pluginroute/appsettings/migration.go) | `SettingsMigration` |

All definitions are assembled in `ProvideMigrationRegistry` in [pkg/server/wire_helpers.go](../../../server/wire_helpers.go).

## Migration flow

```mermaid
flowchart TD
    START(["Grafana startup"]) --> ELIGIBLE{"Unified storage type<br/>and eligible target?"}
    ELIGIBLE -- no --> DONE(["Skip, release GC gate"])
    ELIGIBLE -- yes --> VALIDATE["Validate every MigratedUnifiedResources<br/>entry has a registered migration"]
    VALIDATE --> ENABLED{"enableMigration<br/>for all resources<br/>in the definition?"}
    ENABLED -- no --> DONE
    ENABLED -- yes --> LOGGED{"Successful row in<br/>unifiedstorage_migration_log?"}
    LOGGED -- yes --> DONE
    LOGGED -- no --> GUARD{"Legacy dual-write marker<br/>says already on unified?"}
    GUARD -- yes --> RECORD
    GUARD -- no --> EXISTS{"SkipWhenMissing and<br/>legacy table absent?"}
    EXISTS -- yes --> RECORD
    EXISTS -- no --> LOCK["Lock legacy tables"]

    LOCK --> ORG["For each organization"]

    subgraph perorg["Per organization"]
        direction TB
        ORG --> STREAM["MigratorFunc streams rows<br/>into BulkProcess"]
        STREAM --> INDEX["RebuildIndexes<br/><i>retried with backoff</i>"]
        INDEX --> VER["Run validators"]
    end

    VER --> RENAME["Rename tables listed in RenameTables<br/>if renaming is enabled"]
    RENAME --> RECORD["Record row in<br/>unifiedstorage_migration_log"]
    RECORD --> DONE
```

Notes on the guards:

- **Eligibility** — `cfg.ShouldRunMigrations()` requires the `unified` storage type and an `all` or `core`
  target. The GC gate is released on every exit path so storage garbage collection can start.
- **Enablement parity** — a definition covering several resources fails fast if `enableMigration` differs
  between them; they must all be enabled or all disabled.
- **Dual-write marker** — folders and dashboards only. Older Grafana versions recorded dual-write state in
  `kv_store` (12.1+) or `<data_path>/dualwrite.json` (12.0). If it says the resources are already on unified
  storage, the migration is skipped rather than wiping unified storage and repopulating it from SQL.
- **Namespace** — comes from `types.OrgNamespaceFormatter` (`default` for org 1, `org-{orgId}` otherwise)
  and reaches the migrator as `opts.Namespace`. Never build it by hand.
- **Bulk import** — the import replaces each target collection in the organization's namespace. With chunked writes, the import can span multiple transactions.
- **SQLite fallback** — if the in-memory bulk write fails, the run is retried once with a parquet buffer.

## Storage mode

`MigrationStatusReader` is what consumers ask to decide where a resource lives. Resolution order:

1. Successful log entry for the resource's registered `MigrationID` → `unified`
2. Config `dualWriterMode` 1–3 → `dual-write`
3. Config `dualWriterMode` 4–5 → `unified`
4. Otherwise → `legacy`

For registered resources, the reader caches the configured mode for `storage_mode_cache_ttl` (default `5s`). The next lookup after expiry checks the log again. A successful migration selects `unified` for the life of the process. A replica that doesn't know the resource's migration ID uses config only.

If the reader can't create the log table at startup, lock errors fail startup. For other errors, it uses config until the table becomes available.

The [dual-write builder](../../legacysql/dualwrite/storage_service.go) checks the initial mode when it installs storage. Only `dual-write` installs a writer that asks the reader again on each request. `legacy` and `unified` install their respective stores directly.

`ResourceInfo.FloorVersion` declares the oldest apiVersion that may exist in unified storage for a resource.
The served-version guard uses it to prevent unregistering a version that migrated data still carries, which
would make that data unservable. Datasources register one floor for `datasource.grafana.app`; it also covers
the per-plugin subgroups.

### Multi-tenant callers

Use `migrations.TenantStorageResolver` once per operation, with a concrete request namespace and a `GroupResource`.
Supply the existing `legacysql.LegacyDatabaseProvider`, the migration writer's log ID for each resource,
and a `ConfiguredMode(ctx, resource)` function. The resolver is read-only: it neither creates the log nor caches a stack's result.

- A successful record selects unified. A missing table, absent record, or failed migration uses the configured mode.
- A tenant, SQL, or configuration lookup error stops the operation. Never treat an unavailable stack as unmigrated.
- `Resolve` returns the mode and the tenant helper. Use `helper.Table` for subsequent legacy SQL; it works with both qualified shard tables and proxy-selected schemas. `Resolve` rejects contexts carrying an open SQL transaction because the session may belong to a different tenant. If you already have the correct tenant session and helper, call `ResolveInSession` on the **same resolver**. It uses the same migration IDs and tenant-specific `ConfiguredMode` without opening another session. `NewSessionStatusReader` is for callers that explicitly want a `setting.Cfg` fallback.
- Read-only selectors can use `ReadFromUnified`. Writers must preserve the difference between legacy and dual-write. The folder cascade, for example, removes the unified mirror before deleting a legacy panel in dual-write mode.

Use the process configuration only when it represents the deployment's intended pending mode. A stack-specific source belongs in `ConfiguredMode`; do not infer it from a missing migration record or trust a client-supplied header. Keep API version validation at installation, not inside a tenant query.

## Legacy table rename

`LockTables` blocks writes to whole tables during copying and validation, not just to the rows or JSON fields being migrated. A lock doesn't redirect a write that is already waiting.

After a successful migration, legacy tables listed in `RenameTables` get a `_legacy` suffix so old pods
cannot write to them during a rolling upgrade. Renaming is skipped when `disable_legacy_table_rename = true`
or when `migration_locking = false` — the MySQL path needs the read lock to order the rename.

For a shared table such as [`data_source`](../../../registry/apis/datasource/migration_registrar.go), leave `RenameTables` empty. Once the lock is released, queued writes and old replicas can still update the table. Before a rolling upgrade, check all legacy write paths, including fallbacks. If they can still change the migrated data, pause and drain those writes before the first new replica starts. Resume them only when no replica can write the migrated data to the old store.

| Database | Lock | Rename |
|---|---|---|
| Postgres | `LOCK TABLE … IN SHARE MODE` on the migration session | `ALTER TABLE … RENAME TO` on the same session; Postgres upgrades the lock to `ACCESS EXCLUSIVE` |
| MySQL | `LOCK TABLES … READ` on a dedicated connection | One `RENAME TABLE` per table on separate connections; DDL priority puts them ahead of pending DML when the lock is released |
| SQLite | Shared transaction (single writer) | `ALTER TABLE … RENAME TO` on the same session |

On Postgres and SQLite the rename is part of the framework transaction. On MySQL, DDL auto-commits, so a
crash can leave tables partially renamed; `RecoverRenamedTables()` runs before each migration and restores
`_legacy` tables to their original names so the migration can re-run cleanly.

## Validators

Validators run per organization after the index rebuild, and a failure fails the migration. Items the bulk
API rejected are accounted for and do not fail validation on their own.

- **`CountValidation`** — compares legacy row count with unified storage. `Where` scopes to the org,
  `Distinct` counts unique values, and `Join` adds an inner join so orphaned rows the migrator skips are not
  counted. On SQLite it reads within the migration transaction: current KV revisions for SQLKV, or the
  `resource` table for the SQL backend. Other databases use `GetStats`.
- **`FolderTreeValidation`** — compares folder parent maps built from legacy and unified storage to confirm
  the hierarchy survived.

## Configuration

To enable a resource migration in custom config:

```ini
[unified_storage.librarypanels.dashboard.grafana.app]
enableMigration = true
```

The equivalent environment variable is `GF_UNIFIED_STORAGE_LIBRARYPANELS_DASHBOARD_GRAFANA_APP_ENABLEMIGRATION=true`. On targets that run migrations, Grafana sets `dualWriterMode` to `5` for resources with migration enabled.

Global keys in `[unified_storage]`:

| Key | Default | Purpose |
|---|---|---|
| `migration_locking` | `true` | Lock legacy tables during migration. Disabling also disables the rename and risks data drift; only safe with a single instance and no other writers. |
| `disable_legacy_table_rename` | `false` | Skip the `_legacy` rename, e.g. during development |
| `rename_wait_deadline` | `1m` | How long MySQL waits for renames to queue behind the read lock |
| `migration_cache_size_kb` | `1000000` | SQLite page cache during bulk inserts; prevents a cache spill deadlocking with the legacy read cursor |
| `migration_parquet_buffer` | `false` | Buffer bulk writes through parquet |
| `migration_chunked_writes` | `false` | Commit bulk writes in multiple transactions. The `[database] migration_locking` advisory lock serializes migrations, not reads. Replicas already reading unified storage can see a partial import. |
| `migration_chunk_max_bytes` | `256MiB` | Soft byte budget per chunk |
| `migration_statement_timeout` | unset | Postgres only. Overrides `statement_timeout` for the migration's own transactions (for example `15m`). |

## Adding a new resource

### 1. Implement the migrator

Write a function matching `MigratorFunc` that reads your legacy table and sends resources to the stream.
Buffer rows and close the cursor before streaming — `stream.Send` can be slow and holding a cursor open
across it starves the connection pool. Paginate for large tables. Take the namespace from `opts.Namespace`.

Expose it behind a small interface in a `migrator/` subpackage:

```go
// pkg/registry/apps/myresource/migrator/migrator.go
package migrator

type MyResourceMigrator interface {
    MigrateMyResources(ctx context.Context, orgId int64, opts migrations.MigrateOptions,
        stream resourcepb.BulkStore_BulkProcessClient) error
}

func ProvideMyResourceMigrator(db legacysql.LegacyDatabaseProvider) MyResourceMigrator {
    return &myResourceMigrator{db: db}
}
```

### 2. Create the migration definition

Add `migration_registrar.go` to your team's root package:

```go
package myresource

func MyResourceMigration(m migrator.MyResourceMigrator) migrations.MigrationDefinition {
    gr := schema.GroupResource{Group: myresourceV1.APIGroup, Resource: "myresources"}

    return migrations.MigrationDefinition{
        ID:          "myresources",
        MigrationID: "myresources migration",
        Resources: []migrations.ResourceInfo{
            {
                GroupResource: gr,
                LockTables:    []string{"my_resource_table"},
                FloorVersion:  myresourceV1.APIVersion,
            },
        },
        Migrators: map[schema.GroupResource]migrations.MigratorFunc{
            gr: m.MigrateMyResources,
        },
        Validators: []migrations.ValidatorFactory{
            migrations.CountValidation(gr, migrations.CountValidationOptions{
                Table: "my_resource_table",
                Where: "org_id = ?",
            }),
        },
        RenameTables:    []string{"my_resource_table"},
        SkipWhenMissing: false,
    }
}
```

`LockTables` must list every table the migrator reads. Set `SkipWhenMissing` when new deployments no longer
create the legacy table, so a missing table skips the migration instead of failing it. Leave `RenameTables`
empty while other code paths still read the legacy table. List the stored group for each resource
in `Resources`; datasources use the shared `datasource.grafana.app` group rather than per-plugin groups.

If the migrator sends inline blobs, set `RequiresInlineBlobs: true`, as the [snapshot migration](../../../registry/apis/dashboard/snapshot/migration_registrar.go) does. The migrator then checks server support before sending data.

### 3. Wire it up

Register the definition in [`ProvideMigrationRegistry`](../../../server/wire_helpers.go) and update its [registry test](../../../server/wire_helpers_test.go). Add the migrator provider to both [the server Wire set](../../../server/wire_core.go) and [the bootstrap Wire set](../../../server/bootstrap/wire/sets.go), then run `make gen-go`.

### 4. Declare the resource in settings

Add a constant and a `MigratedUnifiedResources` entry in
[setting_unified_storage.go](../../../setting/setting_unified_storage.go). This is required: startup
validation fails if a map entry has no registered migration, and the map supplies the compiled-in
`enableMigration` default.

```go
const MyResource = "myresources.myresource.grafana.app"

var MigratedUnifiedResources = map[string]bool{
    MyResource: false,
}
```

### Checklist

- [ ] `MigratorFunc` implemented and tested, exposed through a `migrator/` interface
- [ ] `migration_registrar.go` created with `LockTables`, `FloorVersion`, and at least a `CountValidation`
- [ ] Migrator provider added to both Wire sets and definition registered in `ProvideMigrationRegistry`
- [ ] `wire_gen.go` regenerated with `make gen-go`
- [ ] `RenameTables` decided after checking legacy reads and writes, including those from older replicas
- [ ] Resource added to `MigratedUnifiedResources`
- [ ] Test case added to [testcases/](testcases/) and registered in `defaultMigrationTestCases()` or `enterpriseMigrationTestCases()`
- [ ] Add `MigrationID` and its default `enableMigration` value to [`migrationIDsToDefault`](migrator_test.go) or, for Enterprise-only cases, [`enterpriseMigrationIDs`](enterprise_testcases_test.go). `verifyRegisteredMigrations` checks the migration log against these maps.

### Adding a validator

Implement `Validator` and expose it as a `ValidatorFactory`, then add the factory to the `Validators` slice
of your definition:

```go
func MyValidation(resource schema.GroupResource) ValidatorFactory {
    return func(client resourcepb.ResourceIndexClient, opts ValidatorOptions) Validator {
        return &MyValidator{resource: resource, client: client}
    }
}
```

## Testing

### Test cases

The [shared test cases](testcases/) implement `ResourceMigratorTestCase`. Seed representative legacy data in `Setup` and check the result in `Verify`.

```go
type ResourceMigratorTestCase interface {
    Name() string
    Resources() []schema.GroupVersionResource
    FeatureToggles() []string
    RenameTables() []string
    AddLegacySQLMigrations(mg *migrator.Migrator)
    Setup(t *testing.T, helper *apis.K8sTestHelper) bool
    Verify(t *testing.T, helper *apis.K8sTestHelper, shouldExist bool)
}
```

| Test case | File | Coverage |
|---|---|---|
| `NewFoldersAndDashboardsTestCase` | [folders_dashboards.go](testcases/folders_dashboards.go) | Nested folders, dashboards with library panels |
| `NewLibraryPanelsTestCase` | [librarypanels.go](testcases/librarypanels.go) | Library panel name and model |
| `NewPlaylistsTestCase` | [playlists.go](testcases/playlists.go) | Dashboard UID, tag, and mixed items |
| `NewSnapshotsTestCase` | [snapshots.go](testcases/snapshots.go) | Dashboard snapshots |
| `NewShortURLsTestCase` | [shorturls.go](testcases/shorturls.go) | Short URL entries |
| `NewStarsTestCase` | [stars.go](testcases/stars.go) | Starred dashboards per user |
| `NewPreferencesTestCase` | [preferences.go](testcases/preferences.go) | User, team, and org owners |
| `NewDataSourceTestCase` | [datasources.go](testcases/datasources.go) | Secure JSON data. Skipped on SQLite. |
| `NewQueryCacheConfigsTestCase` | [querycacheconfigs.go](testcases/querycacheconfigs.go) | Query cache config entries |

The [default suites](migrator_test.go) cover the default path, chunked writes, and the KV backend. The [Enterprise suites](enterprise_testcases_test.go) also cover query cache configs. App plugin settings have [package-specific migration tests](../../../services/pluginsintegration/pluginroute/appsettings/migration_test.go).

### Re-running a migration

Only rerun a migration if legacy SQL is still the source of truth. A rerun replaces the target collections and can discard changes made only in unified storage. With writers stopped and a backup in place, delete the migration's log row and restart Grafana. For example:

```sql
SELECT * FROM unifiedstorage_migration_log;
DELETE FROM unifiedstorage_migration_log WHERE migration_id = 'playlists migration';
```

### Logs

Migration progress is logged under `storage.unified.migration_runner.{id}`, and the bulk stream under
`storage.unified.migrator`. `grafana_migration_status_reader_bootstrap_failures_total` counts failures to create the
migration log table at startup.
