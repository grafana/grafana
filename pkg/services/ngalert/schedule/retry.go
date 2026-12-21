package schedule

import (
	"github.com/cenkalti/backoff/v7"
)

func retryOptions(cfg RetryConfig) []backoff.RetryOption {
	b := backoff.NewExponentialBackOff()
	b.InitialInterval = cfg.InitialRetryDelay
	b.MaxInterval = cfg.MaxRetryDelay
	b.RandomizationFactor = cfg.RandomizationFactor

	return []backoff.RetryOption{
		backoff.WithBackOff(b),
		backoff.WithMaxTries(uint(max(cfg.MaxAttempts, 1))),
	}
}
