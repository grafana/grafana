package lease_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"iter"
	"maps"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/storage/unified/resource/kv"
	"github.com/grafana/grafana/pkg/storage/unified/resource/lease"
	test "github.com/grafana/grafana/pkg/storage/unified/testing"
)

func TestLease(t *testing.T) {
	test.RunLeaseTest(t, newMapKV())
}

func TestAcquireNameValidation(t *testing.T) {
	m := lease.NewManager(newMapKV(), "holder-validation", "test", nil, lease.WithGarbageCollectionDisabled)

	t.Run("invalid keys are rejected", func(t *testing.T) {
		for _, name := range []string{"", "invalid key", "invalid\nkey"} {
			l, err := m.Acquire(t.Context(), name)
			require.Error(t, err)
			require.ErrorContains(t, err, "invalid lease name")
			require.Nil(t, l)
		}
	})

	t.Run("tilde is rejected", func(t *testing.T) {
		l, err := m.Acquire(t.Context(), "validation/with~tilde")
		require.Error(t, err)
		require.ErrorContains(t, err, "not allowed")
		require.Nil(t, l)
	})

	t.Run("using a name in the internal prefix", func(t *testing.T) {
		l, err := m.Acquire(t.Context(), "lease-internal/test")
		require.ErrorContains(t, err, "cannot use reserved lease name")
		require.Error(t, err)
		require.Nil(t, l)
	})

	t.Run("valid slash-separated name is accepted", func(t *testing.T) {
		l, err := m.Acquire(t.Context(), "validation/slash-separated")
		require.NoError(t, err)
		require.NotNil(t, l)
		require.NoError(t, m.Release(t.Context(), l))
	})
}

func TestAcquireTTLValidation(t *testing.T) {
	const minTTL = 100 * time.Millisecond

	testCases := []struct {
		d       time.Duration
		isValid bool
	}{
		{d: 0, isValid: false},
		{d: -10, isValid: false},
		{d: time.Millisecond, isValid: false},
		{d: 100 * time.Millisecond, isValid: true},
		{d: time.Minute, isValid: true},
		{d: 10 * time.Minute, isValid: true},
		{d: 11 * time.Minute, isValid: false}, // too long
	}

	for _, tc := range testCases {
		t.Run(tc.d.String(), func(t *testing.T) {
			// A fake clock keeps Acquire->Release from outliving a minTTL lease on a loaded machine.
			synctest.Test(t, func(t *testing.T) {
				m := lease.NewManager(newMapKV(), "holder-validation", "test", nil, lease.WithInternalMinTTL(minTTL), lease.WithGarbageCollectionDisabled)
				l, err := m.Acquire(t.Context(), "ttl-validation", lease.WithTTL(tc.d))

				if tc.isValid {
					require.NoError(t, err)
					require.NoError(t, m.Release(t.Context(), l))
				} else {
					require.Error(t, err)
					require.ErrorContains(t, err, "invalid TTL")
					require.Nil(t, l)
				}
			})
		})
	}
}

// mapKV is a thread-safe, in-memory kv.KV implementation scoped to the lease
// package's sections. It is the minimum needed to exercise the lease
// contract. Any unused method panics so an accidental new dependency is loud.
type mapKV struct {
	mu       sync.Mutex
	sections map[string]map[string][]byte
}

func newMapKV() *mapKV {
	return &mapKV{sections: map[string]map[string][]byte{
		kv.LeasesSection:   {},
		kv.LeasesV2Section: {},
	}}
}

// section returns the data of section s. Callers must hold m.mu.
func (m *mapKV) section(s string) map[string][]byte {
	data, ok := m.sections[s]
	if !ok {
		panic(fmt.Sprintf("mapKV: unexpected section %q", s))
	}
	return data
}

func (m *mapKV) checkSection(s string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.section(s)
}

func (m *mapKV) Get(ctx context.Context, sec, key string) (io.ReadCloser, error) {
	m.checkSection(sec)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	v, ok := m.section(sec)[key]
	if !ok {
		return nil, kv.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(v)), nil
}

