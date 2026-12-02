package nats

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/grafana/dskit/services"
	natsclient "github.com/nats-io/nats.go"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/grafana/grafana/pkg/infra/log"
)

const SubscriberServiceName = "nats-subscriber"

// MessageHandler receives a message delivered to a subscribed subject. It
// mirrors Publish's (subject, data) shape so callers never touch nats.go types.
type MessageHandler func(subject string, data []byte)

// Subscription is a handle to a subscription that may still be pending.
type Subscription interface {
	// WaitReady must succeed before relying on delivery for a snapshot-to-live
	// handoff. The context must have a deadline.
	WaitReady(ctx context.Context) error
	// Unsubscribe stops delivery and releases the server-side interest.
	Unsubscribe() error
}

// Subscriber hides nats.go types so callers can mock it.
type Subscriber interface {
	Enabler
	// Subscribe delivers every matching message to handler. By default each
	// running subscriber receives its own copy; pass WithQueueGroup to
	// load-balance delivery across a group instead.
	Subscribe(ctx context.Context, subject string, handler MessageHandler, opts ...SubscribeOption) (Subscription, error)
	// Started is closed once the subscriber can subscribe; Subscribe fails
	// until then. Callers built before the service starts wait on it.
	Started() <-chan struct{}
}

// subscribeConfig holds the resolved options for a Subscribe call.
type subscribeConfig struct {
	queue           string
	onReconnect     func()
	verifyReady     bool
	onDeliveryError func(error)
}

// SubscribeOption customises a single Subscribe call.
type SubscribeOption func(*subscribeConfig)

// WithQueueGroup joins the named queue group so the broker load-balances
// matching messages across every subscriber in the group: each message is
// handled once per group rather than once per subscriber.
func WithQueueGroup(queue string) SubscribeOption {
	return func(c *subscribeConfig) { c.queue = queue }
}

// WithOnReconnect registers a callback invoked after the connection
// re-establishes. The nats client auto-resumes the subscription, but events
// published while it was down are missed; a caller uses this to reconcile them
// (e.g. re-list). fn must not block — it runs on the client's reconnect
// goroutine. The callback is removed when the subscription is unsubscribed.
func WithOnReconnect(fn func()) SubscribeOption {
	return func(c *subscribeConfig) { c.onReconnect = fn }
}

// WithVerifiedReadiness makes WaitReady check the broker's permission result
// for this subscription. Messages are delivered after WaitReady succeeds.
// onDeliveryError, when set, is called if delivery terminates unexpectedly.
func WithVerifiedReadiness(onDeliveryError func(error)) SubscribeOption {
	return func(c *subscribeConfig) {
		c.verifyReady = true
		c.onDeliveryError = onDeliveryError
	}
}

// SubscriberService owns the subscriber lifecycle and implements Subscriber. It is a dskit service that bridges to the monolith background-service contract via Run.
type SubscriberService struct {
	services.NamedService
	*connection
	metrics *subscriberMetrics
}

func newSubscriber(logger log.Logger, m *subscriberMetrics, config *Config) *SubscriberService {
	conn := newConnection(roleSubscriber, logger, m.connectionMetrics, config, config.SubscriberCredentials)
	s := &SubscriberService{connection: conn, metrics: m}
	s.NamedService = services.NewBasicService(s.starting, s.running, s.stopping).WithName(SubscriberServiceName)
	return s
}

// ProvideSubscriber builds the subscriber from the shared connection config,
// which carries the bus config, resolves the mode, and exposes the per-role
// credentials. It registers its own metrics.
func ProvideSubscriber(config *Config, reg prometheus.Registerer) *SubscriberService {
	m := newSubscriberMetrics()
	if config.Enabled() {
		reg.MustRegister(m.collectors()...)
	}
	return newSubscriber(log.New("infra.nats.subscriber"), m, config)
}

func (s *SubscriberService) IsDisabled() bool {
	return !s.Enabled()
}

// Run bridges the dskit service into the monolith background-service contract.
func (s *SubscriberService) Run(ctx context.Context) error {
	if err := s.StartAsync(ctx); err != nil {
		return err
	}
	return s.AwaitTerminated(ctx)
}

// stopping drains the connection, which auto-unsubscribes any active
// subscriptions and flushes in-flight handler deliveries.
func (s *SubscriberService) stopping(_ error) error {
	s.close()
	return nil
}

func (s *SubscriberService) Health(_ context.Context) error {
	return s.healthy()
}

func (s *SubscriberService) Subscribe(ctx context.Context, subject string, handler MessageHandler, opts ...SubscribeOption) (Subscription, error) {
	var cfg subscribeConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	var remove func()
	if cfg.onReconnect != nil {
		// Register before SUB so a reconnect during subscription setup cannot be lost.
		onReconnect := cfg.onReconnect
		if cfg.verifyReady {
			onReconnect = func() {
				go s.notifyWhenResubscribed(ctx, cfg)
			}
		}
		remove = s.onReconnect(onReconnect)
	}
	sub, err := s.subscribe(ctx, subject, func(nc *natsclient.Conn, cb natsclient.MsgHandler) (*natsclient.Subscription, error) {
		if cfg.verifyReady {
			if cfg.queue != "" {
				return nc.QueueSubscribeSync(subject, cfg.queue)
			}
			return nc.SubscribeSync(subject)
		}
		if cfg.queue != "" {
			return nc.QueueSubscribe(subject, cfg.queue, cb)
		}
		return nc.Subscribe(subject, cb)
	}, handler, cfg)
	if err != nil {
		if remove != nil {
			remove()
		}
		return nil, err
	}
	if remove != nil {
		// Fire the callback on every reconnect, and stop firing it once this
		// subscription is unsubscribed.
		sub = &reconnectingSubscription{Subscription: sub, remove: remove}
	}
	return sub, nil
}

