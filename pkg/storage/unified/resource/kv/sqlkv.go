package kv

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"iter"
	"strings"
	"time"
	"uuid"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lib/pq"

	"github.com/grafana/grafana-app-sdk/logging"

	"github.com/grafana/grafana/pkg/util/sqlite"
)

var _ KV = (*SqlKV)(nil)

// DataImportRow represents a single append-only resource_history row written during bulk import.
type DataImportRow struct {
	GUID    string
	KeyPath string
	Value   []byte
}

type SqlKV struct {
	db      *sql.DB
	dialect Dialect
	log     logging.Logger
}

const (
	// Match the existing SQL backend sqlite cap so both bulk import paths chunk the same way.
	dataImportBatchSQLiteMaxRows  = 8
	dataImportBatchDefaultMaxRows = 1000
)

func NewSQLKV(db *sql.DB, driverName string) (KV, error) {
	if db == nil {
		return nil, fmt.Errorf("db is required")
	}

	dialect, err := DialectFromDriver(driverName)
	if err != nil {
		return nil, err
	}

	return &SqlKV{
		db:      db,
		dialect: dialect,
		log:     logging.DefaultLogger.With("logger", "sqlkv"),
	}, nil
}

// getQueryBuilder creates a query builder for the given section
func (k *SqlKV) getQueryBuilder(section string) (*queryBuilder, error) {
	if section == "" {
		return nil, fmt.Errorf("section is required")
	}

	tableName := ""
	switch section {
	case EventsSection:
		tableName = "resource_events"
	case DataSection:
		tableName = "resource_history"
	case PendingDeleteSection:
		tableName = "pending_tenant_deletions"
	case LeasesSection:
		tableName = "kv_leases"
	case SearchSnapshotManifestSection, ExternalSearchIndexSection:
		// Reuse the key/value table; each section has its own key prefix.
		tableName = "search_snapshot_manifest"
	case SearchSnapshotDataSection:
		tableName = "search_snapshot_data"
	case NATSPeersSection:
		tableName = "nats_discovery_peers"
	case VersionPolicySection:
		tableName = "resource_version_policy"
	default:
		return nil, fmt.Errorf("invalid section: %s", section)
	}

	return &queryBuilder{
		dialect:   k.dialect,
		tableName: tableName,
	}, nil
}

// dataLatestTable holds the keys DataSection reserves with DataLatestPrefix.
// resource_history's key_path index is not unique, so they are kept apart,
// where a primary key enforces creates and serializes swaps on them.
const dataLatestTable = "resource_latest"

func (k *SqlKV) latestQueryBuilder() *queryBuilder {
	return &queryBuilder{dialect: k.dialect, tableName: dataLatestTable}
}

// queryBuilderForKey returns the builder for the table that stores key.
func (k *SqlKV) queryBuilderForKey(section, key string) (*queryBuilder, error) {
	if section == DataSection && !isHistoryKey(section, key) {
		if !IsDataLatestKey(key) {
			return nil, fmt.Errorf("invalid data key %q: keys starting with %q are reserved", key, DataHistoryEnd)
		}
		return k.latestQueryBuilder(), nil
	}
	return k.getQueryBuilder(section)
}

// queryBuilderForKeys returns the builder for the table that stores every key,
// failing with ErrMixedDataKeys when they span both DataSection tables.
func (k *SqlKV) queryBuilderForKeys(section string, keys []string) (*queryBuilder, error) {
	qb, err := k.queryBuilderForKey(section, keys[0])
	if err != nil {
		return nil, err
	}
	for _, key := range keys[1:] {
		if isHistoryKey(section, key) != isHistoryKey(section, keys[0]) {
			return nil, ErrMixedDataKeys
		}
		if _, err := k.queryBuilderForKey(section, key); err != nil {
			return nil, err
		}
	}
	return qb, nil
}

// queryBuilderForRange returns the builder for the table that stores the keys
// in [start, end), where an empty end is the end of the section, failing with
// ErrMixedDataKeys when the range spans both DataSection tables.
func (k *SqlKV) queryBuilderForRange(section, start, end string) (*queryBuilder, error) {
	if section != DataSection {
		return k.getQueryBuilder(section)
	}
	if start >= DataHistoryEnd {
		return k.latestQueryBuilder(), nil
	}
	if end != "" && end <= DataHistoryEnd {
		return k.getQueryBuilder(section)
	}
	return nil, ErrMixedDataKeys
}

