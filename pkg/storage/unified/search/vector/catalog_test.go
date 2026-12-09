package vector

import (
	"context"
	"errors"
	"strings"
	"testing"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/storage/unified/sql/test"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func expectCatalogPair(mock sqlmock.Sqlmock, group, resource string) *sqlmock.ExpectedQuery {
	return mock.ExpectQuery(`(?s)FROM embedding_collections.*WHERE.*"group_name".*"resource".*LIMIT 1`).WithArgs(group, resource)
}

func expectCatalogKey(mock sqlmock.Sqlmock, key string) *sqlmock.ExpectedQuery {
	return mock.ExpectQuery(`(?s)FROM embedding_collections.*WHERE.*"partition_key".*LIMIT 1`).WithArgs(key)
}

func TestCollectionPartitionKeyBounds(t *testing.T) {
	for _, resource := range []string{"widgets", "foo_external", "foo-external", strings.Repeat("a", 100), "雪🌨️"} {
		require.NoError(t, ValidateCollectionIdentity("a.example", resource))
		key := collectionPartitionKey("a.example", resource, false, 0)
		require.LessOrEqual(t, len(key), 30)
		require.NotEqual(t, "_external", key[len(key)-len("_external"):])
	}
	require.NoError(t, ValidateCollectionIdentity("a.example", strings.Repeat("雪", 256)))
	key := collectionPartitionKey("a.example", strings.Repeat("雪", 256), false, 0)
	require.LessOrEqual(t, len(key), 30)
}

func TestResolveCollection_CatalogRows(t *testing.T) {
	rdb := test.NewDBProviderNopSQL(t)
	b := NewPgvectorBackend(t.Context(), rdb.DB, 1000, 0, false, nil)
	ctx := testutil.NewDefaultTestContext(t)

	// A resource name with chars a table name can't hold maps to its
	// catalog-assigned partition key.
	expectCatalogPair(rdb.SQLMock, "ext.example.com", "my-things").WillReturnRows(
		sqlmock.NewRows([]string{"group_name", "resource", "partition_key", "is_external", "scope"}).
			AddRow("ext.example.com", "my-things", "my_things", true, "tenant"))

	c, found, err := b.ResolveCollection(ctx, "ext.example.com", "my-things")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "my_things", c.PartitionKey)
	require.True(t, c.IsExternal)

	// Unknown pairs are not found rather than erroring.
	expectCatalogPair(rdb.SQLMock, "nope", "nope").WillReturnRows(emptyCatalogRows())
	_, found, err = b.ResolveCollection(ctx, "nope", "nope")
	require.NoError(t, err)
	require.False(t, found)
	_, found, err = b.ResolveCollection(ctx, "", "widgets")
	require.NoError(t, err)
	require.False(t, found)
	require.NoError(t, rdb.SQLMock.ExpectationsWereMet())
}

func TestEnsureCollection_IsExternalMismatchIsRejected(t *testing.T) {
	// A resolve hit whose stored IsExternal disagrees with the caller's
	// isExternal must be rejected before any further DB work (no insert,
	// no partition DDL) — otherwise a fat-fingered allowlist entry could
	// hand external writers the internal collection.
	rdb := test.NewDBProviderNopSQL(t)
	b := NewPgvectorBackend(t.Context(), rdb.DB, 1000, 0, false, nil)
	ctx := testutil.NewDefaultTestContext(t)

	rdb.SQLMock.ExpectQuery("SELECT").WillReturnRows(
		sqlmock.NewRows([]string{"group_name", "resource", "partition_key", "is_external", "scope"}).
			AddRow("dashboard.grafana.app", "dashboards", "dashboards", false, "tenant"))

	_, err := b.EnsureCollection(ctx, "dashboard.grafana.app", "dashboards", true)
	require.Error(t, err)
	require.Contains(t, err.Error(), "is internal, not writable through the external API")
	require.NoError(t, rdb.SQLMock.ExpectationsWereMet())
}

func TestResolveCollection_DBErrorSurfaces(t *testing.T) {
	// Non-builtin lookups propagate catalog errors instead of silently
	// narrowing the catalog to the built-in entries.
	rdb := test.NewDBProviderNopSQL(t)
	b := NewPgvectorBackend(t.Context(), rdb.DB, 1000, 0, false, nil)
	ctx := testutil.NewDefaultTestContext(t)

	expectCatalogPair(rdb.SQLMock, "ext.example.com", "my-things").WillReturnError(errors.New("db down"))
	_, _, err := b.ResolveCollection(ctx, "ext.example.com", "my-things")
	require.Error(t, err)
	require.NoError(t, rdb.SQLMock.ExpectationsWereMet())
}

