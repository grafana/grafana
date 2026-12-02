package features

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/stretchr/testify/require"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/apps/live/pkg/model"
	"github.com/grafana/grafana/apps/live/pkg/runstream"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
)

type staticPluginContextGetter struct{}

func (staticPluginContextGetter) GetPluginContext(_ context.Context, _ identity.Requester, pluginID string, datasourceUID string, _ bool) (backend.PluginContext, error) {
	return backend.PluginContext{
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

func TestPluginPathRunnerCancelsPendingSubmission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		getter := staticPluginContextGetter{}
		// Leave the manager stopped so submission waits until the client disconnects.
		manager := runstream.NewManager(discardPublisher{}, oneSubscriber{}, getter)
		pathHandler, err := NewPluginRunner("testdata", "ds1", manager, getter, &countingStreamHandler{}).GetHandlerForPath("burst")
		require.NoError(t, err)
		user := &identity.StaticRequester{Type: authlib.TypeUser, UserUID: "u1", OrgID: 1, Namespace: "default"}
		reply, status, err := pathHandler.OnSubscribe(ctx, user, model.SubscribeEvent{Channel: "ds/ds1/burst", Path: "burst"})
		require.NoError(t, err)
		require.Equal(t, backend.SubscribeStreamStatusOK, status)
		require.NotNil(t, reply.OnSubscriptionReady)

		var returned bool
		go func() {
			reply.OnSubscriptionReady()
			returned = true
		}()
		synctest.Wait()
		require.False(t, returned)
		cancel()
		synctest.Wait()
		require.True(t, returned, "disconnecting must cancel the pending submission")
	})
}
