// Package runner hosts an operator as its own process: it registers the
// operator with the Grafana binary's operator command and supplies the
// logger, NATS subscriber, apiserver clients and health endpoint the
// operator runs with.
package runner

import (
	"context"
	"fmt"

	"github.com/grafana/dskit/services"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/operators/operator"
	"github.com/grafana/grafana/pkg/server"
	"github.com/grafana/grafana/pkg/setting"
)

// Register adds op to the operators the Grafana binary can run.
func Register(op operator.Operator) {
	server.RegisterOperator(ServerOperator(op))
}

// ServerOperator adapts op to the server's operator registry.
func ServerOperator(op operator.Operator) server.Operator {
	return server.Operator{
		Name:        op.Name,
		Description: op.Description,
		RunFunc: func(ctx context.Context, deps server.OperatorDependencies) error {
			return Run(ctx, op, deps)
		},
	}
}

// newRuntime builds the Runtime from deps, filling a registerer and tracer the
// server did not pass so nothing reading them gets nil.
func newRuntime(deps server.OperatorDependencies, loggerName string) *operator.Runtime {
	rt := &operator.Runtime{
		Cfg:        deps.Config,
		Logger:     operator.NewLogger(deps.Config, loggerName),
		Registerer: deps.Registerer,
		Tracer:     deps.Tracer,
		Clients:    operator.NewClients(deps.Config),
	}
	if rt.Registerer == nil {
		rt.Registerer = prometheus.NewPedanticRegistry()
	}
	// The no-op tracing service replaces the global OpenTelemetry provider, so
	// build it only when the server passed no tracer.
	if rt.Tracer == nil {
		rt.Tracer = tracing.NewNoopTracerService()
	}
	return rt
}

// Run runs op as a standalone process until ctx is done or one of its
// services fails.
func Run(ctx context.Context, op operator.Operator, deps server.OperatorDependencies) error {
	rt := newRuntime(deps, op.LoggerName())
	natsUsable := !op.NoNATS
	if deps.Config != nil {
		if err := validateExternalNATS(deps.Config); err != nil && !op.NoNATS {
			if op.RequireExternalNATS {
				return fmt.Errorf("setup %s: %w", op.Name, err)
			}
			// A subscriber that cannot connect would fail startup, so run without
			// one and rely on periodic re-lists instead.
			natsUsable = false
			rt.Logger.Warn("NATS deltas unavailable; falling back to periodic re-lists", "operator", op.Name, "error", err)
		}
		rt.Options = operator.ParseOptions(deps.Config, op.Defaults, natsUsable)
	}

	var hostServices []services.Service
	if natsUsable {
		if subscriber := NewSubscriber(deps.Config, rt.Registerer); nats.Enabled(subscriber) {
			rt.Subscriber = subscriber
			hostServices = append(hostServices, subscriber)
		}
	}
	rt.Logger.Info("starting operator", "operator", op.Name)

	var health operator.Health
	if deps.HealthNotifier != nil {
		health = deps.HealthNotifier
	}
	return operator.Run(ctx, op, rt, health, hostServices...)
}

// NewSubscriber returns the operator's NATS subscriber. Operators run against an
// external NATS, so a nil server yields a config that dials the configured
// client URLs. Create it once per process: it registers metrics on reg.
func NewSubscriber(cfg *setting.Cfg, reg prometheus.Registerer) *nats.SubscriberService {
	return nats.ProvideSubscriber(nats.ProvideNATSConfig(cfg, nil), reg)
}

// validateExternalNATS rejects NATS settings an operator process cannot use:
// it runs no embedded server, so it must reach an external one.
func validateExternalNATS(cfg *setting.Cfg) error {
	if !cfg.NATS.Enabled {
		return nil
	}
	if cfg.NATS.Mode != setting.NATSModeExternal {
		return fmt.Errorf("[nats] mode must be %q for operators, got %q", setting.NATSModeExternal, cfg.NATS.Mode)
	}
	if len(cfg.NATS.ClientURLs) == 0 {
		return fmt.Errorf("[nats] client_urls must be set for operators")
	}
	return nil
}