// isHistoryKey reports whether key is stored in resource_history, whose rows
// need their legacy columns filled on insert.
func isHistoryKey(section, key string) bool {
	return section == DataSection && key < DataHistoryEnd
}

// getKeyPath constructs a full key path from section and key
func getKeyPath(section, key string) string {
	return section + "/" + key
}

// getKeyPaths constructs full key paths from section and keys
func getKeyPaths(section string, keys []string) []string {
	result := make([]string, len(keys))
	for i, key := range keys {
		result[i] = getKeyPath(section, key)
	}
	return result
}

func (k *SqlKV) Ping(ctx context.Context) error {
	return k.db.PingContext(ctx)
}

func dataImportBatchRowLimit(dialectName string) int {
	if dialectName == "sqlite" {
		return dataImportBatchSQLiteMaxRows
	}

	return dataImportBatchDefaultMaxRows
}

func dataImportBatchStatementCount(rowCount, maxRows int) int {
	if rowCount == 0 || maxRows <= 0 {
		return 0
	}

	return (rowCount + maxRows - 1) / maxRows
}

func dataImportBatchPayloadBytes(rows []DataImportRow) int {
	payloadBytes := 0
	for _, row := range rows {
		payloadBytes += len(row.Value)
	}

	return payloadBytes
}

// conn returns the dbtx from the context (set during bulk import on SQLite)
// or falls back to the default *sql.DB connection pool.
func (k *SqlKV) conn(ctx context.Context) dbtx {
	if db, ok := dbtxFromCtx(ctx); ok {
		return db
	}
	return k.db
}

// WithStatementTimeout runs fn in a transaction whose Postgres statement_timeout is d, and every
// SqlKV call made with the context fn receives runs in that transaction. Without a positive d, on
// other databases, or when the context already carries a transaction, it runs fn as is.
func (k *SqlKV) WithStatementTimeout(ctx context.Context, d time.Duration, fn func(context.Context) error) (err error) {
	if _, ok := dbtxFromCtx(ctx); ok || d <= 0 || k.dialect.Name() != "postgres" {
		return fn(ctx)
	}
	tx, err := k.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		}
	}()
	if _, err = tx.ExecContext(ctx, fmt.Sprintf("SET LOCAL statement_timeout = %d", d.Milliseconds())); err != nil {
		return fmt.Errorf("failed to set statement timeout: %w", err)
	}
	if err = fn(ContextWithDBTX(ctx, tx)); err != nil {
		return err
	}
	return tx.Commit()
}

