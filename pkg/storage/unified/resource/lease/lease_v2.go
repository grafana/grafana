package lease

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/grafana/grafana-app-sdk/logging"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/grafana/grafana/pkg/storage/unified/resource/kv"
)

const (
	// An observer waits an extra 1/v2ObservationSlackDivisor of the holder's
	// TTL before taking over an unchanged record. The slack absorbs
	// differences between hosts' clock rates and the holder's timer firing
	// late; it does not depend on what time the clocks show.
	v2ObservationSlackDivisor = 10

	// maxV2Observations bounds the records a manager remembers to time
	// unchanged leases. Only contended or abandoned leases are remembered, so
	// the limit is only reached under unusual contention.
	maxV2Observations = 10_000
)

// v2Record is the value stored for a v2 lease. Every write changes the bytes
// of the record, which lets observers detect that the holder is alive without
// comparing timestamps written by another host.
type v2Record struct {
	Holder string `json:"holder"`
	// Token is unique to each acquisition, so a record never comes back to a
	// value an observer has already seen once it is deleted and recreated.
	Token string `json:"token"`
	// Renewal changes the record on every renewal.
	Renewal uint64 `json:"renewal"`
	// TTL tells observers how long the record must stay unchanged before its
	// holder is considered gone.
	TTL time.Duration `json:"ttl_ns"`
}

func decodeV2Record(value []byte) (v2Record, error) {
	var r v2Record
	if err := json.Unmarshal(value, &r); err != nil {
		return v2Record{}, fmt.Errorf("decoding lease record: %w", err)
	}
	return r, nil
}

// abandonAfter returns how long value must stay unchanged before its holder
// is considered gone. Records that cannot be decoded or carry an invalid TTL
// use the maximum TTL, so they can still be taken over eventually.
func abandonAfter(value []byte) time.Duration {
	ttl := maxTTL
	if r, err := decodeV2Record(value); err == nil && r.TTL > 0 && r.TTL <= maxTTL {
		ttl = r.TTL
	}
	return ttl + ttl/v2ObservationSlackDivisor
}

// v2Observation is the record last read for a lease and the local monotonic
// time at which it was first read.
type v2Observation struct {
	value []byte
	since time.Time
}

// v2Manager implements leases as a single key per lease, changed with
// compare-and-swap. It never compares timestamps across hosts: a holder's
// lease is valid until its TTL elapses on the holder's monotonic clock,
// counted from before its last write, and other managers only take over a
// lease after watching its record stay unchanged for longer than the TTL on
// their own monotonic clock.
type v2Manager struct {
	store   kv.KV
	holder  string
	minTTL  time.Duration
	log     logging.Logger
	metrics *Metrics

	mu       sync.Mutex
	observed map[string]v2Observation
}

func newV2Manager(store kv.KV, holder string, log logging.Logger, metrics *Metrics, cfg managerConfig) *v2Manager {
	return &v2Manager{
		store:    store,
		holder:   holder,
		minTTL:   cfg.minTTL,
		log:      log,
		metrics:  metrics,
		observed: make(map[string]v2Observation),
	}
}

type v2Lease struct {
	name     string
	lostCh   chan struct{}
	lostOnce sync.Once
	stop     chan struct{}
	stopOnce sync.Once
	done     chan struct{}

	// Written only by the renewal goroutine until done is closed, then only
	// by Release while holding mu.
	mu       sync.Mutex
	record   v2Record
	value    []byte
	deadline time.Time
	released bool
	// unconfirmedSince is when the first renewal attempt that reported an
	// error, and so may have been written anyway, started.
	unconfirmedSince time.Time
}

func (l *v2Lease) Lost() <-chan struct{} {
	return l.lostCh
}

func (l *v2Lease) notifyLoss() {
	l.lostOnce.Do(func() {
		close(l.lostCh)
	})
}

