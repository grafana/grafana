package migrations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/kvstore"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/sqlstore/migrator"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/util/xorm"
)

// MigrationRunnerOption is a functional option for configuring MigrationRunner.
type MigrationRunnerOption func(*MigrationRunner)

// MigrationRunner executes migrations without implementing the SQL migration interface.
type MigrationRunner struct {
	unifiedMigrator UnifiedMigrator
	tableLocker     MigrationTableLocker
	tableRenamer    MigrationTableRenamer
	definition      MigrationDefinition
	cfg             *setting.Cfg
	log             log.Logger
	resources       []schema.GroupResource
	validators      []Validator
}

// NewMigrationRunner creates a new migration runner.
func NewMigrationRunner(unifiedMigrator UnifiedMigrator, tableLocker MigrationTableLocker, tableRenamer MigrationTableRenamer, cfg *setting.Cfg, def MigrationDefinition, validators []Validator, opts ...MigrationRunnerOption) *MigrationRunner {
	r := &MigrationRunner{
		unifiedMigrator: unifiedMigrator,
		tableLocker:     tableLocker,
		tableRenamer:    tableRenamer,
		cfg:             cfg,
		definition:      def,
		log:             log.New("storage.unified.migration_runner." + def.ID),
		resources:       def.GetGroupResources(),
		validators:      validators,
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// RunOptions configures a migration run.
type RunOptions struct {
	DriverName       string
	UsingDistributor bool
}

// legacyTableRenameEnabled reports whether legacy tables should be renamed after migration.
// Skipped when explicitly disabled, or when locking is off: the MySQL rename path needs the READ
// lock to order the RENAME, so without it the rename would hang.
func (r *MigrationRunner) legacyTableRenameEnabled() bool {
	if r.cfg.DisableLegacyTableRename {
		return false
	}
	return r.cfg.Raw.Section("unified_storage").Key("migration_locking").MustBool(true)
}

// statementTimeout is the Postgres statement_timeout override for this migration, or zero.
func (r *MigrationRunner) statementTimeout(opts RunOptions) time.Duration {
	if opts.DriverName != migrator.Postgres {
		return 0
	}
	return r.cfg.MigrationStatementTimeout
}

// Run executes the migration logic for all organizations.
func (r *MigrationRunner) Run(ctx context.Context, sess *xorm.Session, mg *migrator.Migrator, opts RunOptions) error {
	orgs, err := r.getAllOrgs(sess)
	if err != nil {
		r.log.Error("failed to get organizations", "error", err)
		return fmt.Errorf("failed to get organizations: %w", err)
	}

	if len(orgs) == 0 {
		r.log.Info("No organizations found to migrate, skipping migration")
		return nil
	}

	r.log.Info("Starting migration for all organizations", "org_count", len(orgs), "resources", r.resources)

	// Skip migration if all resources are already on unified storage
	// this handles earlier instances that were writing directly to unistore and never
	// migrated through the legacy path. without this check, the migration would wipe
	// unistore and repopulate from sql, resulting in data loss
	alreadyMigrated, err := r.isAlreadyOnUnifiedStorage(sess)
	if err != nil {
		r.log.Error("failed to check dualwrite state, aborting migration", "error", err)
		return fmt.Errorf("failed to check dualwrite state: %w", err)
	}
	if alreadyMigrated {
		r.log.Warn("skipping folders/dashboards unified-storage migration because a previous dualwrite marker "+
			"says these resources were already migrated to unified storage. This protects data that may exist "+
			"only in unified storage. If a Grafana 12 git-sync or unified-storage trial was disabled and later "+
			"changes continued in legacy SQL, dashboards or folders changed after the trial may appear missing "+
			"or revert to an older version after upgrade. To recover, restore from a pre-upgrade backup or "+
			"follow the remediation steps in https://github.com/grafana/grafana/issues/123616. Only force "+
			"re-migration after confirming legacy SQL is the source of truth; re-migration overwrites "+
			"unified-storage data for folders/dashboards.",
			"resources", r.definition.ConfigResources())
		return nil
	}

	if timeout := r.statementTimeout(opts); timeout > 0 {
		// Covers the table locks and validators run on the migration session
		if _, err := sess.Exec(StatementTimeoutSQL(timeout)); err != nil {
			return fmt.Errorf("failed to set migration statement timeout: %w", err)
		}
	}

	if opts.DriverName == migrator.SQLite {
		// reuse transaction in SQLite to avoid "database is locked" errors
		tx, err := sess.Tx()
		if err != nil {
			r.log.Error("Failed to get transaction from session", "error", err)
			return fmt.Errorf("failed to get transaction: %w", err)
		}
		// Increase page cache to prevent cache spill during bulk inserts.
		// When the cache spills, SQLite needs an EXCLUSIVE lock which deadlocks with the
		// SHARED lock held by the legacy database rows cursor on another connection.
		// Configurable via [unified_storage] migration_cache_size_kb (default: ~1GB).
		cacheKB := 50000
		if r.cfg.MigrationCacheSizeKB > 0 {
			cacheKB = r.cfg.MigrationCacheSizeKB
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA cache_size = -%d", cacheKB)); err != nil {
			r.log.Warn("Failed to set SQLite cache_size for migration", "error", err)
		}
		ctx = resource.ContextWithTransaction(ctx, tx.Tx)
		r.log.Info("Stored migrator transaction in context for bulk operations (SQLite compatibility)")
	}

	r.tableRenamer.Init(sess, mg)
	if err := r.tableRenamer.RecoverRenamedTables(r.definition.RenameTables); err != nil {
		return fmt.Errorf("failed to recover partial rename: %w", err)
	}
	lockTables := r.definition.GetLockTables()

	// Skip migration if the table does not exist
	// This is common for deployments that stop creating the legacy table for new instances
	if r.definition.SkipWhenMissing {
		for _, table := range lockTables {
			found, err := sess.IsTableExist(table)
			if err != nil {
				return fmt.Errorf("failed to check if table exists (%s): %w", table, err)
			}
			if !found {
				r.log.Info("Migration is not required, the legacy SQL table does not exist", "table", table)
				return nil
			}
		}
	}

	unlockTables, err := r.tableLocker.LockMigrationTables(ctx, sess, lockTables)
	if err != nil {
		return fmt.Errorf("failed to lock tables for migration: %w", err)
	}
	defer func() {
		if err := unlockTables(ctx); err != nil {
			r.log.Error("error unlocking legacy tables", "error", err)
		}
	}()

	if err := r.migrateAllOrgs(ctx, sess, mg, orgs, opts); err != nil {
		if opts.DriverName != migrator.SQLite {
			return err
		}
		r.log.Warn("SQLite migration failed, retrying with parquet buffer", "error", err)
		ctx = resource.ContextWithParquetBuffer(ctx)
		if err := r.migrateAllOrgs(ctx, sess, mg, orgs, opts); err != nil {
			return err
		}
	}

	if r.legacyTableRenameEnabled() {
		if err := r.tableRenamer.RenameTables(ctx, r.definition.RenameTables, unlockTables); err != nil {
			return err
		}
	}

	r.log.Info("Migration completed successfully for all organizations", "org_count", len(orgs))

	return nil
}

// migrateAllOrgs writes each org's resources to the namespace the APIs serve
// it from. With a stack id every org maps to the stack's namespace, which
// belongs to org 1: migrating another org there would replace org 1's
// resources, so only the org a namespace belongs to is migrated into it.
func (r *MigrationRunner) migrateAllOrgs(ctx context.Context, sess *xorm.Session, mg *migrator.Migrator, orgs []orgInfo, opts RunOptions) error {
	namespacer := request.GetNamespaceMapper(r.cfg)
	for _, org := range orgs {
		info, err := types.ParseNamespace(namespacer(org.ID))
		if err != nil {
			r.log.Error("Failed to parse organization namespace", "org_id", org.ID, "error", err)
			return fmt.Errorf("failed to parse namespace for org %d: %w", org.ID, err)
		}
		if info.OrgID != org.ID {
			r.log.Warn("Skipping organization: its namespace belongs to another organization", "org_id", org.ID, "namespace", info.Value, "namespace_org_id", info.OrgID)
			continue
		}
		if _, err = r.MigrateOrg(ctx, sess, mg.DBEngine, info, opts); err != nil {
			return err
		}
	}
	return nil
}

// MigrateOrg handles migration for a single organization. On success it returns
// the BulkResponse from the migration so callers can inspect rejected items
// (rejections are non-fatal and do not fail the migration; see validator.go).
func (r *MigrationRunner) MigrateOrg(ctx context.Context, sess *xorm.Session, engine *xorm.Engine, info types.NamespaceInfo, opts RunOptions) (*resourcepb.BulkResponse, error) {
	r.log.Info("Migrating organization", "org_id", info.OrgID, "namespace", info.Value)

	// Create a service identity context for this namespace to authenticate with unified storage
	ctx = identity.WithServiceIdentityForSingleNamespaceContext(ctx, info.Value)

	startTime := time.Now()

	migrateOpts := MigrateOptions{
		Namespace:        info.Value,
		Resources:        r.resources,
		WithHistory:      true, // Migrate with full history
		StatementTimeout: r.statementTimeout(opts),
		Progress: func(count int, msg string) {
			r.log.Info("Migration progress", "org_id", info.OrgID, "count", count, "message", msg)
		},
	}

	// Execute the migration via legacy migrator
	response, err := r.unifiedMigrator.Migrate(ctx, migrateOpts)
	if err != nil {
		r.log.Error("Migration reported error", "org_id", info.OrgID, "error", err, "duration", time.Since(startTime))
		return nil, fmt.Errorf("migration failed for org %d (%s): %w", info.OrgID, info.Value, err)
	}

	migrationFinishedAt := time.Now()

	// Rebuilding and validating build search indexes, whose storage reads then get the migration
	// statement timeout.
	readCtx := resource.ContextWithMigrationRead(ctx)
	err = r.unifiedMigrator.RebuildIndexes(readCtx, RebuildIndexOptions{
		UsingDistributor:    opts.UsingDistributor,
		NamespaceInfo:       info,
		Resources:           r.resources,
		MigrationFinishedAt: migrationFinishedAt,
	})
	if err != nil {
		r.log.Error("Rebuilding indexes failed", "org_id", info.OrgID, "error", err, "duration", time.Since(startTime))
		return nil, fmt.Errorf("rebuilding indexes failed for org %d (%s): %w", info.OrgID, info.Value, err)
	}

	// On MySQL with rename, use a separate session so validator SELECTs don't hold
	// shared MDL on sess's transaction (would deadlock with RENAME's exclusive MDL).
	validationSess := sess
	if opts.DriverName == migrator.MySQL && len(r.definition.RenameTables) > 0 && r.legacyTableRenameEnabled() {
		validationSess = engine.NewSession()
		defer validationSess.Close()
	}
	if err := r.validateMigration(readCtx, validationSess, response, r.validators); err != nil {
		r.log.Error("Migration validation failed", "org_id", info.OrgID, "error", err, "duration", time.Since(startTime))
		return nil, fmt.Errorf("migration validation failed for org %d (%s): %w", info.OrgID, info.Value, err)
	}

	r.log.Info("Migration completed for organization",
		"org_id", info.OrgID,
		"duration", time.Since(startTime),
		"processed", response.Processed,
		"summaries", len(response.Summary),
		"rejected", len(response.Rejected))

	return response, nil
}

// validateMigration runs all validators in sequence.
func (r *MigrationRunner) validateMigration(ctx context.Context, sess *xorm.Session, response *resourcepb.BulkResponse, validators []Validator) error {
	if len(validators) == 0 {
		r.log.Debug("No validators provided, skipping validation")
		return nil
	}

	for _, validator := range validators {
		r.log.Debug("Running validator", "name", validator.Name(), "total", len(validators))
		if err := validator.Validate(ctx, sess, response, r.log); err != nil {
			return fmt.Errorf("validator %s failed: %w", validator.Name(), err)
		}
	}

	r.log.Debug("All validators passed", "count", len(validators))
	return nil
}

// getAllOrgs retrieves all organizations from the database.
func (r *MigrationRunner) getAllOrgs(sess *xorm.Session) ([]orgInfo, error) {
	var orgs []orgInfo
	err := sess.Table("org").Cols("id", "name").Find(&orgs)
	if err != nil {
		return nil, err
	}
	return orgs, nil
}

// ResourceMigration handles migration of specific resource types from legacy to unified storage.
// It implements the SQL migration interface and delegates to MigrationRunner for the actual logic.
type ResourceMigration struct {
	migrator.MigrationBase
	runner      *MigrationRunner
	resources   []schema.GroupResource
	migrationID string
}

// ResourceMigrationOption is a functional option for configuring ResourceMigration.
type ResourceMigrationOption func(*ResourceMigration, *MigrationRunner)

// NewResourceMigration creates a new migration for the specified resources.
// It internally creates a MigrationRunner to handle the actual migration logic.
func NewResourceMigration(
	unifiedMigrator UnifiedMigrator,
	tableLocker MigrationTableLocker,
	tableRenamer MigrationTableRenamer,
	cfg *setting.Cfg,
	def MigrationDefinition,
	validators []Validator,
	opts ...ResourceMigrationOption,
) *ResourceMigration {
	runner := NewMigrationRunner(unifiedMigrator, tableLocker, tableRenamer, cfg, def, validators)
	m := &ResourceMigration{
		runner:      runner,
		resources:   def.GetGroupResources(),
		migrationID: def.ID,
	}
	for _, opt := range opts {
		opt(m, runner)
	}
	return m
}

func (m *ResourceMigration) SkipMigrationLog() bool {
	return false
}

var _ migrator.CodeMigration = (*ResourceMigration)(nil)

// SQL implements migrator.Migration interface. Returns a description string.
func (m *ResourceMigration) SQL(_ migrator.Dialect) string {
	return fmt.Sprintf("unified storage data migration: %s", m.migrationID)
}

// Exec implements migrator.CodeMigration interface. Executes the migration across all organizations.
// It delegates to the internal MigrationRunner for the actual migration logic.
func (m *ResourceMigration) Exec(sess *xorm.Session, mg *migrator.Migrator) error {
	ctx := context.Background()

	return m.runner.Run(ctx, sess, mg, RunOptions{
		DriverName: mg.Dialect.DriverName(),
	})
}

func ParseOrgIDFromNamespace(namespace string) (int64, error) {
	// Use authlib to properly parse all namespace formats including "default" for org 1
	info, err := types.ParseNamespace(namespace)
	if err != nil {
		return 0, fmt.Errorf("failed to parse namespace: %w", err)
	}
	return info.OrgID, nil
}

// orgInfo represents basic organization information
type orgInfo struct {
	ID   int64  `xorm:"id"`
	Name string `xorm:"name"`
}

// dualwriteKVNamespace was used in older versions of grafana to keep track of dual writer state.
// it is no longer used, other than for backwards compatibility
const dualwriteKVNamespace = "unified.dualwrite"

// FoldersDashboardsMigrationID is the definition ID of the folders/dashboards migration.
// It is the only migration whose legacy dualwrite state we need to verify.
const FoldersDashboardsMigrationID = "folders-dashboards"

// dualwriteFileName is the name of the file used by G12.0.0 to persist dualwrite state
// in the data directory. It contains a JSON-encoded map of resource keys
// (e.g. "dashboards.dashboard.grafana.app") to dualwriteStorageStatus.
const dualwriteFileName = "dualwrite.json"

// dualwriteStorageStatus holds info to determine whether a resource was already migrated to unified storage
type dualwriteStorageStatus struct {
	ReadUnified  bool  `json:"read_unified"`
	WriteUnified bool  `json:"write_unified"`
	WriteLegacy  bool  `json:"write_legacy"`
	Migrated     int64 `json:"migrated"`
}

// migratedToUnified reports whether the status indicates a completed migration to unified storage.
func (s dualwriteStorageStatus) migratedToUnified() bool {
	return s.ReadUnified && s.WriteUnified && !s.WriteLegacy && s.Migrated > 0
}

// isAlreadyOnUnifiedStorage checks persisted dualwrite state used by prior versions of Grafana.
// Returns true when all resources in the definition were already migrated to unified storage
// (read_unified=true, write_unified=true, write_legacy=false, and migrated>0).
// This is to prevent data loss, as otherwise unified storage will be wiped and repopulated
// from sql, destroying resources that only exist in unified storage.
//
// Two historical locations are checked:
//   - kv_store table with namespace "unified.dualwrite" (12.1.0+)
//   - <data_path>/dualwrite.json file containing a map[string]StorageStatus (12.0.0)
//
// This legacy path was only ever exposed for folders/dashboards, so this check is skipped
// for every other migration definition.
func (r *MigrationRunner) isAlreadyOnUnifiedStorage(sess *xorm.Session) (bool, error) {
	if r.definition.ID != FoldersDashboardsMigrationID {
		return false, nil
	}

	configResources := r.definition.ConfigResources()
	if len(configResources) == 0 {
		return false, nil
	}

	fileStatuses, err := r.readDualwriteFile()
	if err != nil {
		return false, fmt.Errorf("failed to read dualwrite state file: %w", err)
	}

	for _, key := range configResources {
		if status, ok := fileStatuses[key]; ok {
			if !status.migratedToUnified() {
				return false, nil
			}
			continue
		}

		status, found, err := r.readDualwriteKVState(sess, key)
		if err != nil {
			return false, err
		}
		if !found || !status.migratedToUnified() {
			return false, nil
		}
	}

	return true, nil
}

// readDualwriteKVState loads dualwrite state for the given resource key from kv_store.
func (r *MigrationRunner) readDualwriteKVState(sess *xorm.Session, key string) (dualwriteStorageStatus, bool, error) {
	orgID := int64(0)
	ns := dualwriteKVNamespace
	k := key
	item := kvstore.Item{
		OrgId:     &orgID,
		Namespace: &ns,
		Key:       &k,
	}
	found, err := sess.Get(&item)
	if err != nil {
		return dualwriteStorageStatus{}, false, fmt.Errorf("failed to query dualwrite state for %s: %w", key, err)
	}
	if !found {
		return dualwriteStorageStatus{}, false, nil
	}

	var status dualwriteStorageStatus
	if err := json.Unmarshal([]byte(item.Value), &status); err != nil {
		return dualwriteStorageStatus{}, false, fmt.Errorf("failed to parse dualwrite state for %s: %w", key, err)
	}
	return status, true, nil
}

// readDualwriteFile loads dualwrite state written by G12.0.0 from <data_path>/dualwrite.json.
// Returns an empty map (not an error) when the file or data path is not present.
func (r *MigrationRunner) readDualwriteFile() (map[string]dualwriteStorageStatus, error) {
	if r.cfg == nil || r.cfg.DataPath == "" {
		return nil, nil
	}

	path := filepath.Clean(filepath.Join(r.cfg.DataPath, dualwriteFileName))
	data, err := os.ReadFile(path) // #nosec G304 -- path is derived from trusted config
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	var statuses map[string]dualwriteStorageStatus
	if err := json.Unmarshal(data, &statuses); err != nil {
		return nil, fmt.Errorf("failed to parse %s: %w", path, err)
	}
	return statuses, nil
}
