package test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	kvpkg "github.com/grafana/grafana/pkg/storage/unified/resource/kv"
)

// Test names for the KV test suite
const (
	TestKVGet            = "get operations"
	TestKVSave           = "save operations"
	TestKVAllSections    = "all sections"
	TestKVDelete         = "delete operations"
	TestKVKeys           = "keys listing"
	TestKVKeysWithLimits = "keys with limits and ranges"
	TestKVKeysWithSort   = "keys with sorting"
	TestKVConcurrent     = "concurrent operations"
	TestKVUnixTimestamp  = "unix timestamp"
	TestKVBatchGet       = "batch get operations"
	TestKVBatchDelete    = "batch delete operations"
	TestKVBatch          = "batch operations"
	TestKVBatchCAS       = "batch compare and swap"
	TestKVDataLatest     = "data section latest keys"
	TestKVProperties     = "property-based test"

	// Use `eventsSection` as the section for the tests, as the sqlkv implementation
	// needs a real section to determine which table to use.
	testSection = "unified/events"
)

// KVTestOptions configures which tests to run
type KVTestOptions struct {
	SkipTests map[string]bool
	NSPrefix  string // namespace prefix for isolation
}

// GenerateRandomKVPrefix creates a random namespace prefix for test isolation
func GenerateRandomKVPrefix() string {
	return fmt.Sprintf("kvtest-%d", time.Now().UnixNano())
}

func nsRange(nsPrefix string) (start, end string) {
	p := nsPrefix + "/"
	return p, kvpkg.PrefixRangeEnd(p)
}

// RunKVTest runs the KV test suite against a single shared KV instance. Cases
// isolate themselves using key prefixes (see nsPrefix). The passed store is
// expected to be empty.
func RunKVTest(t *testing.T, kv kvpkg.KV, opts *KVTestOptions) {
	if opts == nil {
		opts = &KVTestOptions{}
	}

	if opts.NSPrefix == "" {
		opts.NSPrefix = GenerateRandomKVPrefix()
	}

	t.Logf("Running KV tests with namespace prefix: %s", opts.NSPrefix)

	cases := []struct {
		name string
		fn   func(*testing.T, kvpkg.KV, string)
	}{
		{TestKVGet, runTestKVGet},
		{TestKVSave, runTestKVSave},
		{TestKVAllSections, runTestKVAllSections},
		{TestKVDelete, runTestKVDelete},
		{TestKVKeys, runTestKVKeys},
		{TestKVKeysWithLimits, runTestKVKeysWithLimits},
		{TestKVKeysWithSort, runTestKVKeysWithSort},
		{TestKVConcurrent, runTestKVConcurrent},
		{TestKVUnixTimestamp, runTestKVUnixTimestamp},
		{TestKVBatchGet, runTestKVBatchGet},
		{TestKVBatchDelete, runTestKVBatchDelete},
		{TestKVBatch, runTestKVBatch},
		{TestKVBatchCAS, runTestKVBatchCompareAndSwap},
		{TestKVDataLatest, runTestKVDataLatest},
		{TestKVProperties, runTestKVProperties},
	}

	for _, tc := range cases {
		if shouldSkip := opts.SkipTests[tc.name]; shouldSkip {
			t.Logf("Skipping test: %s", tc.name)
			continue
		}

		t.Run(tc.name, func(t *testing.T) {
			tc.fn(t, kv, opts.NSPrefix)
		})
	}
}

func namespacedKeys(nsPrefix string, keys []string) []string {
	prefixed := make([]string, 0, len(keys))
	for _, k := range keys {
		prefixed = append(prefixed, nsPrefix+"/"+k)
	}

	return prefixed
}

func namespacedKey(nsPrefix, key string) string {
	return namespacedKeys(nsPrefix, []string{key})[0]
}

func runTestKVGet(t *testing.T, kv kvpkg.KV, nsPrefix string) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	nsPrefix += "-get"

	t.Run("get existing key", func(t *testing.T) {
		// First save a key
		existingKey := namespacedKey(nsPrefix, "existing-key")
		testValue := "test value for get"
		saveKVHelper(t, kv, ctx, testSection, existingKey, strings.NewReader(testValue))

		// Now get it
		reader, err := kv.Get(ctx, testSection, existingKey)
		require.NoError(t, err)

		// Read the value
		value, err := io.ReadAll(reader)
		require.NoError(t, err)
		assert.Equal(t, testValue, string(value))

		// Close the value reader
		err = reader.Close()
		require.NoError(t, err)
	})

	t.Run("get non-existent key", func(t *testing.T) {
		_, err := kv.Get(ctx, testSection, namespacedKey(nsPrefix, "non-existent-key"))
		assert.Error(t, err)
		assert.Equal(t, kvpkg.ErrNotFound, err)
	})

	t.Run("get with empty section", func(t *testing.T) {
		_, err := kv.Get(ctx, "", namespacedKey(nsPrefix, "some-key"))
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "section is required")
	})

	t.Run("get with empty key", func(t *testing.T) {
		_, err := kv.Get(ctx, testSection, "")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "key is required")
	})
}

func runTestKVSave(t *testing.T, kv kvpkg.KV, nsPrefix string) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	nsPrefix += "-save"

	t.Run("save new key", func(t *testing.T) {
		newKey := namespacedKey(nsPrefix, "new-key")
		testValue := "new test value"
		saveKVHelper(t, kv, ctx, testSection, newKey, strings.NewReader(testValue))

		// Verify it was saved
		reader, err := kv.Get(ctx, testSection, newKey)
		require.NoError(t, err)

		value, err := io.ReadAll(reader)
		require.NoError(t, err)
		assert.Equal(t, testValue, string(value))
		err = reader.Close()
		require.NoError(t, err)
	})

	t.Run("save overwrite existing key", func(t *testing.T) {
		overwriteKey := namespacedKey(nsPrefix, "overwrite-key")

		// First save
		saveKVHelper(t, kv, ctx, testSection, overwriteKey, strings.NewReader("old value"))

		// Overwrite
		newValue := "new value"
		saveKVHelper(t, kv, ctx, testSection, overwriteKey, strings.NewReader(newValue))

		// Verify it was updated
		reader, err := kv.Get(ctx, testSection, overwriteKey)
		require.NoError(t, err)

		value, err := io.ReadAll(reader)
		require.NoError(t, err)
		assert.Equal(t, newValue, string(value))
		err = reader.Close()
		require.NoError(t, err)
	})

	t.Run("save overwrite existing key (datastore)", func(t *testing.T) {
		section := "unified/data"
		overwriteKey := namespacedKey(nsPrefix, "overwrite-key")

		// First save
		saveKVHelper(t, kv, ctx, section, overwriteKey, strings.NewReader("old value"))

		// Overwrite
		newValue := "new value"
		saveKVHelper(t, kv, ctx, section, overwriteKey, strings.NewReader(newValue))

		// Verify it was updated
		reader, err := kv.Get(ctx, section, overwriteKey)
		require.NoError(t, err)

		value, err := io.ReadAll(reader)
		require.NoError(t, err)
		assert.Equal(t, newValue, string(value))
		err = reader.Close()
		require.NoError(t, err)
	})

	t.Run("save with empty section", func(t *testing.T) {
		_, err := kv.Save(ctx, "", "some-key")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "section is required")
	})

	t.Run("save binary data", func(t *testing.T) {
		binaryKey := namespacedKey(nsPrefix, "binary-key")

		binaryData := []byte{0x00, 0x01, 0x02, 0x03, 0xFF, 0xFE, 0xFD}
		saveKVHelper(t, kv, ctx, kvpkg.SearchSnapshotDataSection, binaryKey, bytes.NewReader(binaryData))

		// Verify binary data
		reader, err := kv.Get(ctx, kvpkg.SearchSnapshotDataSection, binaryKey)
		require.NoError(t, err)

		value, err := io.ReadAll(reader)
		require.NoError(t, err)
		assert.Equal(t, binaryData, value)
		err = reader.Close()
		require.NoError(t, err)
	})

	t.Run("save key with no data fails", func(t *testing.T) {
		emptyKey := namespacedKey(nsPrefix, "empty-key")

		// Save a key with empty data
		writer, err := kv.Save(ctx, testSection, emptyKey)
		require.NoError(t, err)
		err = writer.Close()
		assert.Error(t, err)
		assert.Equal(t, kvpkg.ErrEmptyValue, err)

		// Verify it was NOT saved
		_, err = kv.Get(ctx, testSection, emptyKey)
		assert.Error(t, err)
		assert.Equal(t, kvpkg.ErrNotFound, err)
	})
}

