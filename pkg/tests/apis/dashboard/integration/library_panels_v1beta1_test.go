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
	"github.com/grafana/grafana/apps/dashboard/pkg/migration/schemaversion"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/tests/apiserver"
	"github.com/grafana/grafana/pkg/util/testutil"
)

type libraryPanelEnvironment struct {
	*apiserver.Environment
	Org1 apiserver.OrgUsers
}

func newLibraryPanelEnvironment(t *testing.T, opts apiserver.Options) *libraryPanelEnvironment {
	t.Helper()
	opts.FeatureFlags = append(opts.FeatureFlags, featuremgmt.FlagAppPlatformGrpcClientAuth)
	opts.Register = (*apiserver.Environment).RegisterDashboards
	env := apiserver.New(t, opts)
	return &libraryPanelEnvironment{env, env.CreateOrgUsers(t, apiserver.OrgUsersArgs{GrafanaAdmin: true})}
}

func TestIntegrationLibraryPanelAlphaWarnsOnSchemaMismatch(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	helper := newLibraryPanelEnvironment(t, apiserver.Options{
		Configure: func(cfg *setting.Cfg) {
			cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
				setting.LibraryPanelResource: {DualWriterMode: grafanarest.Mode5},
			}
		},
	})
	var warnings bytes.Buffer
	cfg := helper.ClientConfig(helper.Org1.Admin)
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

func TestIntegrationLibraryPanelAlphaUpdatePreservesHistoricalSettings(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	helper := newLibraryPanelEnvironment(t, apiserver.Options{
		Configure: func(cfg *setting.Cfg) {
			cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
				setting.LibraryPanelResource: {DualWriterMode: grafanarest.Mode5},
			}
		},
	})
	const namespace, name = "default", "historical-panel"
	alpha := helper.GetResourceClient(t, apiserver.ResourceClientArgs{User: helper.Org1.Admin, Namespace: namespace, GVR: dashv0.LibraryPanelResourceInfo.GroupVersionResource()})
	beta := helper.GetResourceClient(t, apiserver.ResourceClientArgs{User: helper.Org1.Admin, Namespace: namespace, GVR: dashv1beta1.LibraryPanelResourceInfo.GroupVersionResource()})
	// Seed the old stored representation without letting today's create path repair it first.
	ctx := identity.WithServiceIdentityForSingleNamespaceContext(t.Context(), namespace)
	_, err := helper.ResourceClient.Create(ctx, &resourcepb.CreateRequest{
		Key: &resourcepb.ResourceKey{Namespace: namespace, Group: dashv0.APIGroup, Resource: "librarypanels", Name: name},
		Value: []byte(`{"apiVersion":"dashboard.grafana.app/v0alpha1","kind":"LibraryPanel",
			"metadata":{"namespace":"default","name":"historical-panel","uid":"6f2482d9-1002-4080-a911-502500812902"},
			"spec":{"title":"Library","panelTitle":"Display","type":"text"},"status":{"missing":{"maxDataPoints":331}}}`),
	})
	require.NoError(t, err)
	get := func() *unstructured.Unstructured {
		t.Helper()
		panel, err := alpha.Get(t.Context(), name, metav1.GetOptions{})
		require.NoError(t, err)
		return panel
	}
	for _, title := range []string{"New display title", "Another edit"} {
		panel := get()
		delete(panel.Object, "status")
		unstructured.RemoveNestedField(panel.Object, "spec", "additionalProperties")
		require.NoError(t, unstructured.SetNestedField(panel.Object, title, "spec", "panelTitle"))
		_, err := alpha.Update(t.Context(), panel, metav1.UpdateOptions{})
		require.NoError(t, err)
		fresh, err := beta.Get(t.Context(), name, metav1.GetOptions{})
		require.NoError(t, err)
		value, found, err := unstructured.NestedInt64(fresh.Object, "spec", "panel", "maxDataPoints")
		require.NoError(t, err)
		require.True(t, found, "omitting status is not a request to clear historical settings")
		require.EqualValues(t, 331, value)
	}
	panel := get()
	stale := panel.DeepCopy()
	unstructured.RemoveNestedField(panel.Object, "spec", "additionalProperties")
	require.NoError(t, unstructured.SetNestedMap(panel.Object, map[string]any{}, "status", "missing"))
	_, err = alpha.Update(t.Context(), panel, metav1.UpdateOptions{})
	require.NoError(t, err)
	fresh, err := beta.Get(t.Context(), name, metav1.GetOptions{})
	require.NoError(t, err)
	_, found, err := unstructured.NestedFieldNoCopy(fresh.Object, "spec", "panel", "maxDataPoints")
	require.NoError(t, err)
	require.False(t, found, "an explicit empty legacy object must still clear the settings")
	delete(stale.Object, "status")
	_, err = alpha.Update(t.Context(), stale, metav1.UpdateOptions{})
	require.True(t, apierrors.IsConflict(err), "a stale status-free edit must not undo a newer clear: %v", err)

	require.NoError(t, unstructured.SetNestedField(fresh.Object, int64(17), "spec", "panel", "maxDataPoints"))
	fresh, err = beta.Update(t.Context(), fresh, metav1.UpdateOptions{})
	require.NoError(t, err)
	unstructured.RemoveNestedField(fresh.Object, "spec", "panel", "maxDataPoints")
	_, err = beta.Update(t.Context(), fresh, metav1.UpdateOptions{})
	require.NoError(t, err)
	fresh, err = beta.Get(t.Context(), name, metav1.GetOptions{})
	require.NoError(t, err)
	_, found, err = unstructured.NestedFieldNoCopy(fresh.Object, "spec", "panel", "maxDataPoints")
	require.NoError(t, err)
	require.False(t, found, "deleting the last extra field through beta is an explicit clear too")
}

