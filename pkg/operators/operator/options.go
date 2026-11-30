package operator

import (
	"time"

	"github.com/grafana/grafana/pkg/setting"
)

// Options are the [operator] keys every operator shares. An operator sets its
// own defaults in [Operator.Defaults], and the standalone runner resolves them into
// [Runtime.Options].
//
// [operator]
// worker_count =
// resync_interval =
// drain_timeout =
type Options struct {
	Workers int
	Resync  time.Duration
	// NATSResync is the resync_interval default when [nats] is enabled, where
	// live events make frequent re-lists unnecessary. Zero uses Resync.
	NATSResync   time.Duration
	DrainTimeout time.Duration
}

// ParseOptions resolves the [operator] keys against defaults. natsUsable
// selects the NATS resync default.
func ParseOptions(cfg *setting.Cfg, defaults Options, natsUsable bool) Options {
	resync := defaults.Resync
	if natsUsable && cfg.NATS.Enabled && defaults.NATSResync > 0 {
		resync = defaults.NATSResync
	}
	sec := cfg.SectionWithEnvOverrides("operator")
	return Options{
		Workers:      sec.Key("worker_count").MustInt(defaults.Workers),
		Resync:       sec.Key("resync_interval").MustDuration(resync),
		DrainTimeout: sec.Key("drain_timeout").MustDuration(defaults.DrainTimeout),
	}
}
