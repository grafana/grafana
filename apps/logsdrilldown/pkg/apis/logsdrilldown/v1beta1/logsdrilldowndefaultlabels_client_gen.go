package v1beta1

import (
	"context"

	"github.com/grafana/grafana-plugin-sdk-go/v3/resource"
	"github.com/grafana/grafana-plugin-sdk-go/v3/resourceclient"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type LogsDrilldownDefaultLabelsClient struct {
	client *resourceclient.TypedClient[*LogsDrilldownDefaultLabels, *LogsDrilldownDefaultLabelsList]
}

func NewLogsDrilldownDefaultLabelsClient(client resource.Client) *LogsDrilldownDefaultLabelsClient {
	return &LogsDrilldownDefaultLabelsClient{
		client: resourceclient.NewTypedClient[*LogsDrilldownDefaultLabels, *LogsDrilldownDefaultLabelsList](client, LogsDrilldownDefaultLabelsKind()),
	}
}

func NewLogsDrilldownDefaultLabelsClientFromRegistry(registry *resourceclient.ClientRegistry) (*LogsDrilldownDefaultLabelsClient, error) {
	c, err := registry.ClientFor(LogsDrilldownDefaultLabelsKind())
	if err != nil {
		return nil, err
	}
	return NewLogsDrilldownDefaultLabelsClient(c), nil
}

func (c *LogsDrilldownDefaultLabelsClient) Get(ctx context.Context, identifier resource.Identifier) (*LogsDrilldownDefaultLabels, error) {
	return c.client.Get(ctx, identifier)
}

func (c *LogsDrilldownDefaultLabelsClient) List(ctx context.Context, namespace string, opts resource.ListOptions) (*LogsDrilldownDefaultLabelsList, error) {
	return c.client.List(ctx, namespace, opts)
}

func (c *LogsDrilldownDefaultLabelsClient) ListAll(ctx context.Context, namespace string, opts resource.ListOptions) (*LogsDrilldownDefaultLabelsList, error) {
	return c.client.ListAll(ctx, namespace, opts)
}

func (c *LogsDrilldownDefaultLabelsClient) Create(ctx context.Context, obj *LogsDrilldownDefaultLabels, opts resource.CreateOptions) (*LogsDrilldownDefaultLabels, error) {
	return c.client.Create(ctx, obj, opts)
}

func (c *LogsDrilldownDefaultLabelsClient) Update(ctx context.Context, obj *LogsDrilldownDefaultLabels, opts resource.UpdateOptions) (*LogsDrilldownDefaultLabels, error) {
	return c.client.Update(ctx, obj, opts)
}

func (c *LogsDrilldownDefaultLabelsClient) Patch(ctx context.Context, identifier resource.Identifier, req resource.PatchRequest, opts resource.PatchOptions) (*LogsDrilldownDefaultLabels, error) {
	return c.client.Patch(ctx, identifier, req, opts)
}

func (c *LogsDrilldownDefaultLabelsClient) UpdateStatus(ctx context.Context, identifier resource.Identifier, newStatus LogsDrilldownDefaultLabelsStatus, opts resource.UpdateOptions) (*LogsDrilldownDefaultLabels, error) {
	return c.client.Update(ctx, &LogsDrilldownDefaultLabels{
		TypeMeta: metav1.TypeMeta{
			Kind:       LogsDrilldownDefaultLabelsKind().Kind(),
			APIVersion: LogsDrilldownDefaultLabelsKind().GroupVersion().Identifier(),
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

func (c *LogsDrilldownDefaultLabelsClient) Delete(ctx context.Context, identifier resource.Identifier, opts resource.DeleteOptions) error {
	return c.client.Delete(ctx, identifier, opts)
}