// Acquire grabs the lease for name. See Manager.Acquire.
func (m *v2Manager) Acquire(ctx context.Context, name string, opts ...AcquireOption) (lease *v2Lease, retErr error) {
	start := time.Now()
	ctx, span := tracer.Start(ctx, "lease.v2.Acquire", trace.WithAttributes(
		attribute.String("lease.name", name),
		attribute.String("lease.holder", m.holder),
	))
	var attempts int
	defer func() {
		recordSpanError(span, retErr)
		span.SetAttributes(attribute.Int("attempts", attempts))
		span.End()
		m.metrics.observeAcquireRetries(attempts)
		m.metrics.observeAcquireDuration(time.Since(start), acquireOutcome(retErr))
	}()

	if err := validateLeaseName(name); err != nil {
		return nil, err
	}
	cfg, err := resolveAcquireOptions(m.minTTL, opts)
	if err != nil {
		return nil, err
	}
	token, err := newV2Token()
	if err != nil {
		return nil, err
	}
	record := v2Record{Holder: m.holder, Token: token, TTL: cfg.ttl}
	value, err := json.Marshal(record)
	if err != nil {
		return nil, err
	}

	for ; ; attempts++ {
		if attempts >= maxAcquireAttempts {
			return nil, fmt.Errorf("%w: exhausted retries acquiring %s", ErrLeaseAlreadyHeld, name)
		}

		current, err := m.read(ctx, name)
		var op kv.BatchOp
		switch {
		case errors.Is(err, kv.ErrNotFound):
			op = kv.BatchOp{Mode: kv.BatchOpCreate, Key: name, Value: value}
		case err != nil:
			return nil, fmt.Errorf("acquiring %s: %w", name, err)
		case !m.abandoned(name, current):
			return nil, ErrLeaseAlreadyHeld
		default:
			op = kv.BatchOp{Mode: kv.BatchOpCompareAndSwap, Key: name, Expected: current, Value: value}
		}

		// Counting the TTL from before the write ends the lease no later than
		// an observer, which first reads the record after it is written, can
		// take it over.
		writeStart := time.Now()
		err = m.store.Batch(ctx, kv.LeasesV2Section, []kv.BatchOp{op})
		if errors.Is(err, kv.ErrKeyAlreadyExists) || errors.Is(err, kv.ErrCompareAndSwapFailed) || errors.Is(err, kv.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("acquiring %s: %w", name, err)
		}
		m.forget(name)

		l := &v2Lease{
			name:     name,
			lostCh:   make(chan struct{}),
			stop:     make(chan struct{}),
			done:     make(chan struct{}),
			record:   record,
			value:    value,
			deadline: writeStart.Add(cfg.ttl),
		}
		if cfg.autoRenew {
			go m.autoRenewLoop(l, cfg.ttl)
		} else {
			go m.expiryLoop(l)
		}
		return l, nil
	}
}

// Release deletes the lease's record if it still holds the lease. See
// Manager.Release.
func (m *v2Manager) Release(ctx context.Context, lease *v2Lease) (retErr error) {
	start := time.Now()
	ctx, span := tracer.Start(ctx, "lease.v2.Release", trace.WithAttributes(
		attribute.String("lease.name", lease.name),
		attribute.String("lease.holder", m.holder),
	))
	defer func() {
		recordSpanError(span, retErr)
		span.End()
		m.metrics.observeReleaseDuration(time.Since(start), releaseOutcome(retErr))
	}()

	lease.stopOnce.Do(func() { close(lease.stop) })
	<-lease.done
	defer lease.notifyLoss()

	lease.mu.Lock()
	defer lease.mu.Unlock()
	if lease.released {
		return fmt.Errorf("releasing %s: %w (already released)", lease.name, ErrLeaseLost)
	}

	err := m.deleteIfHeld(ctx, lease.name, lease.value)
	if errors.Is(err, kv.ErrCompareAndSwapFailed) || errors.Is(err, kv.ErrNotFound) {
		// A renewal that reported an error may still have been written. The
		// token proves the record is still this acquisition's.
		current, readErr := m.read(ctx, lease.name)
		switch {
		case readErr == nil && m.ownedBy(current, lease.record.Token):
			err = m.deleteIfHeld(ctx, lease.name, current)
		case readErr != nil && !errors.Is(readErr, kv.ErrNotFound):
			return fmt.Errorf("releasing %s: %w", lease.name, readErr)
		}
	}
	if errors.Is(err, kv.ErrCompareAndSwapFailed) || errors.Is(err, kv.ErrNotFound) {
		lease.released = true
		return fmt.Errorf("releasing %s: %w", lease.name, ErrLeaseLost)
	}
	if err != nil {
		return fmt.Errorf("releasing %s: %w", lease.name, err)
	}

	lease.released = true
	if !time.Now().Before(lease.deadline) {
		// Nobody took the lease over, but its holder could no longer count on
		// holding it.
		return fmt.Errorf("releasing %s: %w (expired)", lease.name, ErrLeaseLost)
	}
	return nil
}

// deleteIfHeld deletes the record for name if it still holds value.
func (m *v2Manager) deleteIfHeld(ctx context.Context, name string, value []byte) error {
	return m.store.Batch(ctx, kv.LeasesV2Section, []kv.BatchOp{
		{Mode: kv.BatchOpCompareAndSwap, Key: name, Expected: value, Value: value},
		{Mode: kv.BatchOpDelete, Key: name},
	})
}

func (m *v2Manager) ownedBy(value []byte, token string) bool {
	r, err := decodeV2Record(value)
	return err == nil && r.Holder == m.holder && r.Token == token
}

