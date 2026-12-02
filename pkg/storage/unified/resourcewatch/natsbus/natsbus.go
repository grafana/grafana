// Package natsbus adapts Grafana's NATS subscriber to the app SDK's resource bus.
package natsbus

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"

	"github.com/grafana/grafana-app-sdk/resourcebus"
	natsclient "github.com/nats-io/nats.go"
	"google.golang.org/protobuf/proto"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/resourcewatch"
)

// ProvideSubscriber allows app wiring to supply the bus without importing the NATS transport into the app.
func ProvideSubscriber(sub nats.Subscriber, onFailure func(error)) resourcebus.Subscriber {
	return New(sub, log.New("resourcebus.nats"), onFailure)
}

// New returns a subscriber backed by sub. A nil interface lets the SDK select the Kubernetes watch when NATS is disabled.
func New(sub nats.Subscriber, logger log.Logger, onFailure func(error)) resourcebus.Subscriber {
	if !nats.Enabled(sub) {
		return nil
	}
	return &subscriber{sub: sub, log: logger, onFailure: onFailure}
}

type subscriber struct {
	sub       nats.Subscriber
	log       log.Logger
	onFailure func(error)
}

var _ resourcebus.Subscriber = (*subscriber)(nil)

func (s *subscriber) Subscribe(ctx context.Context, gvr schema.GroupVersionResource, namespace string,
	handler func(context.Context, resourcebus.Event), opts ...resourcebus.SubscribeOption) (resourcebus.Subscription, error) {
	cfg := resourcebus.NewSubscribeConfig(opts...)
	natsOpts := []nats.SubscribeOption{nats.WithVerifiedReadiness(s.onFailure)}
	if cfg.Group.Name != "" {
		switch cfg.Group.Delivery {
		case resourcebus.GroupDeliveryDefault, resourcebus.GroupDeliveryRoundRobin:
			natsOpts = append(natsOpts, nats.WithQueueGroup(cfg.Group.Name))
		default:
			return nil, fmt.Errorf("%w: NATS does not support group delivery %q", resourcebus.ErrSubscriptionRejected, cfg.Group.Delivery)
		}
	}
	if cfg.OnReconnect != nil {
		natsOpts = append(natsOpts, nats.WithOnReconnect(func() {
			if ctx.Err() == nil {
				cfg.OnReconnect()
			}
		}))
	}

	subject := resourcewatch.Subject(gvr, namespace)
	ctx, cancel := context.WithCancel(ctx)
	sub, err := s.sub.Subscribe(ctx, subject, s.onMessage(ctx, handler), natsOpts...)
	if err != nil {
		cancel()
		return nil, err
	}
	closeSubscription := sync.OnceValue(sub.Unsubscribe)
	stop := context.AfterFunc(ctx, func() { _ = closeSubscription() })
	return subscription{Subscription: sub, close: closeSubscription, stop: stop, cancel: cancel}, nil
}

var verbs = map[resourcepb.WatchNotification_Type]resourcebus.Verb{
	resourcepb.WatchNotification_ADDED:    resourcebus.VerbAdded,
	resourcepb.WatchNotification_MODIFIED: resourcebus.VerbModified,
	resourcepb.WatchNotification_DELETED:  resourcebus.VerbDeleted,
}

func (s *subscriber) onMessage(ctx context.Context, handler func(context.Context, resourcebus.Event)) nats.MessageHandler {
	return func(subject string, data []byte) {
		if ctx.Err() != nil {
			return
		}
		var notification resourcepb.WatchNotification
		if err := proto.Unmarshal(data, &notification); err != nil {
			s.log.Warn("dropping malformed NATS notification", "subject", subject, "error", err)
			return
		}
		verb, ok := verbs[notification.Type]
		if !ok {
			s.log.Warn("dropping NATS notification with unknown type", "subject", subject, "type", notification.Type)
			return
		}
		if notification.Name == "" {
			s.log.Warn("dropping NATS notification without a resource name", "subject", subject)
			return
		}
		handler(ctx, resourcebus.Event{
			Verb:            verb,
			Namespace:       notification.Namespace,
			Name:            notification.Name,
			ResourceVersion: strconv.FormatInt(notification.ResourceVersion, 10),
		})
	}
}

type subscription struct {
	nats.Subscription
	close  func() error
	stop   func() bool
	cancel context.CancelFunc
}

var _ resourcebus.Subscription = subscription{}

func (s subscription) WaitReady(ctx context.Context) error {
	err := s.Subscription.WaitReady(ctx)
	if errors.Is(err, natsclient.ErrPermissionViolation) || errors.Is(err, natsclient.ErrMaxSubscriptionsExceeded) {
		return fmt.Errorf("%w: %w", resourcebus.ErrSubscriptionRejected, err)
	}
	return err
}

func (s subscription) Close() error {
	s.stop()
	s.cancel()
	return s.close()
}
