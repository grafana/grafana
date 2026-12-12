package authz

import (
	"context"
	"testing"
	"time"

	"github.com/openfga/openfga/pkg/storage/memory"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/kvstore"
	"github.com/grafana/grafana/pkg/infra/leaderelection"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/apiserver"
	zServer "github.com/grafana/grafana/pkg/services/authz/zanzana/server"
	"github.com/grafana/grafana/pkg/services/authz/zanzana/server/reconciler"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
)

// startSignalElector records that the MT reconciler started and then blocks
// without running the reconcile loop.
type startSignalElector struct {
	started chan struct{}
}

func (e *startSignalElector) Run(ctx context.Context, _ func(ctx context.Context), _ ...leaderelection.RunOption) error {
	close(e.started)
	<-ctx.Done()
	return ctx.Err()
}

func TestEmbeddedZanzanaService_MTReconcilerClientMode(t *testing.T) {
	tests := []struct {
		name          string
		clientMode    setting.ZanzanaMode
		wantReconcile bool
	}{
		{name: "embedded mode starts the MT reconciler", clientMode: setting.ZanzanaModeEmbedded, wantReconcile: true},
		{name: "client mode does not start the MT reconciler", clientMode: setting.ZanzanaModeClient, wantReconcile: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := setting.NewCfg()
			cfg.ZanzanaClient.Mode = tt.clientMode
			cfg.ZanzanaReconciler.Mode = setting.ZanzanaReconcilerModeMT

			elector := &startSignalElector{started: make(chan struct{})}
			srv, err := zServer.NewEmbeddedZanzanaServer(cfg, memory.New(), log.NewNopLogger(), tracing.NewNoopTracerService(),
				prometheus.NewRegistry(), apiserver.WithoutRestConfig, reconciler.DefaultCRDs, elector,
				newReconcilerState(kvstore.NewFakeKVStore()))
			require.NoError(t, err)

			svc := ProvideEmbeddedZanzanaService(cfg, srv, tracing.NewNoopTracerService())
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- svc.Run(ctx) }()

			// The reconciler starts in a goroutine, so a missing start needs a bounded wait.
			select {
			case <-elector.started:
				require.True(t, tt.wantReconcile, "MT reconciler started in %s mode", tt.clientMode)
			case <-time.After(200 * time.Millisecond):
				require.False(t, tt.wantReconcile, "MT reconciler did not start in %s mode", tt.clientMode)
			}

			cancel()
			require.NoError(t, <-done)
		})
	}
}

func TestProvideEmbeddedZanzanaElector_ClientMode(t *testing.T) {
	features := featuremgmt.WithFeatures(featuremgmt.FlagZanzana)
	newCfg := func(clientMode setting.ZanzanaMode) *setting.Cfg {
		cfg := setting.NewCfg()
		cfg.ZanzanaClient.Mode = clientMode
		cfg.ZanzanaReconciler.Mode = setting.ZanzanaReconcilerModeMT
		cfg.ZanzanaReconciler.LeaderElection.Enabled = true
		return cfg
	}

	t.Run("client mode uses the default elector without a KV backend", func(t *testing.T) {
		elector, err := ProvideEmbeddedZanzanaElector(newCfg(setting.ZanzanaModeClient), features, nil, prometheus.NewRegistry())
		require.NoError(t, err)
		require.IsType(t, &leaderelection.DefaultElector{}, elector)
	})

	t.Run("embedded mode requires a KV backend", func(t *testing.T) {
		_, err := ProvideEmbeddedZanzanaElector(newCfg(setting.ZanzanaModeEmbedded), features, nil, prometheus.NewRegistry())
		require.ErrorContains(t, err, "KV lease leader election requires unified storage KV backend")
	})
}
