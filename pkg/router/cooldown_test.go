package router

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

// These tests assert on Until directly rather than a before/after predicate,
// because Until is exactly what aggregateTarget.run resets its timer to -- so
// pinning the returned duration pins the real poll schedule.

func TestCooldown_SteadyStateWhenHealthy(t *testing.T) {
	now := time.Unix(0, 0)
	c := newCooldown(30*time.Second, 5*time.Second, 5*time.Minute)

	require.LessOrEqual(t, c.Until(now), time.Duration(0), "a fresh cooldown must allow an attempt immediately")

	c.OnSuccess(now)
	require.Equal(t, 30*time.Second, c.Until(now))
	require.Equal(t, 29*time.Second, c.Until(now.Add(time.Second)))
	require.Equal(t, time.Duration(0), c.Until(now.Add(30*time.Second)))
}

func TestCooldown_BacksOffOnFailureAndCapsAtMax(t *testing.T) {
	now := time.Unix(0, 0)
	c := newCooldown(30*time.Second, 5*time.Second, 20*time.Second)

	c.OnFailure(now)
	require.Equal(t, 5*time.Second, c.Until(now), "1st failure waits min, not the steady interval")

	now = now.Add(5 * time.Second)
	c.OnFailure(now)
	require.Equal(t, 10*time.Second, c.Until(now), "2nd consecutive failure doubles")

	now = now.Add(10 * time.Second)
	c.OnFailure(now)
	require.Equal(t, 20*time.Second, c.Until(now), "3rd would double to 40s, capped at max")

	now = now.Add(20 * time.Second)
	c.OnFailure(now)
	require.Equal(t, 20*time.Second, c.Until(now), "stays capped, never exceeds max")
}

func TestCooldown_SuccessResetsToSteadyInterval(t *testing.T) {
	now := time.Unix(0, 0)
	c := newCooldown(30*time.Second, 5*time.Second, 5*time.Minute)

	c.OnFailure(now)
	c.OnFailure(now.Add(5 * time.Second))
	now = now.Add(5 * time.Second)

	c.OnSuccess(now)
	require.Equal(t, 30*time.Second, c.Until(now))
}

type slowFailingFetcher struct {
	delay    time.Duration
	attempts atomic.Int64
}

func (f *slowFailingFetcher) Fetch(ctx context.Context) ([]Backend, int, error) {
	f.attempts.Add(1)
	select {
	case <-time.After(f.delay):
	case <-ctx.Done():
	}
	return nil, 0, errors.New("timed out")
}

// A fetch that fails after its timeout must still wait out the whole backoff:
// the cooldown counts from the failure, not from the start of the poll.
func TestPolledSource_BackoffStartsAfterSlowFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fetcher := &slowFailingFetcher{delay: 10 * time.Second}
		source := &PolledSource{source: "slow", fetcher: fetcher, cooldown: newCooldown(time.Minute, 5*time.Second, time.Minute)}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go source.run(ctx, make(chan struct{}, 1))

		time.Sleep(10*time.Second + time.Second)
		require.EqualValues(t, 1, fetcher.attempts.Load())
		time.Sleep(3 * time.Second) // 4s after the failure, inside the 5s backoff
		require.EqualValues(t, 1, fetcher.attempts.Load(), "must not retry before the backoff has passed")
		time.Sleep(2 * time.Second)
		require.EqualValues(t, 2, fetcher.attempts.Load())
	})
}

type slowFetcher struct {
	delay    time.Duration
	attempts atomic.Int64
}

func (f *slowFetcher) Fetch(ctx context.Context) ([]Backend, int, error) {
	f.attempts.Add(1)
	select {
	case <-time.After(f.delay):
	case <-ctx.Done():
	}
	return nil, 0, nil
}

// A successful fetch slower than the interval must still wait a whole
// interval before the next poll: the interval counts from when it returns.
func TestPolledSource_IntervalStartsAfterSlowSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fetcher := &slowFetcher{delay: 10 * time.Second}
		source := &PolledSource{source: "slow", fetcher: fetcher, cooldown: newCooldown(5*time.Second, time.Second, time.Minute)}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go source.run(ctx, make(chan struct{}, 1))

		time.Sleep(10*time.Second + time.Second)
		require.EqualValues(t, 1, fetcher.attempts.Load())
		time.Sleep(3 * time.Second) // 4s after the success, inside the 5s interval
		require.EqualValues(t, 1, fetcher.attempts.Load(), "must not poll again before the interval has passed")
		time.Sleep(2 * time.Second)
		require.EqualValues(t, 2, fetcher.attempts.Load())
	})
}

func TestCooldownJitterStaysWithinItsFractionAndVaries(t *testing.T) {
	c := newCooldown(100*time.Second, 10*time.Second, time.Minute).withJitter(0.1)
	now := time.Now()
	seen := map[time.Duration]bool{}
	for range 200 {
		c.OnSuccess(now)
		d := c.Until(now)
		require.GreaterOrEqual(t, d, 90*time.Second)
		require.LessOrEqual(t, d, 110*time.Second)
		seen[d] = true
	}
	require.Greater(t, len(seen), 50, "polls are spread, not synchronized")

	c.OnFailure(now)
	require.InDelta(t, float64(10*time.Second), float64(c.Until(now)), float64(time.Second))
}
