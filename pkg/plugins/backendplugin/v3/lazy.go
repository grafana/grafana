package v3

import (
	"context"

	"k8s.io/apimachinery/pkg/api/errors"

	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
)

// ClientV3Loader returns a plugin's v3 client once the registry has loaded it.
type ClientV3Loader interface {
	ClientV3(ctx context.Context, pluginID string) (clientv3.Client, bool)
}

// LazyClient finds the plugin's v3 client on each request.
type LazyClient struct {
	clientv3.Client
	loader ClientV3Loader
	id     string
}

// Available is whether the plugin has a v3 client now. Callers that can use
// another protocol check it first, since a call without a client fails as one
// to an unreachable plugin does.
func (c *LazyClient) Available(ctx context.Context) bool {
	_, ok := c.loader.ClientV3(ctx, c.id)
	return ok
}

// NewLazyClient returns a client that finds the plugin's v3 client on each
// request, so a plugin the registry loads later is called once it is loaded.
func NewLazyClient(loader ClientV3Loader, id string) *LazyClient {
	return &LazyClient{loader: loader, id: id, Client: clientv3.ClientFunc(func(ctx context.Context) (clientv3.Client, error) {
		client, ok := loader.ClientV3(ctx, id)
		if !ok {
			return nil, errors.NewServiceUnavailable(
				"the plugin backend does not implement ClientV3")
		}
		return client, nil
	})}
}
