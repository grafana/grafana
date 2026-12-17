package kv

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"math/rand"
	"time"

	badger "github.com/dgraph-io/badger/v4"
)

var ErrNotFound = errors.New("key not found")
var ErrEmptyValue = errors.New("key must have a value")
var ErrKeyAlreadyExists = errors.New("key already exists")

// ErrMixedDataKeys reports an operation other than Batch whose keys or range
// cover both the history keys of DataSection and the keys reserved by
// DataLatestPrefix.
var ErrMixedDataKeys = errors.New("operation mixes data history keys and latest keys")

// ErrCompareAndSwapFailed reports that a BatchOpCompareAndSwap found a value
// other than the expected one.
var ErrCompareAndSwapFailed = errors.New("compare and swap failed: value does not match")

// ErrRetryable marks a transient error that a caller iterating a KV stream
// (Keys, Get, BatchGet) may retry by re-opening the call from a known
// resume point.
//
// KV implementations may opt-in to wrap backend-specific
// transient errors (gRPC status codes, SQL driver errors, retryable
// filesystem errors) with this sentinel.
var ErrRetryable = errors.New("retryable error")

// KeyValue represents a key-value pair returned by BatchGet
type KeyValue struct {
	Key   string
	Value io.ReadCloser
}

// bytesValue is a value the KV already holds in memory and owns, such as a
// freshly scanned row, so ReadAllAndClose can hand its bytes out uncopied.
type bytesValue struct {
	bytes.Buffer
}

// NewBytesValue returns a reader whose bytes ReadAllAndClose hands out without
// copying, so b must not be used or modified afterwards.
func NewBytesValue(b []byte) io.ReadCloser {
	return &bytesValue{Buffer: *bytes.NewBuffer(b)}
}

func (*bytesValue) Close() error { return nil }

// ReadAllAndClose reads r to the end and closes it, returning both errors.
// The returned bytes belong to the caller and stay valid after r is closed.
func ReadAllAndClose(r io.ReadCloser) ([]byte, error) {
	if v, ok := r.(*bytesValue); ok {
		// Values this package owns skip the copy io.ReadAll would make. Detach
		// the buffer so later use of r cannot touch the returned bytes.
		data := v.Bytes()
		v.Buffer = bytes.Buffer{}
		return data, r.Close()
	}
	data, err := io.ReadAll(r)
	return data, errors.Join(err, r.Close())
}

type SortOrder int

const (
	SortOrderAsc SortOrder = iota
	SortOrderDesc
)

type ListOptions struct {
	Sort     SortOrder // sort order of the results. Default is SortOrderAsc.
	StartKey string    // lower bound of the range, included in the results
	EndKey   string    // upper bound of the range, excluded from the results
	Limit    int64     // maximum number of results to return. 0 means no limit.
}

// BatchOpMode controls the semantics of each operation in a batch
type BatchOpMode int

const (
	// BatchOpPut performs an upsert: create or update (never fails on key state)
	BatchOpPut BatchOpMode = iota
	// BatchOpCreate creates a new key, fails if the key already exists
	BatchOpCreate
	// BatchOpUpdate updates an existing key, fails if the key doesn't exist
	BatchOpUpdate
	// BatchOpDelete removes a key, idempotent (never fails on key state)
	BatchOpDelete
	// BatchOpCompareAndSwap replaces the value of an existing key only if it
	// currently holds Expected. A swap to the same value followed by a
	// BatchOpDelete of the key deletes it only if it holds Expected.
	BatchOpCompareAndSwap
)

// BatchOp represents a single operation in an atomic batch
type BatchOp struct {
	Mode     BatchOpMode
	Key      string
	Value    []byte // For Put/Create/Update/CompareAndSwap operations, nil for Delete
	Expected []byte // For CompareAndSwap operations, compared byte for byte
}

// Maximum limit for batch operations
const MaxBatchOps = 20

// BatchError wraps errors from Batch operations with context about which operation failed
type BatchError struct {
	Err   error   // The underlying error
	Index int     // Index of the failed operation in the batch
	Op    BatchOp // The operation that failed
}

