package provisioning

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"slices"
	"strconv"
	"time"

	natsclient "github.com/nats-io/nats.go"
	"github.com/open-feature/go-sdk/openfeature"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-app-sdk/operator"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/grafana/grafana-app-sdk/resourcebus"
	sdknats "github.com/grafana/grafana-app-sdk/resourcebus/nats"
	apisprovisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/controller"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/informer"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/storage/unified/informer/natsbus"
)

var ConnectionOperator = NewConnectionOperator(withRegisteredRunnerOptions())

// NewConnectionOperator declares the connection operator with services its
// host supplies. In the Grafana server it needs [WithConnectionFactory]: the
// default factory decrypts through the secrets service with token exchange,
// which loopback clients do not provide.
func NewConnectionOperator(opts ...Option) runner.Operator {
	return runner.Operator{
		Name:        "provisioning-connection",
		Description: "Watch provisioning connections",
		Logger:      "provisioning-connection-controller",
		Defaults:    operatorDefaults,
		Build: func(rt *runner.Runtime) (*runner.Parts, error) {
			r, err := newProvisioningRunner(rt, opts...)
			if err != nil {
				return nil, err
			}
			return &runner.Parts{Run: func(ctx context.Context, ready func()) error {
				return runConnectionController(ctx, r, ready)
			}}, nil
		},
	}
}

func runConnectionController(ctx context.Context, r *ProvisioningRunner, ready func()) error {
	common, err := r.ControllerDeps()
	if err != nil {
		return err
	}

	connInformer, err := r.ControllerInformer(apisprovisioning.ConnectionResourceInfo.GroupVersionResource())
	if err != nil {
		return err
	}

	connectionFactory, err := r.ConnectionFactory()
	if err != nil {
		return fmt.Errorf("failed to setup connection factory: %w", err)
	}

	deps := controller.ConnectionControllerDeps{
		Deps:              common,
		Informer:          connInformer,
		ConnectionFactory: connectionFactory,
	}
	if nats.Enabled(common.Subscriber) && openfeature.NewDefaultClient().Boolean(ctx, featuremgmt.FlagAppPlatformSdkNatsInformers, false, openfeature.TransactionContext(ctx)) {
		// Join the legacy Connection workers' queue during rolling upgrades.
		bus, err := natsbus.ProvideSubscriber(common.Subscriber, sdknats.WithQueueGroupName(
			func(group string, _ schema.GroupVersionResource, _ string) string { return group },
		))
		if err != nil {
			return err
		}
		return runSDKConnectionController(ctx, r, deps, bus, ready)
	}
	connController, err := controller.ProvideConnectionController(deps)
	if err != nil {
		return err
	}

	return connController.Run(ctx, r.Options.Workers, ready)
}

func runSDKConnectionController(ctx context.Context, r *ProvisioningRunner, deps controller.ConnectionControllerDeps, bus resourcebus.Subscriber, ready func()) error {
	group := resourcebus.Group{
		Name:     informer.QueueGroup,
		Delivery: resourcebus.GroupDeliveryRoundRobin,
	}
	recovery := operator.NewBusRecovery(connectionRecoverySubscriber{bus}, group, operator.BusRecoveryDefaults{
		AllowDegradedStart: true,
		KeyListerFactory:   connectionKeysFactory(deps.Keys),
	})
	config := runner.NewSDKAppConfig(*r.provisioningRESTCfg, recovery)

	return controller.RunConnectionApp(ctx, deps, config, r.Options.Workers, ready)
}

type connectionRecoverySubscriber struct{ resourcebus.Subscriber }

func (s connectionRecoverySubscriber) Subscribe(ctx context.Context, gvr schema.GroupVersionResource, namespace string,
	handler func(context.Context, resourcebus.Event), opts ...resourcebus.SubscribeOption) (resourcebus.Subscription, error) {
	config := resourcebus.NewSubscribeConfig(opts...)
	denied := make(chan error, 1)
	opts = append(slices.Clone(opts), resourcebus.WithOnTerminalError(func(err error) {
		if errors.Is(err, natsclient.ErrPermissionViolation) {
			select {
			case denied <- err:
			default:
			}
		} else if config.OnTerminalError != nil {
			config.OnTerminalError(err)
		}
	}))
	open := func(ctx context.Context) (resourcebus.Subscription, error) {
		return s.Subscriber.Subscribe(ctx, gvr, namespace, handler, opts...)
	}
	subCtx, cancel := context.WithCancel(ctx)
	sub, err := open(subCtx)
	if err != nil || sub == nil {
		cancel()
		return sub, connectionSubscriptionStartupError(err)
	}
	recovery := &connectionRecoverySubscription{initial: sub, cancel: cancel, done: make(chan struct{})}
	go recovery.run(subCtx, open, config, denied)
	return recovery, nil
}