// runTestKVAllSections ensures adding an official section checks persistence
// support in every implementation that runs the shared suite.
func runTestKVAllSections(t *testing.T, kv kvpkg.KV, nsPrefix string) {
	nsPrefix += "-all-sections"

	for _, section := range kvpkg.AllSections {
		t.Run(section, func(t *testing.T) {
			ctx := t.Context()
			key := namespacedKey(nsPrefix, "key")
			// Most SQL sections use text columns, so their fixtures must be valid text.
			value := []byte(`{"value":"all-sections-test"}`)
			switch section {
			case kvpkg.SearchSnapshotDataSection, kvpkg.SearchSnapshotManifestSection:
				// Search snapshots use binary columns and must preserve arbitrary bytes.
				value = []byte{0x00, 0xff, 'a', 'b', 'c'}
			case kvpkg.BlobDataSection:
				// SQL decodes the resource identity and content type into separate columns.
				// PostgreSQL requires the blob UID to be a valid UUID.
				key = (kvpkg.BlobKey{Group: "group", Resource: "resource", Namespace: nsPrefix, Name: "name", UID: "00000000-0000-4000-8000-000000000001"}).String()
				value = append(kvpkg.EncodeBlobValueHeader("application/octet-stream"), 0x00, 0xff, 'a', 'b', 'c')
			case kvpkg.LastImportTimeSection:
				// SQL stores the timestamp from the key and ignores the value.
				key = kvpkg.LastImportTimeKey(nsPrefix, "group", "resource", time.Unix(1700000000, 0))
			}

			w, err := kv.Save(ctx, section, key)
			require.NoError(t, err)
			n, err := w.Write(value)
			require.NoError(t, err)
			require.Equal(t, len(value), n)
			require.NoError(t, w.Close())

			// SQL has no Get path for last import time; listing below verifies persistence.
			if section != kvpkg.LastImportTimeSection {
				r, err := kv.Get(ctx, section, key)
				require.NoError(t, err)
				got, err := io.ReadAll(r)
				closeErr := r.Close()
				require.NoError(t, err)
				require.NoError(t, closeErr)
				require.Equal(t, value, got)
			}

			var keys []string
			for k, err := range kv.Keys(ctx, section, kvpkg.ListOptions{}) {
				require.NoError(t, err)
				keys = append(keys, k)
			}
			require.Contains(t, keys, key)
			require.NoError(t, kv.Delete(ctx, section, key))
		})
	}
}

func runTestKVDelete(t *testing.T, kv kvpkg.KV, nsPrefix string) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	nsPrefix += "-delete"

	t.Run("delete existing key", func(t *testing.T) {
		// First create a key
		deleteKey := namespacedKey(nsPrefix, "delete-key")
		saveKVHelper(t, kv, ctx, testSection, deleteKey, strings.NewReader("delete me"))

		// Verify it exists
		_, err := kv.Get(ctx, testSection, deleteKey)
		require.NoError(t, err)

		// Delete it
		err = kv.Delete(ctx, testSection, deleteKey)
		require.NoError(t, err)

		// Verify it's gone
		_, err = kv.Get(ctx, testSection, deleteKey)
		assert.Error(t, err)
		assert.Equal(t, kvpkg.ErrNotFound, err)
	})

	t.Run("delete non-existent key", func(t *testing.T) {
		err := kv.Delete(ctx, testSection, namespacedKey(nsPrefix, "non-existent-delete-key"))
		assert.NoError(t, err)
	})

	t.Run("delete with empty section", func(t *testing.T) {
		err := kv.Delete(ctx, "", namespacedKey(nsPrefix, "some-key"))
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "section is required")
	})

	t.Run("delete with empty key", func(t *testing.T) {
		err := kv.Delete(ctx, testSection, "")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "key is required")
	})
}

func runTestKVKeys(t *testing.T, kv kvpkg.KV, nsPrefix string) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	nsPrefix += "-keys"

	// Setup test data
	testKeys := namespacedKeys(nsPrefix, []string{"a1", "a2", "b1", "b2", "c1"})
	for _, key := range testKeys {
		saveKVHelper(t, kv, ctx, testSection, key, strings.NewReader("value"+key))
	}

	t.Run("list all keys", func(t *testing.T) {
		start, end := nsRange(nsPrefix)
		var keys []string //nolint:prealloc
		for k, err := range kv.Keys(ctx, testSection, kvpkg.ListOptions{StartKey: start, EndKey: end}) {
			require.NoError(t, err)
			keys = append(keys, k)
		}
		assert.Equal(t, testKeys, keys)
	})

	t.Run("list keys with empty section", func(t *testing.T) {
		var keys []string
		var errors []error
		for k, err := range kv.Keys(ctx, "", kvpkg.ListOptions{}) {
			if err != nil {
				errors = append(errors, err)
				continue
			}
			keys = append(keys, k)
		}
		require.Len(t, errors, 1)
		assert.Contains(t, errors[0].Error(), "section is required")
		assert.Empty(t, keys)
	})

	t.Run("invalid sort option, defaults to asc", func(t *testing.T) {
		start, end := nsRange(nsPrefix)
		var keys []string
		var errors []error
		for k, err := range kv.Keys(ctx, testSection, kvpkg.ListOptions{
			StartKey: start,
			EndKey:   end,
			Sort:     kvpkg.SortOrder(100),
		}) {
			if err != nil {
				errors = append(errors, err)
				continue
			}
			keys = append(keys, k)
		}
		assert.Empty(t, errors)
		assert.Equal(t, testKeys, keys)
	})

	t.Run("list keys with end key < start key", func(t *testing.T) {
		var keys []string
		var errors []error
		for k, err := range kv.Keys(ctx, testSection, kvpkg.ListOptions{
			StartKey: namespacedKey(nsPrefix, "c"),
			EndKey:   namespacedKey(nsPrefix, "a"),
		}) {
			if err != nil {
				errors = append(errors, err)
				continue
			}
			keys = append(keys, k)
		}
		// Nothing is yielded
		assert.Empty(t, errors)
		assert.Empty(t, keys)
	})

	t.Run("list keys returns 0 keys", func(t *testing.T) {
		// Use a key range with no keys.
		startKey, endKey := namespacedKey(nsPrefix, "aaaaa"), namespacedKey(nsPrefix, "aaaaz")

		var keys []string //nolint:prealloc
		for k, err := range kv.Keys(ctx, testSection, kvpkg.ListOptions{
			StartKey: startKey,
			EndKey:   endKey,
		}) {
			require.NoError(t, err)
			keys = append(keys, k)
		}
		assert.Empty(t, keys)
		assert.Len(t, keys, 0)
	})

	t.Run("interrupting the iterator", func(t *testing.T) {
		start, end := nsRange(nsPrefix)
		var keys []string //nolint:prealloc
		for k, err := range kv.Keys(ctx, testSection, kvpkg.ListOptions{StartKey: start, EndKey: end}) {
			require.NoError(t, err)
			keys = append(keys, k)

			if len(keys) == 2 {
				break
			}
		}

		assert.Equal(t, namespacedKeys(nsPrefix, []string{"a1", "a2"}), keys)
	})
}

func runTestKVKeysWithLimits(t *testing.T, kv kvpkg.KV, nsPrefix string) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	nsPrefix += "-keys-with-limits"

	// Setup test data
	testKeys := namespacedKeys(nsPrefix, []string{"a1", "a2", "b1", "b2", "c1", "c2", "d1", "d2"})
	for _, key := range testKeys {
		saveKVHelper(t, kv, ctx, testSection, key, strings.NewReader("value"+key))
	}

	t.Run("keys with limit", func(t *testing.T) {
		start, end := nsRange(nsPrefix)
		var keys []string //nolint:prealloc
		for k, err := range kv.Keys(ctx, testSection, kvpkg.ListOptions{StartKey: start, EndKey: end, Limit: 3}) {
			require.NoError(t, err)
			keys = append(keys, k)
		}
		assert.Equal(t, namespacedKeys(nsPrefix, []string{"a1", "a2", "b1"}), keys)
	})

	t.Run("keys with range", func(t *testing.T) {
		var keys []string //nolint:prealloc
		for k, err := range kv.Keys(ctx, testSection, kvpkg.ListOptions{
			StartKey: namespacedKey(nsPrefix, "b"),
			EndKey:   namespacedKey(nsPrefix, "d"),
		}) {
			require.NoError(t, err)
			keys = append(keys, k)
		}
		assert.Equal(t, namespacedKeys(nsPrefix, []string{"b1", "b2", "c1", "c2"}), keys)
	})

	t.Run("keys with prefix", func(t *testing.T) {
		var keys []string //nolint:prealloc
		for k, err := range kv.Keys(ctx, testSection, kvpkg.ListOptions{
			StartKey: namespacedKey(nsPrefix, "c"),
			EndKey:   namespacedKey(nsPrefix, kvpkg.PrefixRangeEnd("c")),
		}) {
			require.NoError(t, err)
			keys = append(keys, k)
		}
		assert.Equal(t, namespacedKeys(nsPrefix, []string{"c1", "c2"}), keys)
	})

	t.Run("keys with limit and range", func(t *testing.T) {
		var keys []string //nolint:prealloc
		for k, err := range kv.Keys(ctx, testSection, kvpkg.ListOptions{
			StartKey: namespacedKey(nsPrefix, "a"),
			EndKey:   namespacedKey(nsPrefix, "c"),
			Limit:    2,
		}) {
			require.NoError(t, err)
			keys = append(keys, k)
		}
		assert.Equal(t, namespacedKeys(nsPrefix, []string{"a1", "a2"}), keys)
	})
}

