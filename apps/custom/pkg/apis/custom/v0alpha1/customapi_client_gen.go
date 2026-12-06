package v0alpha1

import (
	"context"

	"github.com/grafana/grafana-app-sdk/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type CustomAPIClient struct {
	client *resource.TypedClient[*CustomAPI, *CustomAPIList]
}

func NewCustomAPIClient(client resource.Client) *CustomAPIClient {
	return &CustomAPIClient{
		client: resource.NewTypedClient[*CustomAPI, *CustomAPIList](client, CustomAPIKind()),
	}
}

func NewCustomAPIClientFromGenerator(generator resource.ClientGenerator) (*CustomAPIClient, error) {
	c, err := generator.ClientFor(CustomAPIKind())
	if err != nil {
		return nil, err
	}
	return NewCustomAPIClient(c), nil
}

func (c *CustomAPIClient) Get(ctx context.Context, identifier resource.Identifier) (*CustomAPI, error) {
	return c.client.Get(ctx, identifier)
}

func (c *CustomAPIClient) List(ctx context.Context, namespace string, opts resource.ListOptions) (*CustomAPIList, error) {
	return c.client.List(ctx, namespace, opts)
}

func (c *CustomAPIClient) ListAll(ctx context.Context, namespace string, opts resource.ListOptions) (*CustomAPIList, error) {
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

func (c *CustomAPIClient) Create(ctx context.Context, obj *CustomAPI, opts resource.CreateOptions) (*CustomAPI, error) {
	// Make sure apiVersion and kind are set
	obj.APIVersion = GroupVersion.Identifier()
	obj.Kind = CustomAPIKind().Kind()
	return c.client.Create(ctx, obj, opts)
}

func (c *CustomAPIClient) Update(ctx context.Context, obj *CustomAPI, opts resource.UpdateOptions) (*CustomAPI, error) {
	return c.client.Update(ctx, obj, opts)
}

func (c *CustomAPIClient) Patch(ctx context.Context, identifier resource.Identifier, req resource.PatchRequest, opts resource.PatchOptions) (*CustomAPI, error) {
	return c.client.Patch(ctx, identifier, req, opts)
}

func (c *CustomAPIClient) UpdateStatus(ctx context.Context, identifier resource.Identifier, newStatus CustomAPIStatus, opts resource.UpdateOptions) (*CustomAPI, error) {
	return c.client.Update(ctx, &CustomAPI{
		TypeMeta: metav1.TypeMeta{
			Kind:       CustomAPIKind().Kind(),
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

func (c *CustomAPIClient) Delete(ctx context.Context, identifier resource.Identifier, opts resource.DeleteOptions) error {
	return c.client.Delete(ctx, identifier, opts)
}
