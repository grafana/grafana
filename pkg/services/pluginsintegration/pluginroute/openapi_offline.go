package pluginroute

import (
	"fmt"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/kube-openapi/pkg/spec3"

	sdkmanifest "github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/services/apiserver/kindstore"
)

// OpenAPIOptions are the parts of a running server's configuration that are
// visible in a rendered spec.
type OpenAPIOptions struct {
	// PluginInfo fills the spec description and its x-grafana-plugin extension.
	PluginInfo plugins.Info

	// BuildVersion stamps the spec info version, the same way the server does.
	BuildVersion string
}

// ServedVersions returns the versions a group serves, preferred version first.
func ServedVersions(group sdkmanifest.GroupDefinition) []string {
	discovery := APIGroup(group)
	out := make([]string, len(discovery.Versions))
	for i, v := range discovery.Versions {
		out[i] = v.Version
	}
	return out
}

// BuildOpenAPI renders the OpenAPI v3 spec the router serves for one version of
// a plugin's API group, without storage or a running plugin backend. An empty
// version renders the preferred one.
func BuildOpenAPI(pluginID string, group sdkmanifest.GroupDefinition, version string, opts OpenAPIOptions) (*spec3.OpenAPI, error) {
	if err := ValidateManifest(pluginID, group); err != nil {
		return nil, err
	}
	versions := ServedVersions(group)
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

	if err := kindstore.CheckGroupDefinition(group); err != nil {
		return nil, fmt.Errorf("plugin %q: %w", pluginID, err)
	}
	b := &manifestBuilder{
		group:    group.Group,
		pluginID: pluginID,
		def:      group,
		opts:     Options{PluginInfo: opts.PluginInfo, BuildVersion: opts.BuildVersion},
	}
	// Keep the server's reserved kind and resource checks without starting it.
	if err := b.InstallSchema(runtime.NewScheme()); err != nil {
		return nil, err
	}
	return b.buildOpenAPI(version, nil)
}
