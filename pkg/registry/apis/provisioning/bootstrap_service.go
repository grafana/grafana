package provisioning

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/grafana/grafana-app-sdk/logging"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	clientrest "k8s.io/client-go/rest"

	provisioningv0alpha1 "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	clientset "github.com/grafana/grafana/apps/provisioning/pkg/generated/clientset/versioned"
	"github.com/grafana/grafana/pkg/registry"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/bootstrap"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/setting"
)

// BootstrapServiceName is the background-service module name of [BootstrapService].
const BootstrapServiceName = "provisioning-bootstrap"

var _ registry.CanBeDisabled = (*BootstrapService)(nil)

// BootstrapService registers, updates or removes the repository configured by
// [provisioning] bootstrap_path in every org once the provisioning API is
// served, then closes [BootstrapService.Done]. It keeps reconciling on an
// interval afterwards, so an org created later gets its own repository.
type BootstrapService struct {
	*loopbackService

	registrar bootstrap.Registrar
	interval  time.Duration
	done      chan struct{}
	closeDone func()

	clientset func(restConfig *clientrest.Config) (clientset.Interface, error)
}

// ProvideBootstrapService is called by Wire. Depending on the builder orders it
// after [RegisterAPIService], which registers the provisioning API group with
// the API server.
func ProvideBootstrapService(cfg *setting.Cfg, builder *APIBuilder, orgSvc org.Service) (*BootstrapService, error) {
	done := make(chan struct{})
	s := &BootstrapService{
		done:      done,
		closeDone: sync.OnceFunc(func() { close(done) }),
		clientset: newBootstrapClientset,
	}
	// cfg is only read when provisioning is enabled, which the builder stands for.
	if builder != nil {
		registrar, err := bootstrapRegistrarFromSettings(cfg, orgSvc)
		if err != nil {
			return nil, err
		}
		s.registrar = registrar
		s.interval = resyncInterval(cfg.ProvisioningControllerResyncInterval)
		builder.bootstrapDone = done
	}
	// Done is closed on every path, including shutdown before the API is
	// served, so nothing waits on it forever.
	s.loopbackService = newLoopbackService(BootstrapServiceName, builder, s.runController)
	s.onStop = s.closeDone
	return s, nil
}

// IsDisabled implements registry.CanBeDisabled. disable_controllers does not
// disable it: the bootstrap repository is configuration, not a controller.
func (s *BootstrapService) IsDisabled() bool {
	return s.builder == nil
}

// Done is closed once the bootstrap repository has been reconciled, whether or
// not that succeeded, so a changed or cleared bootstrap_path is applied before
// the repository controller syncs the repository it replaces.
func (s *BootstrapService) Done() <-chan struct{} {
	return s.done
}

func (s *BootstrapService) runController(ctx context.Context, restConfig *clientrest.Config) error {
	repos := s.reconcile(ctx, restConfig)
	s.closeDone()

	// Keeps this module Running, which dskit requires of a dependency, and gives
	// an org created after startup its own repository: nothing publishes an
	// org-created event to subscribe to instead.
	if repos != nil {
		s.registrar.Run(ctx, repos, s.interval)
	}
	<-ctx.Done()
	return nil
}

// reconcile returns the namespace-to-client function the periodic run reuses, or nil when
// there is nothing to reconcile.
func (s *BootstrapService) reconcile(ctx context.Context, restConfig *clientrest.Config) func(string) bootstrap.Repositories {
	// Runs with no path configured too, to remove repositories a previous run registered.
	if !s.registrar.Reconcilable() {
		return nil
	}

	logger := logging.FromContext(ctx).With("path", s.registrar.Path)
	client, err := s.clientset(restConfig)
	if err != nil {
		logger.Error("failed to reconcile bootstrap repositories", "error", err)
		return nil
	}

	repositories := client.ProvisioningV0alpha1().Repositories
	repos := func(namespace string) bootstrap.Repositories { return repositories(namespace) }
	// Org deletion does not remove provisioning repositories, and a deleted org never appears
	// in the org list again, so the orphans are found by listing every namespace.
	s.registrar.Existing = func(ctx context.Context) ([]provisioningv0alpha1.Repository, error) {
		list, err := repositories(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, err
		}
		return list.Items, nil
	}

	// Never fatal: a rejected bootstrap repository must not keep the instance down.
	if err := s.registrar.Reconcile(ctx, repos); err != nil {
		logger.Error("failed to reconcile bootstrap repositories", "error", err)
	}
	return repos
}

func newBootstrapClientset(restConfig *clientrest.Config) (clientset.Interface, error) {
	client, err := clientset.NewForConfig(restConfig)
	if err != nil {
		return nil, fmt.Errorf("create provisioning clientset: %w", err)
	}
	return client, nil
}
