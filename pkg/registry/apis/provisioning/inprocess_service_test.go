package provisioning

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/grafana/dskit/services"
	"github.com/stretchr/testify/require"
	clientrest "k8s.io/client-go/rest"

	"github.com/grafana/grafana/pkg/operators/inprocess"
	"github.com/grafana/grafana/pkg/operators/runner"
)

func TestInprocessService_Run(t *testing.T) {
	t.Run("a controller failure fails the service", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			builder := &APIBuilder{loopbackReady: make(chan struct{})}
			builder.publishLoopbackConfig(&clientrest.Config{})
			errController := errors.New("controller failed")
			svc := newInprocessService("test", builder, inprocess.Deps{}, true, func(context.Context, *runner.Runtime, *clientrest.Config) error {
				return errController
			})

			require.ErrorIs(t, svc.Run(t.Context()), errController)
			require.Equal(t, services.Failed, svc.State())
		})
	})

	t.Run("calls OnStop when stopped before the API is served", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			builder := &APIBuilder{loopbackReady: make(chan struct{})}
			stopped := make(chan struct{})
			svc := newInprocessService("test", builder, inprocess.Deps{OnStop: func() { close(stopped) }}, true, func(context.Context, *runner.Runtime, *clientrest.Config) error {
				t.Error("run must not be called before the API is served")
				return nil
			})

			runErr := make(chan error, 1)
			go func() { runErr <- svc.Run(t.Context()) }()
			synctest.Wait()

			svc.StopAsync()
			require.NoError(t, <-runErr)
			require.True(t, isClosed(stopped))
		})
	})

	t.Run("a cancellation that is not a shutdown fails the service", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			builder := &APIBuilder{loopbackReady: make(chan struct{})}
			builder.publishLoopbackConfig(&clientrest.Config{})
			svc := newInprocessService("test", builder, inprocess.Deps{}, true, func(context.Context, *runner.Runtime, *clientrest.Config) error {
				return context.Canceled
			})

			require.ErrorIs(t, svc.Run(t.Context()), context.Canceled)
			require.Equal(t, services.Failed, svc.State())
		})
	})
}

// requireLoopbackConfig checks that got is a copy of the published loopback
// config, which the in-process host hands out instead of the original.
func requireLoopbackConfig(t *testing.T, want, got *clientrest.Config, msgAndArgs ...any) {
	t.Helper()
	require.NotNil(t, got, msgAndArgs...)
	require.Equal(t, want.Host, got.Host, msgAndArgs...)
	require.Equal(t, want.BearerToken, got.BearerToken, msgAndArgs...)
}
