// Package runner defines a Grafana operator — its controllers, the services
// they need and the runtime they are built from — and runs it.
// pkg/operators/standalone hosts an operator as its own process, and
// pkg/operators/inprocess hosts it inside the Grafana server. This package
// does not import pkg/server, so code the Grafana server depends on can
// declare and host operators.
package runner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/grafana/dskit/services"
	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/operators/supervision"
	"github.com/grafana/grafana/pkg/setting"
)

// Operator declares an operator.
type Operator struct {
	Name        string
	Description string
	// Logger names the operator's log lines; it defaults to Name.
	Logger string
	// NoNATS leaves Runtime.Subscriber nil for operators that consume no NATS
	// deltas, so they neither register its metrics nor dial NATS.
	NoNATS bool
	// RequireExternalNATS fails a standalone operator at startup when [nats] is
	// enabled without an external server to reach, instead of running on
	// re-lists alone.
	RequireExternalNATS bool
	// Defaults are the operator's values for the shared [operator] keys.
	Defaults Options
	// Build wires the operator from its runtime. It runs before any service
	// starts, so it should only read configuration and construct things.
	Build func(rt *Runtime) (*Parts, error)
}

// LoggerName is the name the operator's log lines carry.
func (op Operator) LoggerName() string {
	if op.Logger != "" {
		return op.Logger
	}
	return op.Name
}

// Parts is what an operator runs.
type Parts struct {
	// Services start in order after the host's own services and stop in
	// reverse order; any of them failing stops the operator.
	Services []services.Service
	// Run runs the controllers until ctx is done and calls ready once they
	// serve. ctx is also cancelled when a supervised service fails.
	Run func(ctx context.Context, ready func()) error
	// ShutdownTimeout bounds how long Run may take to return once ctx is
	// done, so a stuck controller cannot block the process from exiting.
	// Zero waits for Run.
	ShutdownTimeout time.Duration
}

// Runtime carries what every operator gets from its host. [Run] fills a nil
// Logger, Registerer or Tracer with [Runtime.SetDefaults], so operators never
// read nil whatever hosts them.
type Runtime struct {
	Cfg        *setting.Cfg
	Logger     logging.Logger
	Registerer prometheus.Registerer
	Tracer     tracing.Tracer
	// Clients builds apiserver clients that share one TLS config and token
	// exchange client, or, in-process, the server's loopback config.
	Clients *Clients
	// Subscriber delivers NATS deltas. It is nil when NATS is disabled or
	// unusable, so controllers fall back to their apiserver watch.
	Subscriber nats.Subscriber
	// Options are the shared [operator] keys resolved against Defaults.
	Options Options
}

// SetDefaults fills a nil Logger, Registerer or Tracer, for a host that uses
// them before [Run] does.
func (rt *Runtime) SetDefaults(loggerName string) {
	if rt.Logger == nil {
		rt.Logger = logging.DefaultLogger.With("logger", loggerName)
	}
	if rt.Registerer == nil {
		rt.Registerer = prometheus.NewPedanticRegistry()
	}
	if rt.Tracer == nil {
		rt.Tracer = noopTracer{Tracer: noop.NewTracerProvider().Tracer(loggerName)}
	}
}

// noopTracer drops spans without replacing the global OpenTelemetry
// provider, which an in-process host shares with the Grafana server.
type noopTracer struct{ trace.Tracer }

func (noopTracer) Inject(context.Context, http.Header, trace.Span) {}

// Health receives an operator's readiness.
type Health interface {
	SetReady()
	SetNotReady()
}

// Run builds op from rt and runs it until ctx is done or one of its services
// fails. hostServices, such as a NATS subscriber the host owns, start before
// the operator's own services. health may be nil.
func Run(ctx context.Context, op Operator, rt *Runtime, health Health, hostServices ...services.Service) (runErr error) {
	rt.SetDefaults(op.LoggerName())
	parts, err := op.Build(rt)
	if err != nil {
		return fmt.Errorf("setup %s: %w", op.Name, err)
	}

	supervised := append(hostServices[:len(hostServices):len(hostServices)], parts.Services...)
	ctx, stop, err := supervision.Start(ctx, supervised...)
	r := &readiness{ctx: ctx, health: health}
	defer func() {
		r.stop()
		runErr = joinStopError(runErr, stop())
	}()
	if err != nil {
		return err
	}

	done := make(chan error, 1)
	go func() {
		done <- parts.Run(ctx, func() {
			if r.ready() {
				rt.Logger.Info("operator is ready", "operator", op.Name)
			}
		})
	}()

	return dependencyCause(ctx, op.await(ctx, rt.Logger, r, parts, done))
}

