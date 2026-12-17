package kv

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"

	badger "github.com/dgraph-io/badger/v4"

	"github.com/stretchr/testify/require"
)

func setupTestBadgerDB(t *testing.T) *badger.DB {
	// Create a temporary directory for the test database
	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	db, err := badger.Open(opts)
	require.NoError(t, err)
	t.Cleanup(func() {
		err := db.Close()
		require.NoError(t, err)
	})
	return db
}

func setupTestKV(t *testing.T) KV {
	db := setupTestBadgerDB(t)
	return NewBadgerKV(db)
}

type failingReadCloser struct {
	readErr, closeErr error
	closed            bool
}

func (r *failingReadCloser) Read([]byte) (int, error) { return 0, r.readErr }

func (r *failingReadCloser) Close() error {
	r.closed = true
	return r.closeErr
}

func TestReadAllAndClose(t *testing.T) {
	t.Run("hands out owned values without copying and consumes them", func(t *testing.T) {
		value := []byte("stored value")
		r := NewBytesValue(value)
		got, err := ReadAllAndClose(r)
		require.NoError(t, err)
		require.Equal(t, value, got)
		require.Same(t, &value[0], &got[0])

		n, err := r.Read(make([]byte, 1))
		require.Zero(t, n)
		require.ErrorIs(t, err, io.EOF)

		_, err = r.(io.Writer).Write([]byte("overwrite"))
		require.NoError(t, err)
		require.Equal(t, []byte("stored value"), got)
	})

	t.Run("returns only the unread part of an owned value", func(t *testing.T) {
		r := NewBytesValue([]byte("stored value"))
		_, err := io.ReadFull(r, make([]byte, len("stored ")))
		require.NoError(t, err)
		got, err := ReadAllAndClose(r)
		require.NoError(t, err)
		require.Equal(t, []byte("value"), got)
	})

	t.Run("reads other readers fully", func(t *testing.T) {
		got, err := ReadAllAndClose(io.NopCloser(strings.NewReader("streamed value")))
		require.NoError(t, err)
		require.Equal(t, []byte("streamed value"), got)
	})

	t.Run("closes and returns both read and close errors", func(t *testing.T) {
		readErr, closeErr := errors.New("read failed"), errors.New("close failed")
		r := &failingReadCloser{readErr: readErr, closeErr: closeErr}
		_, err := ReadAllAndClose(r)
		require.ErrorIs(t, err, readErr)
		require.ErrorIs(t, err, closeErr)
		require.True(t, r.closed)
	})
}

func TestAllSectionsSorted(t *testing.T) {
	require.True(t, slices.IsSorted(AllSections), "AllSections must be sorted by value for binary search validation")
}

func TestIsSupportedSection(t *testing.T) {
	for _, section := range AllSections {
		t.Run(section, func(t *testing.T) {
			require.True(t, IsSupportedSection(section))
		})
	}

	for _, section := range []string{"", "unknown", "unified", DataSection + "/unknown"} {
		t.Run("unsupported/"+section, func(t *testing.T) {
			require.False(t, IsSupportedSection(section))
		})
	}
}

func TestPrefixRangeEnd(t *testing.T) {
	require.Equal(t, "b", PrefixRangeEnd("a"))
	require.Equal(t, "a/c", PrefixRangeEnd("a/b"))
	require.Equal(t, "a/b/d", PrefixRangeEnd("a/b/c"))
	require.Equal(t, "", PrefixRangeEnd(""))
}

func TestBadgerKVSmoke(t *testing.T) {
	// Simple smoke test to ensure the basic badger KV implementation works
	kv := setupTestKV(t)
	ctx := t.Context()

	// Test unix timestamp works
	timestamp, err := kv.UnixTimestamp(ctx)
	require.NoError(t, err)
	require.Greater(t, timestamp, int64(0))

	// Test get non-existent key returns proper error
	_, err = kv.Get(ctx, "test-section", "non-existent")
	require.Error(t, err)
	require.Equal(t, ErrNotFound, err)
}

