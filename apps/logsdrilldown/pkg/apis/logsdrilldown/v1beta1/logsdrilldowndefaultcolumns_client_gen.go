package v1beta1

import (
	"context"

	"github.com/grafana/grafana-plugin-sdk-go/v3/resource"
	"github.com/grafana/grafana-plugin-sdk-go/v3/resourceclient"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type LogsDrilldownDefaultColumnsClient struct {
	client *resourceclient.TypedClient[*LogsDrilldownDefaultColumns, *LogsDrilldownDefaultColumnsList]
}

func NewLogsDrilldownDefaultColumnsClient(client resource.Client) *LogsDrilldownDefaultColumnsClient {
	return &LogsDrilldownDefaultColumnsClient{
		client: resourceclient.NewTypedClient[*LogsDrilldownDefaultColumns, *LogsDrilldownDefaultColumnsList](client, LogsDrilldownDefaultColumnsKind()),
	}
}

func NewLogsDrilldownDefaultColumnsClientFromRegistry(registry *resourceclient.ClientRegistry) (*LogsDrilldownDefaultColumnsClient, error) {
	c, err := registry.ClientFor(LogsDrilldownDefaultColumnsKind())
	if err != nil {
		return nil, err
	}
	return NewLogsDrilldownDefaultColumnsClient(c), nil
}

func (c *LogsDrilldownDefaultColumnsClient) Get(ctx context.Context, identifier resource.Identifier) (*LogsDrilldownDefaultColumns, error) {
	return c.client.Get(ctx, identifier)
}

func (c *LogsDrilldownDefaultColumnsClient) List(ctx context.Context, namespace string, opts resource.ListOptions) (*LogsDrilldownDefaultColumnsList, error) {
	return c.client.List(ctx, namespace, opts)
}

func (c *LogsDrilldownDefaultColumnsClient) ListAll(ctx context.Context, namespace string, opts resource.ListOptions) (*LogsDrilldownDefaultColumnsList, error) {
	return c.client.ListAll(ctx, namespace, opts)
}

func (c *LogsDrilldownDefaultColumnsClient) Create(ctx context.Context, obj *LogsDrilldownDefaultColumns, opts resource.CreateOptions) (*LogsDrilldownDefaultColumns, error) {
	return c.client.Create(ctx, obj, opts)
}

func (c *LogsDrilldownDefaultColumnsClient) Update(ctx context.Context, obj *LogsDrilldownDefaultColumns, opts resource.UpdateOptions) (*LogsDrilldownDefaultColumns, error) {
	return c.client.Update(ctx, obj, opts)
}

func (c *LogsDrilldownDefaultColumnsClient) Patch(ctx context.Context, identifier resource.Identifier, req resource.PatchRequest, opts resource.PatchOptions) (*LogsDrilldownDefaultColumns, error) {
	return c.client.Patch(ctx, identifier, req, opts)
}

func (c *LogsDrilldownDefaultColumnsClient) UpdateStatus(ctx context.Context, identifier resource.Identifier, newStatus LogsDrilldownDefaultColumnsStatus, opts resource.UpdateOptions) (*LogsDrilldownDefaultColumns, error) {
	return c.client.Update(ctx, &LogsDrilldownDefaultColumns{
		TypeMeta: metav1.TypeMeta{
			Kind:       LogsDrilldownDefaultColumnsKind().Kind(),
			APIVersion: LogsDrilldownDefaultColumnsKind().GroupVersion().Identifier(),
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

func (c *LogsDrilldownDefaultColumnsClient) Delete(ctx context.Context, identifier resource.Identifier, opts resource.DeleteOptions) error {
	return c.client.Delete(ctx, identifier, opts)
}
