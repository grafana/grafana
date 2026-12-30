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

// NewLazyClient returns a client that finds the plugin's v3 client on each
// request, so a plugin the registry loads later is called once it is loaded.
func NewLazyClient(loader ClientV3Loader, id string) clientv3.Client {
	return clientv3.ClientFunc(func(ctx context.Context) (clientv3.Client, error) {
		client, ok := loader.ClientV3(ctx, id)
		if !ok {
			return nil, errors.NewServiceUnavailable(
				"the plugin backend does not implement ClientV3")
		}
		return client, nil
	})
}
