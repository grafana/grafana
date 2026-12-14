package playlist

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestLegacyPlaylistItemOptionsRoundTrip(t *testing.T) {
	interval := "30s"
	dashboardView := &DashboardView{QueryString: "var-host=host1&from=now-6h&to=now"}
	obj := LegacyUpdateCommandToUnstructured(UpdatePlaylistCommand{
		Name:     "playlist",
		Interval: "5m",
		Items: []PlaylistItem{{
			Type:          "dashboard_by_uid",
			Value:         "dashboard",
			Interval:      &interval,
			DashboardView: dashboardView,
		}},
	})

	dto := UnstructuredToLegacyPlaylistDTO(obj)
	require.Len(t, dto.Items, 1)
	require.Equal(t, &interval, dto.Items[0].Interval)
	require.Equal(t, dashboardView, dto.Items[0].DashboardView)
}

func TestPreserveLegacyPlaylistItemOptions(t *testing.T) {
	existing := unstructured.Unstructured{Object: map[string]any{
		"spec": map[string]any{
			"items": []any{
				map[string]any{"type": "dashboard_by_uid", "value": "dashboard", "interval": "30s", "dashboardView": map[string]any{"queryString": "var-host=one"}},
				map[string]any{"type": "dashboard_by_uid", "value": "dashboard", "interval": "1m", "dashboardView": map[string]any{"queryString": "var-host=two"}},
			},
		},
	}}
	cmd := UpdatePlaylistCommand{
		Name:     "playlist",
		Interval: "5m",
		Items: []PlaylistItem{
			{Type: "dashboard_by_uid", Value: "dashboard"},
			{Type: "dashboard_by_uid", Value: "dashboard"},
		},
	}
	obj := LegacyUpdateCommandToUnstructured(cmd)

	require.NoError(t, PreserveLegacyPlaylistItemOptions(&obj, &existing, cmd.Items))

	items, found, err := unstructured.NestedSlice(obj.Object, "spec", "items")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "30s", items[0].(map[string]any)["interval"])
	require.Equal(t, map[string]any{"queryString": "var-host=one"}, items[0].(map[string]any)["dashboardView"])
	require.Equal(t, "1m", items[1].(map[string]any)["interval"])
	require.Equal(t, map[string]any{"queryString": "var-host=two"}, items[1].(map[string]any)["dashboardView"])
}

func TestPreserveLegacyPlaylistItemOptionsRespectsSuppliedValues(t *testing.T) {
	existing := unstructured.Unstructured{Object: map[string]any{
		"spec": map[string]any{
			"items": []any{
				map[string]any{"type": "dashboard_by_uid", "value": "dashboard", "interval": "30s", "dashboardView": map[string]any{"queryString": "var-host=prod"}},
				map[string]any{"type": "dashboard_by_uid", "value": "dashboard-to-clear", "interval": "1m", "dashboardView": map[string]any{"queryString": "var-host=staging"}},
			},
		},
	}}
	interval := "10s"
	empty := ""
	replacementView := &DashboardView{QueryString: "var-host=canary"}
	cmd := UpdatePlaylistCommand{
		Name:     "playlist",
		Interval: "5m",
		Items: []PlaylistItem{
			{Type: "dashboard_by_uid", Value: "dashboard", Interval: &interval},
			{
				Type:          "dashboard_by_uid",
				Value:         "dashboard-to-clear",
				Interval:      &empty,
				DashboardView: replacementView,
			},
			{Type: "dashboard_by_uid", Value: "new-dashboard"},
		},
	}
	obj := LegacyUpdateCommandToUnstructured(cmd)

	require.NoError(t, PreserveLegacyPlaylistItemOptions(&obj, &existing, cmd.Items))

	items, found, err := unstructured.NestedSlice(obj.Object, "spec", "items")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "10s", items[0].(map[string]any)["interval"])
	require.Equal(t, map[string]any{"queryString": "var-host=prod"}, items[0].(map[string]any)["dashboardView"])
	require.Equal(t, "", items[1].(map[string]any)["interval"])
	require.Equal(t, map[string]any{"queryString": "var-host=canary"}, items[1].(map[string]any)["dashboardView"])
	require.NotContains(t, items[2].(map[string]any), "interval")
	require.NotContains(t, items[2].(map[string]any), "dashboardView")
}

