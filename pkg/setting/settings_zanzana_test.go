package setting

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadZanzanaSettings_Rollout(t *testing.T) {
	t.Run("parses valid percentages", func(t *testing.T) {
		cfg, err := NewCfgFromBytes([]byte(`
[zanzana.rollout]
dashboard.grafana.app/dashboards = 0.5
folder.grafana.app/folders = 1.0
`))
		require.NoError(t, err)
		assert.Equal(t, map[string]float64{
			"dashboard.grafana.app/dashboards": 0.5,
			"folder.grafana.app/folders":       1.0,
		}, cfg.ZanzanaRollout.ResourcePercentages)
	})

	t.Run("zero and one boundaries are accepted", func(t *testing.T) {
		cfg, err := NewCfgFromBytes([]byte(`
[zanzana.rollout]
dashboard.grafana.app/dashboards = 0.0
folder.grafana.app/folders = 1.0
`))
		require.NoError(t, err)
		assert.Equal(t, map[string]float64{
			"dashboard.grafana.app/dashboards": 0.0,
			"folder.grafana.app/folders":       1.0,
		}, cfg.ZanzanaRollout.ResourcePercentages)
	})

	t.Run("skips entries with non-float values", func(t *testing.T) {
		cfg, err := NewCfgFromBytes([]byte(`
[zanzana.rollout]
dashboard.grafana.app/dashboards = not-a-number
folder.grafana.app/folders = 0.5
`))
		require.NoError(t, err)
		assert.Equal(t, map[string]float64{
			"folder.grafana.app/folders": 0.5,
		}, cfg.ZanzanaRollout.ResourcePercentages)
	})

	t.Run("skips entries with percentage below zero", func(t *testing.T) {
		cfg, err := NewCfgFromBytes([]byte(`
[zanzana.rollout]
dashboard.grafana.app/dashboards = -0.1
folder.grafana.app/folders = 0.5
`))
		require.NoError(t, err)
		assert.Equal(t, map[string]float64{
			"folder.grafana.app/folders": 0.5,
		}, cfg.ZanzanaRollout.ResourcePercentages)
	})

	t.Run("skips entries with percentage above one", func(t *testing.T) {
		cfg, err := NewCfgFromBytes([]byte(`
[zanzana.rollout]
dashboard.grafana.app/dashboards = 1.5
folder.grafana.app/folders = 0.5
`))
		require.NoError(t, err)
		assert.Equal(t, map[string]float64{
			"folder.grafana.app/folders": 0.5,
		}, cfg.ZanzanaRollout.ResourcePercentages)
	})

	t.Run("produces empty map when all entries are invalid", func(t *testing.T) {
		cfg, err := NewCfgFromBytes([]byte(`
[zanzana.rollout]
dashboard.grafana.app/dashboards = bad
folder.grafana.app/folders = 2.0
`))
		require.NoError(t, err)
		assert.Empty(t, cfg.ZanzanaRollout.ResourcePercentages)
	})

	t.Run("empty section produces empty map", func(t *testing.T) {
		cfg, err := NewCfgFromBytes([]byte(`
[zanzana.rollout]
`))
		require.NoError(t, err)
		assert.Empty(t, cfg.ZanzanaRollout.ResourcePercentages)
	})
}

func TestReadZanzanaSettings_OpenFGAExperimentals(t *testing.T) {
	t.Run("disabled by default", func(t *testing.T) {
		cfg, err := NewCfgFromBytes(nil)
		require.NoError(t, err)
		assert.Empty(t, cfg.ZanzanaServer.OpenFgaServerSettings.Experimentals)
	})

	t.Run("reads experimentals from config", func(t *testing.T) {
		cfg, err := NewCfgFromBytes([]byte(`
[openfga]
experimentals = enable-check-optimizations,weighted_graph_check
`))
		require.NoError(t, err)
		assert.Equal(t, []string{"enable-check-optimizations", "weighted_graph_check"}, cfg.ZanzanaServer.OpenFgaServerSettings.Experimentals)
	})

	t.Run("environment overrides config", func(t *testing.T) {
		t.Setenv("GF_OPENFGA_EXPERIMENTALS", "weighted_graph_check")
		cfg, err := NewCfgFromBytes([]byte(`
[openfga]
experimentals = enable-check-optimizations
`))
		require.NoError(t, err)
		assert.Equal(t, []string{"weighted_graph_check"}, cfg.ZanzanaServer.OpenFgaServerSettings.Experimentals)
	})
}

