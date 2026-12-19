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
	opts = slices.Clip(slices.Clone(opts))
	open := func(ctx context.Context) (connectionSubscriptionAttempt, error) {
		// Keep a rejected attempt's denial separate from the active subscription.
		denied := make(chan error, 1)
		attemptOpts := append(opts, resourcebus.WithOnTerminalError(func(err error) {
			if errors.Is(err, natsclient.ErrPermissionViolation) {
				select {
				case denied <- err:
				default:
				}
			} else if config.OnTerminalError != nil {
				config.OnTerminalError(err)
			}
		}))
		sub, err := s.Subscriber.Subscribe(ctx, gvr, namespace, handler, attemptOpts...)
		return connectionSubscriptionAttempt{Subscription: sub, denied: denied}, err
	}
	subCtx, cancel := context.WithCancel(ctx)
	initial, err := open(subCtx)
	if err != nil || initial.Subscription == nil {
		cancel()
		return initial.Subscription, connectionSubscriptionStartupError(err)
	}
	recovery := &connectionRecoverySubscription{initial: initial, cancel: cancel, done: make(chan struct{})}
	go recovery.run(subCtx, open, config)
	return recovery, nil
}

type connectionSubscriptionAttempt struct {
	resourcebus.Subscription
	denied <-chan error
}

// The Connection controller keeps its SDK informer and workers while this
// subscription replaces a live stream that the broker denied on reconnect.
type connectionRecoverySubscription struct {
	initial  connectionSubscriptionAttempt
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

func (s *connectionRecoverySubscription) run(ctx context.Context, open func(context.Context) (connectionSubscriptionAttempt, error), config resourcebus.SubscribeConfig) {
	defer close(s.done)
	active := s.initial
	for {
		select {
		case <-ctx.Done():
			s.closeErr = active.Close()
			return
		case err := <-active.denied:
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

func retryConnectionSubscription(ctx context.Context, open func(context.Context) (connectionSubscriptionAttempt, error)) (connectionSubscriptionAttempt, error) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return connectionSubscriptionAttempt{}, ctx.Err()
		case <-ticker.C:
		}
		sub, err := open(ctx)
		if err == nil && sub.Subscription == nil {
			return connectionSubscriptionAttempt{}, fmt.Errorf("%w: subscriber returned no Connection subscription", resourcebus.ErrSubscriptionRejected)
		}
		if err == nil {
			readyCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err = sub.WaitReady(readyCtx)
			cancel()
		}
		if err == nil {
			return sub, nil
		}
		if sub.Subscription != nil {
			closeConnectionSubscription(ctx, sub)
		}
		if errors.Is(err, resourcebus.ErrSubscriptionRejected) && !errors.Is(err, natsclient.ErrPermissionViolation) {
			return connectionSubscriptionAttempt{}, err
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