func TestIntegrationLibraryPanelBetaAcrossStorageModes(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	for _, mode := range []grafanarest.DualWriterMode{grafanarest.Mode0, grafanarest.Mode1, grafanarest.Mode5} {
		t.Run(fmt.Sprintf("mode %d", mode), func(t *testing.T) {
			helper := newLibraryPanelEnvironment(t, apiserver.Options{
				Configure: func(cfg *setting.Cfg) {
					cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
						setting.LibraryPanelResource: {DualWriterMode: mode},
					}
				},
			})
			alpha := helper.GetResourceClient(t, apiserver.ResourceClientArgs{
				User: helper.Org1.Admin, Namespace: "default", GVR: dashv0.LibraryPanelResourceInfo.GroupVersionResource(),
			})
			beta := helper.GetResourceClient(t, apiserver.ResourceClientArgs{
				User: helper.Org1.Admin, Namespace: "default", GVR: dashv1beta1.LibraryPanelResourceInfo.GroupVersionResource(),
			})
			t.Run("strict grid round trip", func(t *testing.T) {
				testLibraryPanelGridStrictRoundTrip(t, beta)
			})
			t.Run("preserve plugin settings across create and update", func(t *testing.T) {
				const id = int64(9007199254740993)
				targets := []any{
					map[string]any{
						"refId": "A", "queryIDs": []any{id, -id}, "maxDataPoints": int64(500),
						"resultAssertions": map[string]any{"maxFrames": int64(2), "futureOption": true},
					},
					map[string]any{"refId": "B", "maxDataPoints": int64(42)},
				}
				in := &unstructured.Unstructured{Object: map[string]any{
					"apiVersion": dashv1beta1.APIVERSION, "kind": "LibraryPanel",
					"metadata": map[string]any{"name": "panel-integers"},
					"spec": map[string]any{"title": "Library", "panel": map[string]any{
						"type": "text", "options": map[string]any{"counter": id}, "futureCounter": id,
						"title": "Display", "panelTitle": false, "additionalProperties": []any{id},
						"targets": targets,
					}},
				}}
				_, err := beta.Create(t.Context(), in, metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict})
				require.NoError(t, err)
				check := func(want int64, wantTargets []any) *unstructured.Unstructured {
					t.Helper()
					got, err := beta.Get(t.Context(), in.GetName(), metav1.GetOptions{})
					require.NoError(t, err)
					panel, found, err := unstructured.NestedMap(got.Object, "spec", "panel")
					require.NoError(t, err)
					require.True(t, found)
					require.Equal(t, want, panel["futureCounter"])
					require.Equal(t, "Display", panel["title"])
					require.Equal(t, false, panel["panelTitle"])
					require.Equal(t, []any{id}, panel["additionalProperties"])
					require.Equal(t, map[string]any{"counter": id}, panel["options"])
					require.Equal(t, wantTargets, panel["targets"])
					return got
				}
				stored := check(id, targets)
				cleared := []any{targets[0], map[string]any{"refId": "B", "maxDataPoints": nil}}
				require.NoError(t, unstructured.SetNestedSlice(stored.Object, cleared, "spec", "panel", "targets"))
				require.NoError(t, unstructured.SetNestedField(stored.Object, -id, "spec", "panel", "futureCounter"))
				_, err = beta.Update(t.Context(), stored, metav1.UpdateOptions{FieldValidation: metav1.FieldValidationStrict})
				require.NoError(t, err)
				check(-id, []any{targets[0], map[string]any{"refId": "B"}})
			})
			var fixture unstructured.Unstructured
			require.NoError(t, json.Unmarshal([]byte(`{
				"apiVersion":"dashboard.grafana.app/v1beta1","kind":"LibraryPanel",
				"metadata":{"name":"beta-panel"},
				"spec":{"title":"Library title","panel":{"type":"text","title":"Display title",
					"options":{"content":"initial"},"maxDataPoints":100,"futureSetting":false,"maxPerRow":"legacy"}}
			}`), &fixture))
			_, err := beta.Create(t.Context(), &fixture, metav1.CreateOptions{})
			require.True(t, apierrors.IsInvalid(err), "invalid known fields are rejected by default: %v", err)
			require.ErrorContains(t, err, "maxPerRow")
			created, err := beta.Create(t.Context(), &fixture, metav1.CreateOptions{FieldValidation: metav1.FieldValidationWarn})
			require.NoError(t, err)
			require.Equal(t, fixture.GetName(), created.GetName())
			alphaShape, err := alpha.Get(t.Context(), fixture.GetName(), metav1.GetOptions{})
			require.NoError(t, err, "read alpha immediately after beta create")

			require.NoError(t, unstructured.SetNestedField(alphaShape.Object, int64(200), "status", "missing", "maxDataPoints"))
			_, err = alpha.Update(t.Context(), alphaShape, metav1.UpdateOptions{})
			require.NoError(t, err)

			got, err := beta.Get(t.Context(), fixture.GetName(), metav1.GetOptions{})
			require.NoError(t, err)
			spec, _, err := unstructured.NestedMap(got.Object, "spec", "panel")
			require.NoError(t, err)
			require.Equal(t, int64(200), spec["maxDataPoints"])
			require.Equal(t, false, spec["futureSetting"])
			require.Equal(t, "legacy", spec["maxPerRow"])
			require.Equal(t, "Display title", spec["title"])

			// An old value may survive an unrelated edit, not a new invalid write.
			require.NoError(t, unstructured.SetNestedField(got.Object, "Renamed display", "spec", "panel", "title"))
			got, err = beta.Update(t.Context(), got, metav1.UpdateOptions{})
			require.NoError(t, err)
			legacyValue, hadLegacy, err := unstructured.NestedString(got.Object, "spec", "panel", "maxPerRow")
			require.NoError(t, err)
			require.True(t, hadLegacy)
			require.Equal(t, "legacy", legacyValue)
			invalid := got.DeepCopy()
			require.NoError(t, unstructured.SetNestedField(invalid.Object, "another invalid value", "spec", "panel", "maxPerRow"))
			_, err = beta.Update(t.Context(), invalid, metav1.UpdateOptions{})
			require.True(t, apierrors.IsInvalid(err), "changing the invalid value must fail: %v", err)
			invalid = got.DeepCopy()
			require.NoError(t, unstructured.SetNestedField(invalid.Object, "new invalid value", "spec", "panel", "maxDataPoints"))
			_, err = beta.Update(t.Context(), invalid, metav1.UpdateOptions{FieldValidation: metav1.FieldValidationStrict})
			require.True(t, apierrors.IsInvalid(err), "adding another error must fail: %v", err)

			if mode == grafanarest.Mode5 {
				_, err = beta.Patch(t.Context(), fixture.GetName(), types.MergePatchType,
					[]byte(`{"spec":{"panel":{"futureSetting":null,"maxPerRow":null,"options":{"content":"patched"}}}}`), metav1.PatchOptions{})
			} else {
				// Legacy SQL objects have no Kubernetes UID, which the built-in
				// merge-patch handler requires. Use the existing update contract.
				unstructured.RemoveNestedField(got.Object, "spec", "panel", "futureSetting")
				unstructured.RemoveNestedField(got.Object, "spec", "panel", "maxPerRow")
				require.NoError(t, unstructured.SetNestedField(got.Object, "patched", "spec", "panel", "options", "content"))
				_, err = beta.Update(t.Context(), got, metav1.UpdateOptions{})
			}
			require.NoError(t, err)
			oldShape, err := alpha.Get(t.Context(), fixture.GetName(), metav1.GetOptions{})
			require.NoError(t, err)
			content, _, err := unstructured.NestedString(oldShape.Object, "spec", "options", "content")
			require.NoError(t, err)
			require.Equal(t, "patched", content)
			_, found, err := unstructured.NestedFieldNoCopy(oldShape.Object, "status", "missing", "futureSetting")
			require.NoError(t, err)
			require.False(t, found)
			if mode == grafanarest.Mode5 {
				unstructured.RemoveNestedField(oldShape.Object, "status")
				_, err = alpha.Update(t.Context(), oldShape, metav1.UpdateOptions{})
				require.NoError(t, err)
				got, err = beta.Get(t.Context(), fixture.GetName(), metav1.GetOptions{})
				require.NoError(t, err)
				value, found, err := unstructured.NestedInt64(got.Object, "spec", "panel", "maxDataPoints")
				require.NoError(t, err)
				require.True(t, found, "a status-free write must keep spec settings")
				require.EqualValues(t, 200, value)

				oldShape, err = alpha.Get(t.Context(), fixture.GetName(), metav1.GetOptions{})
				require.NoError(t, err)
				require.NoError(t, unstructured.SetNestedMap(oldShape.Object, map[string]any{}, "status", "missing"))
				_, err = alpha.Update(t.Context(), oldShape, metav1.UpdateOptions{})
				require.NoError(t, err)
				got, err = beta.Get(t.Context(), fixture.GetName(), metav1.GetOptions{})
				require.NoError(t, err)
				_, found, err = unstructured.NestedFieldNoCopy(got.Object, "spec", "panel", "maxDataPoints")
				require.NoError(t, err)
				require.False(t, found, "alpha clear must not be revived by the mirrored spec")
			}
			require.NoError(t, beta.Delete(t.Context(), fixture.GetName(), metav1.DeleteOptions{}))
			_, err = alpha.Get(t.Context(), fixture.GetName(), metav1.GetOptions{})
			require.True(t, apierrors.IsNotFound(err), "expected shared deletion: %v", err)
		})
	}
}