// The Connection controller keeps its SDK informer and workers while this
// subscription replaces a live stream that the broker denied on reconnect.
type connectionRecoverySubscription struct {
	initial  resourcebus.Subscription
	cancel   context.CancelFunc
	done     chan struct{}
	closeErr error
}

func (s *connectionRecoverySubscription) WaitReady(ctx context.Context) error {
	return connectionSubscriptionStartupError(s.initial.WaitReady(ctx))
}

func (s *connectionRecoverySubscription) Close() error {
	s.cancel()
	<-s.done
	return s.closeErr
}

func (s *connectionRecoverySubscription) run(ctx context.Context, open func(context.Context) (resourcebus.Subscription, error), config resourcebus.SubscribeConfig, denied <-chan error) {
	defer close(s.done)
	active := s.initial
	for {
		select {
		case <-ctx.Done():
			s.closeErr = active.Close()
			return
		case err := <-denied:
			logging.FromContext(ctx).Warn("Connection NATS subscription denied on reconnect, continuing LIST recovery", "error", err)
		}
		closeConnectionSubscription(ctx, active)
		var err error
		active, err = retryConnectionSubscription(ctx, open)
		if err != nil {
			if ctx.Err() == nil && config.OnTerminalError != nil {
				config.OnTerminalError(err)
			}
			return
		}
		if ctx.Err() == nil && config.OnReconnect != nil {
			// Catch up on changes made while the broker denied subscription.
			config.OnReconnect()
		}
	}
}

func retryConnectionSubscription(ctx context.Context, open func(context.Context) (resourcebus.Subscription, error)) (resourcebus.Subscription, error) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
		sub, err := open(ctx)
		if err == nil && sub == nil {
			return nil, fmt.Errorf("%w: subscriber returned no Connection subscription", resourcebus.ErrSubscriptionRejected)
		}
		if err == nil {
			readyCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err = sub.WaitReady(readyCtx)
			cancel()
		}
		if err == nil {
			return sub, nil
		}
		if sub != nil {
			closeConnectionSubscription(ctx, sub)
		}
		if errors.Is(err, resourcebus.ErrSubscriptionRejected) && !errors.Is(err, natsclient.ErrPermissionViolation) {
			return nil, err
		}
		logging.FromContext(ctx).Debug("Connection NATS subscription still unavailable", "error", err)
	}
}

func closeConnectionSubscription(ctx context.Context, sub resourcebus.Subscription) {
	if err := sub.Close(); err != nil {
		logging.FromContext(ctx).Warn("Failed to close Connection NATS subscription", "error", err)
	}
}

func connectionSubscriptionStartupError(err error) error {
	// Retry an explicit broker denial while Connection health and token
	// refreshes continue through LIST. Keep other rejection causes visible.
	if errors.Is(err, resourcebus.ErrSubscriptionRejected) && errors.Is(err, natsclient.ErrPermissionViolation) {
		return fmt.Errorf("NATS denied the Connection subscription: %w", natsclient.ErrPermissionViolation)
	}
	return err
}

// connectionKeysFactory adapts the host's cluster-wide, unfiltered keys lister.
func connectionKeysFactory(keys keysapi.Lister) operator.KeyListerFactory {
	if keys == nil {
		return nil
	}
	return func(_ resource.Kind, opts operator.ClientListerOptions) (operator.ResourceKeyLister, error) {
		scope := opts.ListWatchOptions
		if scope.Namespace != resource.NamespaceAll || len(scope.LabelFilters) != 0 || len(scope.FieldSelectors) != 0 {
			return nil, operator.ErrProjectionUnsupported
		}
		return connectionKeysLister{keys}, nil
	}
}

type connectionKeysLister struct{ keysapi.Lister }

func (l connectionKeysLister) ListKeys(ctx context.Context) (string, iter.Seq2[operator.ResourceKey, error]) {
	version, keys := l.Lister.ListKeys(ctx)
	rv := strconv.FormatInt(version, 10)
	if keys == nil {
		return rv, nil
	}
	return rv, func(yield func(operator.ResourceKey, error) bool) {
		for key, err := range keys {
			if errors.Is(err, keysapi.ErrUnsupported) {
				err = fmt.Errorf("%w: %w", operator.ErrProjectionUnsupported, err)
			}
			if err != nil {
				yield(operator.ResourceKey{}, err)
				return
			}
			if !yield(operator.ResourceKey{Namespace: key.Namespace, Name: key.Name, ResourceVersion: key.ResourceVersion}, nil) {
				return
			}
		}
	}
}
