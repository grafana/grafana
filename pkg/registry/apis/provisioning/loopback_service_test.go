package provisioning

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/grafana/dskit/services"
	"github.com/stretchr/testify/require"
	clientrest "k8s.io/client-go/rest"
)

func TestLoopbackService_Run(t *testing.T) {
	t.Run("a run failure fails the service", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			builder := &APIBuilder{loopbackReady: make(chan struct{})}
			builder.publishLoopbackConfig(&clientrest.Config{})
			errRun := errors.New("run failed")
			svc := newLoopbackService("test", builder, func(context.Context, *clientrest.Config) error {
				return errRun
			})

			require.ErrorIs(t, svc.Run(t.Context()), errRun)
			require.Equal(t, services.Failed, svc.State())
		})
	})

	t.Run("calls onStop when stopped before the API is served", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			builder := &APIBuilder{loopbackReady: make(chan struct{})}
			ran := false
			svc := newLoopbackService("test", builder, func(context.Context, *clientrest.Config) error {
				ran = true
				return nil
			})
			stopped := make(chan struct{})
			svc.onStop = func() { close(stopped) }

			runErr := make(chan error, 1)
			go func() { runErr <- svc.Run(t.Context()) }()
			synctest.Wait()

			svc.StopAsync()
			require.NoError(t, <-runErr)
			require.True(t, isClosed(stopped))
			require.False(t, ran, "run must not be called before the API is served")
		})
	})

	t.Run("a cancellation that is not a shutdown fails the service", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			builder := &APIBuilder{loopbackReady: make(chan struct{})}
			builder.publishLoopbackConfig(&clientrest.Config{})
			svc := newLoopbackService("test", builder, func(context.Context, *clientrest.Config) error {
				return context.Canceled
			})

			require.ErrorIs(t, svc.Run(t.Context()), context.Canceled)
			require.Equal(t, services.Failed, svc.State())
		})
	})
}