func TestEnsureCollectionRejectsScopeChange(t *testing.T) {
	rdb := test.NewDBProviderNopSQL(t)
	b := NewPgvectorBackend(t.Context(), rdb.DB, 1000, 0, false, nil)
	rdb.SQLMock.ExpectQuery("SELECT").WillReturnRows(
		sqlmock.NewRows([]string{"group_name", "resource", "partition_key", "is_external", "scope"}).
			AddRow("docs.example.com", "articles", "articles_external", true, "tenant"))
	_, err := b.EnsureCollectionWithScope(t.Context(), "docs.example.com", "articles", true, ScopeShared)
	require.ErrorIs(t, err, ErrCollectionScopeMismatch)
	require.NoError(t, rdb.SQLMock.ExpectationsWereMet())
}

func TestResolveCollectionRejectsInvalidCatalogScope(t *testing.T) {
	rdb := test.NewDBProviderNopSQL(t)
	b := NewPgvectorBackend(t.Context(), rdb.DB, 1000, 0, false, nil)
	expectCatalogPair(rdb.SQLMock, "docs.example.com", "articles").WillReturnRows(
		sqlmock.NewRows([]string{"group_name", "resource", "partition_key", "is_external", "scope"}).
			AddRow("docs.example.com", "articles", "articles_external", true, "mystery"))
	_, _, err := b.ResolveCollection(t.Context(), "docs.example.com", "articles")
	require.ErrorContains(t, err, "invalid collection scope")
}

func TestEnsureCollectionRejectsConcurrentDifferentScope(t *testing.T) {
	rdb := test.NewDBProviderNopSQL(t)
	b := NewPgvectorBackend(t.Context(), rdb.DB, 1000, 0, false, nil)
	rdb.SQLMock.ExpectQuery("SELECT").WillReturnRows(emptyCatalogRows())
	rdb.SQLMock.ExpectExec("INSERT INTO embedding_collections").WillReturnResult(sqlmock.NewResult(0, 0))
	rdb.SQLMock.ExpectQuery("SELECT").WillReturnRows(
		sqlmock.NewRows([]string{"group_name", "resource", "partition_key", "is_external", "scope"}).
			AddRow("docs.example.com", "articles", "articles_external", true, "tenant"))
	_, err := b.EnsureCollectionWithScope(t.Context(), "docs.example.com", "articles", true, ScopeShared)
	require.ErrorIs(t, err, ErrCollectionScopeMismatch)
	require.NoError(t, rdb.SQLMock.ExpectationsWereMet())
}

func TestClusterCollectionScope(t *testing.T) {
	require.NoError(t, validateCollectionScope(CollectionScope("cluster"), false))
	require.Error(t, validateCollectionScope(CollectionScope("cluster"), true))
}

func TestCollectionPartitionKeyUsesFullCollectionIdentity(t *testing.T) {
	for _, tc := range []struct {
		group, resource, want string
	}{
		{"a.example", "widgets", "v2_widget_f76373f1b9b422200a51"},
		{"b.example", "widgets", "v2_widget_be206da4eb58a3bbeacb"},
		{"a", "bc", "v2_bc_b534ce16ac9c8b36823f"},
		{"ab", "c", "v2_c_f2939f903016e5bb29b1"},
		{"A.example", "Foo-Bar", "v2_foo_ba_f161413de89c80af6547"},
		{"a.example", "foo_bar", "v2_foo_ba_c44f630b55cbb55ef0f2"},
		{"例子.test", "雪🌨️", "v2_____4b6502c39eae6a5a2823"},
	} {
		got := collectionPartitionKey(tc.group, tc.resource, false, 0)
		require.Equal(t, tc.want, got)
	}
}

