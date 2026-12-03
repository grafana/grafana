package lease

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/grafana/grafana/pkg/storage/unified/resource/kv"
)

// Mode selects the lease implementation used by a Manager.
type Mode string

const (
	// ModeV1 stores each lease as a chain of generation keys whose expiry is a
	// wall-clock timestamp. It relies on hosts' clocks agreeing.
	ModeV1 Mode = "v1"

	// ModeDual acquires every lease through both implementations, so managers
	// in different modes can share a store while it is migrated: v1 and dual
	// managers exclude each other through v1, and dual and v2 managers through
	// v2. v1 and v2 managers must never share a store.
	ModeDual Mode = "dual"

	// ModeV2 stores each lease as a single key changed with compare-and-swap.
	// A holder is considered gone once its record has stayed unchanged for
	// longer than its TTL, measured with the observer's monotonic clock, so it
	// does not rely on hosts' clocks agreeing.
	ModeV2 Mode = "v2"
)

// ParseMode returns the Mode named by s. An empty string selects ModeV1.
func ParseMode(s string) (Mode, error) {
	switch mode := Mode(s); mode {
	case "":
		return ModeV1, nil
	case ModeV1, ModeDual, ModeV2:
		return mode, nil
	default:
		return "", fmt.Errorf("invalid lease mode %q: must be one of %q, %q or %q", s, ModeV1, ModeDual, ModeV2)
	}
}

// releaseDualTimeout bounds releasing the v2 half of a dual acquisition whose
// v1 half failed.
const releaseDualTimeout = 5 * time.Second

// Manager acquires and releases leases backed by a KV store.
type Manager struct {
	mode Mode
	v1   *v1Manager
	v2   *v2Manager
	log  logging.Logger
}

// Lease is a lease acquired through a Manager.
type Lease struct {
	v1   *v1Lease
	v2   *v2Lease
	lost <-chan struct{}

	// Only used in dual mode, so a Release that failed for one implementation
	// can be retried without releasing the other twice.
	mu     sync.Mutex
	v1Done bool
	v2Done bool
}

// Lost returns a channel that is closed when this lease ends: when its TTL
// elapses without auto-renewal, when Release is called, or when an
// auto-renewal finds that another holder has acquired the lease. In dual mode
// it is closed as soon as either implementation's lease ends.
// Calling Lost multiple times returns the same channel; the channel is
// closed at most once. Safe to call from any goroutine.
func (l *Lease) Lost() <-chan struct{} {
	return l.lost
}

type managerConfig struct {
	mode         Mode
	minTTL       time.Duration
	maxClockSkew time.Duration
	now          func() time.Time
	gcDisabled   bool
}

// ManagerOption configures a lease Manager.
type ManagerOption func(*managerConfig)

// WithMode selects the lease implementation. The default is ModeV1. Use
// ParseMode to validate configured values: NewManager panics on an unknown
// mode.
func WithMode(mode Mode) ManagerOption {
	return func(c *managerConfig) {
		c.mode = mode
	}
}

// WithInternalMinTTL overrides the minimum TTL accepted by a Manager and
// disables v1's clock-skew compensation. This is intended only for tests that
// need short lease durations.
func WithInternalMinTTL(d time.Duration) ManagerOption {
	return func(c *managerConfig) {
		c.minTTL = d
		c.maxClockSkew = 0
	}
}

// WithInternalNowFunc overrides the clock used by v1 leases. This is intended
// only for tests that need to control lease timestamps. v2 leases only use
// durations measured with the monotonic clock.
func WithInternalNowFunc(now func() time.Time) ManagerOption {
	return func(c *managerConfig) {
		if now == nil {
			now = time.Now
		}
		c.now = now
	}
}

// WithGarbageCollectionDisabled allows the caller to opt-out of the automated
// garbage collection of v1 leases that were released or expired longer than a
// grace period. v2 leases are deleted when released and need no garbage
// collection.
func WithGarbageCollectionDisabled(c *managerConfig) {
	c.gcDisabled = true
}

