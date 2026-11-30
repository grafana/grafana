package provisioning

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"
	clientrest "k8s.io/client-go/rest"

	"github.com/grafana/grafana/pkg/operators/inprocess"
	"github.com/grafana/grafana/pkg/operators/operator"
	"github.com/grafana/grafana/pkg/setting"
)

func TestLoopbackService_Run(t *testing.T) {
	t.Run("is disabled without a builder", func(t *testing.T) {
		svc := newLoopbackService("test", nil, inprocess.Deps{}, nil, func(context.Context, *operator.Runtime) error { return nil })
		require.True(t, svc.IsDisabled())
	})

	t.Run("waits for the API and waitFor before running", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			builder := &APIBuilder{loopbackReady: make(chan struct{})}
			ran := make(chan struct{})
			waitFor := make(chan struct{})
			svc := newLoopbackService("test", builder, inprocess.Deps{Cfg: setting.NewCfg()}, waitFor, func(context.Context, *operator.Runtime) error {
				close(ran)
				return nil
			})

			runErr := make(chan error, 1)
			go func() { runErr <- svc.Run(t.Context()) }()
			synctest.Wait()
			builder.publishLoopbackConfig(&clientrest.Config{})
			synctest.Wait()
			require.False(t, isClosed(ran))

			close(waitFor)
			require.NoError(t, <-runErr)
			require.True(t, isClosed(ran))
		})
	})
}