func TestEnsureCollectionUsesConcurrentWinnersStoredKey(t *testing.T) {
	rdb := test.NewDBProviderNopSQL(t)
	b := NewPgvectorBackend(t.Context(), rdb.DB, 1000, 0, false, nil)
	rdb.SQLMock.ExpectQuery("SELECT").WillReturnRows(emptyCatalogRows())
	rdb.SQLMock.ExpectExec("INSERT INTO embedding_collections").WillReturnResult(sqlmock.NewResult(0, 0))
	rdb.SQLMock.ExpectQuery("SELECT").WillReturnRows(emptyCatalogRows().AddRow("a.example", "widgets", "legacy_alias", false, "tenant"))
	rdb.SQLMock.ExpectQuery("SELECT").WithArgs("embeddings", "embeddings_legacy_alias", "embeddings_legacy_alias_metadata_idx", "").WillReturnRows(sqlmock.NewRows([]string{"ready"}).AddRow(true))
	got, err := b.EnsureCollection(t.Context(), "a.example", "widgets", false)
	require.NoError(t, err)
	require.Equal(t, "legacy_alias", got.PartitionKey)
	require.NoError(t, rdb.SQLMock.ExpectationsWereMet())
}

func TestEnsureCollectionRetriesOccupiedCandidate(t *testing.T) {
	rdb := test.NewDBProviderNopSQL(t)
	b := NewPgvectorBackend(t.Context(), rdb.DB, 1000, 0, false, nil)
	first := "v2_widget_f76373f1b9b422200a51"
	second := "v2_widget_150dd0f7aa8c46b4b2a1"
	expectCatalogPair(rdb.SQLMock, "a.example", "widgets").WillReturnRows(emptyCatalogRows())
	rdb.SQLMock.ExpectExec("INSERT INTO embedding_collections").WithArgs("a.example", "widgets", first, false, ScopeTenant).WillReturnResult(sqlmock.NewResult(0, 0))
	expectCatalogPair(rdb.SQLMock, "a.example", "widgets").WillReturnRows(emptyCatalogRows())
	expectCatalogKey(rdb.SQLMock, first).WillReturnRows(emptyCatalogRows().AddRow("other.example", "alias", first, false, "tenant"))
	rdb.SQLMock.ExpectExec("INSERT INTO embedding_collections").WithArgs("a.example", "widgets", second, false, ScopeTenant).WillReturnResult(sqlmock.NewResult(0, 1))
	expectCatalogPair(rdb.SQLMock, "a.example", "widgets").WillReturnRows(emptyCatalogRows().AddRow("a.example", "widgets", second, false, "tenant"))
	rdb.SQLMock.ExpectQuery("SELECT").WithArgs("embeddings", "embeddings_"+second, "embeddings_"+second+"_metadata_idx", "").WillReturnRows(sqlmock.NewRows([]string{"ready"}).AddRow(true))
	got, err := b.EnsureCollection(t.Context(), "a.example", "widgets", false)
	require.NoError(t, err)
	require.Equal(t, second, got.PartitionKey)
	require.NoError(t, rdb.SQLMock.ExpectationsWereMet())
}

func TestEnsureCollectionPreservesInsertError(t *testing.T) {
	rdb := test.NewDBProviderNopSQL(t)
	b := NewPgvectorBackend(t.Context(), rdb.DB, 1000, 0, false, nil)
	failure := errors.New("insert unavailable")
	rdb.SQLMock.ExpectQuery("SELECT").WillReturnRows(emptyCatalogRows())
	rdb.SQLMock.ExpectExec("INSERT INTO embedding_collections").WillReturnError(failure)
	_, err := b.EnsureCollection(t.Context(), "a.example", "widgets", false)
	require.ErrorIs(t, err, failure)
	require.NoError(t, rdb.SQLMock.ExpectationsWereMet())
}

func TestEnsureCollectionPreservesConcurrentKindMismatch(t *testing.T) {
	rdb := test.NewDBProviderNopSQL(t)
	b := NewPgvectorBackend(t.Context(), rdb.DB, 1000, 0, false, nil)
	rdb.SQLMock.ExpectQuery("SELECT").WillReturnRows(emptyCatalogRows())
	rdb.SQLMock.ExpectExec("INSERT INTO embedding_collections").WillReturnResult(sqlmock.NewResult(0, 0))
	rdb.SQLMock.ExpectQuery("SELECT").WillReturnRows(emptyCatalogRows().AddRow("a.example", "widgets", "legacy_alias", true, "tenant"))
	_, err := b.EnsureCollection(t.Context(), "a.example", "widgets", false)
	require.ErrorIs(t, err, ErrCollectionKindMismatch)
	require.NoError(t, rdb.SQLMock.ExpectationsWereMet())
}