func TestIntegrationLibraryPanelBetaPanelWritesMatchDashboard(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	helper := newLibraryPanelEnvironment(t, apiserver.Options{
		Configure: func(cfg *setting.Cfg) {
			cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
				setting.LibraryPanelResource: {DualWriterMode: grafanarest.Mode5},
			}
		},
	})
	dashboards := helper.GetResourceClient(t, apiserver.ResourceClientArgs{
		User: helper.Org1.Admin, Namespace: "default", GVR: dashv1beta1.DashboardResourceInfo.GroupVersionResource(),
	})
	libraryPanels := helper.GetResourceClient(t, apiserver.ResourceClientArgs{
		User: helper.Org1.Admin, Namespace: "default", GVR: dashv1beta1.LibraryPanelResourceInfo.GroupVersionResource(),
	})
	strict := metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict}
	writeBoth := func(t *testing.T, name string, panel map[string]any) (*unstructured.Unstructured, *unstructured.Unstructured, error, error) {
		t.Helper()
		dashboard := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": dashv1beta1.APIVERSION, "kind": "Dashboard",
			"metadata": map[string]any{"name": name},
			"spec": map[string]any{
				"title": "Dashboard " + name, "schemaVersion": int64(schemaversion.LATEST_VERSION),
				"panels": []any{panel},
			},
		}}
		library := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": dashv1beta1.APIVERSION, "kind": "LibraryPanel",
			"metadata": map[string]any{"name": name},
			"spec":     map[string]any{"title": "Library " + name, "panel": panel},
		}}
		savedDashboard, dashErr := dashboards.Create(t.Context(), dashboard, strict)
		savedLibrary, libErr := libraryPanels.Create(t.Context(), library, strict)
		return savedDashboard, savedLibrary, dashErr, libErr
	}

	t.Run("cleared options and transient editor state", func(t *testing.T) {
		panel := map[string]any{
			"type": "text", "title": "Panel", "maxDataPoints": nil, "interval": nil,
			"cacheTimeout": nil, "queryCachingTTL": nil, "timeFrom": nil, "timeShift": nil,
			"timeCompare": nil, "hideTimeOverride": nil, "description": nil, "transparent": nil,
			"repeat": nil, "maxPerRow": nil, "pluginVersion": nil,
			"isEditing": true, "scopedVars": map[string]any{"host": "demo"},
			"options": map[string]any{"content": "keep this"},
			"targets": []any{map[string]any{"refId": "A", "expr": "up", "maxDataPoints": nil}},
		}
		dashboard, library, dashErr, libErr := writeBoth(t, "cleared-query-options", panel)
		require.NoError(t, dashErr)
		require.NoError(t, libErr)
		dashboardPanels, found, err := unstructured.NestedSlice(dashboard.Object, "spec", "panels")
		require.NoError(t, err)
		require.True(t, found)
		require.Len(t, dashboardPanels, 1)
		libraryPanel, found, err := unstructured.NestedMap(library.Object, "spec", "panel")
		require.NoError(t, err)
		require.True(t, found)
		for _, key := range []string{"maxDataPoints", "interval", "cacheTimeout", "queryCachingTTL", "timeFrom", "timeShift", "timeCompare", "hideTimeOverride", "repeat", "maxPerRow", "pluginVersion", "transparent", "isEditing", "scopedVars"} {
			require.NotContains(t, dashboardPanels[0], key)
			require.NotContains(t, libraryPanel, key)
		}
		require.NotContains(t, dashboardPanels[0], "description")
		wantTargets := []any{map[string]any{"refId": "A", "expr": "up"}}
		require.Equal(t, wantTargets, dashboardPanels[0].(map[string]any)["targets"])
		require.Equal(t, wantTargets, libraryPanel["targets"])
		if description, present := libraryPanel["description"]; present {
			require.Equal(t, "", description, "flat alpha storage uses an empty string for an unset description")
		}
		require.Equal(t, dashboardPanels[0].(map[string]any)["options"], libraryPanel["options"])

		require.NoError(t, unstructured.SetNestedField(library.Object, int64(250), "spec", "panel", "maxDataPoints"))
		updateOpts := metav1.UpdateOptions{FieldValidation: metav1.FieldValidationStrict}
		library, err = libraryPanels.Update(t.Context(), library, updateOpts)
		require.NoError(t, err)
		require.NoError(t, unstructured.SetNestedField(library.Object, nil, "spec", "panel", "maxDataPoints"))
		require.NoError(t, unstructured.SetNestedField(library.Object, nil, "spec", "panel", "options", "pluginSetting"))
		library, err = libraryPanels.Update(t.Context(), library, updateOpts)
		require.NoError(t, err)
		libraryPanel, found, err = unstructured.NestedMap(library.Object, "spec", "panel")
		require.NoError(t, err)
		require.True(t, found)
		require.NotContains(t, libraryPanel, "maxDataPoints")
		require.Equal(t, map[string]any{"content": "keep this", "pluginSetting": nil}, libraryPanel["options"])
	})

	t.Run("reverse colors", func(t *testing.T) {
		panel := map[string]any{
			"type": "text", "title": "Panel", "options": map[string]any{"content": "keep this"},
			"fieldConfig": map[string]any{
				"defaults":  map[string]any{"color": map[string]any{"mode": "continuous-GrYlRd", "reverse": true}},
				"overrides": []any{},
			},
		}
		_, library, dashErr, libErr := writeBoth(t, "panel-validation-ok", panel)
		require.NoError(t, dashErr)
		require.NoError(t, libErr)
		reverse, found, err := unstructured.NestedBool(library.Object, "spec", "panel", "fieldConfig", "defaults", "color", "reverse")
		require.NoError(t, err)
		require.True(t, found && reverse, "preserve the UI's reverse-color setting")

		require.NoError(t, unstructured.SetNestedField(library.Object, "not a number", "spec", "panel", "maxDataPoints"))
		_, err = libraryPanels.Update(t.Context(), library, metav1.UpdateOptions{FieldValidation: metav1.FieldValidationStrict})
		require.True(t, apierrors.IsInvalid(err), "an unmodeled color field must not hide an invalid query option: %v", err)
		require.ErrorContains(t, err, "maxDataPoints")
	})

	t.Run("invalid shared field", func(t *testing.T) {
		panel := map[string]any{"type": "text", "title": "Panel", "maxDataPoints": "not a number"}
		_, _, dashErr, libErr := writeBoth(t, "panel-validation-bad", panel)
		require.True(t, apierrors.IsInvalid(dashErr), "Dashboard: %v", dashErr)
		require.ErrorContains(t, dashErr, "maxDataPoints")
		require.True(t, apierrors.IsInvalid(libErr), "LibraryPanel: %v", libErr)
		require.ErrorContains(t, libErr, "maxDataPoints")
		for _, want := range []struct {
			err   error
			field string
		}{
			{dashErr, "spec.panels[0].maxDataPoints"},
			{libErr, "spec.panel.maxDataPoints"},
		} {
			var status *apierrors.StatusError
			require.ErrorAs(t, want.err, &status)
			require.NotNil(t, status.ErrStatus.Details)
			require.Len(t, status.ErrStatus.Details.Causes, 1)
			require.Equal(t, want.field, status.ErrStatus.Details.Causes[0].Field)
		}
	})

	for _, tc := range []struct {
		name   string
		fields map[string]any
		bad    string
	}{
		{"data-link", map[string]any{"links": []any{map[string]any{"title": "Docs", "url": "/docs"}}}, ""},
		{"bad-link", map[string]any{"links": []any{map[string]any{"title": "Docs", "url": int64(42)}}}, "url"},
		{"ds-string", map[string]any{"datasource": "prom"}, "datasource"},
		{"ds-variable", map[string]any{"datasource": "$source"}, "datasource"},
		{"ds-variable-ref", map[string]any{"datasource": map[string]any{"uid": "$source"}}, ""},
		{"target-ds-string", map[string]any{"targets": []any{map[string]any{"refId": "A", "datasource": "prom"}}}, ""},
		{"ds-version", map[string]any{"datasource": map[string]any{"uid": "prom", "type": "prometheus", "apiVersion": "v0alpha1"}}, ""},
		{"bad-ds-version", map[string]any{"datasource": map[string]any{"uid": "prom", "apiVersion": int64(42)}}, "apiVersion"},
		{"empty-color", map[string]any{"fieldConfig": map[string]any{
			"defaults": map[string]any{"color": map[string]any{}}, "overrides": []any{},
		}}, ""},
		{"omitted-threshold", map[string]any{"fieldConfig": map[string]any{
			"defaults": map[string]any{"thresholds": map[string]any{"mode": "absolute", "steps": []any{map[string]any{"color": "green"}}}}, "overrides": []any{},
		}}, ""},
		{"bad-reverse", map[string]any{"fieldConfig": map[string]any{
			"defaults": map[string]any{"color": map[string]any{"mode": "fixed", "reverse": "wrong"}}, "overrides": []any{},
		}}, "reverse"},
		{"mixed", map[string]any{
			"maxDataPoints": "not a number",
			"fieldConfig": map[string]any{
				"defaults":  map[string]any{"color": map[string]any{"mode": "continuous-GrYlRd", "reverse": true}},
				"overrides": []any{},
			},
		}, "maxDataPoints"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			panel := map[string]any{"type": "text", "title": "Panel"}
			for k, v := range tc.fields {
				panel[k] = v
			}
			_, _, dashErr, libErr := writeBoth(t, "shared-"+tc.name, panel)
			for _, err := range []error{dashErr, libErr} {
				if tc.bad == "" {
					require.NoError(t, err)
				} else {
					require.True(t, apierrors.IsInvalid(err), "expected invalid %s, got %v", tc.bad, err)
					require.ErrorContains(t, err, tc.bad)
				}
			}
		})
	}
}

