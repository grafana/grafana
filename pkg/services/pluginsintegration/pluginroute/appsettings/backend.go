package appsettings

import (
	"context"
	"net/http"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
)

// pluginBackend calls the plugin for the settings subresources. The settings
// are the served object, so only an implementation knows the plugin protocol.
type pluginBackend interface {
	// CheckHealth checks the plugin with its settings.
	CheckHealth(ctx context.Context, settings *apppluginV0.Settings, secure pluginsettings.DecryptedSecureJSONLoader) (*pluginproto.CheckHealthResponse, error)

	// ServeResources answers a request below the resources subresource,
	// including its errors. It takes the HTTP request because the protocols
	// differ in the headers they forward and the responses they allow.
	ServeResources(w http.ResponseWriter, req *http.Request, settings *apppluginV0.Settings, secure pluginsettings.DecryptedSecureJSONLoader)
}
