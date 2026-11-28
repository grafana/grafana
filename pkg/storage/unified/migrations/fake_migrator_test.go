package migrations

import (
	"context"

	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// fakeUnifiedMigrator is a hand-written test double for UnifiedMigrator.
type fakeUnifiedMigrator struct {
	migrateResponse *resourcepb.BulkResponse
	migrateErr      error
	migrateCalled   int
	namespaces      []string

	rebuildErr           error
	rebuildCalled        int
	rebuildMigrationRead bool
}

func (f *fakeUnifiedMigrator) Migrate(_ context.Context, opts MigrateOptions) (*resourcepb.BulkResponse, error) {
	f.migrateCalled++
	f.namespaces = append(f.namespaces, opts.Namespace)
	return f.migrateResponse, f.migrateErr
}

func (f *fakeUnifiedMigrator) RebuildIndexes(ctx context.Context, _ RebuildIndexOptions) error {
	f.rebuildCalled++
	f.rebuildMigrationRead = resource.MigrationReadFromContext(ctx)
	return f.rebuildErr
}
