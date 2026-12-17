package v1beta1

import (
	"context"

	"github.com/grafana/grafana-app-sdk/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type LibraryPanelClient struct {
	client *resource.TypedClient[*LibraryPanel, *LibraryPanelList]
}

func NewLibraryPanelClient(client resource.Client) *LibraryPanelClient {
	return &LibraryPanelClient{
		client: resource.NewTypedClient[*LibraryPanel, *LibraryPanelList](client, LibraryPanelKind()),
	}
}

func NewLibraryPanelClientFromGenerator(generator resource.ClientGenerator) (*LibraryPanelClient, error) {
	c, err := generator.ClientFor(LibraryPanelKind())
	if err != nil {
		return nil, err
	}
	return NewLibraryPanelClient(c), nil
}

func (c *LibraryPanelClient) Get(ctx context.Context, identifier resource.Identifier) (*LibraryPanel, error) {
	return c.client.Get(ctx, identifier)
}

func (c *LibraryPanelClient) List(ctx context.Context, namespace string, opts resource.ListOptions) (*LibraryPanelList, error) {
	return c.client.List(ctx, namespace, opts)
}

func (c *LibraryPanelClient) ListAll(ctx context.Context, namespace string, opts resource.ListOptions) (*LibraryPanelList, error) {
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

func (c *LibraryPanelClient) Create(ctx context.Context, obj *LibraryPanel, opts resource.CreateOptions) (*LibraryPanel, error) {
	// Make sure apiVersion and kind are set
	obj.APIVersion = GroupVersion.Identifier()
	obj.Kind = LibraryPanelKind().Kind()
	return c.client.Create(ctx, obj, opts)
}

func (c *LibraryPanelClient) Update(ctx context.Context, obj *LibraryPanel, opts resource.UpdateOptions) (*LibraryPanel, error) {
	return c.client.Update(ctx, obj, opts)
}

func (c *LibraryPanelClient) Patch(ctx context.Context, identifier resource.Identifier, req resource.PatchRequest, opts resource.PatchOptions) (*LibraryPanel, error) {
	return c.client.Patch(ctx, identifier, req, opts)
}

func (c *LibraryPanelClient) UpdateStatus(ctx context.Context, identifier resource.Identifier, newStatus LibraryPanelStatus, opts resource.UpdateOptions) (*LibraryPanel, error) {
	return c.client.Update(ctx, &LibraryPanel{
		TypeMeta: metav1.TypeMeta{
			Kind:       LibraryPanelKind().Kind(),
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

func (c *LibraryPanelClient) Delete(ctx context.Context, identifier resource.Identifier, opts resource.DeleteOptions) error {
	return c.client.Delete(ctx, identifier, opts)
}
