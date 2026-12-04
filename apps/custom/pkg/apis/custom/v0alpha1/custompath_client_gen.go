package v0alpha1

import (
	"context"

	"github.com/grafana/grafana-app-sdk/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type CustomPathClient struct {
	client *resource.TypedClient[*CustomPath, *CustomPathList]
}

func NewCustomPathClient(client resource.Client) *CustomPathClient {
	return &CustomPathClient{
		client: resource.NewTypedClient[*CustomPath, *CustomPathList](client, CustomPathKind()),
	}
}

func NewCustomPathClientFromGenerator(generator resource.ClientGenerator) (*CustomPathClient, error) {
	c, err := generator.ClientFor(CustomPathKind())
	if err != nil {
		return nil, err
	}
	return NewCustomPathClient(c), nil
}

func (c *CustomPathClient) Get(ctx context.Context, identifier resource.Identifier) (*CustomPath, error) {
	return c.client.Get(ctx, identifier)
}

func (c *CustomPathClient) List(ctx context.Context, namespace string, opts resource.ListOptions) (*CustomPathList, error) {
	return c.client.List(ctx, namespace, opts)
}

func (c *CustomPathClient) ListAll(ctx context.Context, namespace string, opts resource.ListOptions) (*CustomPathList, error) {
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

func (c *CustomPathClient) Create(ctx context.Context, obj *CustomPath, opts resource.CreateOptions) (*CustomPath, error) {
	// Make sure apiVersion and kind are set
	obj.APIVersion = GroupVersion.Identifier()
	obj.Kind = CustomPathKind().Kind()
	return c.client.Create(ctx, obj, opts)
}

func (c *CustomPathClient) Update(ctx context.Context, obj *CustomPath, opts resource.UpdateOptions) (*CustomPath, error) {
	return c.client.Update(ctx, obj, opts)
}

func (c *CustomPathClient) Patch(ctx context.Context, identifier resource.Identifier, req resource.PatchRequest, opts resource.PatchOptions) (*CustomPath, error) {
	return c.client.Patch(ctx, identifier, req, opts)
}

func (c *CustomPathClient) UpdateStatus(ctx context.Context, identifier resource.Identifier, newStatus CustomPathStatus, opts resource.UpdateOptions) (*CustomPath, error) {
	return c.client.Update(ctx, &CustomPath{
		TypeMeta: metav1.TypeMeta{
			Kind:       CustomPathKind().Kind(),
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

func (c *CustomPathClient) Delete(ctx context.Context, identifier resource.Identifier, opts resource.DeleteOptions) error {
	return c.client.Delete(ctx, identifier, opts)
}