func (m *v2Manager) expiryLoop(lease *v2Lease) {
	defer close(lease.done)
	timer := time.NewTimer(time.Until(lease.deadline))
	defer timer.Stop()
	select {
	case <-lease.stop:
	case <-timer.C:
		m.metrics.recordLoss(lossReasonExpired)
		lease.notifyLoss()
	}
}

func (m *v2Manager) autoRenewLoop(lease *v2Lease, ttl time.Duration) {
	defer close(lease.done)
	renewInterval := ttl / 3
	ticker := time.NewTicker(renewInterval)
	defer ticker.Stop()
	// Unlike v1, loss is signaled as soon as the lease expires rather than on
	// the next renewal attempt.
	expiry := time.NewTimer(time.Until(lease.deadline))
	defer expiry.Stop()
	log := m.log.With("lease", lease.name, "holder", m.holder)

	for {
		select {
		case <-lease.stop:
			return
		case <-expiry.C:
			log.Error("lease lost: not renewed before it expired")
			m.metrics.recordLoss(lossReasonError)
			lease.notifyLoss()
			return
		case <-ticker.C:
			err := m.renewOnce(lease, ttl, renewInterval)
			if errors.Is(err, ErrLeaseLost) {
				log.Warn("lease lost to another holder during renewal", "err", err)
				m.metrics.recordLoss(lossReasonLost)
				lease.notifyLoss()
				return
			}
			if err != nil {
				log.Warn("lease renewal failed, will retry", "time_until_expiry", time.Until(lease.deadline), "err", err)
				continue
			}
			m.metrics.recordRenewal()
			expiry.Reset(time.Until(lease.deadline))
		}
	}
}

// renewOnce writes the next renewal of lease's record. It returns
// ErrLeaseLost when the record no longer belongs to this acquisition.
func (m *v2Manager) renewOnce(lease *v2Lease, ttl, renewInterval time.Duration) error {
	// Stop waiting at the deadline, so a slow store cannot delay noticing
	// that the lease expired.
	timeout := min(renewInterval*3/4, time.Until(lease.deadline))
	if timeout <= 0 {
		return errors.New("lease deadline reached before renewal")
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	next := lease.record
	next.Renewal++
	value, err := json.Marshal(next)
	if err != nil {
		return err
	}

	writeStart := time.Now()
	err = m.store.Batch(ctx, kv.LeasesV2Section, []kv.BatchOp{
		{Mode: kv.BatchOpCompareAndSwap, Key: lease.name, Expected: lease.value, Value: value},
	})
	switch {
	case err == nil:
		lease.record, lease.value, lease.deadline = next, value, writeStart.Add(ttl)
		lease.unconfirmedSince = time.Time{}
		return nil

	case errors.Is(err, kv.ErrCompareAndSwapFailed) || errors.Is(err, kv.ErrNotFound):
		// Renewals are deterministic, so if an earlier attempt that reported
		// an error was written after all, the record holds this same value.
		if !lease.unconfirmedSince.IsZero() {
			current, readErr := m.read(ctx, lease.name)
			if readErr != nil && !errors.Is(readErr, kv.ErrNotFound) {
				return readErr
			}
			if readErr == nil && bytes.Equal(current, value) {
				// That attempt started no earlier than the first unconfirmed one.
				lease.record, lease.value, lease.deadline = next, value, lease.unconfirmedSince.Add(ttl)
				lease.unconfirmedSince = time.Time{}
				return nil
			}
		}
		return fmt.Errorf("renewing %s: %w", lease.name, ErrLeaseLost)

	default:
		if lease.unconfirmedSince.IsZero() {
			lease.unconfirmedSince = writeStart
		}
		return fmt.Errorf("renewing %s: %w", lease.name, err)
	}
}

// abandoned reports whether current has stayed unchanged for longer than its
// TTL since this manager first read it. It must be called right after
// reading current.
func (m *v2Manager) abandoned(name string, current []byte) bool {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()

	if obs, ok := m.observed[name]; ok && bytes.Equal(obs.value, current) {
		return now.Sub(obs.since) > abandonAfter(current)
	}

	if _, ok := m.observed[name]; !ok && len(m.observed) >= maxV2Observations {
		// Forgetting a record only delays taking it over, so any entry will
		// do.
		for evicted := range m.observed {
			delete(m.observed, evicted)
			break
		}
	}
	m.observed[name] = v2Observation{value: bytes.Clone(current), since: now}
	return false
}

func (m *v2Manager) forget(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.observed, name)
}

func (m *v2Manager) read(ctx context.Context, name string) ([]byte, error) {
	r, err := m.store.Get(ctx, kv.LeasesV2Section, name)
	if err != nil {
		return nil, err
	}
	return kv.ReadAllAndClose(r)
}

func newV2Token() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generating lease token: %w", err)
	}
	return hex.EncodeToString(b), nil
}
