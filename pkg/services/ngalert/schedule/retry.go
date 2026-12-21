package schedule

import (
	"github.com/cenkalti/backoff/v7"
)

func retryOptions(cfg RetryConfig) []backoff.RetryOption {
	b := backoff.NewExponentialBackOff()
	b.InitialInterval = cfg.InitialRetryDelay
	b.MaxInterval = cfg.MaxRetryDelay
	b.RandomizationFactor = cfg.RandomizationFactor

	// MaxAttempts is the only limit: the evaluation loops decide on the last
	// attempt by counting, so an elapsed-time limit would stop retrying before
	// the attempt that applies the final state.
	return []backoff.RetryOption{
		backoff.WithBackOff(b),
		backoff.WithMaxTries(uint(max(cfg.MaxAttempts, 1))),
		backoff.WithMaxElapsedTime(0),
	}
}
