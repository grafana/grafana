// Package app is the collections app: it serves stars, the items each user
// has starred. It is written with grafana-plugin-sdk-go/v3 handlers, so it can
// run as a plugin process or, as Grafana runs it, in Grafana's own process.
package app

import (
	"fmt"

	"github.com/grafana/grafana-plugin-sdk-go/v3/plugin"
	"github.com/grafana/grafana-plugin-sdk-go/v3/resourceclient"
	"github.com/grafana/grafana-plugin-sdk-go/v3/routes"

	"github.com/grafana/grafana/apps/collections/pkg/v3apis/collections/v1alpha1"
)

// New returns the collections app's handlers. api calls Grafana's API as the
// caller of each request. Without it the update route answers that the API
// server is unavailable.
func New(api resourceclient.APIClient) (plugin.Handlers, error) {
	r := &starsRoutes{}
	if api != nil {
		client, err := v1alpha1.NewStarsClientFromRegistry(resourceclient.NewClientRegistry(api, resourceclient.DefaultClientConfig()))
		if err != nil {
			return plugin.Handlers{}, fmt.Errorf("creating the stars client: %w", err)
		}
		r.client = client
	}
	return plugin.Handlers{
		Admission:    admission{},
		RouteHandler: routes.NewRouteHandler(r.handler()),
	}, nil
}
