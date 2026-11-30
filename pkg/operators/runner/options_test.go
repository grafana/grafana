package runner

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/operators/operator"
	"github.com/grafana/grafana/pkg/server"
	"github.com/grafana/grafana/pkg/setting"
)

func TestValidateExternalNATS(t *testing.T) {
	for _, tc := range []struct {
		name string
		nats setting.NATSSettings
		err  string
	}{
		{name: "disabled", nats: setting.NATSSettings{Mode: setting.NATSModeEmbedded}},
		{name: "external with URLs", nats: setting.NATSSettings{Enabled: true, Mode: setting.NATSModeExternal, ClientURLs: []string{"nats://nats:4222"}}},
		{name: "embedded", nats: setting.NATSSettings{Enabled: true, Mode: setting.NATSModeEmbedded}, err: `mode must be "external"`},
		{name: "external without URLs", nats: setting.NATSSettings{Enabled: true, Mode: setting.NATSModeExternal}, err: "client_urls must be set"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := setting.NewCfg()
			cfg.NATS = tc.nats
			err := validateExternalNATS(cfg)
			if tc.err == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.err)
		})
	}
}

func TestRunRequireExternalNATS(t *testing.T) {
	cfg := setting.NewCfg()
	cfg.NATS = setting.NATSSettings{Enabled: true, Mode: setting.NATSModeEmbedded}
	built := false
	op := operator.Operator{Name: "test", Build: func(*operator.Runtime) (*operator.Parts, error) {
		built = true
		return nil, context.Canceled
	}}

	strict := op
	strict.RequireExternalNATS = true
	require.ErrorContains(t, Run(t.Context(), strict, server.OperatorDependencies{Config: cfg, Registerer: prometheus.NewRegistry(), HealthNotifier: server.NewHealthNotifier()}), `mode must be "external"`)
	require.False(t, built, "a strict operator must fail before building")

	require.ErrorIs(t, Run(t.Context(), op, server.OperatorDependencies{Config: cfg, Registerer: prometheus.NewRegistry(), HealthNotifier: server.NewHealthNotifier()}), context.Canceled)
	require.True(t, built, "other operators only warn")
}

func TestRunFillsRuntimeDefaults(t *testing.T) {
	var rt *operator.Runtime
	op := operator.Operator{Name: "test", NoNATS: true, Build: func(r *operator.Runtime) (*operator.Parts, error) {
		rt = r
		return nil, context.Canceled
	}}
	require.ErrorIs(t, Run(t.Context(), op, server.OperatorDependencies{Config: setting.NewCfg(), HealthNotifier: server.NewHealthNotifier()}), context.Canceled)
	require.NotNil(t, rt.Registerer)
	require.NotNil(t, rt.Tracer)
	require.NotNil(t, rt.Clients)
}

func TestRunDefaultsSubscriberRegisterer(t *testing.T) {
	cfg := setting.NewCfg()
	cfg.NATS = setting.NATSSettings{Enabled: true, Mode: setting.NATSModeExternal, ClientURLs: []string{"nats://127.0.0.1:4222"}}
	var subscriber nats.Subscriber
	op := operator.Operator{Name: "test", Build: func(rt *operator.Runtime) (*operator.Parts, error) {
		subscriber = rt.Subscriber
		return nil, context.Canceled
	}}
	require.ErrorIs(t, Run(t.Context(), op, server.OperatorDependencies{Config: cfg, HealthNotifier: server.NewHealthNotifier()}), context.Canceled)
	require.NotNil(t, subscriber, "usable NATS must get a subscriber without a supplied registerer")
}

func TestRunWithoutNATSURLsFallsBackToRelists(t *testing.T) {
	cfg := setting.NewCfg()
	cfg.NATS = setting.NATSSettings{Enabled: true, Mode: setting.NATSModeExternal}
	ran := false
	op := operator.Operator{
		Name:     "test",
		Defaults: operator.Options{Resync: 30 * time.Second, NATSResync: 5 * time.Minute},
		Build: func(rt *operator.Runtime) (*operator.Parts, error) {
			require.Nil(t, rt.Subscriber, "an unusable subscriber must not be started")
			require.Equal(t, 30*time.Second, rt.Options.Resync)
			return &operator.Parts{Run: func(_ context.Context, ready func()) error {
				ran = true
				ready()
				return nil
			}}, nil
		},
	}

	require.NoError(t, Run(t.Context(), op, server.OperatorDependencies{Config: cfg, Registerer: prometheus.NewRegistry(), HealthNotifier: server.NewHealthNotifier()}))
	require.True(t, ran, "the operator must reach Run")
}
