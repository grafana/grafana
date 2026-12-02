package nats

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	natsserver "github.com/nats-io/nats-server/v2/server"
	natsclient "github.com/nats-io/nats.go"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/setting"
)

func TestSubscriptionWaitReady(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts []SubscribeOption
	}{
		{name: "plain"},
		{name: "reconnect", opts: []SubscribeOption{WithOnReconnect(func() {})}},
		{name: "verified", opts: []SubscribeOption{WithVerifiedReadiness(nil)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("acknowledges capture before first publish", func(t *testing.T) {
				srv := startTestServer(t)
				pub := newTestPublisher(t, srv)
				subscriber := newTestSubscriber(t, srv)
				received := make(chan []byte, 1)
				sub, err := subscriber.Subscribe(t.Context(), "grafana.ready", func(_ string, data []byte) { received <- data }, tc.opts...)
				require.NoError(t, err)
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				require.NoError(t, sub.WaitReady(ctx))
				require.NoError(t, pub.Publish(ctx, "grafana.ready", []byte("first")))
				select {
				case data := <-received:
					require.Equal(t, "first", string(data))
				case <-ctx.Done():
					t.Fatal("subscription acknowledged without establishing capture")
				}
			})

			t.Run("local subscription is not readiness", func(t *testing.T) {
				cfg := setting.NATSSettings{Enabled: true, Mode: setting.NATSModeExternal, ClientURLs: []string{"nats://127.0.0.1:1"}}
				subscriber := newSubscriber(log.NewNopLogger(), newSubscriberMetrics(), newConfig(cfg, nil))
				t.Cleanup(subscriber.close)
				require.NoError(t, subscriber.starting(t.Context()))
				sub, err := subscriber.Subscribe(t.Context(), "grafana.ready", func(string, []byte) {}, tc.opts...)
				require.NoError(t, err)
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
				defer cancel()
				require.ErrorIs(t, sub.WaitReady(ctx), context.DeadlineExceeded)
			})
		})
	}
}

func TestVerifiedSubscriptionRejectsDeniedSubject(t *testing.T) {
	server, err := natsserver.NewServer(&natsserver.Options{
		DontListen: true, NoLog: true, NoSigs: true, NoAuthUser: "pilot",
		Users: []*natsserver.User{{
			Username: "pilot",
			Permissions: &natsserver.Permissions{Subscribe: &natsserver.SubjectPermission{
				Allow: []string{"grafana.allowed"},
			}},
		}},
	})
	require.NoError(t, err)
	go server.Start()
	t.Cleanup(server.Shutdown)
	require.True(t, server.ReadyForConnections(time.Second))
	subscriber := newTestSubscriber(t, server)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	denied, err := subscriber.Subscribe(ctx, "grafana.denied", func(string, []byte) {}, WithVerifiedReadiness(nil))
	require.NoError(t, err)
	defer func() { require.NoError(t, denied.Unsubscribe()) }()
	require.ErrorIs(t, denied.WaitReady(ctx), natsclient.ErrPermissionViolation)

	allowed, err := subscriber.Subscribe(ctx, "grafana.allowed", func(string, []byte) {}, WithVerifiedReadiness(nil))
	require.NoError(t, err)
	defer func() { require.NoError(t, allowed.Unsubscribe()) }()
	require.NoError(t, allowed.WaitReady(ctx))
}

func TestVerifiedSubscriptionCancellationStopsReceive(t *testing.T) {
	subscriber := newTestSubscriber(t, startTestServer(t))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sub, err := subscriber.Subscribe(ctx, "grafana.canceled", func(string, []byte) {}, WithVerifiedReadiness(nil))
	require.NoError(t, err)
	ready, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	require.NoError(t, sub.WaitReady(ready))

	cancel()
	require.Eventually(t, func() bool {
		return !sub.(*verifiedSubscription).IsValid()
	}, time.Second, time.Millisecond)
	require.NoError(t, sub.Unsubscribe())
}

