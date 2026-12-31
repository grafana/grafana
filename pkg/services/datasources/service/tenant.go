package service

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/storage/legacysql"
)

const dataSourceTable = "data_source"

// tenantSchemaRE restricts tenant schemas to characters that are safe to
// interpolate into SQL as an identifier, since table names cannot be bound as parameters.
var tenantSchemaRE = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

// TenantSchemaResolver returns the database (schema) holding the calling
// tenant's tables, derived from the request context.
type TenantSchemaResolver func(ctx context.Context) (string, error)

// StoreOption configures a SqlStore.
type StoreOption func(*SqlStore)

// WithTenantSchema qualifies every table the store touches with the schema
// returned by resolve for the request context. It takes precedence over the
// database provider's own table naming.
func WithTenantSchema(resolve TenantSchemaResolver) StoreOption {
	return func(ss *SqlStore) { ss.tenantSchema = resolve }
}

// NamespaceTenantSchema uses the requester's namespace as the schema, with
// dashes mapped to underscores (stacks-123 -> stacks_123).
func NamespaceTenantSchema(ctx context.Context) (string, error) {
	requester, err := identity.GetRequester(ctx)
	if err != nil {
		return "", fmt.Errorf("resolving tenant namespace: %w", err)
	}
	return strings.ReplaceAll(requester.GetNamespace(), "-", "_"), nil
}

func validateTenantSchema(schema string) error {
	if !tenantSchemaRE.MatchString(schema) {
		return fmt.Errorf("invalid tenant schema %q", schema)
	}
	return nil
}

// QualifyTable returns schema.table, rejecting schemas that are not safe SQL identifiers.
func QualifyTable(schema, table string) (string, error) {
	if err := validateTenantSchema(schema); err != nil {
		return "", err
	}
	return schema + "." + table, nil
}

// withTenantSchema returns helper with Table qualifying names with the tenant
// schema for ctx. The schema replaces the provider's naming instead of wrapping
// it, so a provider whose Table already qualifies names is not double-prefixed.
// It fails closed: a context that does not resolve to a valid schema is an
// error rather than an unqualified query against the shared default schema.
func (ss *SqlStore) withTenantSchema(ctx context.Context, helper *legacysql.LegacyDatabaseHelper) (*legacysql.LegacyDatabaseHelper, error) {
	if ss.tenantSchema == nil {
		return helper, nil
	}

	schema, err := ss.tenantSchema(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving tenant schema for datasource query: %w", err)
	}
	if err := validateTenantSchema(schema); err != nil {
		return nil, err
	}

	qualified := *helper
	qualified.Table = func(name string) string { return schema + "." + name }
	return &qualified, nil
}