func runTestKVKeysWithSort(t *testing.T, kv kvpkg.KV, nsPrefix string) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	nsPrefix += "-keys-with-sort"

	// Setup test data
	testKeys := namespacedKeys(nsPrefix, []string{"a1", "a2", "b1", "b2", "c1"})
	for _, key := range testKeys {
		saveKVHelper(t, kv, ctx, testSection, key, strings.NewReader("value"+key))
	}

	t.Run("keys in ascending order (default)", func(t *testing.T) {
		start, end := nsRange(nsPrefix)
		var keys []string //nolint:prealloc
		for k, err := range kv.Keys(ctx, testSection, kvpkg.ListOptions{StartKey: start, EndKey: end, Sort: kvpkg.SortOrderAsc}) {
			require.NoError(t, err)
			keys = append(keys, k)
		}
		assert.Equal(t, namespacedKeys(nsPrefix, []string{"a1", "a2", "b1", "b2", "c1"}), keys)
	})

	t.Run("keys in descending order", func(t *testing.T) {
		start, end := nsRange(nsPrefix)
		var keys []string //nolint:prealloc
		for k, err := range kv.Keys(ctx, testSection, kvpkg.ListOptions{StartKey: start, EndKey: end, Sort: kvpkg.SortOrderDesc}) {
			require.NoError(t, err)
			keys = append(keys, k)
		}
		assert.Equal(t, namespacedKeys(nsPrefix, []string{"c1", "b2", "b1", "a2", "a1"}), keys)
	})

	t.Run("keys descending with prefix", func(t *testing.T) {
		var keys []string //nolint:prealloc
		for k, err := range kv.Keys(ctx, testSection, kvpkg.ListOptions{
			StartKey: namespacedKey(nsPrefix, "a"),
			EndKey:   namespacedKey(nsPrefix, kvpkg.PrefixRangeEnd("a")),
			Sort:     kvpkg.SortOrderDesc,
		}) {
			require.NoError(t, err)
			keys = append(keys, k)
		}
		assert.Equal(t, namespacedKeys(nsPrefix, []string{"a2", "a1"}), keys)
	})

	t.Run("keys descending with range keeps end key exclusive", func(t *testing.T) {
		var keys []string //nolint:prealloc
		for k, err := range kv.Keys(ctx, testSection, kvpkg.ListOptions{
			StartKey: namespacedKey(nsPrefix, "a2"),
			EndKey:   namespacedKey(nsPrefix, "b2"),
			Sort:     kvpkg.SortOrderDesc,
		}) {
			require.NoError(t, err)
			keys = append(keys, k)
		}
		assert.Equal(t, namespacedKeys(nsPrefix, []string{"b1", "a2"}), keys)
	})

	t.Run("keys descending with limit", func(t *testing.T) {
		start, end := nsRange(nsPrefix)
		var keys []string //nolint:prealloc
		for k, err := range kv.Keys(ctx, testSection, kvpkg.ListOptions{
			StartKey: start,
			EndKey:   end,
			Sort:     kvpkg.SortOrderDesc,
			Limit:    3,
		}) {
			require.NoError(t, err)
			keys = append(keys, k)
		}
		assert.Equal(t, namespacedKeys(nsPrefix, []string{"c1", "b2", "b1"}), keys)
	})
}

func runTestKVConcurrent(t *testing.T, kv kvpkg.KV, nsPrefix string) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	t.Cleanup(cancel)
	nsPrefix += "-concurrent"

	// Test concurrent operations for both sections, as they have different behaviours
	// in the sqlkv implementation.
	for _, testSection := range []string{"unified/data", "unified/events"} {
		t.Run(testSection, func(t *testing.T) {
			t.Run("concurrent save and get operations", func(t *testing.T) {
				const numGoroutines = 10
				const numOperations = 20

				done := make(chan error, numGoroutines)

				for goroutineID := range numGoroutines {
					go func() {
						var err error
						defer func() { done <- err }()

						for j := range numOperations {
							key := namespacedKey(nsPrefix, fmt.Sprintf("concurrent-key-%d-%d", goroutineID, j))
							value := fmt.Sprintf("concurrent-value-%d-%d", goroutineID, j)

							// Save
							writer, err := kv.Save(ctx, testSection, key)
							if err != nil {
								return
							}
							defer func() {
								err := writer.Close()
								require.NoError(t, err)
							}()
							_, err = io.Copy(writer, strings.NewReader(value))
							if err != nil {
								return
							}
							err = writer.Close()
							if err != nil {
								return
							}

							// Get immediately
							reader, err := kv.Get(ctx, testSection, key)
							if err != nil {
								return
							}

							readValue, err := io.ReadAll(reader)
							require.NoError(t, err)
							err = reader.Close()
							require.NoError(t, err)
							assert.Equal(t, value, string(readValue))
						}
					}()
				}

				// Wait for all goroutines to complete
				for range numGoroutines {
					err := <-done
					require.NoError(t, err)
				}
			})

			t.Run("concurrent save, delete, and list operations", func(t *testing.T) {
				const numGoroutines = 5
				done := make(chan error, numGoroutines)

				for i := range numGoroutines {
					go func(goroutineID int) {
						var err error
						defer func() { done <- err }()

						key := namespacedKey(nsPrefix, fmt.Sprintf("concurrent-ops-key-%d", goroutineID))
						value := fmt.Sprintf("concurrent-ops-value-%d", goroutineID)

						// Save
						writer, err := kv.Save(ctx, testSection, key)
						if err != nil {
							return
						}
						defer func() {
							err := writer.Close()
							require.NoError(t, err)
						}()
						_, err = io.Copy(writer, strings.NewReader(value))
						if err != nil {
							return
						}
						err = writer.Close()
						if err != nil {
							return
						}

						// List to verify it exists
						found := false
						start, end := nsRange(nsPrefix)
						for k, err := range kv.Keys(ctx, testSection, kvpkg.ListOptions{StartKey: start, EndKey: end}) {
							if err != nil {
								return
							}
							if k == key {
								found = true
								break
							}
						}
						if !found {
							err = fmt.Errorf("key %s not found in list", key)
							return
						}

						// Delete
						err = kv.Delete(ctx, testSection, key)
						if err != nil {
							return
						}

						// Verify it's deleted
						_, err = kv.Get(ctx, testSection, key)
						require.ErrorIs(t, kvpkg.ErrNotFound, err)
						err = nil // Expected error, so clear it
					}(i)
				}

				// Wait for all goroutines to complete
				for range numGoroutines {
					err := <-done
					require.NoError(t, err)
				}
			})
		})
	}
}

func runTestKVUnixTimestamp(t *testing.T, kv kvpkg.KV, nsPrefix string) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)

	t.Run("unix timestamp returns milliseconds close to now", func(t *testing.T) {
		before := time.Now().UnixMilli()
		timestamp, err := kv.UnixTimestamp(ctx)
		require.NoError(t, err)
		after := time.Now().UnixMilli()

		// Allow for the store's clock to differ from the test's (up to 5 seconds).
		assert.GreaterOrEqual(t, timestamp, before-5000)
		assert.LessOrEqual(t, timestamp, after+5000)
	})

	t.Run("unix timestamp is consistent", func(t *testing.T) {
		timestamp1, err := kv.UnixTimestamp(ctx)
		require.NoError(t, err)

		timestamp2, err := kv.UnixTimestamp(ctx)
		require.NoError(t, err)

		require.GreaterOrEqual(t, timestamp2, timestamp1)
		require.Less(t, timestamp2-timestamp1, int64(1000))
	})
}

