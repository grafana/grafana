package test

import (
	"context"
	"encoding/json"
	"io"
	"iter"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/storage/unified/resource/kv"
	"github.com/grafana/grafana/pkg/storage/unified/resource/lease"
)

// runLeaseModeCompatibility checks that managers in modes one step apart
// exclude each other on a shared store, as they do while a store is migrated
// from v1 to v2.
func runLeaseModeCompatibility(t *testing.T, store kv.KV) {
	ctx := t.Context()
	t.Cleanup(func() {
		validateLeaseStore(t, store)
		validateLeaseV2Store(t, store)
	})

	requireExclusive := func(t *testing.T, a, b *lease.Manager, name string) {
		t.Helper()
		l, err := a.Acquire(ctx, name)
		require.NoError(t, err)
		_, err = b.Acquire(ctx, name)
		require.ErrorIs(t, err, lease.ErrLeaseAlreadyHeld)
		require.NoError(t, a.Release(ctx, l))

		l, err = b.Acquire(ctx, name)
		require.NoError(t, err)
		_, err = a.Acquire(ctx, name)
		require.ErrorIs(t, err, lease.ErrLeaseAlreadyHeld)
		require.NoError(t, b.Release(ctx, l))
	}

	t.Run("v1 and dual exclude each other", func(t *testing.T) {
		requireExclusive(t,
			newLeaseManagerNoGC(store, lease.ModeV1, "holder-compat-v1"),
			newLeaseManagerNoGC(store, lease.ModeDual, "holder-compat-dual"),
			"compat/v1-dual",
		)
	})

	t.Run("dual and v2 exclude each other", func(t *testing.T) {
		requireExclusive(t,
			newLeaseManagerNoGC(store, lease.ModeDual, "holder-compat-dual"),
			newLeaseManagerNoGC(store, lease.ModeV2, "holder-compat-v2"),
			"compat/dual-v2",
		)
	})

	t.Run("dual gives up its v2 lease when the v1 lease is held", func(t *testing.T) {
		const name = "compat/dual-partial-v1"
		v1 := newLeaseManagerNoGC(store, lease.ModeV1, "holder-compat-partial-v1")
		dual := newLeaseManagerNoGC(store, lease.ModeDual, "holder-compat-partial-dual")
		v2 := newLeaseManagerNoGC(store, lease.ModeV2, "holder-compat-partial-v2")

		held, err := v1.Acquire(ctx, name)
		require.NoError(t, err)
		_, err = dual.Acquire(ctx, name)
		require.ErrorIs(t, err, lease.ErrLeaseAlreadyHeld)

		// v2 has never seen a record for name, so it can only acquire it if
		// dual deleted the record it created.
		l, err := v2.Acquire(ctx, name)
		require.NoError(t, err, "dual should have released the v2 lease it acquired")
		require.NoError(t, v2.Release(ctx, l))
		require.NoError(t, v1.Release(ctx, held))
	})

	t.Run("dual does not take the v1 lease when the v2 lease is held", func(t *testing.T) {
		const name = "compat/dual-partial-v2"
		v2 := newLeaseManagerNoGC(store, lease.ModeV2, "holder-compat-partial-v2")
		dual := newLeaseManagerNoGC(store, lease.ModeDual, "holder-compat-partial-dual")
		v1 := newLeaseManagerNoGC(store, lease.ModeV1, "holder-compat-partial-v1")

		held, err := v2.Acquire(ctx, name)
		require.NoError(t, err)
		_, err = dual.Acquire(ctx, name)
		require.ErrorIs(t, err, lease.ErrLeaseAlreadyHeld)

		l, err := v1.Acquire(ctx, name)
		require.NoError(t, err)
		require.NoError(t, v1.Release(ctx, l))
		require.NoError(t, v2.Release(ctx, held))
	})

	t.Run("dual Lost fires when its leases expire", func(t *testing.T) {
		const ttl = 50 * time.Millisecond
		dual := newLeaseManagerNoGC(store, lease.ModeDual, "holder-compat-lost", lease.WithInternalMinTTL(ttl))
		l, err := dual.Acquire(ctx, "compat/dual-lost", lease.WithTTL(ttl))
		require.NoError(t, err)
		select {
		case <-l.Lost():
		case <-time.After(ttl + 500*time.Millisecond):
			t.Fatal("Lost() did not close after TTL elapsed")
		}
		require.ErrorIs(t, dual.Release(ctx, l), lease.ErrLeaseLost)
		require.ErrorIs(t, dual.Release(ctx, l), lease.ErrLeaseLost)
	})

	t.Run("v1 garbage collection keeps v2 leases", func(t *testing.T) {
		const name = "compat/v2-survives-v1-gc"
		v2 := newLeaseManagerNoGC(store, lease.ModeV2, "holder-compat-gc-v2")
		held, err := v2.Acquire(ctx, name)
		require.NoError(t, err)

		// A clock far ahead makes v1 consider every lease it can see expired.
		future := time.Now().Add(24 * time.Hour)
		v1 := newLeaseManagerNoGC(store, lease.ModeV1, "holder-compat-gc-v1",
			lease.WithInternalNowFunc(func() time.Time { return future }))
		_, err = v1.RunGarbageCollection(ctx)
		require.NoError(t, err)

		r, err := store.Get(ctx, kv.LeasesV2Section, name)
		require.NoError(t, err)
		require.NoError(t, r.Close())
		_, err = v2.Acquire(ctx, name)
		require.ErrorIs(t, err, lease.ErrLeaseAlreadyHeld)
		require.NoError(t, v2.Release(ctx, held))
	})

	t.Run("v1 and dual managers", func(t *testing.T) {
		runLeasePBT(t, newPrefixedKV(store, "v1-dual/"), func(server int) lease.Mode {
			return []lease.Mode{lease.ModeV1, lease.ModeDual}[server%2]
		})
	})

	t.Run("dual and v2 managers", func(t *testing.T) {
		runLeasePBT(t, newPrefixedKV(store, "dual-v2/"), func(server int) lease.Mode {
			return []lease.Mode{lease.ModeDual, lease.ModeV2}[server%2]
		})
	})
}

