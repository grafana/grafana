package routingtree

import (
	"testing"

	"github.com/stretchr/testify/require"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/apps/alerting/notifications/pkg/apis/alertingnotifications/v0alpha1"
	"github.com/grafana/grafana/apps/alerting/notifications/pkg/apis/alertingnotifications/v1beta1"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/util/testutil"
)

var v12Manifests = map[string]string{
	"receivers": `{
		"kind": "Receiver",
		"metadata": {"annotations": {"grafana.com/inUse/routes": "1", "grafana.com/provenance": "none"}},
		"spec": {"title": "ops-webhook", "integrations": [{"type": "webhook", "uid": "", "disableResolveMessage": false, "settings": {"url": "http://localhost/hook"}}]},
		"status": {}
	}`,
	"templategroups": `{
		"kind": "TemplateGroup",
		"metadata": {"annotations": {"grafana.com/provenance": "none"}},
		"spec": {"title": "ops-template", "content": "{{ define \"ops.title\" }}{{ len .Alerts }} alerts{{ end }}"},
		"status": {}
	}`,
	"timeintervals": `{
		"kind": "TimeInterval",
		"metadata": {"annotations": {"grafana.com/provenance": "none"}},
		"spec": {"name": "weekends", "time_intervals": [{"location": "UTC", "times": [{"start_time": "00:00", "end_time": "23:59"}], "weekdays": ["saturday", "sunday"]}]},
		"status": {}
	}`,
	"routingtrees": `{
		"kind": "RoutingTree",
		"metadata": {"name": "user-defined", "annotations": {"grafana.com/provenance": "none"}},
		"spec": {
			"defaults": {"receiver": "ops-webhook", "group_by": ["grafana_folder", "alertname"]},
			"routes": [{"receiver": "ops-webhook", "continue": false, "matchers": [{"type": "=", "label": "team", "value": "ops"}], "mute_time_intervals": ["weekends"]}]
		},
		"status": {}
	}`,
}

func TestIntegrationV12Manifests(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	for _, version := range []string{v0alpha1.APIVersion, v1beta1.APIVersion} {
		t.Run(version, func(t *testing.T) {
			helper := getTestHelper(t)

			for _, plural := range []string{"receivers", "templategroups", "timeintervals", "routingtrees"} {
				client := helper.GetResourceClient(apis.ResourceClientArgs{
					User: helper.Org1.Admin,
					GVR:  schema.GroupVersionResource{Group: v1beta1.APIGroup, Version: version, Resource: plural},
				}).Resource

				manifest := helper.LoadYAMLOrJSON(v12Manifests[plural])
				manifest.SetAPIVersion(v1beta1.APIGroup + "/" + version)

				var current *unstructured.Unstructured
				var err error
				if plural == "routingtrees" {
					current, err = client.Get(t.Context(), models.DefaultRoutingTreeName, v1.GetOptions{})
				} else {
					current, err = client.Create(t.Context(), manifest, v1.CreateOptions{})
				}
				require.NoError(t, err, plural)
				require.NotContains(t, current.GetAnnotations(), v1beta1.ProvenanceStatusAnnotationKey, plural)

				manifest.SetName(current.GetName())
				manifest.SetResourceVersion(current.GetResourceVersion())
				updated, err := client.Update(t.Context(), manifest, v1.UpdateOptions{})
				require.NoError(t, err, plural)
				require.NotContains(t, updated.GetAnnotations(), v1beta1.ProvenanceStatusAnnotationKey, plural)
			}
		})
	}
}