func runTestKVBatchGet(t *testing.T, kv kvpkg.KV, nsPrefix string) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	nsPrefix += "-batchget"

	t.Run("batch get existing keys", func(t *testing.T) {
		// Setup test data
		testData := map[string]string{
			namespacedKey(nsPrefix, "key1"): "value1",
			namespacedKey(nsPrefix, "key2"): "value2",
			namespacedKey(nsPrefix, "key3"): "value3",
		}

		// Save test data
		for key, value := range testData {
			saveKVHelper(t, kv, ctx, testSection, key, strings.NewReader(value))
		}

		// Batch get all keys
		keys := namespacedKeys(nsPrefix, []string{"key1", "key2", "key3"})
		type result struct {
			key   string
			value string
		}
		var results []result //nolint:prealloc
		for kv, err := range kv.BatchGet(ctx, testSection, keys) {
			require.NoError(t, err)
			value, err := io.ReadAll(kv.Value)
			require.NoError(t, err)
			err = kv.Value.Close()
			require.NoError(t, err)
			results = append(results, result{key: kv.Key, value: string(value)})
		}

		// Verify results
		require.Len(t, results, 3)

		// Check that all keys are present and in order
		expectedKeys := namespacedKeys(nsPrefix, []string{"key1", "key2", "key3"})
		actualKeys := make([]string, len(results))
		for i, r := range results {
			actualKeys[i] = r.key
		}
		assert.Equal(t, expectedKeys, actualKeys)

		// Verify values
		for _, r := range results {
			assert.Equal(t, testData[r.key], r.value, "key = %s", r.key)
		}
	})

	t.Run("batch get retains request order beyond ten keys", func(t *testing.T) {
		// The SQL backend rebuilds the request order from an index column. Three
		// keys cannot tell a numeric ordering from a lexicographic one, so use
		// enough that 10 would sort before 2 if the index were compared as text.
		const numKeys = 20
		names := make([]string, numKeys)
		for i := range numKeys {
			names[i] = fmt.Sprintf("ordered-key-%d", i)
			saveKVHelper(t, kv, ctx, testSection, namespacedKey(nsPrefix, names[i]), strings.NewReader(fmt.Sprintf("value-%d", i)))
		}

		keys := namespacedKeys(nsPrefix, names)
		actualKeys := make([]string, 0, numKeys)
		for item, err := range kv.BatchGet(ctx, testSection, keys) {
			require.NoError(t, err)
			require.NoError(t, item.Value.Close())
			actualKeys = append(actualKeys, item.Key)
		}
		assert.Equal(t, keys, actualKeys, "BatchGet must return keys in request order")
	})

	t.Run("batch get with empty section", func(t *testing.T) {
		var kvs []kvpkg.KeyValue
		var errs []error
		keys := namespacedKeys(nsPrefix, []string{"key1", "key2", "key3"})
		for kv, err := range kv.BatchGet(ctx, "", keys) {
			if err != nil {
				errs = append(errs, err)
				continue
			}

			kvs = append(kvs, kv)
		}

		require.Len(t, errs, 1)
		assert.Contains(t, errs[0].Error(), "section is required")
		assert.Empty(t, kvs)
	})

	t.Run("batch get with non-existent keys", func(t *testing.T) {
		// Setup some test data
		saveKVHelper(t, kv, ctx, testSection, namespacedKey(nsPrefix, "existing-key"), strings.NewReader("existing-value"))

		// Batch get with mix of existing and non-existent keys
		keys := namespacedKeys(nsPrefix, []string{"existing-key", "non-existent-1", "non-existent-2"})
		type result struct {
			key   string
			value string
		}
		var results []result //nolint:prealloc
		for kv, err := range kv.BatchGet(ctx, testSection, keys) {
			require.NoError(t, err)
			value, err := io.ReadAll(kv.Value)
			require.NoError(t, err)
			err = kv.Value.Close()
			require.NoError(t, err)
			results = append(results, result{key: kv.Key, value: string(value)})
		}

		// Should only return the existing key
		require.Len(t, results, 1)
		assert.Equal(t, namespacedKey(nsPrefix, "existing-key"), results[0].key)
		assert.Equal(t, "existing-value", results[0].value)
	})

	t.Run("batch get with all non-existent keys", func(t *testing.T) {
		keys := namespacedKeys(nsPrefix, []string{"non-existent-1", "non-existent-2", "non-existent-3"})
		var results []kvpkg.KeyValue //nolint:prealloc
		for kv, err := range kv.BatchGet(ctx, testSection, keys) {
			require.NoError(t, err)
			results = append(results, kv)
		}

		// Should return no results
		assert.Empty(t, results)
	})

	t.Run("batch get with empty keys list", func(t *testing.T) {
		keys := []string{}
		var results []kvpkg.KeyValue //nolint:prealloc
		for kv, err := range kv.BatchGet(ctx, testSection, keys) {
			require.NoError(t, err)
			results = append(results, kv)
		}

		// Should return no results
		assert.Empty(t, results)
	})

	t.Run("batch get with empty section", func(t *testing.T) {
		keys := namespacedKeys(nsPrefix, []string{"some-key"})
		var errors []error
		for kv, err := range kv.BatchGet(ctx, "", keys) {
			if err != nil {
				errors = append(errors, err)
				continue
			}
			_ = kv // unused
		}
		require.Len(t, errors, 1)
		assert.Contains(t, errors[0].Error(), "section is required")
	})

	t.Run("batch get preserves order", func(t *testing.T) {
		// Setup test data
		testData := map[string]string{
			"z-key": "z-value",
			"a-key": "a-value",
			"m-key": "m-value",
		}

		// Save test data
		for key, value := range testData {
			saveKVHelper(t, kv, ctx, testSection, namespacedKey(nsPrefix, key), strings.NewReader(value))
		}

		// Batch get in specific order
		keys := namespacedKeys(nsPrefix, []string{"z-key", "invalid-key1", "a-key", "invalid-key2", "m-key", "invalid-key3"})
		var results []string //nolint:prealloc
		for kv, err := range kv.BatchGet(ctx, testSection, keys) {
			require.NoError(t, err)
			err = kv.Value.Close()
			require.NoError(t, err)
			results = append(results, kv.Key)
		}

		// Verify order is preserved
		require.Len(t, results, 3)
		expectedOrder := namespacedKeys(nsPrefix, []string{"z-key", "a-key", "m-key"})
		assert.Equal(t, expectedOrder, results)
	})
}

func runTestKVBatchDelete(t *testing.T, kv kvpkg.KV, nsPrefix string) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	nsPrefix += "-batchdelete"

	t.Run("batch delete existing keys", func(t *testing.T) {
		// Setup test data
		testData := map[string]string{
			namespacedKey(nsPrefix, "key1"): "value1",
			namespacedKey(nsPrefix, "key2"): "value2",
			namespacedKey(nsPrefix, "key3"): "value3",
		}

		// Save test data
		for key, value := range testData {
			saveKVHelper(t, kv, ctx, testSection, key, strings.NewReader(value))
		}

		// Verify keys exist before deletion
		for key := range testData {
			_, err := kv.Get(ctx, testSection, key)
			require.NoError(t, err)
		}

		// Batch delete all keys
		keys := slices.Collect(maps.Keys(testData))
		err := kv.BatchDelete(ctx, testSection, keys)
		require.NoError(t, err)

		// Verify all keys are deleted
		for _, key := range keys {
			_, err := kv.Get(ctx, testSection, key)
			assert.Error(t, err)
			assert.Equal(t, kvpkg.ErrNotFound, err)
		}
	})

	t.Run("batch delete with non-existent keys", func(t *testing.T) {
		// Setup some test data
		key1, key2 := namespacedKey(nsPrefix, "existing-key-1"), namespacedKey(nsPrefix, "existing-key-2")
		saveKVHelper(t, kv, ctx, testSection, key1, strings.NewReader("value1"))
		saveKVHelper(t, kv, ctx, testSection, key2, strings.NewReader("value2"))

		// Batch delete with mix of existing and non-existent keys
		keys := []string{key1, namespacedKey(nsPrefix, "non-existent-1"), key2, namespacedKey(nsPrefix, "non-existent-2")}
		err := kv.BatchDelete(ctx, testSection, keys)
		require.NoError(t, err)

		// Verify existing keys are deleted
		_, err = kv.Get(ctx, testSection, key1)
		require.Error(t, err)
		assert.Equal(t, kvpkg.ErrNotFound, err)

		_, err = kv.Get(ctx, testSection, key2)
		require.Error(t, err)
		assert.Equal(t, kvpkg.ErrNotFound, err)
	})

	t.Run("batch delete with all non-existent keys", func(t *testing.T) {
		// Batch delete keys that don't exist
		keys := namespacedKeys(nsPrefix, []string{"non-existent-1", "non-existent-2", "non-existent-3"})
		err := kv.BatchDelete(ctx, testSection, keys)
		require.NoError(t, err)
	})

	t.Run("batch delete with empty keys list", func(t *testing.T) {
		keys := []string{}
		err := kv.BatchDelete(ctx, testSection, keys)
		require.NoError(t, err)
	})

	t.Run("batch delete with empty section", func(t *testing.T) {
		keys := namespacedKeys(nsPrefix, []string{"some-key"})
		err := kv.BatchDelete(ctx, "", keys)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "section is required")
	})

	t.Run("batch delete preserves other keys", func(t *testing.T) {
		// Setup test data
		saveKVHelper(t, kv, ctx, testSection, namespacedKey(nsPrefix, "keep-key-1"), strings.NewReader("keep-value-1"))
		saveKVHelper(t, kv, ctx, testSection, namespacedKey(nsPrefix, "delete-key-1"), strings.NewReader("delete-value-1"))
		saveKVHelper(t, kv, ctx, testSection, namespacedKey(nsPrefix, "keep-key-2"), strings.NewReader("keep-value-2"))
		saveKVHelper(t, kv, ctx, testSection, namespacedKey(nsPrefix, "delete-key-2"), strings.NewReader("delete-value-2"))

		// Batch delete specific keys
		keys := namespacedKeys(nsPrefix, []string{"delete-key-1", "delete-key-2"})
		err := kv.BatchDelete(ctx, testSection, keys)
		require.NoError(t, err)

		// Verify deleted keys are gone
		_, err = kv.Get(ctx, testSection, namespacedKey(nsPrefix, "delete-key-1"))
		assert.Error(t, err)
		assert.Equal(t, kvpkg.ErrNotFound, err)

		_, err = kv.Get(ctx, testSection, namespacedKey(nsPrefix, "delete-key-2"))
		assert.Error(t, err)
		assert.Equal(t, kvpkg.ErrNotFound, err)

		// Verify kept keys still exist
		reader, err := kv.Get(ctx, testSection, namespacedKey(nsPrefix, "keep-key-1"))
		require.NoError(t, err)
		value, err := io.ReadAll(reader)
		require.NoError(t, err)
		assert.Equal(t, "keep-value-1", string(value))
		err = reader.Close()
		require.NoError(t, err)

		reader, err = kv.Get(ctx, testSection, namespacedKey(nsPrefix, "keep-key-2"))
		require.NoError(t, err)
		value, err = io.ReadAll(reader)
		require.NoError(t, err)
		assert.Equal(t, "keep-value-2", string(value))
		err = reader.Close()
		require.NoError(t, err)
	})
}