// InsertDataImportBatch writes a batch of append-only resource_history rows for the bulk import path.
func (k *SqlKV) InsertDataImportBatch(ctx context.Context, rows []DataImportRow) (err error) {
	if len(rows) == 0 {
		return nil
	}

	keys := make([]string, len(rows))
	for i, row := range rows {
		keys[i] = strings.TrimPrefix(row.KeyPath, DataSection+"/")
	}
	qb, err := k.queryBuilderForKeys(DataSection, keys)
	if err != nil {
		return err
	}
	buildQuery := qb.buildInsertDatastoreBatchQuery
	if !isHistoryKey(DataSection, keys[0]) {
		buildQuery = qb.buildInsertBatchQuery
	}

	insertStart := time.Now()
	conn := k.conn(ctx)
	var tx *sql.Tx
	usingContextTx := false
	if _, ok := dbtxFromCtx(ctx); !ok {
		tx, err = k.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("failed to begin data import transaction: %w", err)
		}
		conn = tx
		defer func() {
			if err != nil {
				err = errors.Join(err, tx.Rollback())
			}
		}()
	} else {
		usingContextTx = true
	}

	maxRows := dataImportBatchRowLimit(k.dialect.Name())
	statementCount := dataImportBatchStatementCount(len(rows), maxRows)
	payloadBytes := dataImportBatchPayloadBytes(rows)
	for start := 0; start < len(rows); start += maxRows {
		end := min(start+maxRows, len(rows))

		query, args, err := buildQuery(rows[start:end])
		if err != nil {
			return fmt.Errorf("failed to build data import batch query: %w", err)
		}
		if _, err = conn.ExecContext(ctx, query, args...); err != nil {
			k.log.Error("sqlkv bulk import insert failed",
				"error", err,
				"dialect", k.dialect.Name(),
				"rows", len(rows),
				"statements", statementCount,
				"max_rows", maxRows,
				"payload_bytes", payloadBytes,
				"using_context_tx", usingContextTx,
			)
			return fmt.Errorf("failed to insert data import batch: %w", err)
		}
	}

	if tx != nil {
		if err = tx.Commit(); err != nil {
			return fmt.Errorf("failed to commit data import batch: %w", err)
		}
	}

	insertDuration := time.Since(insertStart)
	if insertDuration > 500*time.Millisecond {
		k.log.Warn("slow sqlkv bulk import insert",
			"dialect", k.dialect.Name(),
			"rows", len(rows),
			"statements", statementCount,
			"max_rows", maxRows,
			"payload_bytes", payloadBytes,
			"using_context_tx", usingContextTx,
			"insert", insertDuration,
		)
	} else {
		k.log.Debug("sqlkv bulk import insert timing",
			"dialect", k.dialect.Name(),
			"rows", len(rows),
			"statements", statementCount,
			"max_rows", maxRows,
			"payload_bytes", payloadBytes,
			"using_context_tx", usingContextTx,
			"insert", insertDuration,
		)
	}

	return nil
}

func (k *SqlKV) Keys(ctx context.Context, section string, opt ListOptions) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		if section == LastImportTimeSection {
			k.lastImportTimeKeys(ctx, opt, yield)
			return
		}
		if section == BlobDataSection {
			k.blobKeys(ctx, opt, yield)
			return
		}

		qb, err := k.queryBuilderForRange(section, opt.StartKey, opt.EndKey)
		if err != nil {
			yield("", err)
			return
		}

		startKey := section + "/" + opt.StartKey
		endKey := opt.EndKey
		if endKey == "" {
			endKey = PrefixRangeEnd(section + "/")
		} else {
			endKey = section + "/" + endKey
		}

		sortAsc := opt.Sort != SortOrderDesc

		query, args := qb.buildKeysQuery(startKey, endKey, sortAsc, opt.Limit)
		rows, err := k.conn(ctx).QueryContext(ctx, query, args...)
		if err != nil {
			yield("", err)
			return
		}
		shouldYield := true
		defer func() { closeRows(rows, yield, shouldYield) }()

		for rows.Next() {
			var key string
			if err := rows.Scan(&key); err != nil {
				shouldYield = yield("", fmt.Errorf("error reading row: %w", err))
				return
			}

			if shouldYield = yield(strings.TrimPrefix(key, section+"/"), nil); !shouldYield {
				return
			}
		}

		if err := rows.Err(); err != nil {
			shouldYield = yield("", fmt.Errorf("failed to read rows: %w", err))
		}
	}
}

func (k *SqlKV) Get(ctx context.Context, section string, key string) (io.ReadCloser, error) {
	if key == "" {
		return nil, fmt.Errorf("key is required")
	}
	if section == BlobDataSection {
		return k.getBlob(ctx, key)
	}

	qb, err := k.queryBuilderForKey(section, key)
	if err != nil {
		return nil, err
	}

	keyPath := getKeyPath(section, key)
	query, args := qb.buildGetQuery(keyPath)
	row := k.conn(ctx).QueryRowContext(ctx, query, args...)

	var value []byte
	if err := row.Scan(&value); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("failed to get key: %w", err)
	}

	return NewBytesValue(value), nil
}

