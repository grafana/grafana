package libraryelements

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	dashv1beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1beta1"
)

func TestLibraryPanelQueryRoundTrip(t *testing.T) {
	targets := []any{map[string]any{
		"refId":            "A",
		"resultAssertions": map[string]any{"maxFrames": int64(2), "futureOption": true},
	}}
	beta := &dashv1beta1.LibraryPanel{Spec: dashv1beta1.LibraryPanelSpec{
		Title: "Library", Panel: map[string]any{"type": "timeseries", "targets": targets},
	}}
	spec, err := json.Marshal(beta.Spec)
	require.NoError(t, err)
	require.Empty(t, dashv1.ValidateLibraryPanelSpec(spec))
	require.Empty(t, ValidateLibraryPanelStorageFields(beta.Spec))

	alpha, err := LibraryPanelToV0Alpha1(beta)
	require.NoError(t, err)
	got, err := LibraryPanelToV1Beta1(alpha)
	require.NoError(t, err)
	require.Equal(t, targets, got.Spec.Panel["targets"])
}

func TestLibraryPanelQueryLimit(t *testing.T) {
	for _, tc := range []struct {
		limit any
		valid bool
	}{
		{int64(math.MinInt64), true}, {int64(math.MaxInt64), true}, {float64(42), true}, {"42", true},
		{1.5, false}, {float64(-9223372036854775809), false}, {float64(1 << 63), false},
		{"9223372036854775808", false}, {"", false}, {false, false}, {nil, true},
	} {
		beta := &dashv1beta1.LibraryPanel{Spec: dashv1beta1.LibraryPanelSpec{
			Title: "Library", Panel: map[string]any{"type": "text", "targets": []any{
				map[string]any{"refId": "A", "maxDataPoints": tc.limit},
			}},
		}}
		errs := ValidateLibraryPanelStorageFields(beta.Spec)
		if tc.valid {
			require.Empty(t, errs, "limit: %v", tc.limit)
			_, err := LibraryPanelToV0Alpha1(beta)
			require.NoError(t, err, "limit: %v", tc.limit)
		} else {
			require.Len(t, errs, 1, "limit: %v", tc.limit)
			require.Equal(t, "spec.panel.targets[0].maxDataPoints", errs[0].Field)
		}
	}
}

func TestCanonicalLibraryPanelSpecRoundTrip(t *testing.T) {
	const model = `{
		"type": "timeseries",
		"title": "Panel title",
		"options": {"pluginSpecific": {"enabled": false, "threshold": 42}},
		"fieldConfig": {"defaults": {}, "overrides": []},
		"targets": [{"refId": "A", "datasource": "$source", "expr": "up"}],
		"repeat": "region",
		"repeatDirection": "v",
		"timeFrom": "now-6h",
		"hideTimeOverride": false,
		"maxDataPoints": 500,
		"transformations": [{"id": "organize", "options": {}}]
	}`
	flat, status, err := LegacyModelToLibraryPanel("Library title", json.RawMessage(model))
	require.NoError(t, err)
	status.Warnings = []string{"legacy warning"}
	original := &dashv0.LibraryPanel{
		ObjectMeta: metav1.ObjectMeta{Name: "panel-uid", Namespace: "org-1", Generation: 3},
		Spec:       flat,
		Status:     status,
	}
	before := original.DeepCopy()
	nested, err := ToCanonicalLibraryPanelSpec(original)
	require.NoError(t, err)
	require.Equal(t, "Library title", nested.Title)
	require.Equal(t, "Panel title", nested.Panel["title"])
	require.Equal(t, "region", nested.Panel["repeat"])
	require.Equal(t, "v", nested.Panel["repeatDirection"])
	require.Equal(t, "now-6h", nested.Panel["timeFrom"])
	require.Equal(t, int64(500), nested.Panel["maxDataPoints"])
	require.Equal(t, false, nested.Panel["hideTimeOverride"])
	require.Equal(t, []any{map[string]any{"id": "organize", "options": map[string]any{}}}, nested.Panel["transformations"])
	target := nested.Panel["targets"].([]any)[0].(map[string]any)
	require.Equal(t, "$source", target["datasource"].(map[string]any)["uid"])
	require.Equal(t, "up", target["expr"])
	require.Equal(t, map[string]any{"enabled": false, "threshold": int64(42)}, nested.Panel["options"].(map[string]any)["pluginSpecific"])
	body, err := json.Marshal(nested)
	require.NoError(t, err)
	require.Empty(t, dashv1.ValidateLibraryPanelSpec(body))
	require.NotContains(t, string(body), "status")

	var fromFile CanonicalLibraryPanelSpec
	require.NoError(t, json.Unmarshal(body, &fromFile))
	converted, err := fromFile.ToV0Alpha1(original)
	require.NoError(t, err)
	require.Equal(t, original.ObjectMeta, converted.ObjectMeta)
	require.Equal(t, original.Status.Warnings, converted.Status.Warnings)
	require.Equal(t, false, converted.Status.Missing.Object["hideTimeOverride"])
	require.Equal(t, before, original)
	again, err := ToCanonicalLibraryPanelSpec(converted)
	require.NoError(t, err)
	againJSON, err := json.Marshal(again)
	require.NoError(t, err)
	require.JSONEq(t, string(body), string(againJSON))

	delete(fromFile.Panel, "transformations")
	cleared, err := fromFile.ToV0Alpha1(original)
	require.NoError(t, err)
	require.NotContains(t, cleared.Status.Missing.Object, "transformations")
	require.Contains(t, original.Status.Missing.Object, "transformations")
}

