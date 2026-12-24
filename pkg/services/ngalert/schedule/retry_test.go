package schedule

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cenkalti/backoff/v7"
	"github.com/stretchr/testify/require"
)

func TestRetryOptions_MaxAttempts(t *testing.T) {
	errFailed := errors.New("failed")

	for _, tc := range []struct {
		name         string
		maxAttempts  int64
		wantAttempts int
	}{
		{name: "zero runs once", maxAttempts: 0, wantAttempts: 1},
		{name: "one runs once", maxAttempts: 1, wantAttempts: 1},
		{name: "five runs five times", maxAttempts: 5, wantAttempts: 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := RetryConfig{
				MaxAttempts:       tc.maxAttempts,
				InitialRetryDelay: time.Millisecond,
				MaxRetryDelay:     time.Millisecond,
			}

			attempts := 0
			_, err := backoff.Retry(context.Background(), func() (struct{}, error) {
				attempts++
				return struct{}{}, errFailed
			}, retryOptions(cfg)...)

			require.ErrorIs(t, err, backoff.ErrExhausted)
			require.ErrorIs(t, err, errFailed)
			require.Equal(t, tc.wantAttempts, attempts)
		})
	}
}

func TestRetryOptions_DelaysWithinBounds(t *testing.T) {
	initialDelay := 2 * time.Millisecond
	maxDelay := 10 * time.Millisecond
	cfg := RetryConfig{
		MaxAttempts:       6,
		InitialRetryDelay: initialDelay,
		MaxRetryDelay:     maxDelay,
	}

	var delays []time.Duration
	opts := append(retryOptions(cfg), backoff.WithNotify(func(_ error, d time.Duration) {
		delays = append(delays, d)
	}))
	_, err := backoff.Retry(context.Background(), func() (struct{}, error) {
		return struct{}{}, errors.New("failed")
	}, opts...)

	require.ErrorIs(t, err, backoff.ErrExhausted)
	require.Len(t, delays, int(cfg.MaxAttempts)-1)
	for _, d := range delays {
		require.GreaterOrEqual(t, d, initialDelay)
		require.LessOrEqual(t, d, maxDelay)
	}
}

func TestRetryOptions_NoElapsedTimeLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := RetryConfig{
			MaxAttempts:       3,
			InitialRetryDelay: time.Second,
			MaxRetryDelay:     time.Second,
		}

		attempts := 0
		_, err := backoff.Retry(context.Background(), func() (struct{}, error) {
			attempts++
			time.Sleep(10 * time.Minute)
			return struct{}{}, errors.New("failed")
		}, retryOptions(cfg)...)

		require.ErrorIs(t, err, backoff.ErrExhausted)
		require.Equal(t, int(cfg.MaxAttempts), attempts)
	})
}

func TestRetryOptions_ZeroInitialDelayRetriesImmediately(t *testing.T) {
	cfg := RetryConfig{MaxAttempts: 3, MaxRetryDelay: time.Second}

	var delays []time.Duration
	opts := append(retryOptions(cfg), backoff.WithNotify(func(_ error, d time.Duration) {
		delays = append(delays, d)
	}))
	_, err := backoff.Retry(context.Background(), func() (struct{}, error) {
		return struct{}{}, errors.New("failed")
	}, opts...)

	require.ErrorIs(t, err, backoff.ErrExhausted)
	require.Equal(t, []time.Duration{0, 0}, delays)
}

func TestRetryOptions_ZeroMaxDelayKeepsInitialDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := RetryConfig{MaxAttempts: 4, InitialRetryDelay: time.Second}

		var delays []time.Duration
		opts := append(retryOptions(cfg), backoff.WithNotify(func(_ error, d time.Duration) {
			delays = append(delays, d)
		}))
		_, err := backoff.Retry(context.Background(), func() (struct{}, error) {
			return struct{}{}, errors.New("failed")
		}, opts...)

		require.ErrorIs(t, err, backoff.ErrExhausted)
		require.Equal(t, []time.Duration{time.Second, time.Second, time.Second}, delays)
	})
}