func testLibraryPanelGridStrictRoundTrip(t *testing.T, beta dynamic.ResourceInterface) {
	t.Helper()
	for _, tc := range []struct {
		name, grid    string
		height, width int64
	}{
		{"omitted-height", `{"w":10,"x":1,"y":0}`, 9, 10},
		{"omitted-width", `{"h":6,"x":0,"y":2}`, 6, 12},
		{"empty-grid", `{}`, 9, 12},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var panel unstructured.Unstructured
			require.NoError(t, json.Unmarshal([]byte(`{
				"apiVersion":"dashboard.grafana.app/v1beta1","kind":"LibraryPanel",
				"spec":{"title":"`+tc.name+`","panel":{"type":"text","gridPos":`+tc.grid+`}}
			}`), &panel))
			panel.SetName(tc.name)
			_, err := beta.Create(t.Context(), &panel, metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict})
			require.NoError(t, err)

			got, err := beta.Get(t.Context(), tc.name, metav1.GetOptions{})
			require.NoError(t, err)
			require.NoError(t, unstructured.SetNestedField(got.Object, "Updated "+tc.name, "spec", "title"))
			updated, err := beta.Update(t.Context(), got, metav1.UpdateOptions{FieldValidation: metav1.FieldValidationStrict})
			require.NoError(t, err, "a panel accepted by a strict create must allow a second strict write")
			for key, want := range map[string]int64{"h": tc.height, "w": tc.width} {
				dimension, found, err := unstructured.NestedInt64(updated.Object, "spec", "panel", "gridPos", key)
				require.NoError(t, err)
				require.True(t, found)
				require.Equal(t, want, dimension)
			}

			require.NoError(t, unstructured.SetNestedField(updated.Object, int64(0), "spec", "panel", "gridPos", "h"))
			_, err = beta.Update(t.Context(), updated, metav1.UpdateOptions{FieldValidation: metav1.FieldValidationStrict})
			require.True(t, apierrors.IsInvalid(err), "an explicit zero height must still be invalid: %v", err)
		})
	}
}