func TestCanonicalLibraryPanelSpecValidation(t *testing.T) {
	for _, tc := range []struct {
		name, spec string
		valid      bool
	}{
		{"valid", `{"title":"library","panel":{"type":"text","options":{"arbitrary":true}}}`, true},
		{"panel links", `{"title":"library","panel":{"type":"text","links":[{"title":"Docs","url":"/docs"}]}}`, true},
		{"invalid panel link", `{"title":"library","panel":{"type":"text","links":[{"title":"Docs","url":42}]}}`, false},
		{"datasource metadata", `{"title":"library","panel":{"type":"text","datasource":{"type":"prometheus","uid":"prom","apiVersion":"datasource.grafana.app/v0alpha1"}}}`, true},
		{"invalid datasource API version", `{"title":"library","panel":{"type":"text","datasource":{"apiVersion":42}}}`, false},
		{"invalid datasource UID", `{"title":"library","panel":{"type":"text","datasource":{"uid":42,"apiVersion":"datasource.grafana.app/v0alpha1"}}}`, false},
		{"missing panel", `{"title":"library"}`, false},
		{"missing title", `{"panel":{"type":"text"}}`, false},
		{"missing panel type", `{"title":"library","panel":{}}`, false},
		{"empty panel type", `{"title":"library","panel":{"type":""}}`, false},
		{"invalid setting with legacy fields", `{"title":"library","panel":{"type":"text","maxDataPoints":"500","aliasColors":{}}}`, false},
		{"invalid nested field with legacy fields", `{"title":"library","panel":{"type":"text","gridPos":{"h":"large","w":12,"x":0,"y":0},"aliasColors":{}}}`, false},
		{"grid position defaults", `{"title":"library","panel":{"type":"text","gridPos":{"w":12,"x":0,"y":0}}}`, true},
		{"missing required threshold color", `{"title":"library","panel":{"type":"text","fieldConfig":{"defaults":{"thresholds":{"mode":"absolute","steps":[{"value":0}]}},"overrides":[]}}}`, false},
		{"invalid shared field with valid panel links", `{"title":"library","panel":{"type":"text","links":[{"title":"Docs","url":"/docs"}],"maxDataPoints":"500"}}`, false},
		{"unknown panel field", `{"title":"library","panel":{"type":"text","futureSetting":true}}`, true},
		{"unknown spec field", `{"title":"library","panel":{"type":"text"},"futureSetting":true}`, false},
		{"legacy flat", `{"title":"library","type":"text","options":{}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			errs := dashv1.ValidateLibraryPanelSpec([]byte(tc.spec))
			if tc.valid {
				require.Empty(t, errs)
			} else {
				require.NotEmpty(t, errs)
			}
		})
	}
}

func TestCanonicalLibraryPanelSpecPreservesUnknownSettings(t *testing.T) {
	flat, status, err := LegacyModelToLibraryPanel("Library title", json.RawMessage(`{
		"type":"text",
		"futureSetting":{"enabled":false}
	}`))
	require.NoError(t, err)
	original := &dashv0.LibraryPanel{Spec: flat, Status: status}

	nested, err := ToCanonicalLibraryPanelSpec(original)
	require.NoError(t, err)
	require.Equal(t, map[string]any{"enabled": false}, nested.Panel["futureSetting"])
	body, err := json.Marshal(nested)
	require.NoError(t, err)
	require.Empty(t, dashv1.ValidateLibraryPanelSpec(body))

	roundTrip, err := nested.ToV0Alpha1(original)
	require.NoError(t, err)
	require.Equal(t, original.Status.Missing, roundTrip.Status.Missing)
}

func TestLibraryPanelVersionConversionsKeepLegacyGraph(t *testing.T) {
	const legacy = `{
		"type":"graph","title":"Display","lines":true,"bars":false,
		"aliasColors":{"series":"blue"},"options":{"legacy":true}
	}`
	flat, status, err := LegacyModelToLibraryPanel("Library title", json.RawMessage(legacy))
	require.NoError(t, err)
	alpha := &dashv0.LibraryPanel{Spec: flat, Status: status}
	beta, err := LibraryPanelToV1Beta1(alpha)
	require.NoError(t, err)
	require.Equal(t, "graph", beta.Spec.Panel["type"], "version conversion must not migrate the visualization plugin")

	roundTrip, err := LibraryPanelToV0Alpha1(beta)
	require.NoError(t, err)
	model, err := LibraryPanelToLegacyModel(roundTrip)
	require.NoError(t, err)
	before, err := LibraryPanelToLegacyModel(alpha)
	require.NoError(t, err)
	require.JSONEq(t, string(before), string(model))
}

func TestCanonicalLibraryPanelSpecNormalizesClearedQueryOptions(t *testing.T) {
	flat, status, err := LegacyModelToLibraryPanel("Library title", json.RawMessage(`{
		"type":"text","maxDataPoints":null,"interval":null,"cacheTimeout":null,"queryCachingTTL":null,
		"hideTimeOverride":false,"options":{"maxDataPoints":null}
	}`))
	require.NoError(t, err)
	alpha := &dashv0.LibraryPanel{Spec: flat, Status: status}

	beta, err := LibraryPanelToV1Beta1(alpha)
	require.NoError(t, err)
	body, err := json.Marshal(beta.Spec)
	require.NoError(t, err)
	require.Empty(t, dashv1.ValidateLibraryPanelSpec(body))
	for _, key := range []string{"maxDataPoints", "interval", "cacheTimeout", "queryCachingTTL"} {
		require.NotContains(t, beta.Spec.Panel, key)
		require.Contains(t, alpha.Status.Missing.Object, key, "alpha retains the original setting")
	}
	require.Equal(t, map[string]any{"maxDataPoints": nil}, beta.Spec.Panel["options"])
	require.Equal(t, false, beta.Spec.Panel["hideTimeOverride"])
}