func TestVerifiedSubscriptionReportsPermissionDeniedAfterReconnect(t *testing.T) {
	const subject = "grafana.allowed-at-start"
	denied, err := natsserver.NewServer(&natsserver.Options{
		Host: "127.0.0.1", Port: natsserver.RANDOM_PORT, NoLog: true, NoSigs: true, NoAuthUser: "pilot",
		Users: []*natsserver.User{{
			Username: "pilot",
			Permissions: &natsserver.Permissions{Subscribe: &natsserver.SubjectPermission{
				Deny: []string{subject},
			}},
		}},
	})
	require.NoError(t, err)
	go denied.Start()
	t.Cleanup(denied.Shutdown)
	require.True(t, denied.ReadyForConnections(time.Second))

	broker, err := natsserver.NewServer(&natsserver.Options{
		Host: "127.0.0.1", Port: natsserver.RANDOM_PORT, NoLog: true, NoSigs: true,
	})
	require.NoError(t, err)
	go broker.Start()
	t.Cleanup(broker.Shutdown)
	require.True(t, broker.ReadyForConnections(time.Second))

	cfg := setting.NATSSettings{Enabled: true, Mode: setting.NATSModeExternal, ClientURLs: []string{broker.ClientURL()}}
	subscriber := newSubscriber(log.NewNopLogger(), newSubscriberMetrics(), newConfig(cfg, nil))
	t.Cleanup(subscriber.close)
	require.NoError(t, subscriber.starting(t.Context()))

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	failed := make(chan error, 1)
	received := make(chan struct{}, 1)
	sub, err := subscriber.Subscribe(ctx, subject, func(_ string, _ []byte) {
		received <- struct{}{}
	}, WithVerifiedReadiness(func(err error) {
		failed <- err
	}), WithOnReconnect(func() {}))
	require.NoError(t, err)
	defer func() { require.NoError(t, sub.Unsubscribe()) }()
	require.NoError(t, sub.WaitReady(ctx))

	pub := newTestPublisher(t, broker)
	require.NoError(t, pub.Publish(ctx, subject, []byte("before reconnect")))
	select {
	case <-received:
	case <-ctx.Done():
		t.Fatal("subscription never delivered on the first broker")
	}

	conn, err := subscriber.get(ctx)
	require.NoError(t, err)
	require.NoError(t, conn.SetServerPool([]string{denied.ClientURL()}))
	require.NoError(t, conn.ForceReconnect())
	select {
	case err := <-failed:
		require.ErrorIs(t, err, natsclient.ErrPermissionViolation)
		require.Equal(t, denied.ClientURL(), conn.ConnectedUrl())
	case <-ctx.Done():
		t.Fatal("the denied subscription did not report its loss of delivery")
	}
}

func TestVerifiedSubscriptionAfterBrokerLimit(t *testing.T) {
	server, err := natsserver.NewServer(&natsserver.Options{
		DontListen: true, NoLog: true, NoSigs: true, MaxSubs: 1,
	})
	require.NoError(t, err)
	go server.Start()
	t.Cleanup(server.Shutdown)
	require.True(t, server.ReadyForConnections(time.Second))
	subscriber := newTestSubscriber(t, server)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	first, err := subscriber.Subscribe(ctx, "grafana.first", func(string, []byte) {}, WithVerifiedReadiness(nil))
	require.NoError(t, err)
	require.NoError(t, first.WaitReady(ctx))

	excess, err := subscriber.Subscribe(ctx, "grafana.excess", func(string, []byte) {}, WithVerifiedReadiness(nil))
	require.NoError(t, err)
	conn, err := subscriber.get(ctx)
	require.NoError(t, err)
	require.NoError(t, conn.FlushWithContext(ctx))
	require.ErrorIs(t, conn.LastError(), natsclient.ErrMaxSubscriptionsExceeded)
	limitErrors := subscriber.metrics.asyncErrors.WithLabelValues(asyncErrorLabels(nil, natsclient.ErrMaxSubscriptionsExceeded))
	require.Eventually(t, func() bool {
		return testutil.ToFloat64(limitErrors) == 1
	}, time.Second, time.Millisecond)

	require.NoError(t, excess.Unsubscribe())
	require.NoError(t, first.Unsubscribe())
	received := make(chan string, 1)
	next, err := subscriber.Subscribe(ctx, "grafana.next", func(_ string, data []byte) { received <- string(data) }, WithVerifiedReadiness(nil))
	require.NoError(t, err)
	defer func() { require.NoError(t, next.Unsubscribe()) }()
	require.NoError(t, next.WaitReady(ctx))
	require.ErrorIs(t, conn.LastError(), natsclient.ErrMaxSubscriptionsExceeded, "the previous connection error is still present")

	publisher := newTestPublisher(t, server)
	require.NoError(t, publisher.Publish(ctx, "grafana.next", []byte("delivered")))
	select {
	case message := <-received:
		require.Equal(t, "delivered", message)
	case <-ctx.Done():
		t.Fatal("the subscription did not deliver after a slot became available")
	}
}

