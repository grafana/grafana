package definition

import (
	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-plugin-sdk-go/experimental/pluginschema"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana/pkg/plugins"
)

// Plugin definition contains the normalized static information defined inside a plugin.
// This is currently read from multiple files, however it will eventually be combined into
// a single file that can be loaded in a single request.
// NOTE: Although this has json tags it is not intended as a long term API format
type PluginDefinition struct {
	JSONData plugins.JSONData `json:"jsonData"`

	// apiVersion -> schema (currently only v0alpha1)
	// This will be nil if no schemas are found, or if withSchemas is false when loading.
	// NOTE: this will soon be merged into ManifestData (automatically)
	Schemas map[string]*pluginschema.PluginSchema `json:"schemas,omitempty"`

	// Legacy fields for older readers. ApplyPluginManifest replaces them
	// with the APIs the router serves, preserving operator webhooks.
	Manifests []*app.ManifestData `json:"manifests,omitempty"`
	Settings  *app.ManifestData   `json:"settings,omitempty"`

	// Plugin is authoritative for the plugin's APIs. It comes from plugin.api.json
	// or, when absent, from plugin.json, schemas and app-sdk-manifest.json.
	Plugin *manifest.PluginManifest `json:"plugin,omitempty"`

	// ShipsPluginManifest is whether the plugin was published with a
	// plugin.api.json, and so should be called over plugin protocol v3. Plugin
	// does not tell, because it is also set for plugins converted from older
	// files. A publisher that predates this field leaves it unset.
	ShipsPluginManifest bool `json:"shipsPluginManifest,omitempty"`
}

// Internal, cloud specific type used by the router to know which MT plugins exist
type PluginDeployment struct {
	Definition PluginDefinition `json:"definition"`

	// Host is a "host:port" for the plugin's gRPC backend, set only when
	// configured for this plugin; plugin-manifests does not otherwise use or validate it.
	// An http or https URL is an operator served over HTTP instead.
	Host string `json:"host,omitempty"`

	// Webhooks are where the HTTP operator at Host serves the webhooks of
	// every API group it serves. A PluginManifest has no place for them, as an
	// operator should serve the gRPC services instead.
	Webhooks *OperatorWebhooks `json:"webhooks,omitempty"`
}

// OperatorWebhooks are the paths an HTTP operator serves its admission and
// conversion webhooks at. An empty path is the operator's default.
type OperatorWebhooks struct {
	ValidationPath string `json:"validationPath,omitempty"`
	MutationPath   string `json:"mutationPath,omitempty"`
	ConversionPath string `json:"conversionPath,omitempty"`
}

// OperatorWebhooksOf returns the webhook paths an app manifest's operator
// declares, for a deployment that does not name them.
func OperatorWebhooksOf(m *app.ManifestData) (OperatorWebhooks, bool) {
	if m == nil || m.Operator == nil || m.Operator.Webhooks == nil {
		return OperatorWebhooks{}, false
	}
	w := m.Operator.Webhooks
	return OperatorWebhooks{ValidationPath: w.ValidationPath, MutationPath: w.MutationPath, ConversionPath: w.ConversionPath}, true
}

// WebhooksFor returns where the deployment's operator serves the webhooks of
// the group m declares: as the deployment names them, or else as m declares
// them.
func (d PluginDeployment) WebhooksFor(m *app.ManifestData) OperatorWebhooks {
	if d.Webhooks != nil {
		return *d.Webhooks
	}
	w, _ := OperatorWebhooksOf(m)
	return w
}

// Internal, cloud specific type used by the router to know which MT plugins exist
type PluginDeployments struct {
	// Key indicates if anything may have changed in the deployments
	// This may be an resource version or timestamp when things were last loaded
	Key string `json:"key"`

	// The list of plugin deployments
	Plugins []PluginDeployment `json:"plugins"`
}
