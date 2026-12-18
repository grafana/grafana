// Package app is the preferences app: it validates preferences, and answers
// preferences/merged with the caller's preferences merged over the configured
// defaults. It is written with grafana-plugin-sdk-go/v3 handlers, so it can run
// as a plugin process or, as Grafana runs it, in Grafana's own process.
package app

import (
	"fmt"

	"github.com/grafana/grafana-plugin-sdk-go/v3/plugin"
	"github.com/grafana/grafana-plugin-sdk-go/v3/resourceclient"
	"github.com/grafana/grafana-plugin-sdk-go/v3/routes"

	v1 "github.com/grafana/grafana/apps/preferences/pkg/v3apis/preferences/v1"
)

// New returns the preferences app's handlers. api calls Grafana's API as the
// caller of each request. Without it the merged route answers that the API
// server is unavailable. A nil config leaves the app without defaults, and it
// accepts any theme.
func New(api resourceclient.APIClient, config *Config) (plugin.Handlers, error) {
	if config == nil {
		config = &Config{}
	}
	merged := &mergedRoute{config: config}
	if api != nil {
		client, err := v1.NewPreferencesClientFromRegistry(resourceclient.NewClientRegistry(api, resourceclient.DefaultClientConfig()))
		if err != nil {
			return plugin.Handlers{}, fmt.Errorf("creating the preferences client: %w", err)
		}
		merged.lister = client
	}
	return plugin.Handlers{
		Admission:    admission{config: config},
		RouteHandler: routes.NewRouteHandler(merged.handler()),
	}, nil
}
