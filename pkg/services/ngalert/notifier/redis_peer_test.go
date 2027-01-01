package notifier

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/alicebob/miniredis/v2/server"
	dstls "github.com/grafana/dskit/crypto/tls"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/util/testutil/testcerts"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestNewRedisPeerClusterMode(t *testing.T) {
	// Write client and server certificates/keys to tempDir, both issued by the same CA
	certPaths := testcerts.WriteMTLSFiles(t)

	// Set up tls.Config and start miniredis with server-side TLS
	x509Cert, err := tls.LoadX509KeyPair(certPaths.ServerCert, certPaths.ServerKey)
	require.NoError(t, err)

	mr, err := miniredis.RunTLS(&tls.Config{
		Certificates: []tls.Certificate{x509Cert},
		ClientAuth:   tls.NoClientCert,
	})
	require.NoError(t, err)
	defer mr.Close()

	redisPeer, err := newRedisPeer(redisConfig{
		clusterMode: true,
		addr:        mr.Addr(),
		tlsEnabled:  true,
		tls: dstls.ClientConfig{
			CAPath:     certPaths.CA,
			ServerName: "localhost",
		}}, log.NewNopLogger(), prometheus.NewRegistry(), time.Second*60)
	require.NoError(t, err)

	ping := redisPeer.redis.Ping(t.Context())
	require.NoError(t, ping.Err())
}

func TestNewRedisPeerSentinelMode(t *testing.T) {
	const masterName = "grafana"
	master := miniredis.RunT(t)
	sentinel := miniredis.RunT(t)

	host, port, err := net.SplitHostPort(master.Addr())
	require.NoError(t, err)
	require.NoError(t, sentinel.Server().Register("SENTINEL", func(peer *server.Peer, _ string, args []string) {
		if len(args) != 2 || args[1] != masterName {
			peer.WriteError("ERR unexpected SENTINEL arguments")
			return
		}
		switch strings.ToLower(args[0]) {
		case "get-master-addr-by-name":
			peer.WriteStrings([]string{host, port})
		case "sentinels":
			peer.WriteLen(0)
		default:
			peer.WriteError("ERR unexpected SENTINEL command")
		}
	}))

	redisPeer, err := newRedisPeer(redisConfig{
		sentinelMode: true,
		masterName:   masterName,
		addr:         sentinel.Addr(),
	}, log.NewNopLogger(), prometheus.NewRegistry(), time.Second*60)
	require.NoError(t, err)
	t.Cleanup(func() {
		redisPeer.Shutdown()
		require.NoError(t, redisPeer.redis.Close())
	})

	require.NoError(t, redisPeer.redis.Set(t.Context(), "grafana", "alertmanager", 0).Err())
	value, err := master.Get("grafana")
	require.NoError(t, err)
	require.Equal(t, "alertmanager", value)
}

func TestRedisPeerReceiveLoopsHandleClosedSubscription(t *testing.T) {
	client := redis.NewClient(&redis.Options{})
	t.Cleanup(func() { require.NoError(t, client.Close()) })

	sub := client.Subscribe(t.Context())
	require.NoError(t, sub.Close())
	_, open := <-sub.Channel()
	require.False(t, open)

	peer := &redisPeer{
		shutdownc: make(chan struct{}),
		subs: map[string]*redis.PubSub{
			fullStateChannel:    sub,
			fullStateChannelReq: sub,
		},
	}
	for _, tc := range []struct {
		name string
		run  func()
	}{
		{name: "partial state", run: func() { peer.receiveLoop(sub) }},
		{name: "full state requests", run: peer.fullStateReqReceiveLoop},
		{name: "full state", run: peer.fullStateSyncReceiveLoop},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NotPanics(t, tc.run)
		})
	}
}

