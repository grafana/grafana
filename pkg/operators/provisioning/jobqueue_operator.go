package provisioning

import (
	"context"
	"fmt"
	"time"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana/pkg/operators/runner"
	"k8s.io/client-go/tools/cache"
)

var JobQueueOperator = NewJobQueueOperator(withRegisteredRunnerOptions())

// NewJobQueueOperator declares the job queue operator with services its host
// supplies. In the Grafana server it needs [WithRepositoryFactory],
// [WithResourceClients] and [WithResourceLister], which loopback clients
// cannot build.
func NewJobQueueOperator(opts ...Option) runner.Operator {
	return runner.Operator{
		Name:        "provisioning-jobqueue",
		Description: "Pick and execute provisioning jobs using lease-based claiming",
		Logger:      "provisioning-jobqueue-controller",
		Defaults:    operatorDefaults,
		Build: func(rt *runner.Runtime) (*runner.Parts, error) {
			r, err := newProvisioningRunner(rt, opts...)
			if err != nil {
				return nil, err
			}
			manifestServices, err := r.manifestServices()
			if err != nil {
				return nil, err
			}
			return &runner.Parts{
				Services: manifestServices,
				Run: func(ctx context.Context, ready func()) error {
					return runJobQueueController(ctx, rt.Logger, r, ready)
				},
				// Running jobs get their full timeout to finish before the process exits.
				ShutdownTimeout: r.JobQueueConfig().MaxJobTimeout + 30*time.Second,
			}, nil
		},
	}
}

func runJobQueueController(ctx context.Context, logger logging.Logger, r *ProvisioningRunner, ready func()) error {
	queue, err := buildJobQueue(r)
	if err != nil {
		return fmt.Errorf("build job queue: %w", err)
	}

	queueDone := make(chan struct{})
	go func() {
		defer close(queueDone)
		if err := queue.Run(ctx); err != nil {
			logger.Error("job driver failed", "error", err)
		}
		logger.Info("job driver stopped")
	}()

	// The sync only fails once ctx is done, which is a shutdown, not a failure.
	if !cache.WaitForCacheSync(ctx.Done(), queue.HasSynced) {
		<-queueDone
		return context.Cause(ctx)
	}
	ready()
	<-queueDone
	return nil
}