func TestPreserveLegacyPlaylistItemOptionsClearsExplicitNull(t *testing.T) {
	existing := unstructured.Unstructured{Object: map[string]any{
		"spec": map[string]any{
			"items": []any{
				map[string]any{
					"type":          "dashboard_by_uid",
					"value":         "dashboard",
					"interval":      "30s",
					"dashboardView": map[string]any{"queryString": "var-host=prod"},
				},
			},
		},
	}}
	var cmd UpdatePlaylistCommand
	require.NoError(t, json.Unmarshal([]byte(`{
		"name": "playlist",
		"interval": "5m",
		"items": [{
			"type": "dashboard_by_uid",
			"value": "dashboard",
			"interval": null,
			"dashboardView": null
		}]
	}`), &cmd))
	obj := LegacyUpdateCommandToUnstructured(cmd)

	require.NoError(t, PreserveLegacyPlaylistItemOptions(&obj, &existing, cmd.Items))

	items, found, err := unstructured.NestedSlice(obj.Object, "spec", "items")
	require.NoError(t, err)
	require.True(t, found)
	require.NotContains(t, items[0].(map[string]any), "interval")
	require.NotContains(t, items[0].(map[string]any), "dashboardView")
}

func TestPreserveLegacyPlaylistItemOptionsWhenOccurrencesChange(t *testing.T) {
	const (
		dashboard = `{"type":"dashboard_by_uid","value":"dashboard"}`
		other     = `{"type":"dashboard_by_uid","value":"other"}`
		one       = `{"type":"dashboard_by_uid","value":"dashboard","interval":"30s"}`
		two       = `{"type":"dashboard_by_uid","value":"dashboard","interval":"1m"}`
	)

	for _, tc := range []struct {
		name     string
		existing string
		supplied string
		want     string
	}{
		{name: "insert a duplicate with omitted options", existing: one, supplied: dashboard + "," + dashboard},
		{name: "delete a duplicate with distinct options", existing: one + "," + two, supplied: dashboard},
		{
			name:     "move a duplicate past a retained item with omitted options",
			existing: one + "," + other + "," + two,
			supplied: dashboard + "," + dashboard + "," + other,
		},
		{
			name:     "reorder duplicates with explicit options",
			existing: one + "," + other + "," + two,
			supplied: two + "," + one + "," + other,
			want:     two + "," + one + "," + other,
		},
		{
			name:     "insert duplicate with explicit options and clears",
			existing: one,
			supplied: `{"type":"dashboard_by_uid","value":"dashboard","interval":null,"dashboardView":null},` + one,
			want:     dashboard + "," + one,
		},
		{name: "remove a duplicate with identical options", existing: one + "," + one, supplied: dashboard, want: one},
		{name: "add a duplicate with no saved options", existing: dashboard, supplied: dashboard + "," + dashboard, want: dashboard + "," + dashboard},
		{name: "reorder unique items", existing: one + "," + other, supplied: other + "," + dashboard, want: other + "," + one},
		{
			name:     "insert an unrelated item before duplicates",
			existing: one + "," + two,
			supplied: other + "," + dashboard + "," + dashboard,
			want:     other + "," + one + "," + two,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decode := func(items string) UpdatePlaylistCommand {
				t.Helper()
				var cmd UpdatePlaylistCommand
				require.NoError(t, json.Unmarshal([]byte(`{"name":"playlist","interval":"5m","items":[`+items+`]}`), &cmd))
				return cmd
			}
			existing := LegacyUpdateCommandToUnstructured(decode(tc.existing))
			cmd := decode(tc.supplied)
			obj := LegacyUpdateCommandToUnstructured(cmd)
			err := PreserveLegacyPlaylistItemOptions(&obj, &existing, cmd.Items)
			if tc.want == "" {
				require.ErrorContains(t, err, "ambiguous options for repeated playlist item")
				return
			}
			require.NoError(t, err)
			items, found, err := unstructured.NestedSlice(obj.Object, "spec", "items")
			require.NoError(t, err)
			require.True(t, found)
			got, err := json.Marshal(items)
			require.NoError(t, err)
			require.JSONEq(t, "["+tc.want+"]", string(got))
		})
	}
}