// saveKVHelper is a helper function to save data to KV store using the new WriteCloser interface
func saveKVHelper(t *testing.T, kv kvpkg.KV, ctx context.Context, section, key string, value io.Reader) {
	t.Helper()

	writer, err := kv.Save(ctx, section, key)
	require.NoError(t, err)
	_, err = io.Copy(writer, value)
	require.NoError(t, err)
	err = writer.Close()
	require.NoError(t, err)
}

func runTestKVBatch(t *testing.T, kv kvpkg.KV, nsPrefix string) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	nsPrefix += "-batch"
	section := testSection
	nk := func(k string) string { return namespacedKey(nsPrefix, k) }

	t.Run("batch with empty section", func(t *testing.T) {
		err := kv.Batch(ctx, "", nil)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "section is required")
	})

	t.Run("batch with empty ops succeeds", func(t *testing.T) {
		err := kv.Batch(ctx, section, nil)
		require.NoError(t, err)
	})

	t.Run("batch put creates new key", func(t *testing.T) {
		ops := []kvpkg.BatchOp{
			{Mode: kvpkg.BatchOpPut, Key: nk("put-key"), Value: []byte("put-value")},
		}

		err := kv.Batch(ctx, section, ops)
		require.NoError(t, err)

		// Verify the key was created
		reader, err := kv.Get(ctx, section, nk("put-key"))
		require.NoError(t, err)
		value, err := io.ReadAll(reader)
		require.NoError(t, err)
		assert.Equal(t, "put-value", string(value))
		err = reader.Close()
		require.NoError(t, err)
	})

	t.Run("batch put updates existing key", func(t *testing.T) {
		// First create a key
		saveKVHelper(t, kv, ctx, section, nk("put-update-key"), strings.NewReader("original-value"))

		ops := []kvpkg.BatchOp{
			{Mode: kvpkg.BatchOpPut, Key: nk("put-update-key"), Value: []byte("updated-value")},
		}

		err := kv.Batch(ctx, section, ops)
		require.NoError(t, err)

		// Verify the key was updated
		reader, err := kv.Get(ctx, section, nk("put-update-key"))
		require.NoError(t, err)
		value, err := io.ReadAll(reader)
		require.NoError(t, err)
		assert.Equal(t, "updated-value", string(value))
		err = reader.Close()
		require.NoError(t, err)
	})

	t.Run("batch create succeeds for new key", func(t *testing.T) {
		ops := []kvpkg.BatchOp{
			{Mode: kvpkg.BatchOpCreate, Key: nk("create-new-key"), Value: []byte("new-value")},
		}

		err := kv.Batch(ctx, section, ops)
		require.NoError(t, err)

		// Verify the key was created
		reader, err := kv.Get(ctx, section, nk("create-new-key"))
		require.NoError(t, err)
		value, err := io.ReadAll(reader)
		require.NoError(t, err)
		assert.Equal(t, "new-value", string(value))
		err = reader.Close()
		require.NoError(t, err)
	})

	t.Run("batch create fails for existing key", func(t *testing.T) {
		// First create a key
		saveKVHelper(t, kv, ctx, section, nk("create-exists-key"), strings.NewReader("existing-value"))

		ops := []kvpkg.BatchOp{
			{Mode: kvpkg.BatchOpCreate, Key: nk("create-exists-key"), Value: []byte("new-value")},
		}

		err := kv.Batch(ctx, section, ops)
		assert.ErrorIs(t, err, kvpkg.ErrKeyAlreadyExists)

		// Verify the original value is unchanged
		reader, err := kv.Get(ctx, section, nk("create-exists-key"))
		require.NoError(t, err)
		value, err := io.ReadAll(reader)
		require.NoError(t, err)
		assert.Equal(t, "existing-value", string(value))
		err = reader.Close()
		require.NoError(t, err)
	})

	t.Run("batch update succeeds for existing key", func(t *testing.T) {
		// First create a key
		saveKVHelper(t, kv, ctx, section, nk("update-exists-key"), strings.NewReader("original-value"))

		ops := []kvpkg.BatchOp{
			{Mode: kvpkg.BatchOpUpdate, Key: nk("update-exists-key"), Value: []byte("updated-value")},
		}

		err := kv.Batch(ctx, section, ops)
		require.NoError(t, err)

		// Verify the key was updated
		reader, err := kv.Get(ctx, section, nk("update-exists-key"))
		require.NoError(t, err)
		value, err := io.ReadAll(reader)
		require.NoError(t, err)
		assert.Equal(t, "updated-value", string(value))
		err = reader.Close()
		require.NoError(t, err)
	})

	t.Run("batch update succeeds for existing key with same value", func(t *testing.T) {
		saveKVHelper(t, kv, ctx, section, nk("update-same-value-key"), strings.NewReader("same-value"))

		ops := []kvpkg.BatchOp{
			{Mode: kvpkg.BatchOpUpdate, Key: nk("update-same-value-key"), Value: []byte("same-value")},
		}

		err := kv.Batch(ctx, section, ops)
		require.NoError(t, err)

		reader, err := kv.Get(ctx, section, nk("update-same-value-key"))
		require.NoError(t, err)
		value, err := io.ReadAll(reader)
		require.NoError(t, err)
		assert.Equal(t, "same-value", string(value))
		err = reader.Close()
		require.NoError(t, err)
	})

	t.Run("batch update fails for non-existent key", func(t *testing.T) {
		ops := []kvpkg.BatchOp{
			{Mode: kvpkg.BatchOpUpdate, Key: nk("update-nonexistent-key"), Value: []byte("new-value")},
		}

		err := kv.Batch(ctx, section, ops)
		assert.ErrorIs(t, err, kvpkg.ErrNotFound)

		// Verify the key was not created
		_, err = kv.Get(ctx, section, nk("update-nonexistent-key"))
		assert.ErrorIs(t, err, kvpkg.ErrNotFound)
	})

	t.Run("batch delete removes existing key", func(t *testing.T) {
		// First create a key
		saveKVHelper(t, kv, ctx, section, nk("delete-exists-key"), strings.NewReader("to-be-deleted"))

		ops := []kvpkg.BatchOp{
			{Mode: kvpkg.BatchOpDelete, Key: nk("delete-exists-key")},
		}

		err := kv.Batch(ctx, section, ops)
		require.NoError(t, err)

		// Verify the key was deleted
		_, err = kv.Get(ctx, section, nk("delete-exists-key"))
		assert.ErrorIs(t, err, kvpkg.ErrNotFound)
	})

	t.Run("batch delete is idempotent for non-existent key", func(t *testing.T) {
		ops := []kvpkg.BatchOp{
			{Mode: kvpkg.BatchOpDelete, Key: nk("delete-nonexistent-key")},
		}

		err := kv.Batch(ctx, section, ops)
		require.NoError(t, err) // Should succeed even though key doesn't exist
	})

	t.Run("batch multiple operations atomic success", func(t *testing.T) {
		ops := []kvpkg.BatchOp{
			{Mode: kvpkg.BatchOpPut, Key: nk("multi-key1"), Value: []byte("value1")},
			{Mode: kvpkg.BatchOpPut, Key: nk("multi-key2"), Value: []byte("value2")},
			{Mode: kvpkg.BatchOpPut, Key: nk("multi-key3"), Value: []byte("value3")},
		}

		err := kv.Batch(ctx, section, ops)
		require.NoError(t, err)

		// Verify all keys were created
		for i := 1; i <= 3; i++ {
			key := nk(fmt.Sprintf("multi-key%d", i))
			reader, err := kv.Get(ctx, section, key)
			require.NoError(t, err)
			value, err := io.ReadAll(reader)
			require.NoError(t, err)
			assert.Equal(t, fmt.Sprintf("value%d", i), string(value))
			err = reader.Close()
			require.NoError(t, err)
		}
	})

	t.Run("batch multiple operations atomic rollback on failure", func(t *testing.T) {
		// First create a key that will cause the batch to fail
		saveKVHelper(t, kv, ctx, section, nk("rollback-exists"), strings.NewReader("existing"))

		ops := []kvpkg.BatchOp{
			{Mode: kvpkg.BatchOpPut, Key: nk("rollback-new1"), Value: []byte("value1")},
			{Mode: kvpkg.BatchOpCreate, Key: nk("rollback-exists"), Value: []byte("should-fail")}, // This will fail
			{Mode: kvpkg.BatchOpPut, Key: nk("rollback-new2"), Value: []byte("value2")},
		}

		err := kv.Batch(ctx, section, ops)
		assert.ErrorIs(t, err, kvpkg.ErrKeyAlreadyExists)

		// Verify rollback: the first operation should NOT have persisted
		_, err = kv.Get(ctx, section, nk("rollback-new1"))
		assert.ErrorIs(t, err, kvpkg.ErrNotFound)

		// Verify the third operation was not executed
		_, err = kv.Get(ctx, section, nk("rollback-new2"))
		assert.ErrorIs(t, err, kvpkg.ErrNotFound)
	})

	t.Run("batch mixed operations", func(t *testing.T) {
		// Setup: create a key to update and one to delete
		saveKVHelper(t, kv, ctx, section, nk("mixed-update"), strings.NewReader("original"))
		saveKVHelper(t, kv, ctx, section, nk("mixed-delete"), strings.NewReader("to-delete"))

		ops := []kvpkg.BatchOp{
			{Mode: kvpkg.BatchOpCreate, Key: nk("mixed-create"), Value: []byte("created")},
			{Mode: kvpkg.BatchOpUpdate, Key: nk("mixed-update"), Value: []byte("updated")},
			{Mode: kvpkg.BatchOpDelete, Key: nk("mixed-delete")},
			{Mode: kvpkg.BatchOpPut, Key: nk("mixed-put"), Value: []byte("put")},
		}

		err := kv.Batch(ctx, section, ops)
		require.NoError(t, err)

		// Verify create
		reader, err := kv.Get(ctx, section, nk("mixed-create"))
		require.NoError(t, err)
		value, err := io.ReadAll(reader)
		require.NoError(t, err)
		assert.Equal(t, "created", string(value))
		err = reader.Close()
		require.NoError(t, err)

		// Verify update
		reader, err = kv.Get(ctx, section, nk("mixed-update"))
		require.NoError(t, err)
		value, err = io.ReadAll(reader)
		require.NoError(t, err)
		assert.Equal(t, "updated", string(value))
		err = reader.Close()
		require.NoError(t, err)

		// Verify delete
		_, err = kv.Get(ctx, section, nk("mixed-delete"))
		assert.ErrorIs(t, err, kvpkg.ErrNotFound)

		// Verify put
		reader, err = kv.Get(ctx, section, nk("mixed-put"))
		require.NoError(t, err)
		value, err = io.ReadAll(reader)
		require.NoError(t, err)
		assert.Equal(t, "put", string(value))
		err = reader.Close()
		require.NoError(t, err)
	})

	t.Run("batch too many operations", func(t *testing.T) {
		ops := make([]kvpkg.BatchOp, kvpkg.MaxBatchOps+1)
		for i := range ops {
			ops[i] = kvpkg.BatchOp{Mode: kvpkg.BatchOpPut, Key: nk(fmt.Sprintf("key-%d", i)), Value: []byte("value")}
		}

		err := kv.Batch(ctx, section, ops)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "too many operations")
	})

	t.Run("concurrent create - only one succeeds", func(t *testing.T) {
		key := nk("concurrent-create")
		values := [][]byte{[]byte("from-goroutine-0"), []byte("from-goroutine-1")}

		var wg sync.WaitGroup
		errs := make([]error, 2)
		start := make(chan struct{})
		for i := range 2 {
			wg.Go(func() {
				<-start
				errs[i] = kv.Batch(ctx, section, []kvpkg.BatchOp{
					{Mode: kvpkg.BatchOpCreate, Key: key, Value: values[i]},
				})
			})
		}
		close(start)
		wg.Wait()

		winner := -1
		losers := 0
		for i, err := range errs {
			if err == nil {
				require.Equal(t, -1, winner, "more than one batch succeeded")
				winner = i
			} else {
				losers++
			}
		}
		require.NotEqual(t, -1, winner, "no batch succeeded")
		require.Equal(t, 1, losers, "exactly one batch should have failed")

		reader, err := kv.Get(ctx, section, key)
		require.NoError(t, err)
		stored, err := io.ReadAll(reader)
		require.NoError(t, err)
		require.NoError(t, reader.Close())
		assert.Equal(t, string(values[winner]), string(stored))
	})

	t.Run("concurrent put - both succeed", func(t *testing.T) {
		key := nk("concurrent-put")
		values := [][]byte{[]byte("from-goroutine-0"), []byte("from-goroutine-1")}

		var wg sync.WaitGroup
		errs := make([]error, 2)
		start := make(chan struct{})
		for i := range 2 {
			wg.Go(func() {
				<-start
				errs[i] = kv.Batch(ctx, section, []kvpkg.BatchOp{
					{Mode: kvpkg.BatchOpPut, Key: key, Value: values[i]},
				})
			})
		}
		close(start)
		wg.Wait()

		for i, err := range errs {
			require.NoError(t, err, "goroutine %d should have succeeded", i)
		}

		reader, err := kv.Get(ctx, section, key)
		require.NoError(t, err)
		stored, err := io.ReadAll(reader)
		require.NoError(t, err)
		require.NoError(t, reader.Close())
		assert.Contains(t, []string{string(values[0]), string(values[1])}, string(stored))
	})

	t.Run("batch error context with later operation failure", func(t *testing.T) {
		// Create some keys first
		saveKVHelper(t, kv, ctx, section, nk("error-context-key2"), strings.NewReader("existing"))

		ops := []kvpkg.BatchOp{
			{Mode: kvpkg.BatchOpPut, Key: nk("error-context-key0"), Value: []byte("value0")},
			{Mode: kvpkg.BatchOpPut, Key: nk("error-context-key1"), Value: []byte("value1")},
			{Mode: kvpkg.BatchOpUpdate, Key: nk("error-context-nonexistent"), Value: []byte("should-fail")}, // This will fail at index 2
			{Mode: kvpkg.BatchOpPut, Key: nk("error-context-key3"), Value: []byte("value3")},
		}

		err := kv.Batch(ctx, section, ops)
		assert.ErrorIs(t, err, kvpkg.ErrNotFound)

		// Verify atomic rollback - no keys should have been created
		_, err = kv.Get(ctx, section, nk("error-context-key0"))
		assert.ErrorIs(t, err, kvpkg.ErrNotFound, "first operation should have been rolled back")

		_, err = kv.Get(ctx, section, nk("error-context-key1"))
		assert.ErrorIs(t, err, kvpkg.ErrNotFound, "second operation should have been rolled back")

		_, err = kv.Get(ctx, section, nk("error-context-key3"))
		assert.ErrorIs(t, err, kvpkg.ErrNotFound, "fourth operation should not have been executed")
	})
}