func TestNewRedisPeerWithTLS(t *testing.T) {
	// Write client and server certificates/keys to tempDir, both issued by the same CA
	certPaths := testcerts.WriteMTLSFiles(t)

	// Set up tls.Config and start miniredis with server-side TLS
	x509Cert, err := tls.LoadX509KeyPair(certPaths.ServerCert, certPaths.ServerKey)
	require.NoError(t, err)

	mr, err := miniredis.RunTLS(&tls.Config{
		Certificates: []tls.Certificate{x509Cert},
		ClientAuth:   tls.NoClientCert,
	})
	require.NoError(t, err)
	defer mr.Close()

	// Create redis peer with TLS enabled, server does
	// not need to verify any client certificates
	redisPeer, err := newRedisPeer(redisConfig{
		addr:       mr.Addr(),
		tlsEnabled: true,
		tls: dstls.ClientConfig{
			CAPath:     certPaths.CA,
			ServerName: "localhost",
		}}, log.NewNopLogger(), prometheus.NewRegistry(), time.Second*60)
	require.NoError(t, err)

	ping := redisPeer.redis.Ping(t.Context())
	require.NoError(t, ping.Err())
}

func TestNewRedisPeerWithMutualTLS(t *testing.T) {
	// Write client and server certificates/keys to tempDir, both issued by the same CA
	certPaths := testcerts.WriteMTLSFiles(t)

	// Set up tls.Config and start miniredis with server-side TLS
	x509Cert, err := tls.LoadX509KeyPair(certPaths.ServerCert, certPaths.ServerKey)
	require.NoError(t, err)
	clientCAPool := x509.NewCertPool()
	clientCAFile, err := os.ReadFile(certPaths.CA)
	require.NoError(t, err)
	clientCAPool.AppendCertsFromPEM(clientCAFile)

	mr, err := miniredis.RunTLS(&tls.Config{
		Certificates: []tls.Certificate{x509Cert},
		ClientCAs:    clientCAPool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
	})
	require.NoError(t, err)
	defer mr.Close()

	// Create redis peer with client-side TLS
	redisPeer, err := newRedisPeer(redisConfig{
		addr:       mr.Addr(),
		tlsEnabled: true,
		tls: dstls.ClientConfig{
			CertPath:   certPaths.ClientCert,
			KeyPath:    certPaths.ClientKey,
			CAPath:     certPaths.CA,
			ServerName: "localhost",
		}}, log.NewNopLogger(), prometheus.NewRegistry(), time.Second*60)
	require.NoError(t, err)

	ping := redisPeer.redis.Ping(t.Context())
	require.NoError(t, ping.Err())
}

// mgetFailingRedis returns members from Scan but fails every MGet,
// simulating a Redis error between the two calls in membersSync.
type mgetFailingRedis struct {
	redis.UniversalClient
	members []string
}

func (f *mgetFailingRedis) Scan(_ context.Context, _ uint64, _ string, _ int64) *redis.ScanCmd {
	return redis.NewScanCmdResult(f.members, 0, nil)
}

func (f *mgetFailingRedis) MGet(_ context.Context, _ ...string) *redis.SliceCmd {
	cmd := redis.NewSliceCmd(context.Background())
	cmd.SetErr(errors.New("redis unavailable"))
	return cmd
}

func TestMembersSyncMGetFailureKeepsLastKnownMembers(t *testing.T) {
	lastKnown := []string{"peer-a", "peer-b"}
	p := &redisPeer{
		redis:            &mgetFailingRedis{members: []string{"peer-a", "peer-b", "peer-c"}},
		logger:           log.NewNopLogger(),
		members:          lastKnown,
		membersFetchedAt: time.Now(),
	}

	require.NotPanics(t, p.membersSync)
	require.Equal(t, lastKnown, p.Members())
}

func TestMembersSyncMGetFailureExpiresLastKnownMembers(t *testing.T) {
	p := &redisPeer{
		redis:            &mgetFailingRedis{members: []string{"peer-a", "peer-b", "peer-c"}},
		logger:           log.NewNopLogger(),
		members:          []string{"peer-a", "peer-b"},
		membersFetchedAt: time.Now().Add(-membersValidFor - time.Second),
	}

	require.NotPanics(t, p.membersSync)
	require.Empty(t, p.Members())
}
