package nats

import (
	"context"
	"testing"
	"time"

	natsserver "github.com/nats-io/nats-server/v2/server"
	natsclient "github.com/nats-io/nats.go"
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

func TestVerifiedSubscriptionRejectsBrokerLimit(t *testing.T) {
	server, err := natsserver.NewServer(&natsserver.Options{
		DontListen: true, NoLog: true, NoSigs: true, MaxSubs: 1,
	})
	require.NoError(t, err)
	go server.Start()
	t.Cleanup(server.Shutdown)
	require.True(t, server.ReadyForConnections(time.Second))
	subscriber := newTestSubscriber(t, server)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	first, err := subscriber.Subscribe(ctx, "grafana.first", func(string, []byte) {}, WithVerifiedReadiness(nil))
	require.NoError(t, err)
	defer func() { require.NoError(t, first.Unsubscribe()) }()
	require.NoError(t, first.WaitReady(ctx))

	excess, err := subscriber.Subscribe(ctx, "grafana.excess", func(string, []byte) {}, WithVerifiedReadiness(nil))
	require.NoError(t, err)
	defer func() { require.NoError(t, excess.Unsubscribe()) }()
	require.ErrorIs(t, excess.WaitReady(ctx), natsclient.ErrMaxSubscriptionsExceeded)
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
