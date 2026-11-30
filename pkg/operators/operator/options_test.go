package operator

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/setting"
)

func TestParseOptions(t *testing.T) {
	defaults := Options{Workers: 2, Resync: 30 * time.Second, NATSResync: 5 * time.Minute, DrainTimeout: 10 * time.Second}

	t.Run("defaults without NATS", func(t *testing.T) {
		require.Equal(t, Options{Workers: 2, Resync: 30 * time.Second, DrainTimeout: 10 * time.Second}, ParseOptions(setting.NewCfg(), defaults, true))
	})

	t.Run("NATS resync default", func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.NATS.Enabled = true
		require.Equal(t, 5*time.Minute, ParseOptions(cfg, defaults, true).Resync)
	})

	t.Run("unusable NATS keeps the re-list resync", func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.NATS.Enabled = true
		require.Equal(t, 30*time.Second, ParseOptions(cfg, defaults, false).Resync)
	})

	t.Run("configured keys win", func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.NATS.Enabled = true
		sec := cfg.SectionWithEnvOverrides("operator")
		sec.Key("worker_count").SetValue("4")
		sec.Key("resync_interval").SetValue("1m")
		sec.Key("drain_timeout").SetValue("2s")
		require.Equal(t, Options{Workers: 4, Resync: time.Minute, DrainTimeout: 2 * time.Second}, ParseOptions(cfg, defaults, true))
	})
}