func (e *BatchError) Error() string {
	return fmt.Sprintf("batch operation %d (mode: %d, key: %s) failed: %v",
		e.Index, e.Op.Mode, e.Op.Key, e.Err)
}

func (e *BatchError) Unwrap() error {
	return e.Err
}

type KV interface {
	// Keys returns all the keys in the store
	Keys(ctx context.Context, section string, opt ListOptions) iter.Seq2[string, error]

	// Get retrieves the value for a key from the store
	Get(ctx context.Context, section string, key string) (io.ReadCloser, error)

	// BatchGet retrieves multiple values for the given keys from the store.
	// Non-existent entries will not appear in the result.
	// The order of the keys is retained in the result.
	BatchGet(ctx context.Context, section string, keys []string) iter.Seq2[KeyValue, error]

	// Save a new value - returns a WriteCloser to write the value to.
	// Existent keys will be overwritten with the new value.
	// Trying to save a key without a value returns an error
	Save(ctx context.Context, section string, key string) (io.WriteCloser, error)

	// Delete a value.
	// Non-existent keys will not return an error.
	Delete(ctx context.Context, section string, key string) error

	// BatchDelete removes multiple keys from the store.
	// Non-existent keys will be skipped silently without error.
	BatchDelete(ctx context.Context, section string, keys []string) error

	// UnixTimestamp returns the store's current time in milliseconds since Epoch.
	// This is used to ensure the server and client are not too far apart in time.
	UnixTimestamp(ctx context.Context) (int64, error)

	// Batch executes all operations atomically within a single transaction.
	// If any operation fails, all operations are rolled back.
	// Operations are executed in order; the batch stops on first failure.
	// Put/Create/Update/CompareAndSwap without a value, and CompareAndSwap
	// without Expected, fail with ErrEmptyValue. Operations are validated
	// before any is executed, so such a batch fails without running any of its
	// operations, even ones that would fail earlier in the batch.
	//
	// Operation semantics:
	//   - BatchOpPut: Upsert (create or update), never fails on key state
	//   - BatchOpCreate: Fail with ErrKeyAlreadyExists if key exists
	//   - BatchOpUpdate: Fail with ErrNotFound if key doesn't exist
	//   - BatchOpDelete: Idempotent, never fails on key state
	//   - BatchOpCompareAndSwap: Fail with ErrNotFound if key doesn't exist, or
	//     with ErrCompareAndSwapFailed if its value is not Expected
	//
	// Batch is the only operation that may mix DataSection history keys with
	// the keys reserved by DataLatestPrefix. SqlKV keeps history keys in a table
	// whose key_path index is not unique, so Create and Put on one only hold
	// against concurrent writers of the same key when the batch first writes
	// the object's latest key, which serializes them.
	Batch(ctx context.Context, section string, ops []BatchOp) error
}

var _ KV = (*badgerKV)(nil)

// Reference implementation of the KV interface using BadgerDB
// This is only used for testing purposes, and will not work HA
type badgerKV struct {
	db *badger.DB
}

// NewBadgerKV panics if db was opened without conflict detection, which
// badger.DefaultOptions enables. Batch relies on it to make Create, Update and
// CompareAndSwap atomic: without it, concurrent batches could all pass their
// checks and commit.
func NewBadgerKV(db *badger.DB) *badgerKV {
	if !db.Opts().DetectConflicts {
		panic("badger KV requires a database opened with conflict detection enabled")
	}
	return &badgerKV{
		db: db,
	}
}

