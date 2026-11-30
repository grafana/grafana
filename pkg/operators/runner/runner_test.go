package runner

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/dskit/services"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/operators/operator"
	"github.com/grafana/grafana/pkg/server"
	"github.com/grafana/grafana/pkg/setting"
)

func testDeps() server.OperatorDependencies {
	return server.OperatorDependencies{
		Config:         setting.NewCfg(),
		Registerer:     prometheus.NewRegistry(),
		HealthNotifier: server.NewHealthNotifier(),
	}
}

func recordingService(name string, events *[]string) services.Service {
	return services.NewIdleService(
		func(context.Context) error { *events = append(*events, "start "+name); return nil },
		func(error) error { *events = append(*events, "stop "+name); return nil },
	)
}

func TestOperatorRun(t *testing.T) {
	t.Run("starts services before Run and stops them in reverse order", func(t *testing.T) {
		var events []string
		deps := testDeps()
		op := operator.Operator{Name: "test", Build: func(rt *operator.Runtime) (*operator.Parts, error) {
			require.NotNil(t, rt.Logger)
			require.Same(t, deps.Config, rt.Cfg)
			return &operator.Parts{
				Services: []services.Service{recordingService("a", &events), recordingService("b", &events)},
				Run: func(ctx context.Context, ready func()) error {
					ready()
					assert.True(t, deps.HealthNotifier.IsReady())
					events = append(events, "run")
					return nil
				},
			}, nil
		}}

		require.NoError(t, Run(context.Background(), op, deps))
		assert.Equal(t, []string{"start a", "start b", "run", "stop b", "stop a"}, events)
		assert.False(t, deps.HealthNotifier.IsReady())
	})

	t.Run("returns Build and Run errors", func(t *testing.T) {
		buildErr := errors.New("build")
		err := Run(context.Background(), operator.Operator{Name: "test", Build: func(*operator.Runtime) (*operator.Parts, error) { return nil, buildErr }}, testDeps())
		require.ErrorIs(t, err, buildErr)

		runErr := errors.New("run")
		err = Run(context.Background(), operator.Operator{Name: "test", Build: func(*operator.Runtime) (*operator.Parts, error) {
			return &operator.Parts{Run: func(context.Context, func()) error { return runErr }}, nil
		}}, testDeps())
		require.ErrorIs(t, err, runErr)
	})

	t.Run("gives up on a stuck Run after the shutdown timeout", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			stuck := make(chan struct{})
			defer close(stuck)
			op := operator.Operator{Name: "test", Build: func(*operator.Runtime) (*operator.Parts, error) {
				return &operator.Parts{
					Run:             func(context.Context, func()) error { <-stuck; return nil },
					ShutdownTimeout: time.Minute,
				}, nil
			}}

			done := make(chan error, 1)
			start := time.Now()
			go func() { done <- Run(ctx, op, testDeps()) }()
			cancel()
			require.NoError(t, <-done)
			assert.Equal(t, time.Minute, time.Since(start))
		})
	})

	t.Run("leaves the subscriber nil when the operator opts out of NATS", func(t *testing.T) {
		err := Run(context.Background(), operator.Operator{Name: "test", NoNATS: true, Build: func(rt *operator.Runtime) (*operator.Parts, error) {
			assert.Nil(t, rt.Subscriber)
			return &operator.Parts{Run: func(context.Context, func()) error { return nil }}, nil
		}}, testDeps())
		require.NoError(t, err)
	})

	t.Run("reports a failed service instead of the cancellation it caused", func(t *testing.T) {
		svcErr := errors.New("subscriber lost")
		fail := make(chan struct{})
		failing := services.NewBasicService(nil, func(ctx context.Context) error {
			select {
			case <-fail:
				return svcErr
			case <-ctx.Done():
				return nil
			}
		}, nil)
		err := Run(context.Background(), operator.Operator{Name: "test", Build: func(*operator.Runtime) (*operator.Parts, error) {
			return &operator.Parts{
				Services: []services.Service{failing},
				Run: func(ctx context.Context, _ func()) error {
					close(fail)
					<-ctx.Done()
					return ctx.Err()
				},
			}, nil
		}}, testDeps())
		require.ErrorIs(t, err, svcErr)
		require.NotErrorIs(t, err, context.Canceled)
	})

	t.Run("reports a failed service stop on shutdown instead of the cancellation", func(t *testing.T) {
		stopErr := errors.New("flush failed")
		ctx, cancel := context.WithCancel(context.Background())
		failingStop := services.NewIdleService(nil, func(error) error { return stopErr })
		err := Run(ctx, operator.Operator{Name: "test", Build: func(*operator.Runtime) (*operator.Parts, error) {
			return &operator.Parts{
				Services: []services.Service{failingStop},
				Run: func(ctx context.Context, _ func()) error {
					cancel()
					<-ctx.Done()
					return ctx.Err()
				},
			}, nil
		}}, testDeps())
		require.ErrorIs(t, err, stopErr)
		require.NotErrorIs(t, err, context.Canceled)
	})

	t.Run("keeps a Run error alongside a failed service stop", func(t *testing.T) {
		runErr, stopErr := errors.New("run"), errors.New("flush failed")
		failingStop := services.NewIdleService(nil, func(error) error { return stopErr })
		err := Run(context.Background(), operator.Operator{Name: "test", Build: func(*operator.Runtime) (*operator.Parts, error) {
			return &operator.Parts{
				Services: []services.Service{failingStop},
				Run:      func(context.Context, func()) error { return runErr },
			}, nil
		}}, testDeps())
		require.ErrorIs(t, err, runErr)
		require.ErrorIs(t, err, stopErr)
	})

	t.Run("keeps Run's cleanup error alongside a failed service", func(t *testing.T) {
		svcErr, cleanupErr := errors.New("subscriber lost"), errors.New("cleanup failed")
		fail := make(chan struct{})
		failing := services.NewBasicService(nil, func(ctx context.Context) error {
			select {
			case <-fail:
				return svcErr
			case <-ctx.Done():
				return nil
			}
		}, nil)
		err := Run(context.Background(), operator.Operator{Name: "test", Build: func(*operator.Runtime) (*operator.Parts, error) {
			return &operator.Parts{
				Services: []services.Service{failing},
				Run: func(ctx context.Context, _ func()) error {
					close(fail)
					<-ctx.Done()
					return errors.Join(ctx.Err(), cleanupErr)
				},
			}, nil
		}}, testDeps())
		require.ErrorIs(t, err, svcErr)
		require.ErrorIs(t, err, cleanupErr)
		require.NotErrorIs(t, err, context.Canceled)
	})

	t.Run("ignores a ready callback that arrives after shutdown began", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			deps := testDeps()
			lateReady := make(chan struct{})
			op := operator.Operator{Name: "test", Build: func(*operator.Runtime) (*operator.Parts, error) {
				return &operator.Parts{
					Run: func(ctx context.Context, ready func()) error {
						<-ctx.Done()
						<-lateReady
						ready()
						return nil
					},
					ShutdownTimeout: time.Minute,
				}, nil
			}}

			done := make(chan error, 1)
			go func() { done <- Run(ctx, op, deps) }()
			cancel()
			require.NoError(t, <-done)
			close(lateReady)
			synctest.Wait()
			assert.False(t, deps.HealthNotifier.IsReady())
		})
	})
}
