package manifestdata

import "github.com/grafana/grafana-plugin-sdk-go/v3/manifest"

func Group() manifest.GroupDefinition {
	return appManifestData.DeepCopy()
}