func getKVValue(t *testing.T, ctx context.Context, kv kvpkg.KV, section, key string) string {
	t.Helper()
	reader, err := kv.Get(ctx, section, key)
	require.NoError(t, err)
	value, err := kvpkg.ReadAllAndClose(reader)
	require.NoError(t, err)
	return string(value)
}

func runTestKVBatchCompareAndSwap(t *testing.T, kv kvpkg.KV, nsPrefix string) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	nsPrefix += "-batch-cas"
	section := testSection
	nk := func(k string) string { return namespacedKey(nsPrefix, k) }
	cas := func(key, expected, value string) kvpkg.BatchOp {
		return kvpkg.BatchOp{Mode: kvpkg.BatchOpCompareAndSwap, Key: key, Expected: []byte(expected), Value: []byte(value)}
	}
	// A swap to the same value guards a delete in the same batch.
	guardedDelete := func(key, expected string) []kvpkg.BatchOp {
		return []kvpkg.BatchOp{cas(key, expected, expected), {Mode: kvpkg.BatchOpDelete, Key: key}}
	}

	t.Run("succeeds when value matches", func(t *testing.T) {
		key := nk("match")
		saveKVHelper(t, kv, ctx, section, key, strings.NewReader("v1"))

		require.NoError(t, kv.Batch(ctx, section, []kvpkg.BatchOp{cas(key, "v1", "v2")}))
		assert.Equal(t, "v2", getKVValue(t, ctx, kv, section, key))
	})

	t.Run("succeeds when swapping to the same value", func(t *testing.T) {
		key := nk("same-value")
		saveKVHelper(t, kv, ctx, section, key, strings.NewReader("v1"))

		require.NoError(t, kv.Batch(ctx, section, []kvpkg.BatchOp{cas(key, "v1", "v1")}))
		assert.Equal(t, "v1", getKVValue(t, ctx, kv, section, key))
	})

	t.Run("fails when value differs", func(t *testing.T) {
		key := nk("mismatch")
		saveKVHelper(t, kv, ctx, section, key, strings.NewReader("v2"))

		err := kv.Batch(ctx, section, []kvpkg.BatchOp{cas(key, "v1", "v3")})
		require.ErrorIs(t, err, kvpkg.ErrCompareAndSwapFailed)
		var batchErr *kvpkg.BatchError
		require.ErrorAs(t, err, &batchErr)
		assert.Equal(t, 0, batchErr.Index)
		assert.Equal(t, "v2", getKVValue(t, ctx, kv, section, key))
	})

	// SQL collations can compare text case, trailing-space and accent insensitively.
	t.Run("compares bytes exactly", func(t *testing.T) {
		key := nk("exact")
		saveKVHelper(t, kv, ctx, section, key, strings.NewReader("Token"))

		for _, expected := range []string{"token", "Token ", "Tokén", "Toke"} {
			err := kv.Batch(ctx, section, []kvpkg.BatchOp{cas(key, expected, "replaced")})
			require.ErrorIs(t, err, kvpkg.ErrCompareAndSwapFailed, "expected %q", expected)
		}
		assert.Equal(t, "Token", getKVValue(t, ctx, kv, section, key))
	})

	t.Run("fails for non-existent key", func(t *testing.T) {
		key := nk("missing")
		err := kv.Batch(ctx, section, []kvpkg.BatchOp{cas(key, "v1", "v2")})
		require.ErrorIs(t, err, kvpkg.ErrNotFound)
		_, err = kv.Get(ctx, section, key)
		require.ErrorIs(t, err, kvpkg.ErrNotFound)
	})

	t.Run("requires expected and value", func(t *testing.T) {
		key := nk("empty")
		saveKVHelper(t, kv, ctx, section, key, strings.NewReader("v1"))
		require.ErrorIs(t, kv.Batch(ctx, section, []kvpkg.BatchOp{cas(key, "", "v2")}), kvpkg.ErrEmptyValue)
		require.ErrorIs(t, kv.Batch(ctx, section, []kvpkg.BatchOp{cas(key, "v1", "")}), kvpkg.ErrEmptyValue)
		// An invalid operation fails the batch before an earlier one can run.
		err := kv.Batch(ctx, section, []kvpkg.BatchOp{cas(key, "other", "v2"), cas(key, "", "v2")})
		require.ErrorIs(t, err, kvpkg.ErrEmptyValue)
		var batchErr *kvpkg.BatchError
		require.ErrorAs(t, err, &batchErr)
		assert.Equal(t, 1, batchErr.Index)
		assert.Equal(t, "v1", getKVValue(t, ctx, kv, section, key))
	})

	t.Run("sees earlier operations in the batch", func(t *testing.T) {
		key := nk("in-batch")
		require.NoError(t, kv.Batch(ctx, section, []kvpkg.BatchOp{
			{Mode: kvpkg.BatchOpCreate, Key: key, Value: []byte("v1")},
			cas(key, "v1", "v2"),
		}))
		assert.Equal(t, "v2", getKVValue(t, ctx, kv, section, key))
	})

	t.Run("failure rolls back earlier operations", func(t *testing.T) {
		guarded := nk("rollback-guarded")
		other := nk("rollback-other")
		saveKVHelper(t, kv, ctx, section, guarded, strings.NewReader("v2"))

		err := kv.Batch(ctx, section, []kvpkg.BatchOp{
			{Mode: kvpkg.BatchOpPut, Key: other, Value: []byte("written")},
			cas(guarded, "v1", "v3"),
		})
		require.ErrorIs(t, err, kvpkg.ErrCompareAndSwapFailed)
		var batchErr *kvpkg.BatchError
		require.ErrorAs(t, err, &batchErr)
		assert.Equal(t, 1, batchErr.Index)
		_, err = kv.Get(ctx, section, other)
		require.ErrorIs(t, err, kvpkg.ErrNotFound)
		assert.Equal(t, "v2", getKVValue(t, ctx, kv, section, guarded))
	})

	t.Run("concurrent swaps - only one succeeds", func(t *testing.T) {
		key := nk("concurrent")
		saveKVHelper(t, kv, ctx, section, key, strings.NewReader("v0"))

		const writers = 4
		var wg sync.WaitGroup
		errs := make([]error, writers)
		start := make(chan struct{})
		for i := range writers {
			wg.Go(func() {
				<-start
				errs[i] = kv.Batch(ctx, section, []kvpkg.BatchOp{cas(key, "v0", fmt.Sprintf("from-%d", i))})
			})
		}
		close(start)
		wg.Wait()

		winner := -1
		for i, err := range errs {
			if err == nil {
				require.Equal(t, -1, winner, "more than one swap succeeded")
				winner = i
				continue
			}
			require.ErrorIs(t, err, kvpkg.ErrCompareAndSwapFailed, "losers must see the winner's value")
		}
		require.NotEqual(t, -1, winner, "no swap succeeded")
		assert.Equal(t, fmt.Sprintf("from-%d", winner), getKVValue(t, ctx, kv, section, key))
	})

	// The swap sees the key either before the create, as missing, or after it,
	// holding the expected value. It never sees a different value.
	t.Run("concurrent create and swap of a missing key", func(t *testing.T) {
		for i := range 50 {
			key := nk(fmt.Sprintf("create-race-%d", i))
			var wg sync.WaitGroup
			var createErr, casErr error
			start := make(chan struct{})
			wg.Go(func() {
				<-start
				createErr = kv.Batch(ctx, section, []kvpkg.BatchOp{{Mode: kvpkg.BatchOpCreate, Key: key, Value: []byte("v1")}})
			})
			wg.Go(func() {
				<-start
				casErr = kv.Batch(ctx, section, []kvpkg.BatchOp{cas(key, "v1", "v2")})
			})
			close(start)
			wg.Wait()

			require.NoError(t, createErr)
			if casErr != nil {
				require.ErrorIs(t, casErr, kvpkg.ErrNotFound, "iteration %d", i)
				assert.Equal(t, "v1", getKVValue(t, ctx, kv, section, key))
			} else {
				assert.Equal(t, "v2", getKVValue(t, ctx, kv, section, key))
			}
		}
	})

	t.Run("guarded delete succeeds when value matches", func(t *testing.T) {
		key := nk("guarded-delete-match")
		saveKVHelper(t, kv, ctx, section, key, strings.NewReader("v1"))

		require.NoError(t, kv.Batch(ctx, section, guardedDelete(key, "v1")))
		_, err := kv.Get(ctx, section, key)
		require.ErrorIs(t, err, kvpkg.ErrNotFound)
	})

	t.Run("guarded delete keeps the key when value differs", func(t *testing.T) {
		key := nk("guarded-delete-mismatch")
		saveKVHelper(t, kv, ctx, section, key, strings.NewReader("Token"))

		for _, expected := range []string{"v1", "token", "Token "} {
			err := kv.Batch(ctx, section, guardedDelete(key, expected))
			require.ErrorIs(t, err, kvpkg.ErrCompareAndSwapFailed, "expected %q", expected)
		}
		assert.Equal(t, "Token", getKVValue(t, ctx, kv, section, key))
	})

	t.Run("concurrent guarded deletes and swaps - only one succeeds", func(t *testing.T) {
		key := nk("guarded-delete-concurrent")
		saveKVHelper(t, kv, ctx, section, key, strings.NewReader("v0"))

		batches := [][]kvpkg.BatchOp{
			guardedDelete(key, "v0"),
			guardedDelete(key, "v0"),
			{cas(key, "v0", "swapped-0")},
			{cas(key, "v0", "swapped-1")},
		}
		var wg sync.WaitGroup
		errs := make([]error, len(batches))
		start := make(chan struct{})
		for i, ops := range batches {
			wg.Go(func() {
				<-start
				errs[i] = kv.Batch(ctx, section, ops)
			})
		}
		close(start)
		wg.Wait()

		winner := -1
		for i, err := range errs {
			if err == nil {
				require.Equal(t, -1, winner, "more than one batch succeeded")
				winner = i
			}
		}
		require.NotEqual(t, -1, winner, "no batch succeeded")

		// Losers fail only after the winner commits, so they all see its result:
		// a deleted key, or a key holding the winner's value.
		deleted := winner < 2
		wantErr := kvpkg.ErrCompareAndSwapFailed
		if deleted {
			wantErr = kvpkg.ErrNotFound
		}
		for i, err := range errs {
			if i != winner {
				require.ErrorIs(t, err, wantErr, "batch %d lost to batch %d", i, winner)
			}
		}
		if deleted {
			_, err := kv.Get(ctx, section, key)
			require.ErrorIs(t, err, kvpkg.ErrNotFound)
		} else {
			assert.Equal(t, fmt.Sprintf("swapped-%d", winner-2), getKVValue(t, ctx, kv, section, key))
		}
	})

	t.Run("guarded delete fails for non-existent key", func(t *testing.T) {
		err := kv.Batch(ctx, section, guardedDelete(nk("guarded-delete-missing"), "v1"))
		require.ErrorIs(t, err, kvpkg.ErrNotFound)
	})
}

