package schedule

import (
	"time"

	"github.com/cenkalti/backoff/v7"
)

const retryStop = backoff.Stop

type exponentialBackoffRetryer struct {
	backoff    *backoff.ExponentialBackOff
	maxRetries int64
	retries    int64
}

func newExponentialBackoffRetryer(
	maxRetries int64,
	initialRetryDelay time.Duration,
	maxRetryDelay time.Duration,
	randomizationFactor float64,
) *exponentialBackoffRetryer {
	b := backoff.NewExponentialBackOff()
	b.MaxInterval = maxRetryDelay
	b.InitialInterval = initialRetryDelay
	b.RandomizationFactor = randomizationFactor
	b.Reset()

	return &exponentialBackoffRetryer{
		backoff:    b,
		maxRetries: maxRetries,
	}
}

func (r *exponentialBackoffRetryer) NextAttemptIn() time.Duration {
	if r.retries >= r.maxRetries {
		return retryStop
	}
	r.retries++
	return r.backoff.NextBackOff()
}
