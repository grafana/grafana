package v1alpha1

import (
	"context"
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"fmt"
	"net/http"

	"github.com/grafana/grafana-plugin-sdk-go/v3/resource"
	"github.com/grafana/grafana-plugin-sdk-go/v3/resourceclient"
)

type StarsClient struct {
	client *resourceclient.TypedClient[*Stars, *StarsList]
}

func NewStarsClient(client resource.Client) *StarsClient {
	return &StarsClient{
		client: resourceclient.NewTypedClient[*Stars, *StarsList](client, StarsKind()),
	}
}

func NewStarsClientFromRegistry(registry *resourceclient.ClientRegistry) (*StarsClient, error) {
	c, err := registry.ClientFor(StarsKind())
	if err != nil {
		return nil, err
	}
	return NewStarsClient(c), nil
}

func (c *StarsClient) Get(ctx context.Context, identifier resource.Identifier) (*Stars, error) {
	return c.client.Get(ctx, identifier)
}

func (c *StarsClient) List(ctx context.Context, namespace string, opts resource.ListOptions) (*StarsList, error) {
	return c.client.List(ctx, namespace, opts)
}

func (c *StarsClient) ListAll(ctx context.Context, namespace string, opts resource.ListOptions) (*StarsList, error) {
	return c.client.ListAll(ctx, namespace, opts)
}

func (c *StarsClient) Create(ctx context.Context, obj *Stars, opts resource.CreateOptions) (*Stars, error) {
	return c.client.Create(ctx, obj, opts)
}

func (c *StarsClient) Update(ctx context.Context, obj *Stars, opts resource.UpdateOptions) (*Stars, error) {
	return c.client.Update(ctx, obj, opts)
}

func (c *StarsClient) Patch(ctx context.Context, identifier resource.Identifier, req resource.PatchRequest, opts resource.PatchOptions) (*Stars, error) {
	return c.client.Patch(ctx, identifier, req, opts)
}

func (c *StarsClient) Delete(ctx context.Context, identifier resource.Identifier, opts resource.DeleteOptions) error {
	return c.client.Delete(ctx, identifier, opts)
}

// RemoveStarRequestPath holds the parameters in the path /update/{group}/{kind}/{id}.
type RemoveStarRequestPath struct {
	Group string
	Kind  string
	Id    string
}

type RemoveStarRequest struct {
	Path    RemoveStarRequestPath
	Headers http.Header
}

func (c *StarsClient) RemoveStar(ctx context.Context, identifier resource.Identifier, request RemoveStarRequest) (*Stars, error) {
	resp, err := c.client.SubresourceRequest(ctx, identifier, resource.CustomRouteRequestOptions{
		Path: "/update/{group}/{kind}/{id}",
		PathParams: map[string]string{
			"group": request.Path.Group,
			"kind":  request.Path.Kind,
			"id":    request.Path.Id,
		},
		Verb:    "DELETE",
		Headers: request.Headers,
	})
	if err != nil {
		return nil, err
	}
	cast := Stars{}
	err = json.Unmarshal(resp, &cast, jsonv1.DefaultOptionsV1())
	if err != nil {
		return nil, fmt.Errorf("unable to unmarshal response bytes into Stars: %w", err)
	}
	return &cast, nil
}

// AddStarRequestPath holds the parameters in the path /update/{group}/{kind}/{id}.
type AddStarRequestPath struct {
	Group string
	Kind  string
	Id    string
}

type AddStarRequest struct {
	Path    AddStarRequestPath
	Headers http.Header
}

func (c *StarsClient) AddStar(ctx context.Context, identifier resource.Identifier, request AddStarRequest) (*Stars, error) {
	resp, err := c.client.SubresourceRequest(ctx, identifier, resource.CustomRouteRequestOptions{
		Path: "/update/{group}/{kind}/{id}",
		PathParams: map[string]string{
			"group": request.Path.Group,
			"kind":  request.Path.Kind,
			"id":    request.Path.Id,
		},
		Verb:    "PUT",
		Headers: request.Headers,
	})
	if err != nil {
		return nil, err
	}
	cast := Stars{}
	err = json.Unmarshal(resp, &cast, jsonv1.DefaultOptionsV1())
	if err != nil {
		return nil, fmt.Errorf("unable to unmarshal response bytes into Stars: %w", err)
	}
	return &cast, nil
}
