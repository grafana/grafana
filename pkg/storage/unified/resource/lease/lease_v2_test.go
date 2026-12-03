package lease_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/storage/unified/resource/kv"
	"github.com/grafana/grafana/pkg/storage/unified/resource/lease"
)

func newV2Manager(store kv.KV, holder string, opts ...lease.ManagerOption) *lease.Manager {
	opts = append(opts, lease.WithMode(lease.ModeV2))
	return lease.NewManager(store, holder, "test", nil, opts...)
}

func TestParseMode(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  lease.Mode
	}{
		{value: "", want: lease.ModeV1},
		{value: "v1", want: lease.ModeV1},
		{value: "dual", want: lease.ModeDual},
		{value: "v2", want: lease.ModeV2},
	} {
		got, err := lease.ParseMode(tc.value)
		require.NoError(t, err)
		require.Equal(t, tc.want, got)
	}

	for _, value := range []string{"V2", "v3", " v1"} {
		_, err := lease.ParseMode(value)
		require.ErrorContains(t, err, "invalid lease mode")
	}
}

func TestNewManagerRejectsUnknownMode(t *testing.T) {
	require.Panics(t, func() {
		lease.NewManager(newMapKV(), "holder", "test", nil, lease.WithMode("v3"))
	})
}

func TestNewManagerEmptyModeIsV1(t *testing.T) {
	store := newMapKV()
	m := lease.NewManager(store, "holder", "test", nil, lease.WithMode(""), lease.WithGarbageCollectionDisabled)
	require.Equal(t, lease.ModeV1, m.Mode())

	l, err := m.Acquire(t.Context(), "mode/empty")
	require.NoError(t, err)
	defer func() { require.NoError(t, m.Release(t.Context(), l)) }()
	_, err = store.Get(t.Context(), kv.LeasesV2Section, "mode/empty")
	require.ErrorIs(t, err, kv.ErrNotFound, "an empty mode must not acquire v2 leases")
}

func TestDualReleasesTheOtherHalfWhenOneIsLost(t *testing.T) {
	for _, tc := range []struct {
		name          string
		failing       string
		survivingMode lease.Mode
	}{
		{name: "v2 lost", failing: kv.LeasesV2Section, survivingMode: lease.ModeV1},
		{name: "v1 lost", failing: kv.LeasesSection, survivingMode: lease.ModeV2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const (
					name = "dual/half-lost"
					ttl  = 10 * time.Second
				)
				inner := newMapKV()
				store := &batchHookKV{KV: inner}
				dual := lease.NewManager(store, "holder-dual", "test", nil,
					lease.WithMode(lease.ModeDual), lease.WithGarbageCollectionDisabled)
				l, err := dual.Acquire(t.Context(), name, lease.WithTTL(ttl), lease.WithAutoRenew())
				require.NoError(t, err)

				store.setHook(func(section string, _ []kv.BatchOp) error {
					if section == tc.failing {
						return errors.New("store unavailable")
					}
					return nil
				})
				<-l.Lost()
				synctest.Wait()

				// The surviving half must have been released even though the
				// caller never called Release: a manager using only that
				// implementation, which has never seen the lease, gets it
				// right away.
				other := lease.NewManager(inner, "holder-other", "test", nil,
					lease.WithMode(tc.survivingMode), lease.WithGarbageCollectionDisabled)
				held, err := other.Acquire(t.Context(), name)
				require.NoError(t, err)
				require.NoError(t, other.Release(t.Context(), held))

				store.setHook(nil)
				require.ErrorIs(t, dual.Release(t.Context(), l), lease.ErrLeaseLost)
			})
		})
	}
}

func TestDualModeRegistersMetricsForBothImplementations(t *testing.T) {
	reg := prometheus.NewPedanticRegistry()
	m := lease.NewManager(newMapKV(), "holder", "test", reg, lease.WithMode(lease.ModeDual), lease.WithGarbageCollectionDisabled)
	l, err := m.Acquire(t.Context(), "metrics/dual")
	require.NoError(t, err)
	require.NoError(t, m.Release(t.Context(), l))

	families, err := reg.Gather()
	require.NoError(t, err)
	implementations := map[string]bool{}
	for _, family := range families {
		if family.GetName() != "grafana_lease_manager_acquire_duration_seconds" {
			continue
		}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == "implementation" {
					implementations[label.GetValue()] = true
				}
			}
		}
	}
	require.Equal(t, map[string]bool{"v1": true, "v2": true}, implementations)
}

