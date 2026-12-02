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
// onDeliveryError, when set, is called if delivery or reconnect verification
// fails. WithOnReconnect also signals when delivery resumes after client drops.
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
	nc, err := s.get(ctx)
	if err != nil {
		return nil, err
	}
	deliver := func(msg *natsclient.Msg) {
		s.metrics.messagesReceived.Inc()
		start := time.Now()
		handler(msg.Subject, msg.Data)
		s.metrics.handlerDuration.Observe(time.Since(start).Seconds())
	}

	var verified *verifiedSubscription
	if cfg.verifyReady {
		deliveryCtx, cancel := context.WithCancel(ctx)
		verified = &verifiedSubscription{
			ctx:     deliveryCtx,
			cancel:  cancel,
			deliver: deliver,
			onError: cfg.onDeliveryError,
			onGap:   cfg.onReconnect,
		}
	}

	var removeReconnect func()
	if cfg.onReconnect != nil {
		// Register before SUB so a reconnect during subscription setup cannot be lost.
		onReconnect := cfg.onReconnect
		if verified != nil {
			onReconnect = func() { go notifyWhenResubscribed(verified.ctx, nc.FlushWithContext, cfg) }
		}
		removeReconnect = s.onReconnect(onReconnect)
	}
	var raw *natsclient.Subscription
	switch {
	case cfg.verifyReady && cfg.queue != "":
		raw, err = nc.QueueSubscribeSync(subject, cfg.queue)
	case cfg.verifyReady:
		raw, err = nc.SubscribeSync(subject)
	case cfg.queue != "":
		raw, err = nc.QueueSubscribe(subject, cfg.queue, deliver)
	default:
		raw, err = nc.Subscribe(subject, deliver)
	}
	if err != nil {
		if verified != nil {
			verified.cancel()
		}
		if removeReconnect != nil {
			removeReconnect()
		}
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
	ready := &readySubscription{Subscription: raw, conn: nc}
	var sub Subscription = ready
	if verified != nil {
		verified.readySubscription = ready
		verified.close = sync.OnceValue(raw.Unsubscribe)
		// Unsubscribe wakes the receive loop when the subscription is canceled.
		context.AfterFunc(verified.ctx, func() { _ = verified.close() })
		sub = verified
	}
	if removeReconnect != nil {
		sub = &reconnectingSubscription{Subscription: sub, remove: removeReconnect}
	}
	return sub, nil
}

type readySubscription struct {
	*natsclient.Subscription
	conn *natsclient.Conn
}

// WaitReady waits for the server to process the subscription command.
func (s *readySubscription) WaitReady(ctx context.Context) error {
	return s.conn.FlushWithContext(ctx)
}

type verifiedSubscription struct {
	*readySubscription
	ctx     context.Context
	cancel  context.CancelFunc
	close   func() error
	deliver natsclient.MsgHandler
	onError func(error)
	onGap   func()
	mu      sync.Mutex
	started bool
}

func (s *verifiedSubscription) WaitReady(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if s.started {
		return nil
	}
	if err := s.readySubscription.WaitReady(ctx); err != nil {
		return err
	}
	// The server can reply to PING even if it rejected SUB. A nonblocking
	// read surfaces that subscription's permission error or a queued message.
	// Subjectless broker-limit errors are logged and counted by the connection.
	first, err := s.NextMsg(0)
	if errors.Is(err, natsclient.ErrSlowConsumer) {
		first, err = s.NextMsg(0)
	}
	if err != nil && !errors.Is(err, natsclient.ErrTimeout) {
		return err
	}
	s.started = true
	go s.run(first)
	return nil
}

func (s *verifiedSubscription) Unsubscribe() error {
	s.cancel()
	return s.close()
}

func (s *verifiedSubscription) run(first *natsclient.Msg) {
	// Msgs wakes on a broker permission error while waiting for messages.
	if first != nil && s.ctx.Err() == nil {
		s.deliver(first)
	}
	for s.ctx.Err() == nil {
		for msg, err := range s.Msgs() {
			if s.ctx.Err() != nil {
				return
			}
			switch {
			case errors.Is(err, natsclient.ErrSlowConsumer):
				if s.onGap != nil {
					s.onGap()
				}
			case err != nil:
				if s.onError != nil {
					s.onError(err)
				}
				return
			default:
				s.deliver(msg)
			}
		}
	}
}

func notifyWhenResubscribed(ctx context.Context, flush func(context.Context) error, cfg subscribeConfig) {
	readyCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err := flush(readyCtx)
	if ctx.Err() != nil {
		return
	}
	if err != nil && cfg.onDeliveryError != nil {
		cfg.onDeliveryError(fmt.Errorf("verify NATS subscription after reconnect: %w", err))
		return
	}
	// Callers without a failure callback can still request catch-up.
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