func TestNewBadgerKVRequiresConflictDetection(t *testing.T) {
	db, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil).WithDetectConflicts(false))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	require.PanicsWithValue(t, "badger KV requires a database opened with conflict detection enabled", func() {
		NewBadgerKV(db)
	})
}

func TestBadgerKV_UnderlyingStorage(t *testing.T) {
	// Test internal key storage format and structure
	db := setupTestBadgerDB(t)
	kv := NewBadgerKV(db)
	ctx := t.Context()

	t.Run("keys are stored with section prefix", func(t *testing.T) {
		section := "test-section"
		key := "test-key"
		value := "test-value"
		expectedInternalKey := section + "/" + key

		// Save through KV interface
		saveKVHelper(t, kv, ctx, section, key, strings.NewReader(value))

		// Verify the raw key exists in badger with correct format
		err := db.View(func(txn *badger.Txn) error {
			item, err := txn.Get([]byte(expectedInternalKey))
			require.NoError(t, err)

			// Verify the value is correct
			valueBytes, err := item.ValueCopy(nil)
			require.NoError(t, err)
			require.Equal(t, value, string(valueBytes))

			return nil
		})
		require.NoError(t, err)
	})

	t.Run("sections are properly isolated", func(t *testing.T) {
		section1 := "section1"
		section2 := "section2"
		key := "same-key"
		value1 := "value-from-section1"
		value2 := "value-from-section2"

		// Save same key in different sections
		saveKVHelper(t, kv, ctx, section1, key, strings.NewReader(value1))
		saveKVHelper(t, kv, ctx, section2, key, strings.NewReader(value2))

		// Verify both keys exist in badger with different internal keys
		err := db.View(func(txn *badger.Txn) error {
			// Check section1 key
			item1, err := txn.Get([]byte(section1 + "/" + key))
			require.NoError(t, err)
			value1Bytes, err := item1.ValueCopy(nil)
			require.NoError(t, err)
			require.Equal(t, value1, string(value1Bytes))

			// Check section2 key
			item2, err := txn.Get([]byte(section2 + "/" + key))
			require.NoError(t, err)
			value2Bytes, err := item2.ValueCopy(nil)
			require.NoError(t, err)
			require.Equal(t, value2, string(value2Bytes))

			return nil
		})
		require.NoError(t, err)

		// Verify KV interface returns correct values for each section
		reader1, err := kv.Get(ctx, section1, key)
		require.NoError(t, err)
		val1, err := io.ReadAll(reader1)
		require.NoError(t, err)
		require.Equal(t, value1, string(val1))
		err = reader1.Close()
		require.NoError(t, err)

		reader2, err := kv.Get(ctx, section2, key)
		require.NoError(t, err)
		val2, err := io.ReadAll(reader2)
		require.NoError(t, err)
		require.Equal(t, value2, string(val2))
		err = reader2.Close()
		require.NoError(t, err)
	})

	t.Run("delete removes correct internal key", func(t *testing.T) {
		section := "delete-section"
		key := "delete-key"
		value := "delete-value"
		internalKey := section + "/" + key

		// Save and verify it exists
		saveKVHelper(t, kv, ctx, section, key, strings.NewReader(value))

		// Verify it exists in badger
		err := db.View(func(txn *badger.Txn) error {
			_, err := txn.Get([]byte(internalKey))
			return err
		})
		require.NoError(t, err)

		// Delete through KV interface
		err = kv.Delete(ctx, section, key)
		require.NoError(t, err)

		// Verify it's gone from badger
		err = db.View(func(txn *badger.Txn) error {
			_, err := txn.Get([]byte(internalKey))
			return err
		})
		require.Error(t, err)
		require.Equal(t, badger.ErrKeyNotFound, err)
	})

	t.Run("keys iteration respects section boundaries", func(t *testing.T) {
		section1 := "alpha"
		section2 := "beta"

		// Add keys to both sections
		keys1 := []string{"a1", "a2", "a3"}
		keys2 := []string{"b1", "b2", "b3"}

		for _, k := range keys1 {
			saveKVHelper(t, kv, ctx, section1, k, strings.NewReader("value"+k))
		}
		for _, k := range keys2 {
			saveKVHelper(t, kv, ctx, section2, k, strings.NewReader("value"+k))
		}

		// List keys from section1 only
		var foundKeys1 []string //nolint:prealloc
		for k, err := range kv.Keys(ctx, section1, ListOptions{}) {
			require.NoError(t, err)
			foundKeys1 = append(foundKeys1, k)
		}
		require.Equal(t, keys1, foundKeys1)

		// List keys from section2 only
		var foundKeys2 []string //nolint:prealloc
		for k, err := range kv.Keys(ctx, section2, ListOptions{}) {
			require.NoError(t, err)
			foundKeys2 = append(foundKeys2, k)
		}
		require.Equal(t, keys2, foundKeys2)

		// Verify raw badger contains all keys with proper prefixes
		var allRawKeys []string
		err := db.View(func(txn *badger.Txn) error {
			opts := badger.DefaultIteratorOptions
			opts.PrefetchValues = false
			iter := txn.NewIterator(opts)
			defer iter.Close()

			for iter.Rewind(); iter.Valid(); iter.Next() {
				item := iter.Item()
				allRawKeys = append(allRawKeys, string(item.Key()))
			}
			return nil
		})
		require.NoError(t, err)

		// Check that all expected internal keys exist
		expectedInternalKeys := []string{
			"alpha/a1", "alpha/a2", "alpha/a3",
			"beta/b1", "beta/b2", "beta/b3",
		}
		for _, expectedKey := range expectedInternalKeys {
			require.Contains(t, allRawKeys, expectedKey, "Expected internal key %s should exist", expectedKey)
		}
	})
}