func TestV2TakeoverRequiresWatchingAnUnchangedRecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const (
			name = "v2/takeover"
			ttl  = 10 * time.Second
		)
		store := newMapKV()
		a := newV2Manager(store, "holder-a")
		b := newV2Manager(store, "holder-b")

		// a never releases its lease, as if its process died.
		abandoned, err := a.Acquire(t.Context(), name, lease.WithTTL(ttl))
		require.NoError(t, err)

		// No matter how old the record is, b cannot tell when it was
		// written, so it has to watch it for a full TTL first.
		time.Sleep(time.Hour)
		_, err = b.Acquire(t.Context(), name)
		require.ErrorIs(t, err, lease.ErrLeaseAlreadyHeld)
		time.Sleep(ttl)
		_, err = b.Acquire(t.Context(), name)
		require.ErrorIs(t, err, lease.ErrLeaseAlreadyHeld, "b must also wait for the observation slack")
		time.Sleep(ttl/10 + time.Millisecond)
		l, err := b.Acquire(t.Context(), name)
		require.NoError(t, err)

		// Releasing the abandoned lease must not delete b's record.
		require.ErrorIs(t, a.Release(t.Context(), abandoned), lease.ErrLeaseLost)
		_, err = a.Acquire(t.Context(), name)
		require.ErrorIs(t, err, lease.ErrLeaseAlreadyHeld)
		require.NoError(t, b.Release(t.Context(), l))
	})
}

func TestV2RenewalsKeepTheLease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const (
			name = "v2/renewals"
			ttl  = 10 * time.Second
		)
		store := newMapKV()
		a := newV2Manager(store, "holder-a")
		b := newV2Manager(store, "holder-b")

		l, err := a.Acquire(t.Context(), name, lease.WithTTL(ttl), lease.WithAutoRenew())
		require.NoError(t, err)
		for range 10 {
			_, err = b.Acquire(t.Context(), name)
			require.ErrorIs(t, err, lease.ErrLeaseAlreadyHeld)
			time.Sleep(ttl)
		}
		select {
		case <-l.Lost():
			t.Fatal("Lost() fired despite auto-renewal")
		default:
		}

		// A released lease can be acquired right away.
		require.NoError(t, a.Release(t.Context(), l))
		l, err = b.Acquire(t.Context(), name)
		require.NoError(t, err)
		require.NoError(t, b.Release(t.Context(), l))
	})
}

func TestV2ReleaseDeletesTheRecord(t *testing.T) {
	store := newMapKV()
	m := newV2Manager(store, "holder")
	l, err := m.Acquire(t.Context(), "v2/release")
	require.NoError(t, err)
	require.NoError(t, m.Release(t.Context(), l))

	_, err = store.Get(t.Context(), kv.LeasesV2Section, "v2/release")
	require.ErrorIs(t, err, kv.ErrNotFound)
	require.ErrorIs(t, m.Release(t.Context(), l), lease.ErrLeaseLost)
}

func TestV2LostAtDeadlineWhenRenewalsFail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const ttl = 10 * time.Second
		store := &batchHookKV{KV: newMapKV()}
		m := newV2Manager(store, "holder")

		start := time.Now()
		l, err := m.Acquire(t.Context(), "v2/failing-renewals", lease.WithTTL(ttl), lease.WithAutoRenew())
		require.NoError(t, err)
		store.setHook(func(string, []kv.BatchOp) error { return errors.New("store unavailable") })

		<-l.Lost()
		require.LessOrEqual(t, time.Since(start), ttl, "Lost() must fire by the deadline")
		require.Equal(t, 1.0, testutil.ToFloat64(m.Metrics().LossesTotal.WithLabelValues("error")))

		store.setHook(nil)
		require.ErrorIs(t, m.Release(t.Context(), l), lease.ErrLeaseLost)
	})
}

