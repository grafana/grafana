package searchroutes

import (
	"k8s.io/apimachinery/pkg/runtime/schema"

	sdkmanifest "github.com/grafana/grafana-plugin-sdk-go/v3/manifest"

	"github.com/grafana/grafana/pkg/apimachinery/manifestcompat"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// BuildForServedGroups is BuildForServedGroupVersions for plugin SDK groups.
func BuildForServedGroups(
	groups []sdkmanifest.GroupDefinition,
	served map[schema.GroupVersion]bool,
	searchEnabled bool,
	trashEnabled bool,
	tracer tracing.Tracer,
	index resourcepb.ResourceIndexClient,
	opts Options,
) ([]builder.GroupVersionRoutes, error) {
	manifests, err := manifestcompat.AppManifests(groups)
	if err != nil {
		return nil, err
	}
	return BuildForServedGroupVersions(manifests, served, searchEnabled, trashEnabled, tracer, index, opts)
}
