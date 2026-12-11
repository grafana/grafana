package apiserver

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/grafana/dskit/services"
	"github.com/stretchr/testify/require"
)

func TestEventualRestConfigProviderReadiness(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		provider := ProvideEventualRestConfigProvider()
		require.False(t, provider.IsReady())

		finishStarting := make(chan struct{})
		server := &service{NamedService: services.NewBasicService(
			func(ctx context.Context) error {
				select {
				case <-finishStarting:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			},
			func(ctx context.Context) error {
				<-ctx.Done()
				return nil
			}, nil,
		).WithName("apiserver-test")}
		provider.cfg = server
		close(provider.ready)
		require.False(t, provider.IsReady())

		require.NoError(t, server.StartAsync(t.Context()))
		synctest.Wait()
		require.False(t, provider.IsReady())

		close(finishStarting)
		require.NoError(t, server.AwaitRunning(t.Context()))
		require.True(t, provider.IsReady())

		server.StopAsync()
		require.NoError(t, server.AwaitTerminated(t.Context()))
		require.False(t, provider.IsReady())
	})
}
