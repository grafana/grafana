package v0alpha1

import (
	"context"

	"github.com/grafana/grafana-app-sdk/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type SettingsSchemaClient struct {
	client *resource.TypedClient[*SettingsSchema, *SettingsSchemaList]
}

func NewSettingsSchemaClient(client resource.Client) *SettingsSchemaClient {
	return &SettingsSchemaClient{
		client: resource.NewTypedClient[*SettingsSchema, *SettingsSchemaList](client, SettingsSchemaKind()),
	}
}

func NewSettingsSchemaClientFromGenerator(generator resource.ClientGenerator) (*SettingsSchemaClient, error) {
	c, err := generator.ClientFor(SettingsSchemaKind())
	if err != nil {
		return nil, err
	}
	return NewSettingsSchemaClient(c), nil
}

func (c *SettingsSchemaClient) Get(ctx context.Context, identifier resource.Identifier) (*SettingsSchema, error) {
	return c.client.Get(ctx, identifier)
}

func (c *SettingsSchemaClient) List(ctx context.Context, namespace string, opts resource.ListOptions) (*SettingsSchemaList, error) {
	return c.client.List(ctx, namespace, opts)
}

func (c *SettingsSchemaClient) ListAll(ctx context.Context, namespace string, opts resource.ListOptions) (*SettingsSchemaList, error) {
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

func (c *SettingsSchemaClient) Create(ctx context.Context, obj *SettingsSchema, opts resource.CreateOptions) (*SettingsSchema, error) {
	// Make sure apiVersion and kind are set
	obj.APIVersion = GroupVersion.Identifier()
	obj.Kind = SettingsSchemaKind().Kind()
	return c.client.Create(ctx, obj, opts)
}

func (c *SettingsSchemaClient) Update(ctx context.Context, obj *SettingsSchema, opts resource.UpdateOptions) (*SettingsSchema, error) {
	return c.client.Update(ctx, obj, opts)
}

func (c *SettingsSchemaClient) Patch(ctx context.Context, identifier resource.Identifier, req resource.PatchRequest, opts resource.PatchOptions) (*SettingsSchema, error) {
	return c.client.Patch(ctx, identifier, req, opts)
}

func (c *SettingsSchemaClient) UpdateStatus(ctx context.Context, identifier resource.Identifier, newStatus SettingsSchemaStatus, opts resource.UpdateOptions) (*SettingsSchema, error) {
	return c.client.Update(ctx, &SettingsSchema{
		TypeMeta: metav1.TypeMeta{
			Kind:       SettingsSchemaKind().Kind(),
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

func (c *SettingsSchemaClient) Delete(ctx context.Context, identifier resource.Identifier, opts resource.DeleteOptions) error {
	return c.client.Delete(ctx, identifier, opts)
}
