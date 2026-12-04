package v0alpha1

import (
	"context"

	"github.com/grafana/grafana-app-sdk/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type CustomComponentsClient struct {
	client *resource.TypedClient[*CustomComponents, *CustomComponentsList]
}

func NewCustomComponentsClient(client resource.Client) *CustomComponentsClient {
	return &CustomComponentsClient{
		client: resource.NewTypedClient[*CustomComponents, *CustomComponentsList](client, CustomComponentsKind()),
	}
}

func NewCustomComponentsClientFromGenerator(generator resource.ClientGenerator) (*CustomComponentsClient, error) {
	c, err := generator.ClientFor(CustomComponentsKind())
	if err != nil {
		return nil, err
	}
	return NewCustomComponentsClient(c), nil
}

func (c *CustomComponentsClient) Get(ctx context.Context, identifier resource.Identifier) (*CustomComponents, error) {
	return c.client.Get(ctx, identifier)
}

func (c *CustomComponentsClient) List(ctx context.Context, namespace string, opts resource.ListOptions) (*CustomComponentsList, error) {
	return c.client.List(ctx, namespace, opts)
}

func (c *CustomComponentsClient) ListAll(ctx context.Context, namespace string, opts resource.ListOptions) (*CustomComponentsList, error) {
	resp, err := c.client.List(ctx, namespace, resource.ListOptions{
		ResourceVersion: opts.ResourceVersion,
		Limit:           opts.Limit,
		LabelFilters:    opts.LabelFilters,
		FieldSelectors:  opts.FieldSelectors,
	})
	if err != nil {
		return nil, err
	}
	for resp.GetContinue() != "" {
		page, err := c.client.List(ctx, namespace, resource.ListOptions{
			Continue:        resp.GetContinue(),
			ResourceVersion: opts.ResourceVersion,
			Limit:           opts.Limit,
			LabelFilters:    opts.LabelFilters,
			FieldSelectors:  opts.FieldSelectors,
		})
		if err != nil {
			return nil, err
		}
		resp.SetContinue(page.GetContinue())
		resp.SetResourceVersion(page.GetResourceVersion())
		resp.SetItems(append(resp.GetItems(), page.GetItems()...))
	}
	return resp, nil
}

func (c *CustomComponentsClient) Create(ctx context.Context, obj *CustomComponents, opts resource.CreateOptions) (*CustomComponents, error) {
	// Make sure apiVersion and kind are set
	obj.APIVersion = GroupVersion.Identifier()
	obj.Kind = CustomComponentsKind().Kind()
	return c.client.Create(ctx, obj, opts)
}

func (c *CustomComponentsClient) Update(ctx context.Context, obj *CustomComponents, opts resource.UpdateOptions) (*CustomComponents, error) {
	return c.client.Update(ctx, obj, opts)
}

func (c *CustomComponentsClient) Patch(ctx context.Context, identifier resource.Identifier, req resource.PatchRequest, opts resource.PatchOptions) (*CustomComponents, error) {
	return c.client.Patch(ctx, identifier, req, opts)
}

func (c *CustomComponentsClient) UpdateStatus(ctx context.Context, identifier resource.Identifier, newStatus CustomComponentsStatus, opts resource.UpdateOptions) (*CustomComponents, error) {
	return c.client.Update(ctx, &CustomComponents{
		TypeMeta: metav1.TypeMeta{
			Kind:       CustomComponentsKind().Kind(),
			APIVersion: GroupVersion.Identifier(),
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
	})
}

func (c *CustomComponentsClient) Delete(ctx context.Context, identifier resource.Identifier, opts resource.DeleteOptions) error {
	return c.client.Delete(ctx, identifier, opts)
}
