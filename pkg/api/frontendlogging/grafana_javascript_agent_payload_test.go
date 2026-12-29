package frontendlogging

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"
)

func TestLogKeyValContext(t *testing.T) {
	entry := Log{Context: LogContext{
		"zeta":    "last",
		"empty":   "",
		"alpha":   "first",
		"message": "context value",
	}}

	context := entry.KeyValContext()
	require.Equal(t, []any{
		"context_alpha", "first",
		"context_message", "context value",
		"context_zeta", "last",
	}, keyValEntries(context))
	require.Equal(t, map[string]any{
		"context_alpha":   "first",
		"context_message": "context value",
		"context_zeta":    "last",
	}, KeyValToInterfaceMap(context))
}

func TestMergeKeyValPreservesInsertionOrder(t *testing.T) {
	target := NewKeyVal()
	KeyValAdd(target, "shared", "old")
	KeyValAdd(target, "existing", "unchanged")

	source := NewKeyVal()
	source.Set("zeta", 42)
	KeyValAdd(source, "shared", "new")
	KeyValAdd(source, "alpha", "last inserted")

	MergeKeyVal(target, source)

	require.Equal(t, []any{
		"shared", "new",
		"existing", "unchanged",
		"zeta", 42,
		"alpha", "last inserted",
	}, keyValEntries(target))
}

func TestKeyValIterationSnapshot(t *testing.T) {
	kv := NewKeyVal()
	kv.Set("first", "old")
	kv.Set("second", "unchanged")

	first := kv.Oldest()
	kv.Set("first", "new")
	kv.Set("third", "added")

	require.NotNil(t, first)
	require.Equal(t, "old", first.Value)
	second := first.Next()
	require.NotNil(t, second)
	require.Equal(t, "second", second.Key)
	require.Nil(t, second.Next())
	require.Equal(t, []any{"first", "new", "second", "unchanged", "third", "added"}, keyValEntries(kv))
}

func TestKeyValConcurrentAccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		kv := NewKeyVal()
		kv.Set("shared", 0)

		go func() {
			kv.Set("shared", 1)
			kv.Set("worker", 2)
		}()

		require.Contains(t, KeyValToInterfaceMap(kv), "shared")
		kv.Set("main", 3)
		synctest.Wait()

		require.Equal(t, map[string]any{"shared": 1, "worker": 2, "main": 3}, KeyValToInterfaceMap(kv))
	})
}

func keyValEntries(kv *KeyVal) []any {
	var entries []any
	for pair := kv.Oldest(); pair != nil; pair = pair.Next() {
		entries = append(entries, pair.Key, pair.Value)
	}
	return entries
}