func TestReadZanzanaSettings_ClientKeepalive(t *testing.T) {
	t.Run("defaults to 6m", func(t *testing.T) {
		cfg, err := NewCfgFromBytes(nil)
		require.NoError(t, err)
		assert.Equal(t, 6*time.Minute, cfg.ZanzanaClient.KeepaliveTime)
	})

	t.Run("reads keepalive time from config", func(t *testing.T) {
		cfg, err := NewCfgFromBytes([]byte(`
[zanzana.client]
grpc_client_keepalive_time = 30s
`))
		require.NoError(t, err)
		assert.Equal(t, 30*time.Second, cfg.ZanzanaClient.KeepaliveTime)
	})

	t.Run("zero disables keepalive", func(t *testing.T) {
		cfg, err := NewCfgFromBytes([]byte(`
[zanzana.client]
grpc_client_keepalive_time = 0
`))
		require.NoError(t, err)
		assert.Equal(t, time.Duration(0), cfg.ZanzanaClient.KeepaliveTime)
	})
}

func TestInProcessZanzanaReconcilerMode(t *testing.T) {
	tests := []struct {
		name       string
		clientMode string
		mode       string
		want       ZanzanaReconcilerMode
	}{
		{name: "defaults", want: ZanzanaReconcilerModeLegacy},
		{name: "embedded legacy", clientMode: "embedded", mode: "legacy", want: ZanzanaReconcilerModeLegacy},
		{name: "embedded mt", clientMode: "embedded", mode: "mt", want: ZanzanaReconcilerModeMT},
		{name: "embedded disabled", clientMode: "embedded", mode: "disabled", want: ZanzanaReconcilerModeDisabled},
		{name: "client default", clientMode: "client", want: ZanzanaReconcilerModeDisabled},
		{name: "client legacy", clientMode: "client", mode: "legacy", want: ZanzanaReconcilerModeDisabled},
		{name: "client mt", clientMode: "client", mode: "mt", want: ZanzanaReconcilerModeDisabled},
		{name: "invalid client mode falls back to embedded", clientMode: "unknown", mode: "mt", want: ZanzanaReconcilerModeMT},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ini := ""
			if tt.clientMode != "" {
				ini += "[zanzana.client]\nmode = " + tt.clientMode + "\n"
			}
			if tt.mode != "" {
				ini += "[zanzana.reconciler]\nmode = " + tt.mode + "\n"
			}
			cfg, err := NewCfgFromBytes([]byte(ini))
			require.NoError(t, err)
			assert.Equal(t, tt.want, cfg.InProcessZanzanaReconcilerMode())
		})
	}

	t.Run("client mode keeps the configured reconciler mode for the standalone server", func(t *testing.T) {
		cfg, err := NewCfgFromBytes([]byte("[zanzana.client]\nmode = client\n[zanzana.reconciler]\nmode = mt\n"))
		require.NoError(t, err)
		assert.Equal(t, ZanzanaReconcilerModeMT, cfg.ZanzanaReconciler.Mode)
	})
}

func TestReadZanzanaSettings_ClientCallTimeout(t *testing.T) {
	t.Run("defaults to 30s", func(t *testing.T) {
		cfg, err := NewCfgFromBytes(nil)
		require.NoError(t, err)
		assert.Equal(t, 30*time.Second, cfg.ZanzanaClient.CallTimeout)
	})

	t.Run("reads timeout from config", func(t *testing.T) {
		cfg, err := NewCfgFromBytes([]byte(`
[zanzana.client]
grpc_client_timeout = 10s
`))
		require.NoError(t, err)
		assert.Equal(t, 10*time.Second, cfg.ZanzanaClient.CallTimeout)
	})
}
