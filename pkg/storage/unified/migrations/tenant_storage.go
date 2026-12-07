package migrations

import (
	"context"
	"errors"
	"fmt"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/storage/dbproxy/sqldriver"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/storage/unified/migrations/contract"
)

// TenantStorageResolver checks the migration log on each operation. ConfiguredMode is
// consulted only when the tenant has no successful record, never on a lookup error.
type TenantStorageResolver struct {
	SQL            legacysql.LegacyDatabaseProvider
	MigrationIDs   map[schema.GroupResource]string
	ConfiguredMode func(context.Context, schema.GroupResource) (contract.StorageMode, error)
}

// Resolve returns the same tenant helper used for the lookup so legacy work does not
// need to resolve the stack again. The caller owns any subsequent SQL sessions.
// Inside a known tenant session, use ResolveInSession on the same resolver.
func (r TenantStorageResolver) Resolve(ctx context.Context, gr schema.GroupResource) (*legacysql.LegacyDatabaseHelper, contract.StorageMode, error) {
	id, err := r.migrationID(ctx, gr)
	if err != nil {
		return nil, 0, err
	}
	if r.SQL == nil {
		return nil, 0, fmt.Errorf("missing tenant database provider for %s", gr)
	}
	if sqlstore.IsInTransaction(ctx) {
		return nil, 0, errors.New("cannot resolve tenant storage inside an existing SQL transaction")
	}
	lookupCtx := sqldriver.WithQueryName(ctx, "storage.migration_status")
	helper, err := r.SQL(lookupCtx)
	if err != nil {
		return nil, 0, err
	}
	var migrated bool
	err = helper.DB.WithDbSession(lookupCtx, func(sess *sqlstore.DBSession) error {
		var err error
		migrated, err = (tenantMigrationLog{sess, helper}).hasSuccessfulMigration(id)
		return err
	})
	// ConfiguredMode may call a remote service; release the SQL session first.
	mode, err := modeAfterMigrationLookup(ctx, gr, migrated, err, r.ConfiguredMode)
	if err != nil {
		return nil, 0, err
	}
	return helper, mode, nil
}

// ResolveInSession uses the same policy as Resolve without opening another session.
// The caller must supply a session and helper already bound to the namespace in ctx.
// If needed, ConfiguredMode runs while the caller owns the session.
func (r TenantStorageResolver) ResolveInSession(ctx context.Context, gr schema.GroupResource, sess *sqlstore.DBSession, helper *legacysql.LegacyDatabaseHelper) (contract.StorageMode, error) {
	id, err := r.migrationID(ctx, gr)
	if err != nil {
		return 0, err
	}
	if sess == nil || helper == nil {
		return 0, errors.New("tenant storage resolution requires a tenant session and helper")
	}
	migrated, err := (tenantMigrationLog{sess, helper}).hasSuccessfulMigration(id)
	return modeAfterMigrationLookup(ctx, gr, migrated, err, r.ConfiguredMode)
}

func (r TenantStorageResolver) migrationID(ctx context.Context, gr schema.GroupResource) (string, error) {
	if ns := request.NamespaceValue(ctx); ns == "" || ns == "*" {
		return "", errors.New("storage resolution requires a concrete namespace")
	}
	id := r.MigrationIDs[gr]
	if id == "" || r.ConfiguredMode == nil {
		return "", fmt.Errorf("incomplete tenant storage configuration for %s", gr)
	}
	return id, ctx.Err()
}

func modeAfterMigrationLookup(ctx context.Context, gr schema.GroupResource, migrated bool, lookupErr error, configured func(context.Context, schema.GroupResource) (contract.StorageMode, error)) (contract.StorageMode, error) {
	if lookupErr != nil {
		return 0, fmt.Errorf("check tenant migration status for %s: %w", gr, lookupErr)
	}
	if migrated {
		return contract.StorageModeUnified, nil
	}
	mode, err := configured(ctx, gr)
	if err != nil {
		return 0, err
	}
	switch mode {
	case contract.StorageModeLegacy, contract.StorageModeDualWrite, contract.StorageModeUnified:
		return mode, nil
	default:
		return 0, fmt.Errorf("invalid configured storage mode %d for %s", mode, gr)
	}
}

// ReadFromUnified lets read-only consumers use dualwrite.NewSelector.
func (r TenantStorageResolver) ReadFromUnified(ctx context.Context, gr schema.GroupResource) (bool, error) {
	_, mode, err := r.Resolve(ctx, gr)
	return mode == contract.StorageModeUnified, err
}
