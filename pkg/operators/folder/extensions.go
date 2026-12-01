package folder

import (
	"context"

	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/storage/legacysql"
)

// LegacyDBFactory opens the provider that resolves a stack's legacy database, and closes it; a nil
// provider turns the feature off. The provider must resolve the stack from the context's request
// namespace, which is what the cascade sets; the requester it carries is a service identity whose
// namespace is "*".
type LegacyDBFactory func(ctx context.Context, rt *runner.Runtime) (legacysql.LegacyDatabaseProvider, func(), error)

var legacyDBFactory LegacyDBFactory

// RegisterLegacyDB sets the factory called at startup; call it from an init function.
func RegisterLegacyDB(f LegacyDBFactory) { legacyDBFactory = f }
