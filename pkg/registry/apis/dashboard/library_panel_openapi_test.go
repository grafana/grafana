package dashboard

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/kube-openapi/pkg/validation/spec"

	dashv1beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1beta1"
)

func TestLibraryPanelBetaOpenAPIDescribesPanelFields(t *testing.T) {
	const refPrefix = "#/components/schemas/"
	defs := (&DashboardsAPIBuilder{}).GetOpenAPIDefinitions()(func(name string) spec.Ref {
		return spec.MustCreateRef(refPrefix + name)
	})
	panelSpec, ok := defs[dashv1beta1.LibraryPanelSpec{}.OpenAPIModelName()]
	require.True(t, ok)
	panel := panelSpec.Schema.Properties["panel"]
	if ref := panel.Ref.String(); ref != "" {
		def, ok := defs[strings.TrimPrefix(ref, refPrefix)]
		require.True(t, ok, "missing panel schema %q", ref)
		panel = def.Schema
	}
	require.Equal(t, spec.StringOrArray{"string"}, panel.Properties["type"].Type)
	require.Equal(t, spec.StringOrArray{"number"}, panel.Properties["maxPerRow"].Type)
	require.Contains(t, panel.Required, "type")
	require.NotNil(t, panel.AdditionalProperties)
	require.True(t, panel.AdditionalProperties.Allows, "legacy and plugin-specific fields are allowed")
}