func TestIntegrationLibraryPanelBetaRejectsInvalidStorageFields(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	helper := newLibraryPanelEnvironment(t, apiserver.Options{
		Configure: func(cfg *setting.Cfg) {
			cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
				setting.LibraryPanelResource: {DualWriterMode: grafanarest.Mode5},
			}
		},
	})
	beta := helper.GetResourceClient(t, apiserver.ResourceClientArgs{
		User: helper.Org1.Admin, Namespace: "default", GVR: dashv1beta1.LibraryPanelResourceInfo.GroupVersionResource(),
	})
	for _, tc := range []struct {
		name, spec, field string
	}{
		{"missing-title", `{"panel":{"type":"text"}}`, "spec.title"},
		{"empty-title", `{"title":"","panel":{"type":"text"}}`, "spec.title"},
		{"missing-panel", `{"title":"Panel"}`, "spec.panel"},
		{"null-panel", `{"title":"Panel","panel":null}`, "spec.panel"},
		{"missing-type", `{"title":"Panel","panel":{}}`, "spec.panel.type"},
		{"non-string-type", `{"title":"Panel","panel":{"type":12}}`, "spec.panel.type"},
		{"empty-type", `{"title":"Panel","panel":{"type":""}}`, "spec.panel.type"},
		{"panel-id", `{"title":"Panel","panel":{"type":"text","id":7}}`, "spec.panel.id"},
		{"library-ref", `{"title":"Panel","panel":{"type":"text","libraryPanel":{"name":"Panel","uid":"uid"}}}`, "spec.panel.libraryPanel"},
		{"static-grid", `{"title":"Panel","panel":{"type":"text","gridPos":{"w":12,"h":9,"x":0,"y":0,"static":true}}}`, "spec.panel.gridPos.static"},
		{"unknown-grid", `{"title":"Panel","panel":{"type":"text","gridPos":{"unit":"px"}}}`, "spec.panel.gridPos.unit"},
		{"unknown-datasource", `{"title":"Panel","panel":{"type":"text","datasource":{"uid":"source","extra":"keep"}}}`, "spec.panel.datasource.extra"},
		{"unknown-target-source", `{"title":"Panel","panel":{"type":"text","targets":[{"refId":"A","datasource":{"uid":"source","extra":"keep"}}]}}`, "spec.panel.targets[0].datasource.extra"},
		{"fractional-query-limit", `{"title":"Panel","panel":{"type":"text","targets":[{"refId":"A"},{"refId":"B","maxDataPoints":1.5}]}}`, "spec.panel.targets[1].maxDataPoints"},
		{"overflow-query-limit", `{"title":"Panel","panel":{"type":"text","targets":[{"refId":"A","maxDataPoints":-9223372036854775809}]}}`, "spec.panel.targets[0].maxDataPoints"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var panel unstructured.Unstructured
			require.NoError(t, json.Unmarshal([]byte(`{
				"apiVersion":"dashboard.grafana.app/v1beta1","kind":"LibraryPanel",
				"spec":`+tc.spec+`
			}`), &panel))
			panel.SetName("invalid-panel-" + tc.name)
			for _, mode := range []string{metav1.FieldValidationStrict, metav1.FieldValidationWarn, metav1.FieldValidationIgnore} {
				_, err := beta.Create(t.Context(), &panel, metav1.CreateOptions{FieldValidation: mode})
				require.True(t, apierrors.IsInvalid(err), "expected an invalid field error in %s, got %v", mode, err)
				require.ErrorContains(t, err, tc.field)
			}
		})
	}
}

func TestIntegrationLibraryPanelBetaRespectsFieldValidation(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	helper := newLibraryPanelEnvironment(t, apiserver.Options{
		Configure: func(cfg *setting.Cfg) {
			cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
				setting.LibraryPanelResource: {DualWriterMode: grafanarest.Mode5},
			}
		},
	})
	var warnings bytes.Buffer
	cfg := helper.ClientConfig(helper.Org1.Admin)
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
			targets := []any{map[string]any{"refId": "A", "maxDataPoints": nil}}
			require.NoError(t, unstructured.SetNestedSlice(fixture.Object, targets, "spec", "panel", "targets"))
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
			require.Equal(t, []any{map[string]any{"refId": "A"}}, actual["targets"])
			require.Equal(t, false, actual["futureSetting"])
		})
	}
}