func TestEnsureCollectionExhaustsOccupiedCandidates(t *testing.T) {
	rdb := test.NewDBProviderNopSQL(t)
	b := NewPgvectorBackend(t.Context(), rdb.DB, 1000, 0, false, nil)
	rdb.SQLMock.ExpectQuery("SELECT").WillReturnRows(emptyCatalogRows())
	for i := uint32(0); i < maxCollectionKeyCandidates; i++ {
		key := collectionPartitionKey("a.example", "widgets", false, i)
		rdb.SQLMock.ExpectExec("INSERT INTO embedding_collections").WithArgs("a.example", "widgets", key, false, ScopeTenant).WillReturnResult(sqlmock.NewResult(0, 0))
		rdb.SQLMock.ExpectQuery("SELECT").WillReturnRows(emptyCatalogRows())
		rdb.SQLMock.ExpectQuery("SELECT").WillReturnRows(emptyCatalogRows().AddRow("other.example", "alias", key, false, "tenant"))
	}
	_, err := b.EnsureCollection(t.Context(), "a.example", "widgets", false)
	require.ErrorContains(t, err, "exhausted 16 partition key candidates")
	require.NoError(t, rdb.SQLMock.ExpectationsWereMet())
}

func TestEnsureCollectionPreservesCollisionLookupError(t *testing.T) {
	rdb := test.NewDBProviderNopSQL(t)
	b := NewPgvectorBackend(t.Context(), rdb.DB, 1000, 0, false, nil)
	failure := errors.New("catalog unavailable")
	rdb.SQLMock.ExpectQuery("SELECT").WillReturnRows(emptyCatalogRows())
	rdb.SQLMock.ExpectExec("INSERT INTO embedding_collections").WillReturnResult(sqlmock.NewResult(0, 0))
	rdb.SQLMock.ExpectQuery("SELECT").WillReturnRows(emptyCatalogRows())
	expectCatalogKey(rdb.SQLMock, "v2_widget_f76373f1b9b422200a51").WillReturnError(failure)
	_, err := b.EnsureCollection(t.Context(), "a.example", "widgets", false)
	require.ErrorIs(t, err, failure)
	require.NoError(t, rdb.SQLMock.ExpectationsWereMet())
}

func TestEnsureCollectionRejectsMissingOwnerAfterInsert(t *testing.T) {
	rdb := test.NewDBProviderNopSQL(t)
	b := NewPgvectorBackend(t.Context(), rdb.DB, 1000, 0, false, nil)
	rdb.SQLMock.ExpectQuery("SELECT").WillReturnRows(emptyCatalogRows())
	rdb.SQLMock.ExpectExec("INSERT INTO embedding_collections").WillReturnResult(sqlmock.NewResult(0, 0))
	rdb.SQLMock.ExpectQuery("SELECT").WillReturnRows(emptyCatalogRows())
	rdb.SQLMock.ExpectQuery("SELECT").WillReturnRows(emptyCatalogRows())
	_, err := b.EnsureCollection(t.Context(), "a.example", "widgets", false)
	require.ErrorContains(t, err, "catalog row missing after insert")
	require.NoError(t, rdb.SQLMock.ExpectationsWereMet())
}

func TestCollectionPartitionKeyFitsDerivedIdentifiers(t *testing.T) {
	key := collectionPartitionKey("a.example", strings.Repeat("r", 100), true, 0)
	require.Len(t, key, maxPartitionKeyLen)
	require.LessOrEqual(t, len(subtreeName(key)+"_metadata_idx"), pgMaxIdentifierLen)
	require.LessOrEqual(t, len(subtreeName(key)+"_ts_idx"), pgMaxIdentifierLen)
	require.LessOrEqual(t, len(partialHNSWName(key, strings.Repeat("namespace", 20))), pgMaxIdentifierLen)
}

func TestEnsureCollectionHonorsCancellation(t *testing.T) {
	rdb := test.NewDBProviderNopSQL(t)
	b := NewPgvectorBackend(t.Context(), rdb.DB, 1000, 0, false, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := b.EnsureCollection(ctx, "a.example", "widgets", false)
	require.ErrorIs(t, err, context.Canceled)
	require.NoError(t, rdb.SQLMock.ExpectationsWereMet())
}

func TestValidateCollectionIdentity(t *testing.T) {
	require.NoError(t, ValidateCollectionIdentity(strings.Repeat("雪", 256), "widgets"))
	for _, pair := range [][2]string{{"", "widgets"}, {"a.example", ""}, {strings.Repeat("雪", 257), "widgets"}, {"a.example", strings.Repeat("雪", 257)}} {
		require.Error(t, ValidateCollectionIdentity(pair[0], pair[1]))
	}
}