// validateLeaseV2Store checks that every v2 record is well formed. Released
// leases are deleted, so only leases left to expire remain.
func validateLeaseV2Store(t *testing.T, store kv.KV) {
	type record struct {
		Holder string        `json:"holder"`
		Token  string        `json:"token"`
		TTL    time.Duration `json:"ttl_ns"`
	}

	ctx, stop := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
	defer stop()

	for key, err := range store.Keys(ctx, kv.LeasesV2Section, kv.ListOptions{}) {
		require.NoError(t, err)

		r, err := store.Get(ctx, kv.LeasesV2Section, key)
		require.NoError(t, err)
		data, err := io.ReadAll(r)
		require.NoError(t, r.Close())
		require.NoError(t, err)

		var rec record
		require.NoError(t, json.Unmarshal(data, &rec), "lease %q", key)
		require.NotEmpty(t, rec.Holder, "lease %q", key)
		require.NotEmpty(t, rec.Token, "lease %q", key)
		require.Positive(t, rec.TTL, "lease %q", key)
		require.LessOrEqual(t, rec.TTL, 10*time.Minute, "lease %q", key)
	}
}

// prefixedKV confines a kv.KV to keys starting with prefix, so suites sharing
// a store cannot see each other's keys, including when listing a section.
type prefixedKV struct {
	kv.KV
	prefix string
}

func newPrefixedKV(store kv.KV, prefix string) *prefixedKV {
	return &prefixedKV{KV: store, prefix: prefix}
}

func (p *prefixedKV) Keys(ctx context.Context, section string, opt kv.ListOptions) iter.Seq2[string, error] {
	inner := opt
	inner.StartKey = p.prefix + opt.StartKey
	if opt.EndKey == "" {
		inner.EndKey = kv.PrefixRangeEnd(p.prefix)
	} else {
		inner.EndKey = p.prefix + opt.EndKey
	}
	return func(yield func(string, error) bool) {
		for key, err := range p.KV.Keys(ctx, section, inner) {
			if err != nil {
				yield("", err)
				return
			}
			if !yield(strings.TrimPrefix(key, p.prefix), nil) {
				return
			}
		}
	}
}

func (p *prefixedKV) Get(ctx context.Context, section, key string) (io.ReadCloser, error) {
	return p.KV.Get(ctx, section, p.prefix+key)
}

func (p *prefixedKV) BatchGet(ctx context.Context, section string, keys []string) iter.Seq2[kv.KeyValue, error] {
	return func(yield func(kv.KeyValue, error) bool) {
		for item, err := range p.KV.BatchGet(ctx, section, p.prefixAll(keys)) {
			if err != nil {
				yield(kv.KeyValue{}, err)
				return
			}
			item.Key = strings.TrimPrefix(item.Key, p.prefix)
			if !yield(item, nil) {
				return
			}
		}
	}
}

func (p *prefixedKV) Save(ctx context.Context, section, key string) (io.WriteCloser, error) {
	return p.KV.Save(ctx, section, p.prefix+key)
}

func (p *prefixedKV) Delete(ctx context.Context, section, key string) error {
	return p.KV.Delete(ctx, section, p.prefix+key)
}

func (p *prefixedKV) BatchDelete(ctx context.Context, section string, keys []string) error {
	return p.KV.BatchDelete(ctx, section, p.prefixAll(keys))
}

func (p *prefixedKV) Batch(ctx context.Context, section string, ops []kv.BatchOp) error {
	prefixed := make([]kv.BatchOp, len(ops))
	for i, op := range ops {
		op.Key = p.prefix + op.Key
		prefixed[i] = op
	}
	return p.KV.Batch(ctx, section, prefixed)
}

func (p *prefixedKV) prefixAll(keys []string) []string {
	prefixed := make([]string, len(keys))
	for i, key := range keys {
		prefixed[i] = p.prefix + key
	}
	return prefixed
}