func TestVerifiedSubscriptionSignalsSlowConsumerGap(t *testing.T) {
	server := startTestServer(t)
	subscriber := newTestSubscriber(t, server)
	publisher := newTestPublisher(t, server)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	blocked, resume := make(chan struct{}), make(chan struct{})
	gap := make(chan struct{}, 1)
	handle, err := subscriber.Subscribe(ctx, "grafana.slow", func(_ string, data []byte) {
		if string(data) == "block" {
			close(blocked)
			select {
			case <-resume:
			case <-ctx.Done():
			}
		}
	}, WithVerifiedReadiness(nil), WithOnReconnect(func() {
		select {
		case gap <- struct{}{}:
		default:
		}
	}))
	require.NoError(t, err)
	defer func() { require.NoError(t, handle.Unsubscribe()) }()
	raw := handle.(*reconnectingSubscription).Subscription.(*verifiedSubscription)
	require.NoError(t, raw.SetPendingLimits(1, -1))
	require.NoError(t, handle.WaitReady(ctx))
	require.NoError(t, publisher.Publish(ctx, "grafana.slow", []byte("block")))
	select {
	case <-blocked:
	case <-ctx.Done():
		t.Fatal("first delivery did not start")
	}
	for range 4 {
		require.NoError(t, publisher.Publish(ctx, "grafana.slow", []byte("queued")))
	}
	require.Eventually(t, func() bool {
		drops, err := raw.Dropped()
		return err == nil && drops > 0
	}, time.Second, time.Millisecond)
	close(resume)

	select {
	case <-gap:
	case <-ctx.Done():
		t.Fatal("the slow consumer drop did not signal recovery")
	}
}

func TestReconnectVerificationTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var failure error
		cfg := subscribeConfig{
			onReconnect:     func() { t.Error("reconnect verification did not succeed") },
			onDeliveryError: func(err error) { failure = err },
		}
		flush := func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		}
		notifyWhenResubscribed(t.Context(), flush, cfg)
		require.ErrorIs(t, failure, context.DeadlineExceeded)

		failure = nil
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		notifyWhenResubscribed(ctx, flush, cfg)
		require.NoError(t, failure, "subscription shutdown must not report a verification failure")
	})
}

func TestSubscriberStarted(t *testing.T) {
	isClosed := func(ch <-chan struct{}) bool {
		select {
		case <-ch:
			return true
		default:
			return false
		}
	}

	t.Run("closes once starting returns", func(t *testing.T) {
		srv := startTestServer(t)
		s := newSubscriber(log.NewNopLogger(), newSubscriberMetrics(), newTestConfig(srv, setting.NATSSettings{Enabled: true}))
		t.Cleanup(s.close)
		require.False(t, isClosed(s.Started()))
		_, err := s.Subscribe(t.Context(), "grafana.started", func(string, []byte) {})
		require.Error(t, err, "subscribing before start fails, which is why callers wait")

		require.NoError(t, s.starting(t.Context()))
		require.True(t, isClosed(s.Started()))
		_, err = s.Subscribe(t.Context(), "grafana.started", func(string, []byte) {})
		require.NoError(t, err)
	})

	t.Run("closes when stopped before starting", func(t *testing.T) {
		s := newSubscriber(log.NewNopLogger(), newSubscriberMetrics(), newConfig(setting.NATSSettings{Enabled: true}, nil))
		s.close()
		require.True(t, isClosed(s.Started()))
	})
}