func (k *SqlKV) BatchGet(ctx context.Context, section string, keys []string) iter.Seq2[KeyValue, error] {
	return func(yield func(KeyValue, error) bool) {
		if len(keys) == 0 {
			return
		}

		qb, err := k.queryBuilderForKeys(section, keys)
		if err != nil {
			yield(KeyValue{}, err)
			return
		}

		keyPaths := getKeyPaths(section, keys)
		query, args := qb.buildBatchGetQuery(keyPaths)
		rows, err := k.conn(ctx).QueryContext(ctx, query, args...)
		if err != nil {
			yield(KeyValue{}, err)
			return
		}
		shouldYield := true
		defer func() { closeRows(rows, yield, shouldYield) }()

		for rows.Next() {
			var key string
			var value []byte
			if err := rows.Scan(&key, &value); err != nil {
				shouldYield = yield(KeyValue{}, fmt.Errorf("error reading row: %w", err))
				return
			}

			kv := KeyValue{
				Key:   strings.TrimPrefix(key, section+"/"),
				Value: NewBytesValue(value),
			}
			if shouldYield = yield(kv, nil); !shouldYield {
				return
			}
		}

		if err := rows.Err(); err != nil {
			shouldYield = yield(KeyValue{}, fmt.Errorf("failed to read rows: %w", err))
		}
	}
}

func (k *SqlKV) Save(ctx context.Context, section string, key string) (io.WriteCloser, error) {
	if section == "" {
		return nil, fmt.Errorf("section is required")
	}
	if key == "" {
		return nil, fmt.Errorf("key is required")
	}
	if !IsSupportedSection(section) {
		return nil, fmt.Errorf("invalid section: %s", section)
	}

	return &sqlWriteCloser{
		kv:      k,
		ctx:     ctx,
		section: section,
		key:     key,
		buf:     &bytes.Buffer{},
		closed:  false,
	}, nil
}

type sqlWriteCloser struct {
	kv      *SqlKV
	ctx     context.Context
	section string
	key     string
	buf     *bytes.Buffer
	closed  bool
}

func (w *sqlWriteCloser) Write(value []byte) (int, error) {
	if w.closed {
		return 0, errors.New("write to closed writer")
	}

	return w.buf.Write(value)
}

func (w *sqlWriteCloser) Close() error {
	if w.closed {
		return nil
	}

	w.closed = true
	value := w.buf.Bytes()
	if len(value) == 0 {
		return ErrEmptyValue
	}

	if w.section == LastImportTimeSection {
		return w.kv.saveLastImportTime(w.ctx, w.key)
	}
	if w.section == BlobDataSection {
		return w.kv.saveBlob(w.ctx, w.key, value)
	}

	qb, err := w.kv.queryBuilderForKey(w.section, w.key)
	if err != nil {
		return err
	}

	keyPath := getKeyPath(w.section, w.key)

	// Do regular kv save for keys that map to dedicated key-value tables.
	// resource_history still goes through its own path until the legacy
	// columns are dropped.
	if !isHistoryKey(w.section, w.key) {
		query, args := qb.buildUpsertQuery(keyPath, value)
		_, err := w.kv.conn(w.ctx).ExecContext(w.ctx, query, args...)
		if err != nil {
			return fmt.Errorf("failed to save: %w", err)
		}
		return nil
	}

	return w.kv.putHistory(w.ctx, w.kv.conn(w.ctx), qb, keyPath, value)
}

// putHistory upserts a resource_history row. Its key_path index is not unique,
// so the existence check only holds against concurrent writers of the same key
// when the caller serializes them, as a batch that also swaps the object's
// latest key does.
func (k *SqlKV) putHistory(ctx context.Context, conn dbtx, qb *queryBuilder, keyPath string, value []byte) error {
	exists, err := k.historyExists(ctx, conn, qb, keyPath)
	if err != nil {
		return fmt.Errorf("failed to get for save: %w", err)
	}
	if !exists {
		query, args := qb.buildInsertDatastoreQuery(keyPath, value, uuid.NewV4().String())
		if _, err := conn.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("failed to insert to datastore: %w", err)
		}
		return nil
	}

	query, args := qb.buildUpdateDatastoreQuery(keyPath, value)
	if _, err := conn.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("failed to update to datastore: %w", err)
	}
	return nil
}

