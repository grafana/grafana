package server

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/api"
	"github.com/grafana/grafana/pkg/setting"
)

func TestCoreServiceDefersInitializationUntilStart(t *testing.T) {
	cfg := &setting.Cfg{}
	failure := errors.New("server initialization failed")
	calls := 0
	service, err := NewService(cfg, Options{}, api.ServerOptions{}, func(ctx context.Context, got *setting.Cfg, _ Options, _ api.ServerOptions) (*Server, error) {
		calls++
		require.Same(t, cfg, got)
		require.Equal(t, t.Context(), ctx)
		return nil, failure
	})
	require.NoError(t, err)
	require.Zero(t, calls)
	require.ErrorIs(t, service.start(t.Context()), failure)
	require.Equal(t, 1, calls)
}
