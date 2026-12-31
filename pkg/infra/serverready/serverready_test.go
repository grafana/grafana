package serverready

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"
)

func TestWaitForReadiness(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := ProvideService()
		result := make(chan error, 2)
		for range 2 {
			go func() { result <- s.Wait(t.Context()) }()
		}
		synctest.Wait()
		require.Empty(t, result)

		s.SetReady()
		s.SetReady()
		require.NoError(t, <-result)
		require.NoError(t, <-result)
		require.NoError(t, s.Wait(t.Context()))
	})
}

func TestWaitCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := ProvideService()
		ctx, cancel := context.WithCancel(t.Context())
		result := make(chan error, 1)
		go func() { result <- s.Wait(ctx) }()
		synctest.Wait()
		require.Empty(t, result)

		cancel()
		require.ErrorIs(t, <-result, context.Canceled)
		s.SetReady()
		require.ErrorIs(t, s.Wait(ctx), context.Canceled)
	})
}
