package provisioning

import (
	"context"
	"time"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-app-sdk/operator"
	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/controller"
)

// JobsOperator runs the expired-job and historic-job cleanup.
var JobsOperator = NewJobsOperator(withRegisteredRunnerOptions())

// NewJobsOperator declares the jobs operator with services its host supplies.
// Historic-job cleanup is off when [JobsSettings.HistoryExpiration] is not
// positive.
func NewJobsOperator(opts ...Option) runner.Operator {
	return runner.Operator{
		Name:        "provisioning-jobs",
		Description: "Manage provisioning job and history cleanup",
		Logger:      "provisioning-job-controller",
		Defaults:    operatorDefaults,
		NoNATS:      true,
		Build: func(rt *runner.Runtime) (*runner.Parts, error) {
			r, err := newProvisioningRunner(rt, opts...)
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
}

func runJobController(ctx context.Context, logger logging.Logger, r *ProvisioningRunner, ready func()) error {
	common, err := r.ControllerDeps()
	if err != nil {
		return err
	}
	runHistory, err := historyCleanup(ctx, logger, r)
	if err != nil {
		return err
	}
	cleanup, err := controller.ProvideJobCleanup(common, r.historyWriter, r.JobsSettings().ClaimExpiry)
	if err != nil {
		return err
	}

	// Historic-job cleanup runs off its own re-lists alongside the expired-job reaper.
	historyDone := make(chan struct{})
	go func() {
		defer close(historyDone)
		runHistory()
	}()
	ready()
	if err := cleanup.Run(ctx); err != nil && ctx.Err() == nil {
		logger.Error("job cleanup controller failed", "error", err)
	}
	logger.Info("job cleanup controller stopped")
	// A failed cleanup pass must not take down history cleanup, so keep serving until shutdown.
	<-ctx.Done()
	// The API server may stop once this returns, so history cleanup must be done with it first.
	<-historyDone
	return nil
}

// historyCleanup builds the historic-job cleanup and returns what runs it
// until ctx is done, which does nothing when no expiration is configured.
//
// With the SDK flag enabled, cleanup uses a periodic LIST. Otherwise it
// uses an API server watch when NATS is off and a periodic LIST when NATS is on.
// Cleanup needs no live NATS subscription in any mode.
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
	config := runner.NewSDKAppConfig(
		*r.provisioningRESTCfg,
		operator.NewPeriodicList(operator.PeriodicListOptions{}),
	)
	cleanup, err := controller.ProvideHistoryJobCleanup(ctx, r.Cfg.NATS.Enabled, common.Client, expiration, config)
	if err != nil {
		return nil, err
	}
	logger.Info("history cleanup enabled", "expiration", expiration.String())
	return func() {
		if err := cleanup.Run(ctx); err != nil && ctx.Err() == nil {
			logger.Error("history cleanup failed", "error", err)
		}
	}, nil
}
