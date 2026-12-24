package schedule

import (
	"github.com/cenkalti/backoff/v7"
)

func retryOptions(cfg RetryConfig) []backoff.RetryOption {
	var b backoff.BackOff = &backoff.ZeroBackOff{}
	if cfg.InitialRetryDelay > 0 {
		exp := backoff.NewExponentialBackOff()
		exp.InitialInterval = cfg.InitialRetryDelay
		exp.MaxInterval = cfg.MaxRetryDelay
		if exp.MaxInterval <= 0 {
			exp.MaxInterval = cfg.InitialRetryDelay
		}
		exp.RandomizationFactor = cfg.RandomizationFactor
		b = exp
	}

	// MaxAttempts is the only limit: the evaluation loops decide on the last
	// attempt by counting, so an elapsed-time limit would stop retrying before
	// the attempt that applies the final state.
	return []backoff.RetryOption{
		backoff.WithBackOff(b),
		backoff.WithMaxTries(uint(max(cfg.MaxAttempts, 1))),
		backoff.WithMaxElapsedTime(0),
	}
}
