package v1

import (
	"context"

	"github.com/grafana/grafana-plugin-sdk-go/v3/resource"
	"github.com/grafana/grafana-plugin-sdk-go/v3/resourceclient"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type PlaylistClient struct {
	client *resourceclient.TypedClient[*Playlist, *PlaylistList]
}

func NewPlaylistClient(client resource.Client) *PlaylistClient {
	return &PlaylistClient{
		client: resourceclient.NewTypedClient[*Playlist, *PlaylistList](client, PlaylistKind()),
	}
}

func NewPlaylistClientFromRegistry(registry *resourceclient.ClientRegistry) (*PlaylistClient, error) {
	c, err := registry.ClientFor(PlaylistKind())
	if err != nil {
		return nil, err
	}
	return NewPlaylistClient(c), nil
}

func (c *PlaylistClient) Get(ctx context.Context, identifier resource.Identifier) (*Playlist, error) {
	return c.client.Get(ctx, identifier)
}

func (c *PlaylistClient) List(ctx context.Context, namespace string, opts resource.ListOptions) (*PlaylistList, error) {
	return c.client.List(ctx, namespace, opts)
}

func (c *PlaylistClient) ListAll(ctx context.Context, namespace string, opts resource.ListOptions) (*PlaylistList, error) {
	return c.client.ListAll(ctx, namespace, opts)
}

func (c *PlaylistClient) Create(ctx context.Context, obj *Playlist, opts resource.CreateOptions) (*Playlist, error) {
	return c.client.Create(ctx, obj, opts)
}

func (c *PlaylistClient) Update(ctx context.Context, obj *Playlist, opts resource.UpdateOptions) (*Playlist, error) {
	return c.client.Update(ctx, obj, opts)
}

func (c *PlaylistClient) Patch(ctx context.Context, identifier resource.Identifier, req resource.PatchRequest, opts resource.PatchOptions) (*Playlist, error) {
	return c.client.Patch(ctx, identifier, req, opts)
}

func (c *PlaylistClient) UpdateStatus(ctx context.Context, identifier resource.Identifier, newStatus PlaylistStatus, opts resource.UpdateOptions) (*Playlist, error) {
	return c.client.Update(ctx, &Playlist{
		TypeMeta: metav1.TypeMeta{
			Kind:       PlaylistKind().Kind(),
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
		DryRun:          opts.DryRun,
	})
}

func (c *PlaylistClient) Delete(ctx context.Context, identifier resource.Identifier, opts resource.DeleteOptions) error {
	return c.client.Delete(ctx, identifier, opts)
}