func TestIsValidKey(t *testing.T) {
	tests := []struct {
		name     string
		key      string
		expected bool
	}{
		// Valid keys
		{"simple key", "a", true},
		{"key with numbers", "a123", true},
		{"key with hyphens", "a-b-c", true},
		{"key with dots", "a.b.c", true},
		{"key with mixed", "a1-b2.c3", true},
		{"composite key with slash", "ns/group", true},
		{"composite key with tilde", "ns~action", true},
		{"complex composite key", "ns/group/resource/name", true},
		{"data key format", "ns/group/resource/name/123~created", true},
		{"metadata key format", "group/resource/ns/name/123~created~folder", true},
		{"metadata key format ending with a ~", "group/resource/ns/name/123~created~", true},
		{"uppercase letters", "Valid", true},
		{"underscores", "a_b", true},
		{"key with underscores and mixed chars", "4_D6mSh4z", true},
		{"complex key with underscores", "ns/group_name/resource-name/Name_123~action-type", true},
		{"colon in name segment", "a:b", true},
		{"user-storage key with colon",
			"userstorage.grafana.app/user-storage/default/grafana-splash-screen:myuser1234abcd/2052318477101322240~created~", true},

		// invalid keys
		{"empty key", "", false},
		{"special characters", "a@b", false},
		{"spaces", "a b", false},
		{"leading space", " key", false},
		{"trailing space", "key ", false},
		{"tab character", "a\tb", false},
		{"newline character", "a\nb", false},
		{"non-ascii letter", "caf\u00e9", false},
		{"invalid utf-8", "a\xffb", false},
		{"nul byte", "a\x00b", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := IsValidKey(tt.key)
			require.Equal(t, tt.expected, result,
				"IsValidKey(%q) = %v, expected %v", tt.key, result, tt.expected)
		})
	}
}

