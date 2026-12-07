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
func (r TenantStorageResolver) Resolve(ctx context.Context, gr schema.GroupResource) (*legacysql.LegacyDatabaseHelper, contract.StorageMode, error) {
	if ns := request.NamespaceValue(ctx); ns == "" || ns == "*" {
		return nil, 0, errors.New("storage resolution requires a concrete namespace")
	}
	id := r.MigrationIDs[gr]
	if id == "" || r.SQL == nil || r.ConfiguredMode == nil {
		return nil, 0, fmt.Errorf("incomplete tenant storage configuration for %s", gr)
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, err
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
	if err != nil {
		return nil, 0, fmt.Errorf("check tenant migration status for %s: %w", gr, err)
	}
	if migrated {
		return helper, contract.StorageModeUnified, nil
	}
	mode, err := r.ConfiguredMode(ctx, gr)
	if err != nil {
		return nil, 0, err
	}
	switch mode {
	case contract.StorageModeLegacy, contract.StorageModeDualWrite, contract.StorageModeUnified:
		return helper, mode, nil
	default:
		return nil, 0, fmt.Errorf("invalid configured storage mode %d for %s", mode, gr)
	}
}

// ReadFromUnified lets read-only consumers use dualwrite.NewSelector.
func (r TenantStorageResolver) ReadFromUnified(ctx context.Context, gr schema.GroupResource) (bool, error) {
	_, mode, err := r.Resolve(ctx, gr)
	return mode == contract.StorageModeUnified, err
}
