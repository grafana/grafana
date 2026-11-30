package provisioning

import (
	"context"
	"time"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/controller"
)

// JobsOperator runs the expired-job and historic-job cleanup in one process;
// [NewJobCleanupOperator] and [NewHistoryCleanupOperator] run them apart.
var JobsOperator = runner.Operator{
	Name:        "provisioning-jobs",
	Description: "Manage provisioning job and history cleanup",
	Logger:      "provisioning-job-controller",
	Defaults:    operatorDefaults,
	NoNATS:      true,
	Build: func(rt *runner.Runtime) (*runner.Parts, error) {
		r, err := newProvisioningRunner(rt, withRegisteredRunnerOptions())
		if err != nil {
			return nil, err
		}
		return &runner.Parts{
			Run: func(ctx context.Context, ready func()) error {
				return runJobController(ctx, rt.Logger, r, ready)
			},
			ShutdownTimeout: 30 * time.Second,
		}, nil
	},
}

// NewJobCleanupOperator declares the operator that requeues or fails jobs
// whose claim expired.
func NewJobCleanupOperator(opts ...Option) runner.Operator {
	return runner.Operator{
		Name:        "provisioning-job-cleanup",
		Description: "Requeue or fail provisioning jobs whose claim expired",
		Logger:      "provisioning-job-cleanup-controller",
		Defaults:    operatorDefaults,
		NoNATS:      true,
		Build: func(rt *runner.Runtime) (*runner.Parts, error) {
			r, err := newProvisioningRunner(rt, opts...)
			if err != nil {
				return nil, err
			}
			return &runner.Parts{
				Run: func(ctx context.Context, ready func()) error {
					return runJobCleanup(ctx, r, ready)
				},
				ShutdownTimeout: 30 * time.Second,
			}, nil
		},
	}
}

// NewHistoryCleanupOperator declares the operator that deletes historic jobs
// older than [JobsSettings.HistoryExpiration]. Without an expiration it idles
// until shutdown.
func NewHistoryCleanupOperator(opts ...Option) runner.Operator {
	return runner.Operator{
		Name:        "provisioning-history-cleanup",
		Description: "Delete expired provisioning historic jobs",
		Logger:      "provisioning-history-cleanup-controller",
		Defaults:    operatorDefaults,
		NoNATS:      true,
		Build: func(rt *runner.Runtime) (*runner.Parts, error) {
			r, err := newProvisioningRunner(rt, opts...)
			if err != nil {
				return nil, err
			}
			return &runner.Parts{
				Run: func(ctx context.Context, ready func()) error {
					run, err := historyCleanup(ctx, rt.Logger, r)
					if err != nil {
						return err
					}
					ready()
					run()
					<-ctx.Done()
					return nil
				},
			}, nil
		},
	}
}

func runJobController(ctx context.Context, logger logging.Logger, r *ProvisioningRunner, ready func()) error {
	if _, err := r.ControllerDeps(); err != nil {
		return err
	}
	runHistory, err := historyCleanup(ctx, logger, r)
	if err != nil {
		return err
	}
	// Historic-job cleanup runs off its own re-lists alongside the expired-job reaper.
	go runHistory()

	if err := runJobCleanup(ctx, r, ready); err != nil {
		logger.Error("job cleanup controller failed", "error", err)
	}
	logger.Info("job cleanup controller stopped")
	// A failed cleanup pass must not take down history cleanup, so keep serving until shutdown.
	<-ctx.Done()
	return nil
}

func runJobCleanup(ctx context.Context, r *ProvisioningRunner, ready func()) error {
	common, err := r.ControllerDeps()
	if err != nil {
		return err
	}
	cleanup, err := controller.ProvideJobCleanup(common, r.historyWriter, r.JobsSettings().ClaimExpiry)
	if err != nil {
		return err
	}
	ready()
	return cleanup.Run(ctx)
}

// historyCleanup builds the historic-job cleanup and returns what runs it
// until ctx is done, which does nothing when no expiration is configured.
//
// Historic-job cleanup is age-based and needs no live events: when NATS is off
// the source is an apiserver informer (watch-fed cache replayed on resync),
// when NATS is on it is a cron-style periodic re-list. Either way each pass
// delivers every job to the handler, which deletes the expired ones. The
// source choice reads the NATS config flag directly, not a subscriber: the
// cleanup has no NATS consumer role and holds no subscriber.
func historyCleanup(ctx context.Context, logger logging.Logger, r *ProvisioningRunner) (func(), error) {
	expiration := r.JobsSettings().HistoryExpiration
	if expiration <= 0 {
		logger.Info("history cleanup disabled", "history_expiration", expiration.String())
		return func() {}, nil
	}
	common, err := r.ControllerDeps()
	if err != nil {
		return nil, err
	}
	source, err := controller.ProvideHistoryJobCleanup(ctx, r.Cfg.NATS.Enabled, common.Client, expiration)
	if err != nil {
		return nil, err
	}
	logger.Info("history cleanup enabled", "expiration", expiration.String())
	return func() { source.Run(ctx.Done()) }, nil
}
