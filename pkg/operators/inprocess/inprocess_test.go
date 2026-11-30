package inprocess

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/grafana/dskit/services"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/rest"

	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/operators/operator"
	"github.com/grafana/grafana/pkg/setting"
)

func runOperator(run func(ctx context.Context, rt *operator.Runtime) error) operator.Operator {
	return operator.Operator{Name: "test", Build: func(rt *operator.Runtime) (*operator.Parts, error) {
		return &operator.Parts{Run: func(ctx context.Context, _ func()) error { return run(ctx, rt) }}, nil
	}}
}

func started(loopback *rest.Config) func(context.Context) (*rest.Config, error) {
	return func(context.Context) (*rest.Config, error) { return loopback, nil }
}

func TestService(t *testing.T) {
	t.Run("serves every client from the loopback config", func(t *testing.T) {
		loopback := &rest.Config{Host: "https://loopback", BearerToken: "loopback-token"}
		var got *rest.Config
		svc := New(runOperator(func(_ context.Context, rt *operator.Runtime) error {
			var err error
			got, err = rt.Clients.RESTConfig("provisioning_server_url", "provisioning.grafana.app")
			return err
		}), Deps{Cfg: setting.NewCfg(), Start: started(loopback)})

		require.NoError(t, svc.Run(t.Context()))
		require.Equal(t, loopback, got)
		require.NotSame(t, loopback, got, "operators must not mutate the server's loopback config")
	})

	t.Run("drops a nil subscriber the server passed as an interface", func(t *testing.T) {
		var subscriber nats.Subscriber = (*nats.SubscriberService)(nil)
		svc := New(runOperator(func(_ context.Context, rt *operator.Runtime) error {
			require.Nil(t, rt.Subscriber)
			return nil
		}), Deps{Cfg: setting.NewCfg(), Subscriber: subscriber, Start: started(&rest.Config{})})

		require.NoError(t, svc.Run(t.Context()))
	})

	t.Run("an operator failure fails the service", func(t *testing.T) {
		errOperator := errors.New("operator failed")
		svc := New(runOperator(func(context.Context, *operator.Runtime) error { return errOperator }), Deps{Start: started(&rest.Config{})})

		require.ErrorIs(t, svc.Run(t.Context()), errOperator)
		require.Equal(t, services.Failed, svc.State())
	})

	t.Run("a cancellation that is not a shutdown fails the service", func(t *testing.T) {
		svc := New(runOperator(func(context.Context, *operator.Runtime) error { return context.Canceled }), Deps{Start: started(&rest.Config{})})

		require.ErrorIs(t, svc.Run(t.Context()), context.Canceled)
		require.Equal(t, services.Failed, svc.State())
	})

	t.Run("calls OnStop when stopped before it starts", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			stopped := make(chan struct{})
			svc := New(runOperator(func(context.Context, *operator.Runtime) error {
				t.Error("the operator must not run before Start returns")
				return nil
			}), Deps{
				Start: func(ctx context.Context) (*rest.Config, error) {
					<-ctx.Done()
					return nil, context.Cause(ctx)
				},
				OnStop: func() { close(stopped) },
			})

			runErr := make(chan error, 1)
			go func() { runErr <- svc.Run(t.Context()) }()
			synctest.Wait()

			svc.StopAsync()
			require.NoError(t, <-runErr)
			<-stopped
		})
	})
}