// NewManager returns a Manager that uses store for persistence and identifies
// itself as holder.
func NewManager(store kv.KV, holder string, component string, reg prometheus.Registerer, opts ...ManagerOption) *Manager {
	cfg := managerConfig{
		mode:         ModeV1,
		minTTL:       defaultMinTTL,
		maxClockSkew: defaultMaxClockSkew,
		now:          time.Now,
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	mode, err := ParseMode(string(cfg.mode))
	if err != nil {
		panic(err)
	}
	cfg.mode = mode

	log := logging.DefaultLogger.With("logger", "lease-manager")
	m := &Manager{mode: cfg.mode, log: log}
	if cfg.mode != ModeV2 {
		m.v1 = newV1Manager(store, holder, log, newMetrics(reg, component, implementationV1), cfg)
	}
	if cfg.mode != ModeV1 {
		m.v2 = newV2Manager(store, holder, log.With("implementation", implementationV2), newMetrics(reg, component, implementationV2), cfg)
	}
	return m
}

// Mode returns the lease implementation used by the Manager.
func (m *Manager) Mode() Mode {
	return m.mode
}

// Metrics returns the metrics of the v1 implementation, or of v2 when the
// Manager only uses v2. Exposed primarily for tests that want to inspect
// specific collectors after exercising the Manager.
func (m *Manager) Metrics() *Metrics {
	if m.v1 != nil {
		return m.v1.metrics
	}
	return m.v2.metrics
}

// Acquire grabs the lease for `name` on behalf of the manager's holder. On
// success it returns a *Lease handle that must be passed to Release.
//
// On failure, Acquire returns an error. ErrLeaseAlreadyHeld indicates that
// an unexpired lease for name is currently owned by some holder (including
// possibly the caller).
func (m *Manager) Acquire(ctx context.Context, name string, opts ...AcquireOption) (*Lease, error) {
	switch m.mode {
	case ModeV1:
		l, err := m.v1.Acquire(ctx, name, opts...)
		if err != nil {
			return nil, err
		}
		return &Lease{v1: l, lost: l.Lost()}, nil

	case ModeV2:
		l, err := m.v2.Acquire(ctx, name, opts...)
		if err != nil {
			return nil, err
		}
		return &Lease{v2: l, lost: l.Lost()}, nil

	default:
		// v2 goes first so it sees the current record even when v1 refuses:
		// v2 only takes over records it has watched stay unchanged, while v1
		// needs no history.
		l2, err := m.v2.Acquire(ctx, name, opts...)
		if err != nil {
			return nil, err
		}
		l1, err := m.v1.Acquire(ctx, name, opts...)
		if err != nil {
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseDualTimeout)
			defer cancel()
			if releaseErr := m.v2.Release(releaseCtx, l2); releaseErr != nil {
				m.log.Warn("failed to release v2 lease after failing to acquire v1 lease", "lease", name, "err", releaseErr)
			}
			return nil, err
		}
		lost := make(chan struct{})
		l := &Lease{v1: l1, v2: l2, lost: lost}
		go m.watchDual(l, lost)
		return l, nil
	}
}

// Release releases lease. It is not idempotent: releasing a lease that has
// already been released — or one that has expired — returns ErrLeaseLost.
func (m *Manager) Release(ctx context.Context, lease *Lease) error {
	switch {
	case lease.v2 == nil:
		return m.v1.Release(ctx, lease.v1)
	case lease.v1 == nil:
		return m.v2.Release(ctx, lease.v2)
	}

	lease.mu.Lock()
	defer lease.mu.Unlock()
	if lease.v1Done && lease.v2Done {
		return fmt.Errorf("releasing: %w", ErrLeaseLost)
	}

	// Release in the reverse order of Acquire.
	var errs []error
	if !lease.v1Done {
		err := m.v1.Release(ctx, lease.v1)
		lease.v1Done = err == nil || errors.Is(err, ErrLeaseLost)
		errs = append(errs, err)
	}
	if !lease.v2Done {
		err := m.v2.Release(ctx, lease.v2)
		lease.v2Done = err == nil || errors.Is(err, ErrLeaseLost)
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// Stop stops the garbage collection goroutine. Blocks until garbage collection
// stops running.
func (m *Manager) Stop() {
	if m.v1 != nil {
		m.v1.Stop()
	}
}

// RunGarbageCollection runs one v1 garbage collection attempt synchronously.
// Used for testing.
func (m *Manager) RunGarbageCollection(ctx context.Context) (int, error) {
	if m.v1 == nil {
		return 0, nil
	}
	return m.v1.RunGarbageCollection(ctx)
}

// watchDual closes lost as soon as either half of a dual lease ends, then
// releases the other half. Callers may treat Lost as the end of the lease and
// never call Release, and a half that kept renewing would then stop everyone
// from acquiring the lease.
func (m *Manager) watchDual(l *Lease, lost chan struct{}) {
	select {
	case <-l.v1.Lost():
	case <-l.v2.Lost():
	}
	close(lost)

	l.mu.Lock()
	defer l.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), releaseDualTimeout)
	defer cancel()
	// A half whose Lost is closed but that is not done ended on its own; its
	// Release is left to the caller so it reports ErrLeaseLost.
	if !l.v1Done && !isClosed(l.v1.Lost()) {
		err := m.v1.Release(ctx, l.v1)
		l.v1Done = err == nil || errors.Is(err, ErrLeaseLost)
		if err != nil {
			m.log.Warn("failed to release v1 lease after losing v2 lease", "err", err)
		}
	}
	if !l.v2Done && !isClosed(l.v2.Lost()) {
		err := m.v2.Release(ctx, l.v2)
		l.v2Done = err == nil || errors.Is(err, ErrLeaseLost)
		if err != nil {
			m.log.Warn("failed to release v2 lease after losing v1 lease", "err", err)
		}
	}
}

func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}