func (k *badgerKV) Get(ctx context.Context, section string, key string) (io.ReadCloser, error) {
	if k.db.IsClosed() {
		return nil, fmt.Errorf("database is closed")
	}

	txn := k.db.NewTransaction(false)
	defer txn.Discard()

	if section == "" {
		return nil, fmt.Errorf("section is required")
	}
	if key == "" {
		return nil, fmt.Errorf("key is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	key = section + "/" + key

	item, err := txn.Get([]byte(key))
	if err != nil {
		if errors.Is(err, badger.ErrKeyNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	// Get the value and create a reader from it
	value, err := item.ValueCopy(nil)
	if err != nil {
		return nil, err
	}

	return NewBytesValue(value), nil
}

func (k *badgerKV) BatchGet(ctx context.Context, section string, keys []string) iter.Seq2[KeyValue, error] {
	if section == "" {
		return func(yield func(KeyValue, error) bool) {
			yield(KeyValue{}, fmt.Errorf("section is required"))
		}
	}

	return func(yield func(KeyValue, error) bool) {
		// Re-check at iteration time, not just when BatchGet() was called.
		// The closure can be invoked much later, after ctx has been
		// cancelled (e.g. gRPC Stop) or the DB has been closed.
		if err := ctx.Err(); err != nil {
			yield(KeyValue{}, err)
			return
		}
		if k.db.IsClosed() {
			yield(KeyValue{}, fmt.Errorf("database is closed"))
			return
		}

		txn := k.db.NewTransaction(false)
		defer txn.Discard()

		for _, key := range keys {
			if err := ctx.Err(); err != nil {
				yield(KeyValue{}, err)
				return
			}
			keyWithSection := section + "/" + key

			item, err := txn.Get([]byte(keyWithSection))
			if err != nil {
				if errors.Is(err, badger.ErrKeyNotFound) {
					// Skip non-existent keys as per the requirement
					continue
				}
				// For other errors, yield the error and stop
				yield(KeyValue{}, err)
				return
			}

			// Get the value and create a reader from it
			value, err := item.ValueCopy(nil)
			if err != nil {
				yield(KeyValue{}, err)
				return
			}

			kv := KeyValue{
				Key:   key,
				Value: NewBytesValue(value),
			}

			if !yield(kv, nil) {
				return
			}
		}
	}
}

// badgerWriteCloser implements io.WriteCloser for badgerKV
type badgerWriteCloser struct {
	db             *badger.DB
	ctx            context.Context
	keyWithSection string
	buf            *bytes.Buffer
	closed         bool
}

// Write implements io.Writer
func (w *badgerWriteCloser) Write(p []byte) (int, error) {
	if w.closed {
		return 0, fmt.Errorf("write to closed writer")
	}
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.buf.Write(p)
}

// Close implements io.Closer - stores the buffered data in BadgerDB
func (w *badgerWriteCloser) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true

	if err := w.ctx.Err(); err != nil {
		return err
	}
	if w.db.IsClosed() {
		return fmt.Errorf("database is closed")
	}

	data := w.buf.Bytes()
	if len(data) == 0 {
		return ErrEmptyValue
	}

	txn := w.db.NewTransaction(true)
	defer txn.Discard()

	err := txn.Set([]byte(w.keyWithSection), data)
	if err != nil {
		return err
	}
	return txn.Commit()
}

func (k *badgerKV) Save(ctx context.Context, section string, key string) (io.WriteCloser, error) {
	if k.db.IsClosed() {
		return nil, fmt.Errorf("database is closed")
	}

	if section == "" {
		return nil, fmt.Errorf("section is required")
	}

	if key == "" {
		return nil, fmt.Errorf("key is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	return &badgerWriteCloser{
		db:             k.db,
		ctx:            ctx,
		keyWithSection: section + "/" + key,
		buf:            &bytes.Buffer{},
		closed:         false,
	}, nil
}

func (k *badgerKV) Delete(ctx context.Context, section string, key string) error {
	if k.db.IsClosed() {
		return fmt.Errorf("database is closed")
	}

	if section == "" {
		return fmt.Errorf("section is required")
	}
	if key == "" {
		return fmt.Errorf("key is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	txn := k.db.NewTransaction(true)
	defer txn.Discard()

	key = section + "/" + key

	err := txn.Delete([]byte(key))
	if err != nil {
		return err
	}
	return txn.Commit()
}

func (k *badgerKV) Keys(ctx context.Context, section string, opt ListOptions) iter.Seq2[string, error] {
	if section == "" {
		return func(yield func(string, error) bool) {
			yield("", fmt.Errorf("section is required"))
		}
	}

	opts := badger.DefaultIteratorOptions
	opts.PrefetchValues = false

	start := section + "/" + opt.StartKey
	end := section + "/" + opt.EndKey
	if opt.EndKey == "" {
		end = PrefixRangeEnd(section + "/")
	}
	if opt.Sort == SortOrderDesc {
		start, end = end, start
		opts.Reverse = true
	}

	isEnd := func(item *badger.Item) bool {
		if opt.Sort == SortOrderDesc {
			return string(item.Key()) < end
		}
		return string(item.Key()) >= end
	}

	count := int64(0)

	return func(yield func(string, error) bool) {
		// Re-check at iteration time, not just when Keys() was called.
		// The closure can be invoked much later, after ctx has been
		// cancelled (e.g. gRPC Stop) or the DB has been closed.
		if err := ctx.Err(); err != nil {
			yield("", err)
			return
		}
		if k.db.IsClosed() {
			yield("", fmt.Errorf("database is closed"))
			return
		}

		txn := k.db.NewTransaction(false)
		iter := txn.NewIterator(opts)
		defer txn.Discard()
		defer iter.Close()

		for iter.Seek([]byte(start)); iter.Valid(); iter.Next() {
			if err := ctx.Err(); err != nil {
				yield("", err)
				return
			}
			item := iter.Item()
			if opt.Sort == SortOrderDesc && string(item.Key()) >= start {
				continue
			}
			if opt.Limit > 0 && count >= opt.Limit {
				break
			}
			if isEnd(item) {
				break
			}
			if !yield(string(item.Key())[len(section)+1:], nil) {
				break
			}
			count++
		}
	}
}

func (k *badgerKV) UnixTimestamp(ctx context.Context) (int64, error) {
	return time.Now().UnixMilli(), nil
}

// PrefixRangeEnd returns the end key for the given prefix
func PrefixRangeEnd(prefix string) string {
	key := []byte(prefix)
	end := make([]byte, len(key))
	copy(end, key)
	for i := len(end) - 1; i >= 0; i-- {
		if end[i] < 0xff {
			end[i] = end[i] + 1
			end = end[:i+1]
			return string(end)
		}
	}
	return string(end)
}

// validKeyChars marks the bytes allowed in unified storage keys: ASCII
// letters, digits, '.', ':', '/', '~', '_' and '-'. A lookup table instead of
// a regexp because KV clients run IsValidKey on every key a Keys() scan returns.
var validKeyChars = func() (t [256]bool) {
	for _, c := range []byte("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.:/~_-") {
		t[c] = true
	}
	return t
}()

// IsValidKey reports whether key is non-empty and contains only validKeyChars.
func IsValidKey(key string) bool {
	if key == "" {
		return false
	}
	for i := 0; i < len(key); i++ {
		if !validKeyChars[key[i]] {
			return false
		}
	}
	return true
}

func (k *badgerKV) BatchDelete(ctx context.Context, section string, keys []string) error {
	if k.db.IsClosed() {
		return fmt.Errorf("database is closed")
	}

	if section == "" {
		return fmt.Errorf("section is required")
	}

	txn := k.db.NewTransaction(true)
	defer txn.Discard()

	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return err
		}
		keyWithSection := section + "/" + key

		// Delete the key (BadgerDB's Delete is idempotent - succeeds even if key doesn't exist)
		err := txn.Delete([]byte(keyWithSection))
		if err != nil {
			return err
		}
	}

	return txn.Commit()
}

func (k *badgerKV) Batch(ctx context.Context, section string, ops []BatchOp) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if k.db.IsClosed() {
		return fmt.Errorf("database is closed")
	}

	if section == "" {
		return fmt.Errorf("section is required")
	}

	if len(ops) > MaxBatchOps {
		return fmt.Errorf("too many operations: %d > %d", len(ops), MaxBatchOps)
	}

	// Reject invalid operations before running any, so a batch that is invalid
	// fails the same way whatever its other operations would do.
	for i, op := range ops {
		if (op.Mode != BatchOpDelete && len(op.Value) == 0) || (op.Mode == BatchOpCompareAndSwap && len(op.Expected) == 0) {
			return &BatchError{Err: ErrEmptyValue, Index: i, Op: op}
		}
	}

	// Retry the batch operation up to `maxAttempts` times in case of conflict, with a
	// random delay between retries to increase the chances of success. Badger will
	// fail the `Commit()` call on the transaction if a conflict is detected internally,
	// which can happen if multiple callers are trying to apply a similar batch of
	// operations at the same time.
	const maxAttempts = 5
	const maxRetryJitter = 100 * time.Millisecond
	var lastConflict error
	for attempt := range maxAttempts {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := k.batchOnce(ctx, section, ops)
		if errors.Is(err, badger.ErrConflict) {
			lastConflict = err
			if attempt < maxAttempts-1 {
				if err := sleepWithJitter(ctx, maxRetryJitter); err != nil {
					return err
				}
			}
			continue
		}
		return err
	}
	return fmt.Errorf("after %d attempts: %w", maxAttempts, lastConflict)
}

func (k *badgerKV) batchOnce(ctx context.Context, section string, ops []BatchOp) error {
	txn := k.db.NewTransaction(true)
	defer txn.Discard()

	for i, op := range ops {
		if err := ctx.Err(); err != nil {
			return err
		}
		keyWithSection := section + "/" + op.Key

		switch op.Mode {
		case BatchOpCreate:
			// Check that key doesn't exist, then set
			_, err := txn.Get([]byte(keyWithSection))
			if err == nil {
				return &BatchError{Err: ErrKeyAlreadyExists, Index: i, Op: op}
			}
			if !errors.Is(err, badger.ErrKeyNotFound) {
				return &BatchError{Err: err, Index: i, Op: op}
			}
			if err := txn.Set([]byte(keyWithSection), op.Value); err != nil {
				return &BatchError{Err: err, Index: i, Op: op}
			}

		case BatchOpUpdate:
			// Check that key exists, then set
			_, err := txn.Get([]byte(keyWithSection))
			if errors.Is(err, badger.ErrKeyNotFound) {
				return &BatchError{Err: ErrNotFound, Index: i, Op: op}
			}
			if err != nil {
				return &BatchError{Err: err, Index: i, Op: op}
			}
			if err := txn.Set([]byte(keyWithSection), op.Value); err != nil {
				return &BatchError{Err: err, Index: i, Op: op}
			}

		case BatchOpPut:
			// Upsert: create or update
			if err := txn.Set([]byte(keyWithSection), op.Value); err != nil {
				return &BatchError{Err: err, Index: i, Op: op}
			}

		case BatchOpDelete:
			// Idempotent delete - don't error if not found
			if err := txn.Delete([]byte(keyWithSection)); err != nil {
				return &BatchError{Err: err, Index: i, Op: op}
			}

		case BatchOpCompareAndSwap:
			if err := badgerCompare(txn, keyWithSection, op.Expected); err != nil {
				return &BatchError{Err: err, Index: i, Op: op}
			}
			if err := txn.Set([]byte(keyWithSection), op.Value); err != nil {
				return &BatchError{Err: err, Index: i, Op: op}
			}

		default:
			return &BatchError{Err: fmt.Errorf("unknown operation mode: %d", op.Mode), Index: i, Op: op}
		}
	}

	return txn.Commit()
}

// badgerCompare fails unless key holds expected. The read joins the
// transaction's read set, so a concurrent change fails the commit with
// badger.ErrConflict and Batch retries the comparison.
func badgerCompare(txn *badger.Txn, key string, expected []byte) error {
	item, err := txn.Get([]byte(key))
	if errors.Is(err, badger.ErrKeyNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	// Compare in place: the value is only valid inside the callback, and
	// copying it out would allocate on every comparison and retry.
	var matches bool
	if err := item.Value(func(current []byte) error {
		matches = bytes.Equal(current, expected)
		return nil
	}); err != nil {
		return err
	}
	if !matches {
		return ErrCompareAndSwapFailed
	}
	return nil
}

func sleepWithJitter(ctx context.Context, max time.Duration) error {
	delay := time.Duration(rand.Int63n(int64(max) + 1))
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
