package dashboard

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/kube-openapi/pkg/validation/spec"

	dashv1beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1beta1"
)

func TestLibraryPanelBetaOpenAPIPublishesOpenPanelSpec(t *testing.T) {
	defs := (&DashboardsAPIBuilder{}).GetOpenAPIDefinitions()(func(name string) spec.Ref {
		return spec.MustCreateRef("#/components/schemas/" + name)
	})
	panelSpec, ok := defs[dashv1beta1.LibraryPanelSpec{}.OpenAPIModelName()]
	require.True(t, ok)
	require.ElementsMatch(t, []string{"title", "panel"}, panelSpec.Schema.Required)
	title := panelSpec.Schema.Properties["title"]
	require.Equal(t, spec.StringOrArray{"string"}, title.Type)
	require.NotNil(t, title.MinLength)
	require.EqualValues(t, 1, *title.MinLength)
	panel := panelSpec.Schema.Properties["panel"]
	require.Equal(t, spec.StringOrArray{"object"}, panel.Type)
	require.NotNil(t, panel.AdditionalProperties)
	require.True(t, panel.AdditionalProperties.Allows, "legacy and plugin-specific fields are allowed")
}