func TestV2LostWhenRecordChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const (
			name = "v2/overwritten"
			ttl  = 10 * time.Second
		)
		store := newMapKV()
		m := newV2Manager(store, "holder")
		l, err := m.Acquire(t.Context(), name, lease.WithTTL(ttl), lease.WithAutoRenew())
		require.NoError(t, err)

		w, err := store.Save(t.Context(), kv.LeasesV2Section, name)
		require.NoError(t, err)
		_, err = io.Copy(w, strings.NewReader(`{"holder":"other","token":"other","renewal":0,"ttl_ns":10000000000}`))
		require.NoError(t, err)
		require.NoError(t, w.Close())

		<-l.Lost()
		require.Equal(t, 1.0, testutil.ToFloat64(m.Metrics().LossesTotal.WithLabelValues("lost")))
		require.ErrorIs(t, m.Release(t.Context(), l), lease.ErrLeaseLost)
		_, err = store.Get(t.Context(), kv.LeasesV2Section, name)
		require.NoError(t, err, "Release must not delete another holder's record")
	})
}

func TestV2RenewalWrittenDespiteAnError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const (
			name = "v2/ambiguous-renewal"
			ttl  = 10 * time.Second
		)
		inner := newMapKV()
		store := &batchHookKV{KV: inner}
		m := newV2Manager(store, "holder")
		other := newV2Manager(inner, "other")

		l, err := m.Acquire(t.Context(), name, lease.WithTTL(ttl), lease.WithAutoRenew())
		require.NoError(t, err)

		// The first renewal is written, but the holder is told it failed.
		var failed atomic.Bool
		store.setHook(func(section string, ops []kv.BatchOp) error {
			if failed.CompareAndSwap(false, true) {
				if err := inner.Batch(t.Context(), section, ops); err != nil {
					return err
				}
				return errors.New("timeout after commit")
			}
			return nil
		})

		for range 6 {
			_, err = other.Acquire(t.Context(), name)
			require.ErrorIs(t, err, lease.ErrLeaseAlreadyHeld)
			time.Sleep(ttl / 2)
		}
		require.True(t, failed.Load())
		select {
		case <-l.Lost():
			t.Fatal("Lost() fired although every renewal was written")
		default:
		}

		require.NoError(t, m.Release(t.Context(), l))
		_, err = inner.Get(t.Context(), kv.LeasesV2Section, name)
		require.ErrorIs(t, err, kv.ErrNotFound)
	})
}

func TestV2UndecodableRecordCanBeTakenOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const name = "v2/undecodable"
		store := newMapKV()
		w, err := store.Save(t.Context(), kv.LeasesV2Section, name)
		require.NoError(t, err)
		_, err = io.Copy(w, strings.NewReader("not json"))
		require.NoError(t, err)
		require.NoError(t, w.Close())

		m := newV2Manager(store, "holder")
		_, err = m.Acquire(t.Context(), name)
		require.ErrorIs(t, err, lease.ErrLeaseAlreadyHeld)

		// The holder's TTL is unknown, so the longest one allowed applies.
		time.Sleep(10 * time.Minute)
		_, err = m.Acquire(t.Context(), name)
		require.ErrorIs(t, err, lease.ErrLeaseAlreadyHeld)
		time.Sleep(time.Minute + time.Second)
		l, err := m.Acquire(t.Context(), name)
		require.NoError(t, err)
		require.NoError(t, m.Release(t.Context(), l))
	})
}

// batchHookKV runs a hook before each Batch and fails the Batch with its
// error.
type batchHookKV struct {
	kv.KV
	hook atomic.Pointer[func(section string, ops []kv.BatchOp) error]
}

func (s *batchHookKV) setHook(hook func(section string, ops []kv.BatchOp) error) {
	if hook == nil {
		s.hook.Store(nil)
		return
	}
	s.hook.Store(&hook)
}

func (s *batchHookKV) Batch(ctx context.Context, section string, ops []kv.BatchOp) error {
	if hook := s.hook.Load(); hook != nil {
		if err := (*hook)(section, ops); err != nil {
			return err
		}
	}
	return s.KV.Batch(ctx, section, ops)
}
