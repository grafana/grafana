package v0alpha1

import (
	"context"

	"github.com/grafana/grafana-plugin-sdk-go/v3/resource"
	"github.com/grafana/grafana-plugin-sdk-go/v3/resourceclient"
)

type UserStorageClient struct {
	client *resourceclient.TypedClient[*UserStorage, *UserStorageList]
}

func NewUserStorageClient(client resource.Client) *UserStorageClient {
	return &UserStorageClient{
		client: resourceclient.NewTypedClient[*UserStorage, *UserStorageList](client, UserStorageKind()),
	}
}

func NewUserStorageClientFromRegistry(registry *resourceclient.ClientRegistry) (*UserStorageClient, error) {
	c, err := registry.ClientFor(UserStorageKind())
	if err != nil {
		return nil, err
	}
	return NewUserStorageClient(c), nil
}

func (c *UserStorageClient) Get(ctx context.Context, identifier resource.Identifier) (*UserStorage, error) {
	return c.client.Get(ctx, identifier)
}

func (c *UserStorageClient) List(ctx context.Context, namespace string, opts resource.ListOptions) (*UserStorageList, error) {
	return c.client.List(ctx, namespace, opts)
}

func (c *UserStorageClient) ListAll(ctx context.Context, namespace string, opts resource.ListOptions) (*UserStorageList, error) {
	return c.client.ListAll(ctx, namespace, opts)
}

func (c *UserStorageClient) Create(ctx context.Context, obj *UserStorage, opts resource.CreateOptions) (*UserStorage, error) {
	return c.client.Create(ctx, obj, opts)
}

func (c *UserStorageClient) Update(ctx context.Context, obj *UserStorage, opts resource.UpdateOptions) (*UserStorage, error) {
	return c.client.Update(ctx, obj, opts)
}

func (c *UserStorageClient) Patch(ctx context.Context, identifier resource.Identifier, req resource.PatchRequest, opts resource.PatchOptions) (*UserStorage, error) {
	return c.client.Patch(ctx, identifier, req, opts)
}

func (c *UserStorageClient) Delete(ctx context.Context, identifier resource.Identifier, opts resource.DeleteOptions) error {
	return c.client.Delete(ctx, identifier, opts)
}