// runTestKVDataLatest checks the keys DataSection reserves with
// DataLatestPrefix behave as part of the section, although SQL stores them in
// their own table.
func runTestKVDataLatest(t *testing.T, kv kvpkg.KV, nsPrefix string) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	section := kvpkg.DataSection
	// These history keys sort after every other test's, so a scan from them
	// into the reserved keys only sees this test's keys.
	historyPrefix := "zz-" + nsPrefix + "/"
	latestPrefix := kvpkg.DataLatestPrefix + historyPrefix
	historyKeys := []string{historyPrefix + "a/1~created~", historyPrefix + "a/2~updated~", historyPrefix + "b/1~created~"}
	latestKeys := []string{latestPrefix + "a", latestPrefix + "b"}
	all := append(slices.Clone(historyKeys), latestKeys...)
	for _, key := range all {
		saveKVHelper(t, kv, ctx, section, key, strings.NewReader("value of "+key))
	}
	reversed := slices.Clone(all)
	slices.Reverse(reversed)

	listKeys := func(t *testing.T, opts kvpkg.ListOptions) []string {
		t.Helper()
		var keys []string
		for key, err := range kv.Keys(ctx, section, opts) {
			require.NoError(t, err)
			keys = append(keys, key)
		}
		return keys
	}
	create := func(key, value string) kvpkg.BatchOp {
		return kvpkg.BatchOp{Mode: kvpkg.BatchOpCreate, Key: key, Value: []byte(value)}
	}
	cas := func(key, expected, value string) kvpkg.BatchOp {
		return kvpkg.BatchOp{Mode: kvpkg.BatchOpCompareAndSwap, Key: key, Expected: []byte(expected), Value: []byte(value)}
	}

	t.Run("get", func(t *testing.T) {
		for _, key := range all {
			assert.Equal(t, "value of "+key, getKVValue(t, ctx, kv, section, key))
		}
	})

	t.Run("keys span history and latest keys", func(t *testing.T) {
		end := kvpkg.PrefixRangeEnd(latestPrefix)
		for _, tc := range []struct {
			name  string
			sort  kvpkg.SortOrder
			limit int64
			want  []string
		}{
			{name: "ascending", sort: kvpkg.SortOrderAsc, want: all},
			{name: "descending", sort: kvpkg.SortOrderDesc, want: reversed},
			{name: "ascending limit across the boundary", sort: kvpkg.SortOrderAsc, limit: 4, want: all[:4]},
			{name: "descending limit across the boundary", sort: kvpkg.SortOrderDesc, limit: 3, want: reversed[:3]},
			{name: "ascending limit before the boundary", sort: kvpkg.SortOrderAsc, limit: 2, want: all[:2]},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got := listKeys(t, kvpkg.ListOptions{StartKey: historyPrefix, EndKey: end, Sort: tc.sort, Limit: tc.limit})
				assert.Equal(t, tc.want, got)
			})
		}

		assert.Equal(t, latestKeys, listKeys(t, kvpkg.ListOptions{StartKey: latestPrefix, EndKey: end}))
		assert.Equal(t, historyKeys, listKeys(t, kvpkg.ListOptions{StartKey: historyPrefix, EndKey: kvpkg.PrefixRangeEnd(historyPrefix)}))
	})

	t.Run("batch get keeps the requested order", func(t *testing.T) {
		keys := []string{latestKeys[1], historyKeys[0], historyKeys[2], latestKeys[0]}
		var got []string
		for item, err := range kv.BatchGet(ctx, section, keys) {
			require.NoError(t, err)
			value, err := kvpkg.ReadAllAndClose(item.Value)
			require.NoError(t, err)
			assert.Equal(t, "value of "+item.Key, string(value))
			got = append(got, item.Key)
		}
		assert.Equal(t, keys, got)
	})

	t.Run("batch delete", func(t *testing.T) {
		key, history := latestPrefix+"delete", historyPrefix+"delete/1~created~"
		saveKVHelper(t, kv, ctx, section, key, strings.NewReader("v"))
		saveKVHelper(t, kv, ctx, section, history, strings.NewReader("v"))

		require.NoError(t, kv.BatchDelete(ctx, section, []string{history, key}))
		for _, k := range []string{history, key} {
			_, err := kv.Get(ctx, section, k)
			require.ErrorIs(t, err, kvpkg.ErrNotFound)
		}
		assert.Equal(t, "value of "+latestKeys[0], getKVValue(t, ctx, kv, section, latestKeys[0]))
	})

	t.Run("batch writes history and latest keys together", func(t *testing.T) {
		key := latestPrefix + "batch"
		v1, v2, v3 := historyPrefix+"batch/1~created~", historyPrefix+"batch/2~updated~", historyPrefix+"batch/3~updated~"

		require.NoError(t, kv.Batch(ctx, section, []kvpkg.BatchOp{create(key, "1"), create(v1, "body 1")}))
		assert.Equal(t, "body 1", getKVValue(t, ctx, kv, section, v1))

		err := kv.Batch(ctx, section, []kvpkg.BatchOp{create(key, "2"), create(v2, "body 2")})
		require.ErrorIs(t, err, kvpkg.ErrKeyAlreadyExists)
		_, err = kv.Get(ctx, section, v2)
		require.ErrorIs(t, err, kvpkg.ErrNotFound, "a rejected batch must not write its history key")

		require.NoError(t, kv.Batch(ctx, section, []kvpkg.BatchOp{cas(key, "1", "2"), create(v2, "body 2")}))
		err = kv.Batch(ctx, section, []kvpkg.BatchOp{cas(key, "1", "3"), create(v3, "body 3")})
		require.ErrorIs(t, err, kvpkg.ErrCompareAndSwapFailed)
		_, err = kv.Get(ctx, section, v3)
		require.ErrorIs(t, err, kvpkg.ErrNotFound)

		err = kv.Batch(ctx, section, []kvpkg.BatchOp{cas(key, "2", "3"), create(v2, "again")})
		require.ErrorIs(t, err, kvpkg.ErrKeyAlreadyExists)
		assert.Equal(t, "2", getKVValue(t, ctx, kv, section, key))
		assert.Equal(t, "body 2", getKVValue(t, ctx, kv, section, v2))

		require.NoError(t, kv.Batch(ctx, section, []kvpkg.BatchOp{
			{Mode: kvpkg.BatchOpPut, Key: v2, Value: []byte("put")},
			cas(key, "2", "2"),
			{Mode: kvpkg.BatchOpDelete, Key: key},
		}))
		assert.Equal(t, "put", getKVValue(t, ctx, kv, section, v2))
		_, err = kv.Get(ctx, section, key)
		require.ErrorIs(t, err, kvpkg.ErrNotFound)
	})

	t.Run("concurrent writers of one latest key - only one succeeds", func(t *testing.T) {
		const writers = 4
		run := func(t *testing.T, name string, ops func(i int, history string) []kvpkg.BatchOp, wantErr error) {
			var wg sync.WaitGroup
			errs := make([]error, writers)
			start := make(chan struct{})
			for i := range writers {
				wg.Go(func() {
					<-start
					errs[i] = kv.Batch(ctx, section, ops(i, fmt.Sprintf("%s%s/%d~updated~", historyPrefix, name, i+2)))
				})
			}
			close(start)
			wg.Wait()

			winners := 0
			for _, err := range errs {
				if err == nil {
					winners++
					continue
				}
				require.ErrorIs(t, err, wantErr)
			}
			require.Equal(t, 1, winners)
			written := listKeys(t, kvpkg.ListOptions{StartKey: historyPrefix + name + "/", EndKey: kvpkg.PrefixRangeEnd(historyPrefix + name + "/")})
			require.Len(t, written, 1, "only the winner may write its history key")
		}

		t.Run("creates", func(t *testing.T) {
			key := latestPrefix + "concurrent-create"
			run(t, "concurrent-create", func(i int, history string) []kvpkg.BatchOp {
				return []kvpkg.BatchOp{create(key, fmt.Sprint(i)), create(history, "body")}
			}, kvpkg.ErrKeyAlreadyExists)
		})

		t.Run("swaps", func(t *testing.T) {
			key := latestPrefix + "concurrent-swap"
			saveKVHelper(t, kv, ctx, section, key, strings.NewReader("0"))
			run(t, "concurrent-swap", func(i int, history string) []kvpkg.BatchOp {
				return []kvpkg.BatchOp{cas(key, "0", fmt.Sprint(i+1)), create(history, "body")}
			}, kvpkg.ErrCompareAndSwapFailed)
		})
	})
}