func TestBadgerKV_Batch(t *testing.T) {
	kv := setupTestKV(t)
	ctx := t.Context()
	section := "test-section"

	t.Run("put creates new keys", func(t *testing.T) {
		err := kv.Batch(ctx, section, []BatchOp{
			{Mode: BatchOpPut, Key: "put-new-1", Value: []byte("value1")},
			{Mode: BatchOpPut, Key: "put-new-2", Value: []byte("value2")},
		})
		require.NoError(t, err)

		val, err := kv.Get(ctx, section, "put-new-1")
		require.NoError(t, err)
		b, _ := io.ReadAll(val)
		require.Equal(t, "value1", string(b))

		val, err = kv.Get(ctx, section, "put-new-2")
		require.NoError(t, err)
		b, _ = io.ReadAll(val)
		require.Equal(t, "value2", string(b))
	})

	t.Run("put overwrites existing keys", func(t *testing.T) {
		saveKVHelper(t, kv, ctx, section, "put-overwrite", strings.NewReader("original"))

		err := kv.Batch(ctx, section, []BatchOp{
			{Mode: BatchOpPut, Key: "put-overwrite", Value: []byte("updated")},
		})
		require.NoError(t, err)

		val, err := kv.Get(ctx, section, "put-overwrite")
		require.NoError(t, err)
		b, _ := io.ReadAll(val)
		require.Equal(t, "updated", string(b))
	})

	t.Run("create succeeds for new key", func(t *testing.T) {
		err := kv.Batch(ctx, section, []BatchOp{
			{Mode: BatchOpCreate, Key: "create-new", Value: []byte("created")},
		})
		require.NoError(t, err)

		val, err := kv.Get(ctx, section, "create-new")
		require.NoError(t, err)
		b, _ := io.ReadAll(val)
		require.Equal(t, "created", string(b))
	})

	t.Run("create fails if key exists", func(t *testing.T) {
		saveKVHelper(t, kv, ctx, section, "create-exists", strings.NewReader("existing"))

		err := kv.Batch(ctx, section, []BatchOp{
			{Mode: BatchOpCreate, Key: "create-exists", Value: []byte("new")},
		})
		require.Error(t, err)
		var batchErr *BatchError
		require.ErrorAs(t, err, &batchErr)
		require.ErrorIs(t, batchErr.Err, ErrKeyAlreadyExists)
		require.Equal(t, 0, batchErr.Index)
	})

	t.Run("update succeeds for existing key", func(t *testing.T) {
		saveKVHelper(t, kv, ctx, section, "update-exists", strings.NewReader("original"))

		err := kv.Batch(ctx, section, []BatchOp{
			{Mode: BatchOpUpdate, Key: "update-exists", Value: []byte("updated")},
		})
		require.NoError(t, err)

		val, err := kv.Get(ctx, section, "update-exists")
		require.NoError(t, err)
		b, _ := io.ReadAll(val)
		require.Equal(t, "updated", string(b))
	})

	t.Run("update fails if key does not exist", func(t *testing.T) {
		err := kv.Batch(ctx, section, []BatchOp{
			{Mode: BatchOpUpdate, Key: "update-missing", Value: []byte("value")},
		})
		require.Error(t, err)
		var batchErr *BatchError
		require.ErrorAs(t, err, &batchErr)
		require.ErrorIs(t, batchErr.Err, ErrNotFound)
		require.Equal(t, 0, batchErr.Index)
	})

	t.Run("delete removes key", func(t *testing.T) {
		saveKVHelper(t, kv, ctx, section, "delete-me", strings.NewReader("value"))

		err := kv.Batch(ctx, section, []BatchOp{
			{Mode: BatchOpDelete, Key: "delete-me"},
		})
		require.NoError(t, err)

		_, err = kv.Get(ctx, section, "delete-me")
		require.ErrorIs(t, err, ErrNotFound)
	})

	t.Run("delete is idempotent", func(t *testing.T) {
		err := kv.Batch(ctx, section, []BatchOp{
			{Mode: BatchOpDelete, Key: "delete-nonexistent"},
		})
		require.NoError(t, err)
	})

	t.Run("mixed operations in single batch", func(t *testing.T) {
		saveKVHelper(t, kv, ctx, section, "mix-update", strings.NewReader("original"))
		saveKVHelper(t, kv, ctx, section, "mix-delete", strings.NewReader("to-delete"))

		err := kv.Batch(ctx, section, []BatchOp{
			{Mode: BatchOpCreate, Key: "mix-create", Value: []byte("created")},
			{Mode: BatchOpUpdate, Key: "mix-update", Value: []byte("updated")},
			{Mode: BatchOpDelete, Key: "mix-delete"},
			{Mode: BatchOpPut, Key: "mix-put", Value: []byte("upserted")},
		})
		require.NoError(t, err)

		val, err := kv.Get(ctx, section, "mix-create")
		require.NoError(t, err)
		b, _ := io.ReadAll(val)
		require.Equal(t, "created", string(b))

		val, err = kv.Get(ctx, section, "mix-update")
		require.NoError(t, err)
		b, _ = io.ReadAll(val)
		require.Equal(t, "updated", string(b))

		_, err = kv.Get(ctx, section, "mix-delete")
		require.ErrorIs(t, err, ErrNotFound)

		val, err = kv.Get(ctx, section, "mix-put")
		require.NoError(t, err)
		b, _ = io.ReadAll(val)
		require.Equal(t, "upserted", string(b))
	})

	t.Run("atomicity - failure rolls back all operations", func(t *testing.T) {
		saveKVHelper(t, kv, ctx, section, "atomic-existing", strings.NewReader("original"))

		err := kv.Batch(ctx, section, []BatchOp{
			{Mode: BatchOpPut, Key: "atomic-new", Value: []byte("should-rollback")},
			{Mode: BatchOpUpdate, Key: "atomic-existing", Value: []byte("should-rollback")},
			{Mode: BatchOpCreate, Key: "atomic-existing", Value: []byte("fails-duplicate")}, // fails
		})
		require.Error(t, err)
		var batchErr *BatchError
		require.ErrorAs(t, err, &batchErr)
		require.Equal(t, 2, batchErr.Index)
		require.ErrorIs(t, batchErr.Err, ErrKeyAlreadyExists)

		// Verify rollback: new key should not exist
		_, err = kv.Get(ctx, section, "atomic-new")
		require.ErrorIs(t, err, ErrNotFound)

		// Verify rollback: existing key should retain original value
		val, err := kv.Get(ctx, section, "atomic-existing")
		require.NoError(t, err)
		b, _ := io.ReadAll(val)
		require.Equal(t, "original", string(b))
	})

	t.Run("MaxBatchOps limit enforced", func(t *testing.T) {
		ops := make([]BatchOp, MaxBatchOps+1)
		for i := range ops {
			ops[i] = BatchOp{Mode: BatchOpPut, Key: "key", Value: []byte("v")}
		}
		err := kv.Batch(ctx, section, ops)
		require.Error(t, err)
		require.Contains(t, err.Error(), "too many operations")
	})

	t.Run("empty value rejected for write ops", func(t *testing.T) {
		for _, mode := range []BatchOpMode{BatchOpPut, BatchOpCreate, BatchOpUpdate} {
			err := kv.Batch(ctx, section, []BatchOp{
				{Mode: mode, Key: "empty-val"},
			})
			require.Error(t, err)
			var batchErr *BatchError
			require.ErrorAs(t, err, &batchErr)
			require.ErrorIs(t, batchErr.Err, ErrEmptyValue)
		}
	})

	t.Run("empty batch is no-op", func(t *testing.T) {
		err := kv.Batch(ctx, section, []BatchOp{})
		require.NoError(t, err)
	})

	t.Run("create then update in same batch", func(t *testing.T) {
		err := kv.Batch(ctx, section, []BatchOp{
			{Mode: BatchOpCreate, Key: "create-then-update", Value: []byte("v1")},
			{Mode: BatchOpUpdate, Key: "create-then-update", Value: []byte("v2")},
		})
		require.NoError(t, err)

		val, err := kv.Get(ctx, section, "create-then-update")
		require.NoError(t, err)
		b, _ := io.ReadAll(val)
		require.Equal(t, "v2", string(b))
	})

	t.Run("concurrent create reports key exists instead of badger conflict", func(t *testing.T) {
		const rounds = 5
		const goroutines = 10

		for round := range rounds {
			key := "create-race-" + string(rune('a'+round))

			var wg sync.WaitGroup
			start := make(chan struct{})
			errs := make(chan error, goroutines)

			for range goroutines {
				wg.Go(func() {
					<-start
					errs <- kv.Batch(ctx, section, []BatchOp{
						{Mode: BatchOpCreate, Key: key, Value: []byte("created")},
					})
				})
			}

			close(start)
			wg.Wait()
			close(errs)

			var successes int
			for err := range errs {
				switch {
				case err == nil:
					successes++
				case errors.Is(err, ErrKeyAlreadyExists):
					// expected
				default:
					require.NoError(t, err, "unexpected error from concurrent Batch")
				}
			}
			require.Equal(t, 1, successes, "only one writer should succeed")
		}
	})
}

