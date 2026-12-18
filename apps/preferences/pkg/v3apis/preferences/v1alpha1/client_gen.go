package v1alpha1

import (
	"context"
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"fmt"
	"net/http"

	"github.com/grafana/grafana-plugin-sdk-go/v3/resource"
	"github.com/grafana/grafana-plugin-sdk-go/v3/resourceclient"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

type CustomRouteClient struct {
	resource.CustomRouteClient
}

func NewCustomRouteClient(client resource.CustomRouteClient) *CustomRouteClient {
	return &CustomRouteClient{client}
}

func NewCustomRouteClientFromRegistry(registry *resourceclient.ClientRegistry, defaultNamespace string) (*CustomRouteClient, error) {
	client, err := registry.GetCustomRouteClient(schema.GroupVersion{
		Group:   "preferences.grafana.app",
		Version: "v1alpha1",
	}, defaultNamespace)
	if err != nil {
		return nil, err
	}
	return NewCustomRouteClient(client), nil
}

type MergedPreferencesRequest struct {
	Headers http.Header
}

func (c *CustomRouteClient) MergedPreferences(ctx context.Context, namespace string, request MergedPreferencesRequest) (*MergedPreferencesResponse, error) {
	resp, err := c.NamespacedRequest(ctx, namespace, resource.CustomRouteRequestOptions{
		Path:    "/preferences/merged",
		Verb:    "GET",
		Headers: request.Headers,
	})
	if err != nil {
		return nil, err
	}
	cast := MergedPreferencesResponse{}
	err = json.Unmarshal(resp, &cast, jsonv1.DefaultOptionsV1())
	if err != nil {
		return nil, fmt.Errorf("unable to unmarshal response bytes into MergedPreferencesResponse: %w", err)
	}
	return &cast, nil
}
