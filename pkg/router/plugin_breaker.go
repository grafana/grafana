package router

import (
	"context"
	"errors"
	"sync"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/grafana/grafana/pkg/plugins"
)

// Check the group's breaker only when calling the plugin, so requests served
// entirely from storage remain available.
func (*tracedPluginHandler) breaksOnClientCalls() {}

var errPluginClientPanic = errors.New("router: plugin client panicked")

// Failures to reach the client and panics count against it. Errors in plugin
// responses (including admission rejection and HTTP 5xx) say nothing about reachability.
func pluginClientOutcome(ctx context.Context, err error) error {
	if gone := callerGone(ctx); gone != nil {
		return gone
	}
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, errPluginClientPanic),
		errors.Is(err, plugins.ErrPluginNotRegistered),
		errors.Is(err, plugins.ErrPluginUnavailable),
		errors.Is(err, plugins.ErrPluginGrpcConnectionUnavailableBaseFn(ctx)),
		apierrors.IsServiceUnavailable(err):
		return err
	}
	if code := status.Code(err); code == codes.Unavailable || code == codes.DeadlineExceeded {
		return err
	}
	return nil
}

func allowPluginCall(ctx context.Context) (func(error), error) {
	call := backendCallFrom(ctx)
	if call == nil || call.breaker == nil {
		return func(error) {}, nil
	}
	done, err := call.breaker.Allow()
	if err != nil {
		setContextFailure(ctx, failureBreakerOpen)
		return nil, apierrors.NewServiceUnavailable("plugin backend unavailable")
	}
	// Streaming calls report on their first response and again when they end.
	var once sync.Once
	return func(err error) {
		once.Do(func() { done(pluginClientOutcome(ctx, err)) })
	}, nil
}

// reportPluginPanic releases an unsettled attempt before propagating the panic.
func reportPluginPanic(done func(error)) {
	if p := recover(); p != nil {
		done(errPluginClientPanic)
		panic(p)
	}
}

type breakerPluginClientV3 struct{ clientv3.Client }

func (c *breakerPluginClientV3) AdmissionReview(ctx context.Context, req *pluginproto.AdmissionReviewRequest) (*pluginproto.AdmissionReviewResponse, error) {
	done, err := allowPluginCall(ctx)
	if err != nil {
		return nil, err
	}
	defer reportPluginPanic(done)
	res, err := c.Client.AdmissionReview(ctx, req)
	done(err)
	return res, err
}

func (c *breakerPluginClientV3) ConvertObjects(ctx context.Context, req *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
	done, err := allowPluginCall(ctx)
	if err != nil {
		return nil, err
	}
	defer reportPluginPanic(done)
	res, err := c.Client.ConvertObjects(ctx, req)
	done(err)
	return res, err
}

func (c *breakerPluginClientV3) CallRoute(ctx context.Context, req *pluginproto.CallRouteRequest) (grpc.ServerStreamingClient[pluginproto.CallRouteResponse], error) {
	done, err := allowPluginCall(ctx)
	if err != nil {
		return nil, err
	}
	defer reportPluginPanic(done)
	stream, err := c.Client.CallRoute(ctx, req)
	if err != nil {
		done(err)
		return nil, err
	}
	// A caller may abandon the stream without receiving a response. Release its
	// trial slot on cancellation, and stop watching once the first result arrives.
	stop := context.AfterFunc(ctx, func() { done(ctx.Err()) })
	return &breakerPluginRouteStream{ServerStreamingClient: stream, done: func(err error) {
		stop()
		done(err)
	}}, nil
}

func (c *breakerPluginClientV3) CheckHealth(ctx context.Context, req *pluginproto.CheckHealthRequest) (*pluginproto.CheckHealthResponse, error) {
	done, err := allowPluginCall(ctx)
	if err != nil {
		return nil, err
	}
	defer reportPluginPanic(done)
	res, err := c.Client.CheckHealth(ctx, req)
	done(err)
	return res, err
}

type breakerPluginRouteStream struct {
	grpc.ServerStreamingClient[pluginproto.CallRouteResponse]
	done func(error)
}

func (s *breakerPluginRouteStream) Recv() (*pluginproto.CallRouteResponse, error) {
	defer reportPluginPanic(s.done)
	res, err := s.ServerStreamingClient.Recv()
	// gRPC can defer a connection error until Recv. The first response settles
	// the attempt so a long-lived stream cannot hold the half-open trial slot.
	s.done(err)
	return res, err
}

type breakerPluginClient struct{ plugins.Client }

func (c *breakerPluginClient) CheckHealth(ctx context.Context, req *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
	done, err := allowPluginCall(ctx)
	if err != nil {
		return nil, err
	}
	defer reportPluginPanic(done)
	res, err := c.Client.CheckHealth(ctx, req)
	done(err)
	return res, err
}

func (c *breakerPluginClient) CallResource(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	done, err := allowPluginCall(ctx)
	if err != nil {
		return err
	}
	defer reportPluginPanic(done)
	err = c.Client.CallResource(ctx, req, backend.CallResourceResponseSenderFunc(func(res *backend.CallResourceResponse) error {
		done(nil)
		return sender.Send(res)
	}))
	done(err)
	return err
}
