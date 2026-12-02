package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1beta1"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationLibraryPanelAlphaWarnsOnSchemaMismatch(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
		UnifiedStorageConfig: map[string]setting.UnifiedStorageConfig{
			setting.LibraryPanelResource: {DualWriterMode: grafanarest.Mode5},
		},
	})
	var warnings bytes.Buffer
	cfg := helper.Org1.Admin.NewRestConfig()
	cfg.WarningHandler = rest.NewWarningWriter(&warnings, rest.WarningWriterOptions{})
	client, err := dynamic.NewForConfig(cfg)
	require.NoError(t, err)
	alpha := client.Resource(dashv0.LibraryPanelResourceInfo.GroupVersionResource()).Namespace("default")
	var fixture unstructured.Unstructured
	require.NoError(t, json.Unmarshal([]byte(`{
		"apiVersion":"dashboard.grafana.app/v0alpha1","kind":"LibraryPanel",
		"metadata":{"name":"alpha-warn-panel"},
		"spec":{"title":"Library title","panelTitle":"Display title","type":"text","options":{}},
		"status":{"missing":{"maxPerRow":"legacy"}}
	}`), &fixture))

	created, err := alpha.Create(t.Context(), &fixture, metav1.CreateOptions{})
	require.NoError(t, err)
	require.Contains(t, warnings.String(), "maxPerRow")
	title, found, err := unstructured.NestedString(created.Object, "spec", "panelTitle")
	require.NoError(t, err)
	require.True(t, found, "alpha keeps its flat payload")
	require.Equal(t, "Display title", title)
	value, found, err := unstructured.NestedString(created.Object, "status", "missing", "maxPerRow")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "legacy", value)

	warnings.Reset()
	require.NoError(t, unstructured.SetNestedField(created.Object, "Updated title", "spec", "panelTitle"))
	updated, err := alpha.Update(t.Context(), created, metav1.UpdateOptions{FieldValidation: metav1.FieldValidationWarn})
	require.NoError(t, err)
	require.Contains(t, warnings.String(), "maxPerRow")

	warnings.Reset()
	_, err = alpha.Update(t.Context(), updated, metav1.UpdateOptions{FieldValidation: metav1.FieldValidationIgnore})
	require.NoError(t, err)
	require.Empty(t, warnings.String())
}

func TestIntegrationLibraryPanelBetaAcrossStorageModes(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	for _, mode := range []grafanarest.DualWriterMode{grafanarest.Mode0, grafanarest.Mode1, grafanarest.Mode5} {
		t.Run(fmt.Sprintf("mode %d", mode), func(t *testing.T) {
			helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
				UnifiedStorageConfig: map[string]setting.UnifiedStorageConfig{
					setting.LibraryPanelResource: {DualWriterMode: mode},
				},
			})
			alpha := helper.GetResourceClient(apis.ResourceClientArgs{
				User: helper.Org1.Admin, Namespace: "default", GVR: dashv0.LibraryPanelResourceInfo.GroupVersionResource(),
			})
			beta := helper.GetResourceClient(apis.ResourceClientArgs{
				User: helper.Org1.Admin, Namespace: "default", GVR: dashv1beta1.LibraryPanelResourceInfo.GroupVersionResource(),
			})
			var fixture unstructured.Unstructured
			require.NoError(t, json.Unmarshal([]byte(`{
				"apiVersion":"dashboard.grafana.app/v1beta1","kind":"LibraryPanel",
				"metadata":{"name":"beta-panel"},
				"spec":{"title":"Library title","panel":{"type":"text","title":"Display title",
					"options":{"content":"initial"},"maxDataPoints":100,"futureSetting":false,"maxPerRow":"legacy"}}
			}`), &fixture))
			_, err := beta.Resource.Create(t.Context(), &fixture, metav1.CreateOptions{})
			require.True(t, apierrors.IsInvalid(err), "invalid known fields are rejected by default: %v", err)
			require.ErrorContains(t, err, "maxPerRow")
			created, err := beta.Resource.Create(t.Context(), &fixture, metav1.CreateOptions{FieldValidation: metav1.FieldValidationWarn})
			require.NoError(t, err)
			require.Equal(t, fixture.GetName(), created.GetName())
			alphaShape, err := alpha.Resource.Get(t.Context(), fixture.GetName(), metav1.GetOptions{})
			require.NoError(t, err, "read alpha immediately after beta create")

			require.NoError(t, unstructured.SetNestedField(alphaShape.Object, int64(200), "status", "missing", "maxDataPoints"))
			_, err = alpha.Resource.Update(t.Context(), alphaShape, metav1.UpdateOptions{})
			require.NoError(t, err)

			got, err := beta.Resource.Get(t.Context(), fixture.GetName(), metav1.GetOptions{})
			require.NoError(t, err)
			spec, _, err := unstructured.NestedMap(got.Object, "spec", "panel")
			require.NoError(t, err)
			require.Equal(t, int64(200), spec["maxDataPoints"])
			require.Equal(t, false, spec["futureSetting"])
			require.Equal(t, "legacy", spec["maxPerRow"])
			require.Equal(t, "Display title", spec["title"])

			if mode == grafanarest.Mode5 {
				_, err = beta.Resource.Patch(t.Context(), fixture.GetName(), types.MergePatchType,
					[]byte(`{"spec":{"panel":{"futureSetting":null,"maxPerRow":null,"options":{"content":"patched"}}}}`), metav1.PatchOptions{})
			} else {
				// Legacy SQL objects have no Kubernetes UID, which the built-in
				// merge-patch handler requires. Use the existing update contract.
				unstructured.RemoveNestedField(got.Object, "spec", "panel", "futureSetting")
				unstructured.RemoveNestedField(got.Object, "spec", "panel", "maxPerRow")
				require.NoError(t, unstructured.SetNestedField(got.Object, "patched", "spec", "panel", "options", "content"))
				_, err = beta.Resource.Update(t.Context(), got, metav1.UpdateOptions{})
			}
			require.NoError(t, err)
			oldShape, err := alpha.Resource.Get(t.Context(), fixture.GetName(), metav1.GetOptions{})
			require.NoError(t, err)
			content, _, err := unstructured.NestedString(oldShape.Object, "spec", "options", "content")
			require.NoError(t, err)
			require.Equal(t, "patched", content)
			_, found, err := unstructured.NestedFieldNoCopy(oldShape.Object, "status", "missing", "futureSetting")
			require.NoError(t, err)
			require.False(t, found)
			if mode == grafanarest.Mode5 {
				unstructured.RemoveNestedField(oldShape.Object, "status")
				_, err = alpha.Resource.Update(t.Context(), oldShape, metav1.UpdateOptions{})
				require.NoError(t, err)
				got, err = beta.Resource.Get(t.Context(), fixture.GetName(), metav1.GetOptions{})
				require.NoError(t, err)
				_, found, err = unstructured.NestedFieldNoCopy(got.Object, "spec", "panel", "maxDataPoints")
				require.NoError(t, err)
				require.False(t, found, "alpha clear must not be revived by the mirrored spec")
			}
			require.NoError(t, beta.Resource.Delete(t.Context(), fixture.GetName(), metav1.DeleteOptions{}))
			_, err = alpha.Resource.Get(t.Context(), fixture.GetName(), metav1.GetOptions{})
			require.True(t, apierrors.IsNotFound(err), "expected shared deletion: %v", err)
		})
	}
}

