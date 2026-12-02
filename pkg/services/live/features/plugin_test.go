package features

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/require"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/apps/live/pkg/model"
	"github.com/grafana/grafana/apps/live/pkg/runstream"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
)

type staticPluginContextGetter struct{}

func (staticPluginContextGetter) GetPluginContext(_ context.Context, _ identity.Requester, pluginID string, datasourceUID string, _ bool) (backend.PluginContext, error) {
	return backend.PluginContext{
		OrgID:                      1,
		PluginID:                   pluginID,
		DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{UID: datasourceUID},
	}, nil
}

type discardPublisher struct{}

func (discardPublisher) PublishLocal(string, []byte) error { return nil }

type oneSubscriber struct{}

func (oneSubscriber) GetNumLocalSubscribers(string) (int, error) { return 1, nil }

type countingStreamHandler struct {
	runs atomic.Int32
}

func (h *countingStreamHandler) SubscribeStream(context.Context, *backend.SubscribeStreamRequest) (*backend.SubscribeStreamResponse, error) {
	return &backend.SubscribeStreamResponse{Status: backend.SubscribeStreamStatusOK}, nil
}

func (h *countingStreamHandler) PublishStream(context.Context, *backend.PublishStreamRequest) (*backend.PublishStreamResponse, error) {
	return &backend.PublishStreamResponse{Status: backend.PublishStreamStatusPermissionDenied}, nil
}

func (h *countingStreamHandler) RunStream(context.Context, *backend.RunStreamRequest, *backend.StreamSender) error {
	h.runs.Add(1)
	return nil
}

func TestPluginPathRunnerStartsStreamWhenSubscriptionIsReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		getter := staticPluginContextGetter{}
		manager := runstream.NewManager(discardPublisher{}, oneSubscriber{}, getter)
		go func() { _ = manager.Run(ctx) }()

		handler := &countingStreamHandler{}
		pathHandler, err := NewPluginRunner("testdata", "ds1", manager, getter, handler).GetHandlerForPath("burst")
		require.NoError(t, err)

		user := &identity.StaticRequester{Type: authlib.TypeUser, UserUID: "u1", OrgID: 1, Namespace: "default"}
		reply, status, err := pathHandler.OnSubscribe(ctx, user, model.SubscribeEvent{Channel: "ds/ds1/burst", Path: "burst"})
		require.NoError(t, err)
		require.Equal(t, backend.SubscribeStreamStatusOK, status)
		require.NotNil(t, reply.OnSubscriptionReady)

		synctest.Wait()
		require.Zero(t, handler.runs.Load(), "the stream must not start before the subscribe reply is written")

		reply.OnSubscriptionReady()
		synctest.Wait()
		require.Equal(t, int32(1), handler.runs.Load(), "the stream starts once the subscription is ready")
	})
}

// recordingPublisher counts publications, so a subscriber's share is every
// publication made after its subscribe reply was written.
type recordingPublisher struct {
	mu sync.Mutex
	n  int
}

func (p *recordingPublisher) PublishLocal(string, []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.n++
	return nil
}

func (p *recordingPublisher) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.n
}

const burstFrames = 5

// burstStreamHandler publishes all of its frames as soon as it starts and
// then finishes, like a search that already has its result.
type burstStreamHandler struct {
	countingStreamHandler
}

func (h *burstStreamHandler) RunStream(_ context.Context, _ *backend.RunStreamRequest, sender *backend.StreamSender) error {
	h.runs.Add(1)
	for range burstFrames {
		if err := sender.SendFrame(data.NewFrame("burst", data.NewField("seq", nil, []int64{1})), data.IncludeAll); err != nil {
			return err
		}
	}
	return nil
}

// Two subscribers share the channel of a finite stream, and the first one's
// stream finishes before the second one's subscribe reply is written. Today
// the second subscriber starts a new run, so the first gets every frame
// twice; if it joined the finished stream instead, it would get nothing.
func TestPluginPathRunnerFiniteStreamSharedByTwoSubscribers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		pub := &recordingPublisher{}
		getter := staticPluginContextGetter{}
		manager := runstream.NewManager(pub, oneSubscriber{}, getter)
		go func() { _ = manager.Run(ctx) }()

		handler := &burstStreamHandler{}
		pathHandler, err := NewPluginRunner("testdata", "ds1", manager, getter, handler).GetHandlerForPath("burst")
		require.NoError(t, err)

		user := &identity.StaticRequester{Type: authlib.TypeUser, UserUID: "u1", OrgID: 1, Namespace: "default"}
		event := model.SubscribeEvent{Channel: "ds/ds1/burst", Path: "burst"}
		first, _, err := pathHandler.OnSubscribe(ctx, user, event)
		require.NoError(t, err)
		second, _, err := pathHandler.OnSubscribe(ctx, user, event)
		require.NoError(t, err)

		first.OnSubscriptionReady()
		synctest.Wait()
		secondSubscribedAt := pub.count()
		second.OnSubscriptionReady()
		synctest.Wait()

		require.Equal(t, burstFrames, pub.count(), "frames received by the first subscriber")
		require.Equal(t, burstFrames, pub.count()-secondSubscribedAt, "frames received by the second subscriber")
	})
}
