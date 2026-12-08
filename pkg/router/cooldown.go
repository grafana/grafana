package router

import (
	"crypto/rand"
	"encoding/binary"
	"time"
)

// cooldown paces a background discovery poll: a fixed interval while healthy,
// capped exponential backoff after a failure. It only throttles the poll;
// serving is protected by the per-group circuit breaker.
type cooldown struct {
	steady, min, max time.Duration
	next             time.Time
	current          time.Duration
	// jitter is the fraction of each wait that is randomized, up or down, so
	// pods that start or fail together do not poll or retry together. Zero is
	// exact.
	jitter float64
}

// withJitter randomizes each wait by up to frac of its length either way.
func (c *cooldown) withJitter(frac float64) *cooldown {
	c.jitter = frac
	return c
}

func (c *cooldown) spread(d time.Duration) time.Duration {
	if c.jitter == 0 {
		return d
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return d // the spread is only a courtesy to the targets
	}
	unit := float64(binary.LittleEndian.Uint64(b[:])>>11) / (1 << 53) // uniform in [0, 1)
	return time.Duration(float64(d) * (1 + c.jitter*(2*unit-1)))
}

func newCooldown(steady, min, max time.Duration) *cooldown {
	return &cooldown{steady: steady, min: min, max: max}
}

// Until reports how long until the next poll attempt; zero or negative means
// now. It is the poll loop's only pacing source (see PolledSource.run).
func (c *cooldown) Until(now time.Time) time.Duration {
	return c.next.Sub(now)
}

// OnSuccess resets the poller to its steady-state interval.
func (c *cooldown) OnSuccess(now time.Time) {
	c.current = 0
	c.next = now.Add(c.spread(c.steady))
}

// OnFailure doubles the backoff (starting from min), capped at max, and
// schedules the next allowed attempt accordingly.
func (c *cooldown) OnFailure(now time.Time) {
	switch {
	case c.current == 0:
		c.current = c.min
	case c.current*2 > c.max:
		c.current = c.max
	default:
		c.current *= 2
	}
	c.next = now.Add(c.spread(c.current))
}
