package v1

import (
	"context"

	"github.com/grafana/grafana-plugin-sdk-go/v3/resource"
	"github.com/grafana/grafana-plugin-sdk-go/v3/resourceclient"
)

type PreferencesClient struct {
	client *resourceclient.TypedClient[*Preferences, *PreferencesList]
}

func NewPreferencesClient(client resource.Client) *PreferencesClient {
	return &PreferencesClient{
		client: resourceclient.NewTypedClient[*Preferences, *PreferencesList](client, PreferencesKind()),
	}
}

func NewPreferencesClientFromRegistry(registry *resourceclient.ClientRegistry) (*PreferencesClient, error) {
	c, err := registry.ClientFor(PreferencesKind())
	if err != nil {
		return nil, err
	}
	return NewPreferencesClient(c), nil
}

func (c *PreferencesClient) Get(ctx context.Context, identifier resource.Identifier) (*Preferences, error) {
	return c.client.Get(ctx, identifier)
}

func (c *PreferencesClient) List(ctx context.Context, namespace string, opts resource.ListOptions) (*PreferencesList, error) {
	return c.client.List(ctx, namespace, opts)
}

func (c *PreferencesClient) ListAll(ctx context.Context, namespace string, opts resource.ListOptions) (*PreferencesList, error) {
	return c.client.ListAll(ctx, namespace, opts)
}

func (c *PreferencesClient) Create(ctx context.Context, obj *Preferences, opts resource.CreateOptions) (*Preferences, error) {
	return c.client.Create(ctx, obj, opts)
}

func (c *PreferencesClient) Update(ctx context.Context, obj *Preferences, opts resource.UpdateOptions) (*Preferences, error) {
	return c.client.Update(ctx, obj, opts)
}

func (c *PreferencesClient) Patch(ctx context.Context, identifier resource.Identifier, req resource.PatchRequest, opts resource.PatchOptions) (*Preferences, error) {
	return c.client.Patch(ctx, identifier, req, opts)
}

func (c *PreferencesClient) Delete(ctx context.Context, identifier resource.Identifier, opts resource.DeleteOptions) error {
	return c.client.Delete(ctx, identifier, opts)
}