// createHistory inserts a resource_history row, failing with
// ErrKeyAlreadyExists if one exists. See putHistory for when that is atomic.
func (k *SqlKV) createHistory(ctx context.Context, conn dbtx, qb *queryBuilder, keyPath string, value []byte) error {
	exists, err := k.historyExists(ctx, conn, qb, keyPath)
	if err != nil {
		return err
	}
	if exists {
		return ErrKeyAlreadyExists
	}
	query, args := qb.buildInsertDatastoreQuery(keyPath, value, uuid.NewV4().String())
	_, err = conn.ExecContext(ctx, query, args...)
	return err
}

func (k *SqlKV) historyExists(ctx context.Context, conn dbtx, qb *queryBuilder, keyPath string) (bool, error) {
	query, args := qb.buildExistsQuery(keyPath)
	var exists int
	if err := conn.QueryRowContext(ctx, query, args...).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (k *SqlKV) Delete(ctx context.Context, section string, key string) error {
	if key == "" {
		return fmt.Errorf("key is required")
	}

	if section == LastImportTimeSection {
		return k.deleteLastImportTime(ctx, key)
	}
	if section == BlobDataSection {
		return k.deleteBlob(ctx, key)
	}

	qb, err := k.queryBuilderForKey(section, key)
	if err != nil {
		return err
	}

	keyPath := getKeyPath(section, key)
	query, args := qb.buildDeleteQuery(keyPath)
	_, err = k.conn(ctx).ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("failed to delete key: %w", err)
	}

	return nil
}

// maxBatchDeleteKeys bounds a DELETE's IN list.
const maxBatchDeleteKeys = 200

func (k *SqlKV) BatchDelete(ctx context.Context, section string, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	if len(keys) >= maxBatchDeleteKeys {
		return fmt.Errorf("batch delete of %d keys exceeds max %d; caller must chunk", len(keys), maxBatchDeleteKeys-1)
	}

	qb, err := k.queryBuilderForKeys(section, keys)
	if err != nil {
		return err
	}

	keyPaths := getKeyPaths(section, keys)
	query, args := qb.buildBatchDeleteQuery(keyPaths)
	if _, err := k.conn(ctx).ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("failed to batch delete keys: %w", err)
	}

	return nil
}

