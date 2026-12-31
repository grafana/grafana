package natsbus

import (
	"context"
	"testing"
	"time"

	"github.com/grafana/dskit/services"
	"github.com/grafana/grafana-app-sdk/resourcebus"
	natsserver "github.com/nats-io/nats-server/v2/server"
	natsclient "github.com/nats-io/nats.go"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/resourcewatch"
)

func TestGrafanaSubscriberDeliversToSDK(t *testing.T) {
	server, err := natsserver.NewServer(&natsserver.Options{Host: "127.0.0.1", Port: -1, NoLog: true, NoSigs: true})
	require.NoError(t, err)
	go server.Start()
	t.Cleanup(server.Shutdown)
	require.True(t, server.ReadyForConnections(5*time.Second))

	cfg := setting.NewCfg()
	cfg.NATS = setting.NATSSettings{
		Enabled: true, Mode: setting.NATSModeExternal, ClientURLs: []string{server.ClientURL()},
	}
	host := nats.ProvideSubscriber(nats.ProvideNATSConfig(cfg, nil), prometheus.NewRegistry())
	bus, err := ProvideSubscriber(host)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	require.NoError(t, services.StartAndAwaitRunning(ctx, host))
	t.Cleanup(func() {
		stopCtx, stop := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
		defer stop()
		require.NoError(t, services.StopAndAwaitTerminated(stopCtx, host))
	})

	gvr := schema.GroupVersionResource{Group: "provisioning.grafana.app", Version: "v0alpha1", Resource: "connections"}
	events := make(chan resourcebus.Event, 1)
	sub, err := bus.Subscribe(ctx, gvr, "", func(_ context.Context, event resourcebus.Event) {
		events <- event
	})
	require.NoError(t, err)
	defer func() { require.NoError(t, sub.Close()) }()
	require.NoError(t, sub.WaitReady(ctx))

	pub, err := natsclient.Connect(server.ClientURL())
	require.NoError(t, err)
	defer pub.Close()
	data, err := proto.Marshal(&resourcepb.WatchNotification{
		Type: resourcepb.WatchNotification_MODIFIED, Namespace: "default", Name: "connection", ResourceVersion: 42,
	})
	require.NoError(t, err)
	require.NoError(t, pub.Publish(resourcewatch.Subject(gvr, "default"), data))
	select {
	case event := <-events:
		require.Equal(t, resourcebus.Event{
			Verb: resourcebus.VerbModified, Namespace: "default", Name: "connection", ResourceVersion: "42",
		}, event)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestGrafanaSubscriberDisabled(t *testing.T) {
	bus, err := ProvideSubscriber(nil)
	require.NoError(t, err)
	require.Nil(t, bus)
}
