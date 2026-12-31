package notifier

import (
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/prometheus/alertmanager/cluster/clusterpb"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestNewRedisChannel(t *testing.T) {
	mr, err := miniredis.Run()
	require.NoError(t, err)
	defer mr.Close()

	rdb := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
	})

	t.Cleanup(func() { require.NoError(t, rdb.Close()) })

	// handleMessages runs until shutdownc is closed; a nil channel would park it forever
	p := &redisPeer{
		redis:     rdb,
		shutdownc: make(chan struct{}),
	}
	t.Cleanup(func() { close(p.shutdownc) })

	t.Run("default queue size when 0 is passed", func(t *testing.T) {
		channel := newRedisChannel(p, "testKey", "testChannel", "testType", 0)
		require.NotNil(t, channel)
		require.Equal(t, 200, cap(channel.(*RedisChannel).msgc))
	})

	t.Run("custom queue size", func(t *testing.T) {
		channel := newRedisChannel(p, "testKey", "testChannel", "testType", 500)
		require.NotNil(t, channel)
		require.Equal(t, 500, cap(channel.(*RedisChannel).msgc))
	})
}

func TestBroadcastAndHandleMessages(t *testing.T) {
	t.Skip() // TODO fix the flaky test https://github.com/grafana/grafana/issues/94037

	const channelName = "testChannel"

	mr, err := miniredis.Run()
	require.NoError(t, err)
	defer mr.Close()

	rdb := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
	})

	p := &redisPeer{
		redis:            rdb,
		messagesSent:     prometheus.NewCounterVec(prometheus.CounterOpts{}, []string{update}),
		messagesSentSize: prometheus.NewCounterVec(prometheus.CounterOpts{}, []string{update}),
	}

	channel := newRedisChannel(p, "testKey", channelName, "testType", 0).(*RedisChannel)

	pubSub := rdb.Subscribe(t.Context(), channelName)
	msgs := pubSub.Channel()

	msg := []byte("test message")
	channel.Broadcast(msg)

	receivedMsg := <-msgs

	var part clusterpb.Part
	err = part.Unmarshal([]byte(receivedMsg.Payload))
	require.NoError(t, err)

	require.Equal(t, channelName, receivedMsg.Channel)
	require.Equal(t, msg, part.Data)
}
