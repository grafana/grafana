package v1alpha1

import (
	"context"

	"github.com/grafana/grafana-plugin-sdk-go/v3/resource"
	"github.com/grafana/grafana-plugin-sdk-go/v3/resourceclient"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type LogsDrilldownDefaultsClient struct {
	client *resourceclient.TypedClient[*LogsDrilldownDefaults, *LogsDrilldownDefaultsList]
}

func NewLogsDrilldownDefaultsClient(client resource.Client) *LogsDrilldownDefaultsClient {
	return &LogsDrilldownDefaultsClient{
		client: resourceclient.NewTypedClient[*LogsDrilldownDefaults, *LogsDrilldownDefaultsList](client, LogsDrilldownDefaultsKind()),
	}
}

func NewLogsDrilldownDefaultsClientFromRegistry(registry *resourceclient.ClientRegistry) (*LogsDrilldownDefaultsClient, error) {
	c, err := registry.ClientFor(LogsDrilldownDefaultsKind())
	if err != nil {
		return nil, err
	}
	return NewLogsDrilldownDefaultsClient(c), nil
}

func (c *LogsDrilldownDefaultsClient) Get(ctx context.Context, identifier resource.Identifier) (*LogsDrilldownDefaults, error) {
	return c.client.Get(ctx, identifier)
}

func (c *LogsDrilldownDefaultsClient) List(ctx context.Context, namespace string, opts resource.ListOptions) (*LogsDrilldownDefaultsList, error) {
	return c.client.List(ctx, namespace, opts)
}

func (c *LogsDrilldownDefaultsClient) ListAll(ctx context.Context, namespace string, opts resource.ListOptions) (*LogsDrilldownDefaultsList, error) {
	return c.client.ListAll(ctx, namespace, opts)
}

func (c *LogsDrilldownDefaultsClient) Create(ctx context.Context, obj *LogsDrilldownDefaults, opts resource.CreateOptions) (*LogsDrilldownDefaults, error) {
	return c.client.Create(ctx, obj, opts)
}

func (c *LogsDrilldownDefaultsClient) Update(ctx context.Context, obj *LogsDrilldownDefaults, opts resource.UpdateOptions) (*LogsDrilldownDefaults, error) {
	return c.client.Update(ctx, obj, opts)
}

func (c *LogsDrilldownDefaultsClient) Patch(ctx context.Context, identifier resource.Identifier, req resource.PatchRequest, opts resource.PatchOptions) (*LogsDrilldownDefaults, error) {
	return c.client.Patch(ctx, identifier, req, opts)
}

func (c *LogsDrilldownDefaultsClient) UpdateStatus(ctx context.Context, identifier resource.Identifier, newStatus LogsDrilldownDefaultsStatus, opts resource.UpdateOptions) (*LogsDrilldownDefaults, error) {
	return c.client.Update(ctx, &LogsDrilldownDefaults{
		TypeMeta: metav1.TypeMeta{
			Kind:       LogsDrilldownDefaultsKind().Kind(),
			APIVersion: LogsDrilldownDefaultsKind().GroupVersion().Identifier(),
		},
		ObjectMeta: metav1.ObjectMeta{
			ResourceVersion: opts.ResourceVersion,
			Namespace:       identifier.Namespace,
			Name:            identifier.Name,
		},
		Status: newStatus,
	}, resource.UpdateOptions{
		Subresource:     "status",
		ResourceVersion: opts.ResourceVersion,
		DryRun:          opts.DryRun,
	})
}

func (c *LogsDrilldownDefaultsClient) Delete(ctx context.Context, identifier resource.Identifier, opts resource.DeleteOptions) error {
	return c.client.Delete(ctx, identifier, opts)
}
