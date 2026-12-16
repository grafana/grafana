package v3

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
)

func TestLazyClientDataAndDiagnostics(t *testing.T) {
	for _, method := range []string{"QueryChunkedData", "CheckHealth", "CollectMetrics"} {
		t.Run(method, func(t *testing.T) {
			ctx := t.Context()
			backend := &dataDiagnosticsClient{err: errors.New("backend error")}
			loader := &lazyTestLoader{client: backend}
			client := NewLazyClient(loader, "example-app")
			var req any
			var call func() (any, error)
			switch method {
			case "QueryChunkedData":
				in := &pluginproto.QueryChunkedDataRequest{}
				req = in
				call = func() (any, error) { return client.QueryChunkedData(ctx, in) }
			case "CheckHealth":
				in := &pluginproto.CheckHealthRequest{}
				req = in
				call = func() (any, error) { return client.CheckHealth(ctx, in) }
			case "CollectMetrics":
				in := &pluginproto.CollectMetricsRequest{}
				req = in
				call = func() (any, error) { return client.CollectMetrics(ctx, in) }
			}

			_, err := call()
			require.ErrorIs(t, err, backend.err)
			require.Equal(t, "example-app", loader.id)
			require.Equal(t, ctx, backend.ctx)
			require.Same(t, req, backend.req)

			backend.err = nil
			result, err := call()
			require.NoError(t, err)
			require.Same(t, backend.result, result)

			loader.client = nil
			_, err = call()
			require.True(t, apierrors.IsServiceUnavailable(err))
		})
	}
}

type lazyTestLoader struct {
	client clientv3.Client
	id     string
}

func (l *lazyTestLoader) ClientV3(_ context.Context, id string) (clientv3.Client, bool) {
	l.id = id
	return l.client, l.client != nil
}

type dataDiagnosticsClient struct {
	clientv3.Client
	ctx    context.Context
	req    any
	result any
	err    error
}

func (c *dataDiagnosticsClient) QueryChunkedData(ctx context.Context, in *pluginproto.QueryChunkedDataRequest) (grpc.ServerStreamingClient[pluginproto.QueryChunkedDataResponse], error) {
	c.ctx, c.req = ctx, in
	stream := &queryTestStream{}
	c.result = stream
	return stream, c.err
}

func (c *dataDiagnosticsClient) CheckHealth(ctx context.Context, in *pluginproto.CheckHealthRequest) (*pluginproto.CheckHealthResponse, error) {
	c.ctx, c.req = ctx, in
	response := &pluginproto.CheckHealthResponse{}
	c.result = response
	return response, c.err
}

func (c *dataDiagnosticsClient) CollectMetrics(ctx context.Context, in *pluginproto.CollectMetricsRequest) (*pluginproto.CollectMetricsResponse, error) {
	c.ctx, c.req = ctx, in
	response := &pluginproto.CollectMetricsResponse{}
	c.result = response
	return response, c.err
}

type queryTestStream struct {
	grpc.ServerStreamingClient[pluginproto.QueryChunkedDataResponse]
}
