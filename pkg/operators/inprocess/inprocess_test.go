package inprocess

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/dskit/services"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/rest"

	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/setting"
)

func runOperator(run func(ctx context.Context, rt *runner.Runtime) error) runner.Operator {
	return runner.Operator{Name: "test", Build: func(rt *runner.Runtime) (*runner.Parts, error) {
		return &runner.Parts{Run: func(ctx context.Context, _ func()) error { return run(ctx, rt) }}, nil
	}}
}

func loopbackReady(loopback *rest.Config) func(context.Context) (*rest.Config, error) {
	return func(context.Context) (*rest.Config, error) { return loopback, nil }
}

func TestService(t *testing.T) {
	t.Run("serves every client from the loopback config", func(t *testing.T) {
		loopback := &rest.Config{Host: "https://loopback", APIPath: "/apis", BearerToken: "loopback-token"}
		var got *rest.Config
		svc := New(runOperator(func(_ context.Context, rt *runner.Runtime) error {
			var err error
			got, err = rt.Clients.RESTConfig("provisioning_server_url", "provisioning.grafana.app")
			return err
		}), setting.NewCfg(), prometheus.NewRegistry(), loopbackReady(loopback), Options{})

		require.NoError(t, svc.Run(t.Context()))
		require.Equal(t, loopback, got)
		require.NotSame(t, loopback, got, "operators must not mutate the server's loopback config")
	})

	t.Run("runs with the operator defaults, not the standalone [operator] options", func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.SectionWithEnvOverrides("operator").Key("worker_count").SetValue("4")
		var got runner.Options
		op := runOperator(func(_ context.Context, rt *runner.Runtime) error {
			got = rt.Options
			return nil
		})
		op.Defaults = runner.Options{Workers: 1, Resync: time.Minute}

		require.NoError(t, New(op, cfg, prometheus.NewRegistry(), loopbackReady(&rest.Config{}), Options{}).Run(t.Context()))
		require.Equal(t, op.Defaults, got)
	})

	t.Run("settings override the operator defaults field by field", func(t *testing.T) {
		var got runner.Options
		op := runOperator(func(_ context.Context, rt *runner.Runtime) error {
			got = rt.Options
			return nil
		})
		op.Defaults = runner.Options{Workers: 1, Resync: time.Minute, DrainTimeout: 30 * time.Second}

		opts := Options{Settings: runner.Options{Resync: 5 * time.Minute}}
		require.NoError(t, New(op, setting.NewCfg(), prometheus.NewRegistry(), loopbackReady(&rest.Config{}), opts).Run(t.Context()))
		require.Equal(t, runner.Options{Workers: 1, Resync: 5 * time.Minute, DrainTimeout: 30 * time.Second}, got)
	})

	t.Run("drops a nil subscriber the server passed as an interface", func(t *testing.T) {
		var subscriber nats.Subscriber = (*nats.SubscriberService)(nil)
		got := subscriber
		svc := New(runOperator(func(_ context.Context, rt *runner.Runtime) error {
			got = rt.Subscriber
			return nil
		}), setting.NewCfg(), prometheus.NewRegistry(), loopbackReady(&rest.Config{}), Options{Subscriber: subscriber})

		require.NoError(t, svc.Run(t.Context()))
		require.Nil(t, got)
	})

	t.Run("an operator failure fails the service", func(t *testing.T) {
		errOperator := errors.New("operator failed")
		svc := New(runOperator(func(context.Context, *runner.Runtime) error { return errOperator }), setting.NewCfg(), prometheus.NewRegistry(), loopbackReady(&rest.Config{}), Options{})

		require.ErrorIs(t, svc.Run(t.Context()), errOperator)
		require.Equal(t, services.Failed, svc.State())
	})

	t.Run("a cancellation that is not a shutdown fails the service", func(t *testing.T) {
		svc := New(runOperator(func(context.Context, *runner.Runtime) error { return context.Canceled }), setting.NewCfg(), prometheus.NewRegistry(), loopbackReady(&rest.Config{}), Options{})

		require.ErrorIs(t, svc.Run(t.Context()), context.Canceled)
		require.Equal(t, services.Failed, svc.State())
	})

	t.Run("waits for the operator to stop past its shutdown timeout", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			release := make(chan struct{})
			op := runner.Operator{Name: "test", Build: func(*runner.Runtime) (*runner.Parts, error) {
				return &runner.Parts{
					Run: func(ctx context.Context, ready func()) error {
						ready()
						<-ctx.Done()
						<-release
						return nil
					},
					ShutdownTimeout: time.Second,
				}, nil
			}}
			svc := New(op, setting.NewCfg(), prometheus.NewRegistry(), loopbackReady(&rest.Config{}), Options{})

			runErr := make(chan error, 1)
			go func() { runErr <- svc.Run(t.Context()) }()
			synctest.Wait()
			svc.StopAsync()
			time.Sleep(time.Minute)
			select {
			case err := <-runErr:
				t.Fatalf("stopped before the operator returned: %v", err)
			default:
			}

			close(release)
			require.NoError(t, <-runErr)
		})
	})

	t.Run("stops cleanly before it may start", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			svc := New(runOperator(func(context.Context, *runner.Runtime) error {
				t.Error("the operator must not run before awaitStart returns")
				return nil
			}), setting.NewCfg(), prometheus.NewRegistry(), func(ctx context.Context) (*rest.Config, error) {
				<-ctx.Done()
				return nil, context.Cause(ctx)
			}, Options{})

			runErr := make(chan error, 1)
			go func() { runErr <- svc.Run(t.Context()) }()
			synctest.Wait()

			svc.StopAsync()
			require.NoError(t, <-runErr)
			require.Equal(t, services.Terminated, svc.State())
		})
	})
}
