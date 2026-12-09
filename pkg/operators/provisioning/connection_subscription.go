package provisioning

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	natsclient "github.com/nats-io/nats.go"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-app-sdk/resourcebus"
)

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
