package provisioning

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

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

// testTimeout bounds every wait so a broken Run fails the test instead of hanging the suite.
const testTimeout = 10 * time.Second

// receive waits for a value on ch. It fails if Run returns first (when done is
// non-nil) or the deadline passes.
func receive[T any](t *testing.T, ch <-chan T, done <-chan error) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case err := <-done:
		t.Fatalf("Run returned before the expected event: %v", err)
	case <-time.After(testTimeout):
		t.Fatal("timed out waiting for the expected event")
	}
	var zero T
	return zero
}

func waitForRun(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(testTimeout):
		t.Fatal("timed out waiting for Run to return")
		return nil
	}
}

// requireLoopbackConfig checks that got carries the published loopback config.
func requireLoopbackConfig(t *testing.T, want, got *clientrest.Config, msgAndArgs ...any) {
	t.Helper()
	require.NotNil(t, got, msgAndArgs...)
	require.Equal(t, want.Host, got.Host, msgAndArgs...)
	require.Equal(t, want.BearerToken, got.BearerToken, msgAndArgs...)
}

func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}
