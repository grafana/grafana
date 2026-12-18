package dashboard

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/kube-openapi/pkg/validation/spec"

	dashv2 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2"
	dashv2alpha1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2alpha1"
	dashv2beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2beta1"
)

// legacyOptions is a map[string]any, so the schema the apiserver uses for managed fields
// must not restrict its values to objects. The built-in annotation stores a string there.
func TestAnnotationLegacyOptionsAllowsAnyValue(t *testing.T) {
	defs := (&DashboardsAPIBuilder{}).GetOpenAPIDefinitions()(func(name string) spec.Ref {
		return spec.MustCreateRef("#/definitions/" + name)
	})

	names := map[string]string{
		"v2alpha1": dashv2alpha1.DashboardAnnotationQuerySpec{}.OpenAPIModelName(),
		"v2beta1":  dashv2beta1.DashboardAnnotationQuerySpec{}.OpenAPIModelName(),
		"v2":       dashv2.DashboardAnnotationQuerySpec{}.OpenAPIModelName(),
	}
	for version, name := range names {
		t.Run(version, func(t *testing.T) {
			def, ok := defs[name]
			require.True(t, ok, "definition %s is not registered", name)

			legacyOptions, ok := def.Schema.Properties["legacyOptions"]
			require.True(t, ok)
			require.NotNil(t, legacyOptions.AdditionalProperties)
			require.True(t, legacyOptions.AdditionalProperties.Allows)
			require.Nil(t, legacyOptions.AdditionalProperties.Schema, "values must not be restricted to a type")
		})
	}
}
