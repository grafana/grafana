package dashboard

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/admission"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	dashv2 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2"
	dashv2alpha1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2alpha1"
	dashv2beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2beta1"
)

const draftID = "ad8488c2-0db2-8aa9-aee5-f17af13e09ca"

func TestDashboardPanelReleaseAPIVersions(t *testing.T) {
	options := `"options":{"mode":"custom-release","visualRelease":{"releaseId":"` + draftID + `"}}`
	classic := `{"panels":[{"type":"row","panels":[{"id":7,"type":"grafana-assistant-panel",` + options + `}]}]}`
	modern := func(viz string) string {
		return `{"elements":{"panel-7":{"kind":"Panel","spec":{"id":7,"vizConfig":{` + viz + `,"spec":{` + options + `}}}}}}`
	}
	for _, tc := range []struct {
		obj  runtime.Object
		spec string
	}{
		{&dashv0.Dashboard{}, classic}, {&dashv1.Dashboard{}, classic},
		{&dashv2alpha1.Dashboard{}, modern(`"kind":"grafana-assistant-panel"`)},
		{&dashv2beta1.Dashboard{}, modern(`"kind":"VizConfig","group":"grafana-assistant-panel"`)},
		{&dashv2.Dashboard{}, modern(`"kind":"VizConfig","group":"grafana-assistant-panel"`)},
	} {
		require.NoError(t, json.Unmarshal([]byte(`{"spec":`+tc.spec+`}`), tc.obj))
		pins, err := dashboardPanelPins(tc.obj)
		require.NoError(t, err)
		require.Equal(t, panelPins{{7, uuid.MustParse(draftID)}: {}}, pins, "%T", tc.obj)
	}
}

func TestNativeAdmissionOnlyPreparesNewPins(t *testing.T) {
	before := &dashv1.Dashboard{ObjectMeta: metav1.ObjectMeta{Name: "my-dash", Namespace: "stacks-1", UID: "resource-owner"}}
	after := before.DeepCopy()
	require.NoError(t, json.Unmarshal([]byte(`{"spec":{"panels":[{"type":"grafana-assistant-panel","id":3,"options":{"mode":"custom-release","visualRelease":{"releaseId":"`+draftID+`"}}}]}}`), after))
	attrs := func(old runtime.Object, op admission.Operation) admission.Attributes {
		return admission.NewAttributesRecord(after, old, schema.GroupVersionKind{}, before.Namespace, before.Name, schema.GroupVersionResource{}, "", op, nil, true, nil)
	}
	calls := 0
	b := DashboardsAPIBuilder{panelReleaseWriter: func(_ context.Context, ns, name, owner string, pins panelPins, dry bool) error {
		calls++
		require.Equal(t, "stacks-1", ns)
		require.Equal(t, "my-dash", name)
		require.Equal(t, "resource-owner", owner)
		require.True(t, dry)
		require.Contains(t, pins, panelReleasePin{3, uuid.MustParse(draftID)})
		return nil
	}}
	require.NoError(t, b.preparePanelReleases(t.Context(), attrs(before, admission.Update)))
	require.NoError(t, b.preparePanelReleases(t.Context(), attrs(after, admission.Update)))
	require.Error(t, b.preparePanelReleases(t.Context(), attrs(nil, admission.Create)))
	require.Equal(t, 1, calls)
	b.panelReleaseWriter = nil
	require.Error(t, b.preparePanelReleases(t.Context(), attrs(before, admission.Update)))
}
