package provisioning

import (
	"context"
	"fmt"

	"github.com/grafana/grafana/apps/provisioning/pkg/repository"

	apisprovisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/controller"
)

var RepoOperator = NewRepoOperator(withRegisteredRunnerOptions())

// NewRepoOperator declares the repository operator with services its host
// supplies. In the Grafana server it needs [WithRepositoryFactory],
// [WithConnectionFactory], [WithResourceClients] and [WithResourceLister],
// which loopback clients cannot build.
func NewRepoOperator(opts ...Option) runner.Operator {
	return runner.Operator{
		Name:        "provisioning-repo",
		Description: "Watch provisioning repositories",
		Logger:      "provisioning-repo-controller",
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
					return runRepoController(ctx, r, ready)
				},
			}, nil
		},
	}
}

func runRepoController(ctx context.Context, r *ProvisioningRunner, ready func()) error {
	common, err := r.ControllerDeps()
	if err != nil {
		return err
	}

	repoInformer, err := r.ControllerInformer(apisprovisioning.RepositoryResourceInfo.GroupVersionResource())
	if err != nil {
		return err
	}

	clients, err := r.ResourceClients()
	if err != nil {
		return fmt.Errorf("failed to get clients: %w", err)
	}

	resourceLister, err := r.ResourceLister()
	if err != nil {
		return err
	}

	repoFactory, err := r.RepositoryFactory()
	if err != nil {
		return fmt.Errorf("failed to get repository factory: %w", err)
	}

	connectionFactory, err := r.ConnectionFactory()
	if err != nil {
		return fmt.Errorf("failed to get connection factory: %w", err)
	}

	validator, err := r.RepositoryValidator()
	if err != nil {
		return err
	}

	quotaGetter, err := r.QuotaGetter()
	if err != nil {
		return fmt.Errorf("failed to get quota getter: %w", err)
	}

	settings := r.RepositorySettings()
	repoController, err := controller.ProvideRepositoryController(controller.RepositoryControllerDeps{
		Deps:                          common,
		Informer:                      repoInformer,
		RepoFactory:                   repoFactory,
		ConnectionFactory:             connectionFactory,
		ResourceLister:                resourceLister,
		Clients:                       clients,
		Validator:                     validator,
		QuotaGetter:                   quotaGetter,
		IncrementalPolicy:             repository.NewIncrementalSyncPolicy(settings.MaxIncrementalChanges),
		ParallelOperations:            settings.ParallelOperations,
		MinSyncInterval:               settings.MinSyncInterval,
		WebhookSecretRotationInterval: settings.WebhookSecretRotationInterval,
	})
	if err != nil {
		return err
	}

	return repoController.Run(ctx, r.Options.Workers, ready, func() {})
}
