package v0alpha1

import (
	"context"

	"github.com/grafana/grafana-app-sdk/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type CustomRouteClient struct {
	client *resource.TypedClient[*CustomRoute, *CustomRouteList]
}

func NewCustomRouteClient(client resource.Client) *CustomRouteClient {
	return &CustomRouteClient{
		client: resource.NewTypedClient[*CustomRoute, *CustomRouteList](client, CustomRouteKind()),
	}
}

func NewCustomRouteClientFromGenerator(generator resource.ClientGenerator) (*CustomRouteClient, error) {
	c, err := generator.ClientFor(CustomRouteKind())
	if err != nil {
		return nil, err
	}
	return NewCustomRouteClient(c), nil
}

func (c *CustomRouteClient) Get(ctx context.Context, identifier resource.Identifier) (*CustomRoute, error) {
	return c.client.Get(ctx, identifier)
}

func (c *CustomRouteClient) List(ctx context.Context, namespace string, opts resource.ListOptions) (*CustomRouteList, error) {
	return c.client.List(ctx, namespace, opts)
}

func (c *CustomRouteClient) ListAll(ctx context.Context, namespace string, opts resource.ListOptions) (*CustomRouteList, error) {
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

func (c *CustomRouteClient) Create(ctx context.Context, obj *CustomRoute, opts resource.CreateOptions) (*CustomRoute, error) {
	// Make sure apiVersion and kind are set
	obj.APIVersion = GroupVersion.Identifier()
	obj.Kind = CustomRouteKind().Kind()
	return c.client.Create(ctx, obj, opts)
}

func (c *CustomRouteClient) Update(ctx context.Context, obj *CustomRoute, opts resource.UpdateOptions) (*CustomRoute, error) {
	return c.client.Update(ctx, obj, opts)
}

func (c *CustomRouteClient) Patch(ctx context.Context, identifier resource.Identifier, req resource.PatchRequest, opts resource.PatchOptions) (*CustomRoute, error) {
	return c.client.Patch(ctx, identifier, req, opts)
}

func (c *CustomRouteClient) UpdateStatus(ctx context.Context, identifier resource.Identifier, newStatus CustomRouteStatus, opts resource.UpdateOptions) (*CustomRoute, error) {
	return c.client.Update(ctx, &CustomRoute{
		TypeMeta: metav1.TypeMeta{
			Kind:       CustomRouteKind().Kind(),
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

func (c *CustomRouteClient) Delete(ctx context.Context, identifier resource.Identifier, opts resource.DeleteOptions) error {
	return c.client.Delete(ctx, identifier, opts)
}