func (s *SubscriberService) notifyWhenResubscribed(ctx context.Context, cfg subscribeConfig) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := s.get(ctx)
	if err != nil || conn.FlushWithContext(ctx) != nil || ctx.Err() != nil {
		return
	}
	if errors.Is(conn.LastError(), natsclient.ErrMaxSubscriptionsExceeded) && cfg.onDeliveryError != nil {
		cfg.onDeliveryError(natsclient.ErrMaxSubscriptionsExceeded)
		return
	}
	cfg.onReconnect()
}

// reconnectingSubscription unregisters its reconnect callback when unsubscribed.
type reconnectingSubscription struct {
	Subscription
	remove func()
}

func (s *reconnectingSubscription) Unsubscribe() error {
	s.remove()
	return s.Subscription.Unsubscribe()
}

// subscribe centralises the connection lookup, the metrics-instrumented handler
// wrapper, and error accounting shared by Subscribe and QueueSubscribe. The nats
// client re-establishes the subscription automatically on reconnect.
func (s *SubscriberService) subscribe(ctx context.Context, subject string, sub func(*natsclient.Conn, natsclient.MsgHandler) (*natsclient.Subscription, error), handler MessageHandler, cfg subscribeConfig) (Subscription, error) {
	nc, err := s.get(ctx)
	if err != nil {
		return nil, err
	}
	cb := func(msg *natsclient.Msg) {
		s.metrics.messagesReceived.Inc()
		start := time.Now()
		handler(msg.Subject, msg.Data)
		s.metrics.handlerDuration.Observe(time.Since(start).Seconds())
	}
	natsSub, err := sub(nc, cb)
	if err != nil {
		s.metrics.subscribeErrors.Inc()
		if isConnStateErr(err) {
			return nil, fmt.Errorf("subscribe to %q: nats connection not established (status=%s, last_err=%v): %w", subject, nc.Status(), nc.LastError(), err)
		}
		return nil, fmt.Errorf("subscribe to %q: %w", subject, err)
	}
	if !nc.IsConnected() {
		s.log.Warn("subscribed while the nats connection is not established; delivery starts once it connects",
			"subject", subject,
			"status", nc.Status(),
			"last_err", nc.LastError())
	}
	ready := &readySubscription{Subscription: natsSub, conn: nc}
	if cfg.verifyReady {
		ready.verified = &verifiedDelivery{ctx: ctx, deliver: cb, onError: cfg.onDeliveryError}
	}
	return ready, nil
}

type readySubscription struct {
	*natsclient.Subscription
	conn     *natsclient.Conn
	verified *verifiedDelivery
}

type verifiedDelivery struct {
	ctx     context.Context
	deliver natsclient.MsgHandler
	onError func(error)
	mu      sync.Mutex
	started bool
}

// WaitReady lets snapshot-to-live consumers wait until the server has processed
// SUB. Ordinary subscribers can still queue subscriptions while disconnected.
func (s *readySubscription) WaitReady(ctx context.Context) error {
	if s.verified == nil {
		return s.conn.FlushWithContext(ctx)
	}
	delivery := s.verified
	delivery.mu.Lock()
	defer delivery.mu.Unlock()
	if delivery.started {
		return nil
	}
	if err := s.conn.FlushWithContext(ctx); err != nil {
		return err
	}
	// This rejection is reported for the connection, without a subject.
	if errors.Is(s.conn.LastError(), natsclient.ErrMaxSubscriptionsExceeded) {
		return natsclient.ErrMaxSubscriptionsExceeded
	}
	// A PONG alone also succeeds when the broker rejects this SUB. Read the
	// subscription's permission state and retain any first queued message.
	first, err := s.NextMsg(0)
	if errors.Is(err, natsclient.ErrSlowConsumer) {
		first, err = s.NextMsg(0)
	}
	if err != nil && !errors.Is(err, natsclient.ErrTimeout) {
		return err
	}
	delivery.started = true
	go delivery.run(s.Subscription, first)
	return nil
}

func (d *verifiedDelivery) run(sub *natsclient.Subscription, first *natsclient.Msg) {
	if first != nil && d.ctx.Err() == nil {
		d.deliver(first)
	}
	for d.ctx.Err() == nil {
		msg, err := sub.NextMsgWithContext(d.ctx)
		if errors.Is(err, natsclient.ErrSlowConsumer) {
			continue
		}
		if err != nil {
			if d.ctx.Err() == nil && d.onError != nil {
				d.onError(err)
			}
			return
		}
		d.deliver(msg)
	}
}
