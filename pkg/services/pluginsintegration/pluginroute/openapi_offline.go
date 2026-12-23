package pluginroute

import (
	"fmt"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/kube-openapi/pkg/spec3"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana/pkg/plugins"
)

// OpenAPIOptions are the parts of a running server's configuration that are
// visible in a rendered spec.
type OpenAPIOptions struct {
	// PluginInfo fills the spec description and its x-grafana-plugin extension.
	PluginInfo plugins.Info

	// BuildVersion stamps the spec info version, the same way the server does.
	BuildVersion string
}

// ServedVersions returns the versions a manifest serves, preferred version first.
func ServedVersions(manifest *app.ManifestData) []string {
	if manifest == nil {
		return nil
	}
	group := APIGroup(manifest)
	out := make([]string, len(group.Versions))
	for i, v := range group.Versions {
		out[i] = v.Version
	}
	return out
}

// BuildOpenAPI renders the OpenAPI v3 spec the router serves for one version of
// a plugin manifest, without storage or a running plugin backend. An empty
// version renders the preferred one.
func BuildOpenAPI(pluginID string, manifest *app.ManifestData, version string, opts OpenAPIOptions) (*spec3.OpenAPI, error) {
	if err := ValidateManifest(pluginID, manifest); err != nil {
		return nil, err
	}
	versions := ServedVersions(manifest)
	if len(versions) == 0 {
		return nil, fmt.Errorf("plugin %s has no served versions", pluginID)
	}
	if version == "" {
		version = versions[0]
	}
	if !slices.Contains(versions, version) {
		return nil, fmt.Errorf("plugin %s does not serve version %q (available: %s)",
			pluginID, version, strings.Join(versions, ", "))
	}

	b := &manifestBuilder{
		group:    manifest.Group,
		pluginID: pluginID,
		manifest: manifest,
		opts:     Options{PluginInfo: opts.PluginInfo, BuildVersion: opts.BuildVersion},
	}
	// Keep the server's reserved kind and resource checks without starting it.
	if err := b.InstallSchema(runtime.NewScheme()); err != nil {
		return nil, err
	}
	return b.buildOpenAPI(version, nil)
}