func TestBadgerKV_ContextCancellation(t *testing.T) {
	const section = "test-section"

	seed := func(t *testing.T, kv KV, n int) []string {
		t.Helper()
		keys := make([]string, n)
		for i := range n {
			k := fmt.Sprintf("key-%03d", i)
			keys[i] = k
			saveKVHelper(t, kv, t.Context(), section, k, strings.NewReader("value"))
		}
		return keys
	}

	t.Run("Keys: pre-cancelled ctx yields error before any keys", func(t *testing.T) {
		kv := setupTestKV(t)
		seed(t, kv, 5)

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		var got []string
		var gotErr error
		for k, err := range kv.Keys(ctx, section, ListOptions{}) {
			if err != nil {
				gotErr = err
				break
			}
			got = append(got, k)
		}
		require.ErrorIs(t, gotErr, context.Canceled)
		require.Empty(t, got)
	})

	t.Run("Keys: cancellation mid-iteration stops scan", func(t *testing.T) {
		kv := setupTestKV(t)
		seed(t, kv, 100)

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		var got []string
		var gotErr error
		for k, err := range kv.Keys(ctx, section, ListOptions{}) {
			if err != nil {
				gotErr = err
				break
			}
			got = append(got, k)
			if len(got) == 3 {
				cancel()
			}
		}
		require.ErrorIs(t, gotErr, context.Canceled)
		require.GreaterOrEqual(t, len(got), 3)
		require.Less(t, len(got), 100, "iteration should have stopped before draining all keys")
	})

	t.Run("BatchGet: pre-cancelled ctx yields error before any keys", func(t *testing.T) {
		kv := setupTestKV(t)
		keys := seed(t, kv, 5)

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		var got int
		var gotErr error
		for _, err := range kv.BatchGet(ctx, section, keys) {
			if err != nil {
				gotErr = err
				break
			}
			got++
		}
		require.ErrorIs(t, gotErr, context.Canceled)
		require.Equal(t, 0, got)
	})

	t.Run("BatchGet: cancellation mid-iteration stops scan", func(t *testing.T) {
		kv := setupTestKV(t)
		keys := seed(t, kv, 50)

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		var got int
		var gotErr error
		for entry, err := range kv.BatchGet(ctx, section, keys) {
			if err != nil {
				gotErr = err
				break
			}
			require.NoError(t, entry.Value.Close())
			got++
			if got == 3 {
				cancel()
			}
		}
		require.ErrorIs(t, gotErr, context.Canceled)
		require.GreaterOrEqual(t, got, 3)
		require.Less(t, got, 50, "iteration should have stopped before draining all keys")
	})

	t.Run("BatchDelete: pre-cancelled ctx returns error and deletes nothing", func(t *testing.T) {
		kv := setupTestKV(t)
		keys := seed(t, kv, 5)

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		err := kv.BatchDelete(ctx, section, keys)
		require.ErrorIs(t, err, context.Canceled)

		// Transaction should have been discarded; all keys still present.
		for _, k := range keys {
			_, err := kv.Get(t.Context(), section, k)
			require.NoError(t, err, "key %q should still exist", k)
		}
	})

	t.Run("BatchDelete: empty keys with cancelled ctx is a no-op", func(t *testing.T) {
		// BatchDelete is eager and only checks ctx per-iteration, so an empty
		// keys slice short-circuits to a successful empty Commit even when
		// ctx is already cancelled. Documenting that behavior here.
		kv := setupTestKV(t)

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		err := kv.BatchDelete(ctx, section, nil)
		require.NoError(t, err)
	})

	t.Run("Get: pre-cancelled ctx returns error", func(t *testing.T) {
		kv := setupTestKV(t)
		keys := seed(t, kv, 1)

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		_, err := kv.Get(ctx, section, keys[0])
		require.ErrorIs(t, err, context.Canceled)
	})

	t.Run("Save: pre-cancelled ctx returns error", func(t *testing.T) {
		kv := setupTestKV(t)

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		writer, err := kv.Save(ctx, section, "save-cancelled")
		require.ErrorIs(t, err, context.Canceled)
		require.Nil(t, writer)
	})

	t.Run("Save writer: cancellation before close returns error and saves nothing", func(t *testing.T) {
		kv := setupTestKV(t)

		ctx, cancel := context.WithCancel(t.Context())
		writer, err := kv.Save(ctx, section, "save-writer-cancelled")
		require.NoError(t, err)
		_, err = writer.Write([]byte("value"))
		require.NoError(t, err)

		cancel()

		err = writer.Close()
		require.ErrorIs(t, err, context.Canceled)

		_, err = kv.Get(t.Context(), section, "save-writer-cancelled")
		require.ErrorIs(t, err, ErrNotFound)
	})

	t.Run("Delete: pre-cancelled ctx returns error and deletes nothing", func(t *testing.T) {
		kv := setupTestKV(t)
		keys := seed(t, kv, 1)

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		err := kv.Delete(ctx, section, keys[0])
		require.ErrorIs(t, err, context.Canceled)

		_, err = kv.Get(t.Context(), section, keys[0])
		require.NoError(t, err)
	})

	t.Run("Batch: pre-cancelled ctx returns error and applies nothing", func(t *testing.T) {
		kv := setupTestKV(t)

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		err := kv.Batch(ctx, section, []BatchOp{
			{Mode: BatchOpPut, Key: "batch-cancelled", Value: []byte("value")},
		})
		require.ErrorIs(t, err, context.Canceled)

		_, err = kv.Get(t.Context(), section, "batch-cancelled")
		require.ErrorIs(t, err, ErrNotFound)
	})

	t.Run("sanity: errors.Is matches context.Canceled", func(t *testing.T) {
		// Guards against a future change wrapping ctx.Err() into an opaque
		// error type that breaks errors.Is for callers (e.g. retry logic).
		kv := setupTestKV(t)
		seed(t, kv, 1)

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		for _, err := range kv.Keys(ctx, section, ListOptions{}) {
			require.True(t, errors.Is(err, context.Canceled))
			break
		}
	})
}

// saveKVHelper is a helper function to save data to KV store using the new WriteCloser interface
func saveKVHelper(t *testing.T, kv KV, ctx context.Context, section, key string, value io.Reader) {
	t.Helper()
	writer, err := kv.Save(ctx, section, key)
	require.NoError(t, err)
	_, err = io.Copy(writer, value)
	require.NoError(t, err)
	err = writer.Close()
	require.NoError(t, err)
}
