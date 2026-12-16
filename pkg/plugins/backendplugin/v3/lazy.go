package v3

import (
	"context"

	"google.golang.org/grpc"
	"k8s.io/apimachinery/pkg/api/errors"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
)

// ClientV3Loader returns a plugin's v3 client once the registry has loaded it.
type ClientV3Loader interface {
	ClientV3(ctx context.Context, pluginID string) (clientv3.Client, bool)
}

// Lazy client resolves the client before each request
func NewLazyClient(loader ClientV3Loader, id string) clientv3.Client {
	return &lazyClient{loader, id}
}

type lazyClient struct {
	loader ClientV3Loader
	id     string
}

func (c *lazyClient) resolve(ctx context.Context) (clientv3.Client, error) {
	client, ok := c.loader.ClientV3(ctx, c.id)
	if !ok {
		return nil, errors.NewServiceUnavailable(
			"the plugin backend does not implement ClientV3")
	}
	return client, nil
}

// AdmissionReview implements [ClientV3].
func (c *lazyClient) AdmissionReview(ctx context.Context, in *pluginproto.AdmissionReviewRequest) (*pluginproto.AdmissionReviewResponse, error) {
	v, err := c.resolve(ctx)
	if err != nil {
		return nil, err
	}
	return v.AdmissionReview(ctx, in)
}

// CallRoute implements [ClientV3].
func (c *lazyClient) CallRoute(ctx context.Context, in *pluginproto.CallRouteRequest) (grpc.ServerStreamingClient[pluginproto.CallRouteResponse], error) {
	v, err := c.resolve(ctx)
	if err != nil {
		return nil, err
	}
	return v.CallRoute(ctx, in)
}

// ConvertObjects implements [ClientV3].
func (c *lazyClient) ConvertObjects(ctx context.Context, in *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
	v, err := c.resolve(ctx)
	if err != nil {
		return nil, err
	}
	return v.ConvertObjects(ctx, in)
}

func (c *lazyClient) QueryChunkedData(ctx context.Context, in *pluginproto.QueryChunkedDataRequest) (grpc.ServerStreamingClient[pluginproto.QueryChunkedDataResponse], error) {
	v, err := c.resolve(ctx)
	if err != nil {
		return nil, err
	}
	return v.QueryChunkedData(ctx, in)
}

func (c *lazyClient) CheckHealth(ctx context.Context, in *pluginproto.CheckHealthRequest) (*pluginproto.CheckHealthResponse, error) {
	v, err := c.resolve(ctx)
	if err != nil {
		return nil, err
	}
	return v.CheckHealth(ctx, in)
}

func (c *lazyClient) CollectMetrics(ctx context.Context, in *pluginproto.CollectMetricsRequest) (*pluginproto.CollectMetricsResponse, error) {
	v, err := c.resolve(ctx)
	if err != nil {
		return nil, err
	}
	return v.CollectMetrics(ctx, in)
}