func TestIntegrationLibraryPanelBetaRequiresTitle(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
		UnifiedStorageConfig: map[string]setting.UnifiedStorageConfig{
			setting.LibraryPanelResource: {DualWriterMode: grafanarest.Mode5},
		},
	})
	beta := helper.GetResourceClient(apis.ResourceClientArgs{
		User: helper.Org1.Admin, Namespace: "default", GVR: dashv1beta1.LibraryPanelResourceInfo.GroupVersionResource(),
	})
	for _, tc := range []struct {
		name, spec string
	}{
		{"missing", `{"panel":{"type":"text"}}`},
		{"empty", `{"title":"","panel":{"type":"text"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var panel unstructured.Unstructured
			require.NoError(t, json.Unmarshal([]byte(`{
				"apiVersion":"dashboard.grafana.app/v1beta1","kind":"LibraryPanel",
				"spec":`+tc.spec+`
			}`), &panel))
			panel.SetName("invalid-panel-" + tc.name)
			_, err := beta.Resource.Create(t.Context(), &panel, metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict})
			require.True(t, apierrors.IsInvalid(err), "expected an invalid title error, got %v", err)
			require.ErrorContains(t, err, "LibraryPanelSpec.title")
		})
	}
}

func TestIntegrationLibraryPanelBetaRespectsFieldValidation(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
		UnifiedStorageConfig: map[string]setting.UnifiedStorageConfig{
			setting.LibraryPanelResource: {DualWriterMode: grafanarest.Mode5},
		},
	})
	var warnings bytes.Buffer
	cfg := helper.Org1.Admin.NewRestConfig()
	cfg.WarningHandler = rest.NewWarningWriter(&warnings, rest.WarningWriterOptions{})
	client, err := dynamic.NewForConfig(cfg)
	require.NoError(t, err)
	beta := client.Resource(dashv1beta1.LibraryPanelResourceInfo.GroupVersionResource()).Namespace("default")
	for _, mode := range []string{metav1.FieldValidationStrict, metav1.FieldValidationWarn, metav1.FieldValidationIgnore} {
		t.Run(mode, func(t *testing.T) {
			var fixture unstructured.Unstructured
			require.NoError(t, json.Unmarshal([]byte(`{
				"apiVersion":"dashboard.grafana.app/v1beta1","kind":"LibraryPanel",
				"spec":{"title":"Library title","panel":{"type":"text","maxPerRow":"legacy","futureSetting":false}}
			}`), &fixture))
			fixture.SetName("beta-validation-" + strings.ToLower(mode))
			warnings.Reset()
			got, err := beta.Create(t.Context(), &fixture, metav1.CreateOptions{FieldValidation: mode})
			if mode == metav1.FieldValidationStrict {
				require.True(t, apierrors.IsInvalid(err), "expected an invalid field error, got %v", err)
				require.ErrorContains(t, err, "maxPerRow")
				return
			}
			require.NoError(t, err)
			if mode == metav1.FieldValidationWarn {
				require.Contains(t, warnings.String(), "maxPerRow")
			} else {
				require.Empty(t, warnings.String())
			}
			actual, found, err := unstructured.NestedMap(got.Object, "spec", "panel")
			require.NoError(t, err)
			require.True(t, found)
			require.Equal(t, "legacy", actual["maxPerRow"])
			require.Equal(t, false, actual["futureSetting"])
		})
	}
}