func (k *SqlKV) Batch(ctx context.Context, section string, ops []BatchOp) error {
	if section == "" {
		return fmt.Errorf("section is required")
	}
	if len(ops) == 0 {
		return nil
	}

	if len(ops) > MaxBatchOps {
		return fmt.Errorf("too many operations: %d > %d", len(ops), MaxBatchOps)
	}

	for i, op := range ops {
		if (op.Mode != BatchOpDelete && len(op.Value) == 0) || (op.Mode == BatchOpCompareAndSwap && len(op.Expected) == 0) {
			return &BatchError{Err: ErrEmptyValue, Index: i, Op: op}
		}
	}

	builders := make([]*queryBuilder, len(ops))
	for i, op := range ops {
		qb, err := k.queryBuilderForKey(section, op.Key)
		if err != nil {
			return &BatchError{Err: err, Index: i, Op: op}
		}
		builders[i] = qb
	}

	tx, txErr := k.db.BeginTx(ctx, nil)
	if txErr != nil {
		return fmt.Errorf("failed to begin batch transaction: %w", txErr)
	}
	rollback := func() {
		_ = tx.Rollback()
	}

	for i, op := range ops {
		keyPath := getKeyPath(section, op.Key)
		qb := builders[i]
		history := isHistoryKey(section, op.Key)

		var opErr error
		switch op.Mode {
		case BatchOpCreate:
			if history {
				opErr = k.createHistory(ctx, tx, qb, keyPath, op.Value)
			} else {
				opErr = k.batchInsert(ctx, tx, qb, keyPath, op.Value)
			}
		case BatchOpUpdate:
			opErr = k.batchUpdate(ctx, tx, qb, keyPath, op.Value)
		case BatchOpPut:
			if history {
				opErr = k.putHistory(ctx, tx, qb, keyPath, op.Value)
			} else {
				opErr = k.batchPut(ctx, tx, qb, keyPath, op.Value)
			}
		case BatchOpDelete:
			opErr = k.batchDeleteOp(ctx, tx, qb, keyPath)
		case BatchOpCompareAndSwap:
			opErr = k.batchCompareAndSwap(ctx, tx, qb, keyPath, op.Expected, op.Value)
		default:
			opErr = fmt.Errorf("unknown operation mode: %d", op.Mode)
		}
		if opErr != nil {
			rollback()
			return &BatchError{Err: opErr, Index: i, Op: op}
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit batch transaction: %w", err)
	}

	return nil
}

func (k *SqlKV) batchPut(ctx context.Context, conn dbtx, qb *queryBuilder, keyPath string, value []byte) error {
	query, args := qb.buildUpsertQuery(keyPath, value)
	_, err := conn.ExecContext(ctx, query, args...)
	return err
}

// ErrConcurrentReplace reports that a SqlKV batch operation gave up because
// other transactions kept deleting and re-creating its key while it waited.
// The key existed throughout and the batch was rolled back, so it may be
// retried.
var ErrConcurrentReplace = errors.New("key was replaced concurrently")

// maxReplacedRowRetries bounds how often retryReplacedRow retries a statement.
const maxReplacedRowRetries = 3

// retryReplacedRow runs find, which reports whether a statement on keyPath
// found its row. On Postgres at read committed, a statement that waits on the
// lock of a row another transaction deletes and re-creates finds the row
// deleted and can't see the new one, which a new statement can. So when find
// finds nothing, a new statement checks whether the key exists, and if it
// does, find runs again. Without this the key would be reported missing
// although it never was.
func (k *SqlKV) retryReplacedRow(ctx context.Context, conn dbtx, qb *queryBuilder, keyPath string, find func() (bool, error)) (bool, error) {
	found, err := find()
	if found || err != nil || k.dialect.Name() != "postgres" {
		return found, err
	}
	query, args := qb.buildExistsQuery(keyPath)
	for range maxReplacedRowRetries {
		var exists int
		if err := conn.QueryRowContext(ctx, query, args...).Scan(&exists); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return false, nil
			}
			return false, err
		}
		if found, err = find(); found || err != nil {
			return found, err
		}
	}
	return false, fmt.Errorf("%w: %q, %d times while waiting for its lock", ErrConcurrentReplace, keyPath, maxReplacedRowRetries+1)
}

// batchCompareAndSwap updates keyPath's value if it still holds expected.
func (k *SqlKV) batchCompareAndSwap(ctx context.Context, conn dbtx, qb *queryBuilder, keyPath string, expected, value []byte) error {
	if k.dialect.Name() == "sqlite" {
		return k.sqliteCompareAndSwap(ctx, conn, qb, keyPath, expected, value)
	}

	query, args := qb.buildLockValueQuery(keyPath)
	var current []byte
	found, err := k.retryReplacedRow(ctx, conn, qb, keyPath, func() (bool, error) {
		err := conn.QueryRowContext(ctx, query, args...).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return err == nil, err
	})
	if err != nil {
		return err
	}
	if !found {
		return ErrNotFound
	}
	if !bytes.Equal(current, expected) {
		return ErrCompareAndSwapFailed
	}
	// The lock already guards a swap to the same value, and skipping the
	// UPDATE spares Postgres a new row version.
	if bytes.Equal(value, expected) {
		return nil
	}
	query, args = qb.buildUpdateDatastoreQuery(keyPath, value)
	_, err = conn.ExecContext(ctx, query, args...)
	return err
}

// sqliteCompareAndSwap writes first so it waits for the write lock: a
// transaction that reads first can't upgrade its lock while another writer
// commits, and fails with SQLITE_BUSY instead. Holding the write lock, the
// follow-up existence check sees the same state as the UPDATE.
func (k *SqlKV) sqliteCompareAndSwap(ctx context.Context, conn dbtx, qb *queryBuilder, keyPath string, expected, value []byte) error {
	query, args := qb.buildSQLiteCompareAndSwapQuery(keyPath, expected, value)
	result, err := conn.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}

	query, args = qb.buildExistsQuery(keyPath)
	var exists int
	if err := conn.QueryRowContext(ctx, query, args...).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	return ErrCompareAndSwapFailed
}