func (m *mapKV) Keys(ctx context.Context, sec string, opt kv.ListOptions) iter.Seq2[string, error] {
	m.checkSection(sec)

	// Snapshot the matching keys under the lock, then yield outside the lock
	// so consumers can call other mapKV methods during iteration without
	// deadlocking.
	m.mu.Lock()
	data := m.section(sec)
	keys := make([]string, 0, len(data))
	for k := range data {
		if opt.StartKey != "" && k < opt.StartKey {
			continue
		}
		if opt.EndKey != "" && k >= opt.EndKey {
			continue
		}
		keys = append(keys, k)
	}
	m.mu.Unlock()

	slices.Sort(keys)
	if opt.Sort == kv.SortOrderDesc {
		slices.Reverse(keys)
	}

	if opt.Limit > 0 && int64(len(keys)) > opt.Limit {
		keys = keys[:opt.Limit]
	}

	return func(yield func(string, error) bool) {
		for _, k := range keys {
			if err := ctx.Err(); err != nil {
				yield("", err)
				return
			}
			if !yield(k, nil) {
				return
			}
		}
	}
}

func (m *mapKV) Batch(ctx context.Context, sec string, ops []kv.BatchOp) error {
	m.checkSection(sec)
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	data := m.section(sec)
	// Snapshot for atomic rollback on failure.
	snapshot := maps.Clone(data)
	fail := func(i int, op kv.BatchOp, err error) error {
		m.sections[sec] = snapshot
		return &kv.BatchError{Err: err, Index: i, Op: op}
	}

	for i, op := range ops {
		if (op.Mode != kv.BatchOpDelete && len(op.Value) == 0) || (op.Mode == kv.BatchOpCompareAndSwap && len(op.Expected) == 0) {
			return fail(i, op, kv.ErrEmptyValue)
		}
		current, exists := data[op.Key]
		switch op.Mode {
		case kv.BatchOpCreate:
			if exists {
				return fail(i, op, kv.ErrKeyAlreadyExists)
			}
		case kv.BatchOpUpdate:
			if !exists {
				return fail(i, op, kv.ErrNotFound)
			}
		case kv.BatchOpCompareAndSwap:
			if !exists {
				return fail(i, op, kv.ErrNotFound)
			}
			if !bytes.Equal(current, op.Expected) {
				return fail(i, op, kv.ErrCompareAndSwapFailed)
			}
		case kv.BatchOpDelete:
			delete(data, op.Key)
			continue
		default:
			panic(fmt.Sprintf("mapKV: Batch mode %d not implemented", op.Mode))
		}
		data[op.Key] = bytes.Clone(op.Value)
	}
	return nil
}

func (m *mapKV) Save(ctx context.Context, sec, key string) (io.WriteCloser, error) {
	m.checkSection(sec)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &mapKVWriter{m: m, ctx: ctx, section: sec, key: key}, nil
}

type mapKVWriter struct {
	m       *mapKV
	ctx     context.Context
	section string
	key     string
	buf     bytes.Buffer
}

func (w *mapKVWriter) Write(p []byte) (int, error) {
	return w.buf.Write(p)
}

func (w *mapKVWriter) Close() error {
	if err := w.ctx.Err(); err != nil {
		return err
	}

	data := w.buf.Bytes()
	if len(data) == 0 {
		return kv.ErrEmptyValue
	}

	w.m.mu.Lock()
	defer w.m.mu.Unlock()
	w.m.section(w.section)[w.key] = data
	return nil
}

func (m *mapKV) Delete(ctx context.Context, section, key string) error {
	m.checkSection(section)
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.section(section), key)
	return nil
}

func (m *mapKV) BatchGet(ctx context.Context, section string, keys []string) iter.Seq2[kv.KeyValue, error] {
	m.checkSection(section)

	type item struct {
		key   string
		value []byte
	}

	m.mu.Lock()
	data := m.section(section)
	items := make([]item, 0, len(keys))
	for _, key := range keys {
		v, ok := data[key]
		if !ok {
			continue
		}
		copied := make([]byte, len(v))
		copy(copied, v)
		items = append(items, item{key: key, value: copied})
	}
	m.mu.Unlock()

	return func(yield func(kv.KeyValue, error) bool) {
		for _, item := range items {
			if err := ctx.Err(); err != nil {
				yield(kv.KeyValue{}, err)
				return
			}
			if !yield(kv.KeyValue{Key: item.key, Value: io.NopCloser(bytes.NewReader(item.value))}, nil) {
				return
			}
		}
	}
}

func (m *mapKV) BatchDelete(ctx context.Context, section string, keys []string) error {
	m.checkSection(section)
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	data := m.section(section)
	for _, key := range keys {
		delete(data, key)
	}
	return nil
}

func (m *mapKV) UnixTimestamp(ctx context.Context) (int64, error) {
	panic("mapKV: UnixTimestamp not implemented")
}
