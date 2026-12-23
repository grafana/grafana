package keysroutes

import (
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"

	"github.com/grafana/grafana/pkg/apimachinery/manifestcompat"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// BuildForServedGroups is BuildForServedGroupVersions for plugin SDK groups.
func BuildForServedGroups(
	groups []manifest.GroupDefinition,
	served map[schema.GroupVersion]bool,
	enabled bool,
	tracer tracing.Tracer,
	store resourcepb.ResourceStoreClient,
) ([]builder.GroupVersionRoutes, error) {
	manifests, err := manifestcompat.AppManifests(groups)
	if err != nil {
		return nil, err
	}
	return BuildForServedGroupVersions(manifests, served, enabled, tracer, store), nil
}