func (op Operator) await(ctx context.Context, logger logging.Logger, r *readiness, parts *Parts, done <-chan error) error {
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	r.stop()
	logger.Info("operator shutting down", "operator", op.Name)
	if parts.ShutdownTimeout <= 0 {
		return <-done
	}
	select {
	case err := <-done:
		return err
	case <-time.After(parts.ShutdownTimeout):
		logger.Warn("shutdown timeout exceeded, forcing exit", "timeout", parts.ShutdownTimeout)
		return nil
	}
}

// joinStopError adds a failure to stop the services to Run's error. The
// module server ignores errors matching context.Canceled, so when the result
// also holds a real failure, the cancellation branches are dropped to keep
// that failure visible.
func joinStopError(runErr, stopErr error) error {
	err := runErr
	if stopErr != nil {
		err = errors.Join(runErr, stopErr)
	}
	if !errors.Is(err, context.Canceled) {
		return err
	}
	if failures := withoutCancellation(err); failures != nil {
		return failures
	}
	return err
}

// withoutCancellation returns err without its context.Canceled branches, or
// nil if nothing else is left.
func withoutCancellation(err error) error {
	if !errors.Is(err, context.Canceled) {
		return err
	}
	switch e := err.(type) { //nolint:errorlint // walks this error's own unwrap tree one level at a time
	case interface{ Unwrap() []error }:
		var kept []error
		for _, child := range e.Unwrap() {
			if child = withoutCancellation(child); child != nil {
				kept = append(kept, child)
			}
		}
		return errors.Join(kept...)
	case interface{ Unwrap() error }:
		if inner := e.Unwrap(); inner != nil {
			if stripped := withoutCancellation(inner); stripped != nil {
				return &strippedError{msg: err.Error(), err: stripped}
			}
		}
	}
	return nil
}

// strippedError keeps a wrapper's message while unwrapping only to the causes
// left after dropping cancellation.
type strippedError struct {
	msg string
	err error
}

func (e *strippedError) Error() string { return e.msg }
func (e *strippedError) Unwrap() error { return e.err }

// dependencyCause replaces the cancellation Run reports when a supervised
// service failed with that failure, keeping any other errors Run returned.
// The module server ignores context.Canceled, so returning it as is would
// hide the failure.
func dependencyCause(ctx context.Context, err error) error {
	if !errors.Is(err, context.Canceled) {
		return err
	}
	if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
		return joinStopError(err, cause)
	}
	return err
}

// readiness drops ready callbacks that arrive once shutdown has begun or the
// supervised context is done, so a controller finishing its setup late cannot
// mark a stopping operator ready.
type readiness struct {
	ctx     context.Context
	mu      sync.Mutex
	stopped bool
	health  Health
}

func (r *readiness) ready() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped || r.ctx.Err() != nil {
		return false
	}
	if r.health != nil {
		r.health.SetReady()
	}
	return true
}

func (r *readiness) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopped = true
	if r.health != nil {
		r.health.SetNotReady()
	}
}

// NewLogger returns the JSON logger the operators write to stdout, at the
// level set by [operator] log_level (debug, info, warn or error; default debug).
func NewLogger(cfg *setting.Cfg, name string) logging.Logger {
	level := slog.LevelDebug
	if cfg != nil {
		raw := cfg.SectionWithEnvOverrides("operator").Key("log_level").MustString("debug")
		if err := level.UnmarshalText([]byte(strings.ToLower(raw))); err != nil {
			level = slog.LevelDebug
		}
	}
	return logging.NewSLogLogger(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})).With("logger", name)
}