// batchDeleteOp deletes keyPath. On Postgres a delete that waited on a
// replaced row would otherwise succeed and leave the new row in place.
func (k *SqlKV) batchDeleteOp(ctx context.Context, conn dbtx, qb *queryBuilder, keyPath string) error {
	query, args := qb.buildDeleteQuery(keyPath)
	_, err := k.retryReplacedRow(ctx, conn, qb, keyPath, func() (bool, error) {
		result, err := conn.ExecContext(ctx, query, args...)
		if err != nil {
			return false, err
		}
		n, err := result.RowsAffected()
		return n > 0, err
	})
	return err
}

// batchInsert inserts a new row. Relies on the DB's unique constraint on key_path
// to reject duplicates; the driver error is mapped to ErrKeyAlreadyExists.
func (k *SqlKV) batchInsert(ctx context.Context, conn dbtx, qb *queryBuilder, keyPath string, value []byte) error {
	query, args := qb.buildInsertQuery(keyPath, value)
	if _, err := conn.ExecContext(ctx, query, args...); err != nil {
		if isDuplicateKeyError(err) {
			return ErrKeyAlreadyExists
		}
		return err
	}
	return nil
}

// isDuplicateKeyError reports whether the error is a unique-constraint violation
// from any of the supported SQL drivers (SQLite, PostgreSQL, MySQL).
func isDuplicateKeyError(err error) bool {
	if sqlite.IsUniqueConstraintViolation(err) {
		return true
	}

	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		return pgErr.Code == "23505"
	}

	if pqErr, ok := errors.AsType[*pq.Error](err); ok {
		return pqErr.Code == "23505"
	}

	if mysqlErr, ok := errors.AsType[*mysql.MySQLError](err); ok {
		return mysqlErr.Number == 1062
	}

	return false
}

// batchUpdate updates the value for an existing key_path.
// Returns ErrNotFound when the key does not exist.
func (k *SqlKV) batchUpdate(ctx context.Context, conn dbtx, qb *queryBuilder, keyPath string, value []byte) error {
	query, args := qb.buildUpdateDatastoreQuery(keyPath, value)
	updated, err := k.retryReplacedRow(ctx, conn, qb, keyPath, func() (bool, error) {
		result, err := conn.ExecContext(ctx, query, args...)
		if err != nil {
			return false, err
		}
		n, err := result.RowsAffected()
		return n > 0, err
	})
	if err != nil || updated {
		return err
	}
	if k.dialect.Name() != "mysql" {
		return ErrNotFound
	}

	// MySQL reports changed rows by default, not matched rows, so an UPDATE that
	// sets the same value can return 0 even when the key exists.
	query, args = qb.buildExistsQuery(keyPath)
	row := conn.QueryRowContext(ctx, query, args...)

	var exists int
	if err := row.Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	return nil
}

func (k *SqlKV) UnixTimestamp(ctx context.Context) (int64, error) {
	var query string
	switch k.dialect.Name() {
	case "mysql":
		// UNIX_TIMESTAMP(NOW(3)) converts through the session time zone, which is
		// ambiguous for an hour around DST changes. Both functions read the same
		// statement start time, so combining them avoids the conversion.
		query = "SELECT UNIX_TIMESTAMP() * 1000 + MICROSECOND(NOW(6)) DIV 1000"
	case "postgres":
		query = "SELECT FLOOR(EXTRACT(EPOCH FROM statement_timestamp()) * 1000)::BIGINT"
	case "sqlite":
		query = "SELECT CAST(ROUND((julianday('now') - 2440587.5) * 86400000) AS INTEGER)"
	default:
		return 0, fmt.Errorf("unsupported dialect: %s", k.dialect.Name())
	}

	var timestamp int64
	if err := k.conn(ctx).QueryRowContext(ctx, query).Scan(&timestamp); err != nil {
		return 0, fmt.Errorf("failed to get unix timestamp: %w", err)
	}
	return timestamp, nil
}

func closeRows[T any](rows *sql.Rows, yield func(T, error) bool, shouldYield bool) {
	if err := rows.Close(); err != nil && shouldYield {
		var zero T
		yield(zero, fmt.Errorf("error closing rows: %w", err))
	}
}
