package preferences

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"

	preferences "github.com/grafana/grafana/apps/preferences/pkg/apis/preferences/v1"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationPreferences_K8sAPIs(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	// routed serves preferences from the preferences app through the router,
	// which has no legacy sync: the same checks must hold either way.
	for _, routed := range []bool{false, true} {
		t.Run(fmt.Sprintf("routed:%t", routed), func(t *testing.T) {
			testPreferencesK8sAPIs(t, routed)
		})
	}
}

func testPreferencesK8sAPIs(t *testing.T, routed bool) {
	flags := []string{featuremgmt.FlagGrafanaAPIServerWithExperimentalAPIs}
	if routed {
		flags = append(flags,
			featuremgmt.FlagGrafanaUseRouterMiddleware,
			featuremgmt.FlagRouterRegisterCoreAPIs,
			featuremgmt.FlagApppluginsLoadAppManifest,
		)
	}
	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
		AppModeProduction:    false,
		DisableAnonymous:     true,
		LocalPluginAPI:       routed,
		EnableFeatureToggles: flags,
	})
	if routed {
		helper.WaitForCoreApp(preferences.APIGroup)
	}

	t.Run("user preferences round-trip", func(t *testing.T) {
		adminUser := "user-" + helper.Org1.Admin.Identity.GetIdentifier()
		putResult := putUserPrefsK8s(t, helper, helper.Org1.Admin, adminUser, fmt.Sprintf(`{"apiVersion": "preferences.grafana.app/v1", "kind": "Preferences", "metadata": {"name": "%s"}, "spec": {"theme":"dark","weekStart":"monday","timezone":"Europe/London"}}`, adminUser))
		require.NoError(t, putResult.Error())

		got := getUserPrefsK8s(t, helper, helper.Org1.Admin, adminUser)
		require.NotNil(t, got.Spec.Theme)
		require.Equal(t, "dark", *got.Spec.Theme)
		require.NotNil(t, got.Spec.WeekStart)
		require.Equal(t, "monday", *got.Spec.WeekStart)
		require.NotNil(t, got.Spec.Timezone)
		require.Equal(t, "Europe/London", *got.Spec.Timezone)

		// v1alpha1 is the same version as v1, served from the v1 object.
		client := helper.Org1.Admin.RESTClient(t, &preferences.GroupVersion)
		raw, err := client.Get().AbsPath("apis", "preferences.grafana.app", "v1alpha1",
			"namespaces", "default", "preferences", adminUser).Do(t.Context()).Raw()
		require.NoError(t, err, "GET v1alpha1: %s", string(raw))
		alpha := &preferences.Preferences{}
		require.NoError(t, json.Unmarshal(raw, alpha))
		require.Equal(t, adminUser, alpha.Name)
		require.NotNil(t, alpha.Spec.Theme)
		require.Equal(t, "dark", *alpha.Spec.Theme)
	})

	t.Run("team preferences write", func(t *testing.T) {
		teamUID := helper.Org1.Staff.UID
		putResult := putTeamPrefsK8s(t, helper, teamUID, fmt.Sprintf(`{"apiVersion": "preferences.grafana.app/v1", "kind": "Preferences", "metadata": {"name": "team-%s"}, "spec": {"theme":"light","weekStart":"sunday"}}`, teamUID))
		require.NoError(t, putResult.Error())
	})

	t.Run("team preferences read", func(t *testing.T) {
		teamUID := helper.Org1.Staff.UID
		putResult := putTeamPrefsK8s(t, helper, teamUID, fmt.Sprintf(`{"apiVersion": "preferences.grafana.app/v1", "kind": "Preferences", "metadata": {"name": "team-%s"}, "spec": {"theme":"light","weekStart":"sunday"}}`, teamUID))
		require.NoError(t, putResult.Error())

		got := getTeamPrefsK8s(t, helper, teamUID)
		require.NotNil(t, got.Spec.Theme)
		require.Equal(t, "light", *got.Spec.Theme)
		require.NotNil(t, got.Spec.WeekStart)
		require.Equal(t, "sunday", *got.Spec.WeekStart)
	})

	t.Run("org preferences round-trip", func(t *testing.T) {
		putResult := putOrgPrefsK8s(t, helper, `{"apiVersion": "preferences.grafana.app/v1", "kind": "Preferences", "metadata": {"name": "namespace"}, "spec": {"theme":"dark","timezone":"UTC"}}`)
		require.NoError(t, putResult.Error())

		got := getOrgPrefsK8s(t, helper)
		require.NotNil(t, got.Spec.Theme)
		require.Equal(t, "dark", *got.Spec.Theme)
		require.NotNil(t, got.Spec.Timezone)
		require.Equal(t, "UTC", *got.Spec.Timezone)
	})

	t.Run("PATCH on missing upserts", func(t *testing.T) {
		// Use the Editor user — no other subtest writes preferences for them, so
		// the PATCH below is genuinely against a non-existent record. Both the
		// legacy pref.Service and the K8s bridge must upsert here.
		editor := helper.Org1.Editor

		patchResult := patchUserPrefsK8s(t, helper, editor, `{"spec": {"theme":"dark"}}`)
		require.NoError(t, patchResult.Error(), "PATCH on missing should upsert")

		editorName := "user-" + editor.Identity.GetIdentifier()
		got := getUserPrefsK8s(t, helper, editor, editorName)
		require.NotNil(t, got.Spec.Theme)
		require.Equal(t, "dark", *got.Spec.Theme)
	})

	t.Run("PUT replaces, PATCH merges", func(t *testing.T) {
		// Seed full prefs for the org, then PATCH only one field — others must remain.
		putResult := putOrgPrefsK8s(t, helper,
			`{"apiVersion": "preferences.grafana.app/v1", "kind": "Preferences", "metadata": {"name": "namespace"}, "spec": {"theme":"dark","weekStart":"monday","timezone":"UTC"}}`)
		require.NoError(t, putResult.Error())

		patchResult := patchOrgPrefsK8s(t, helper, `{"spec": {"theme":"light"}}`)
		require.NoError(t, patchResult.Error())
		merged := getOrgPrefsK8s(t, helper)
		require.NotNil(t, merged.Spec.Theme)
		require.Equal(t, "light", *merged.Spec.Theme, "PATCH must update theme")
		require.NotNil(t, merged.Spec.WeekStart)
		require.Equal(t, "monday", *merged.Spec.WeekStart, "PATCH must leave weekStart untouched (merge semantics)")
		require.NotNil(t, merged.Spec.Timezone)
		require.Equal(t, "UTC", *merged.Spec.Timezone, "PATCH must leave timezone untouched")

		// PUT now with a sparse body — fields the request omits should clear.
		require.NoError(t, putOrgPrefsK8s(t, helper, `{"apiVersion": "preferences.grafana.app/v1", "kind": "Preferences", "metadata": {"name": "namespace"}, "spec": {"theme":"dark"}}`).Error())
		replaced := getOrgPrefsK8s(t, helper)
		require.NotNil(t, replaced.Spec.Theme)
		require.Equal(t, "dark", *replaced.Spec.Theme)
		// weekStart/timezone must no longer carry the previous values.
		if replaced.Spec.WeekStart != nil {
			require.Equal(t, "", *replaced.Spec.WeekStart, "PUT must clear weekStart it omitted")
		}
		if replaced.Spec.Timezone != nil {
			require.Equal(t, "", *replaced.Spec.Timezone, "PUT must clear timezone it omitted")
		}
	})

	t.Run("a user cannot read another user's preferences", func(t *testing.T) {
		adminName := "user-" + helper.Org1.Admin.Identity.GetIdentifier()
		require.NoError(t, putUserPrefsK8s(t, helper, helper.Org1.Admin, adminName,
			fmt.Sprintf(`{"apiVersion": "preferences.grafana.app/v1", "kind": "Preferences", "metadata": {"name": "%s"}, "spec": {"theme":"dark"}}`, adminName)).Error())

		client := helper.Org1.Viewer.RESTClient(t, &preferences.GroupVersion)
		_, err := client.Get().AbsPath("apis", "preferences.grafana.app", "v1", "namespaces", "default", "preferences", adminName).Do(t.Context()).Raw()
		require.Error(t, err, "the viewer reads the admin's preferences")
		require.True(t, apierrors.IsForbidden(err), "got %v", err)
	})

	t.Run("a user cannot write another user's or the org's preferences", func(t *testing.T) {
		adminName := "user-" + helper.Org1.Admin.Identity.GetIdentifier()
		err := putUserPrefsK8s(t, helper, helper.Org1.Viewer, adminName,
			fmt.Sprintf(`{"apiVersion": "preferences.grafana.app/v1", "kind": "Preferences", "metadata": {"name": "%s"}, "spec": {"theme":"light"}}`, adminName)).Error()
		require.Error(t, err, "the viewer writes the admin's preferences")

		client := helper.Org1.Viewer.RESTClient(t, &preferences.GroupVersion)
		err = client.Put().AbsPath("apis", "preferences.grafana.app", "v1", "namespaces", "default", "preferences", "namespace").
			Body([]byte(`{"apiVersion": "preferences.grafana.app/v1", "kind": "Preferences", "metadata": {"name": "namespace"}, "spec": {"theme":"light"}}`)).
			Do(t.Context()).Error()
		require.Error(t, err, "a viewer writes the org's preferences")
	})

	t.Run("a user lists only the preferences they own", func(t *testing.T) {
		adminName := "user-" + helper.Org1.Admin.Identity.GetIdentifier()
		require.NoError(t, putUserPrefsK8s(t, helper, helper.Org1.Admin, adminName,
			fmt.Sprintf(`{"apiVersion": "preferences.grafana.app/v1", "kind": "Preferences", "metadata": {"name": "%s"}, "spec": {"theme":"dark"}}`, adminName)).Error())

		viewer := helper.Org1.Viewer
		client := viewer.RESTClient(t, &preferences.GroupVersion)
		raw, err := client.Get().AbsPath("apis", "preferences.grafana.app", "v1", "namespaces", "default", "preferences").Do(t.Context()).Raw()
		require.NoError(t, err, string(raw))

		list := &preferences.PreferencesList{}
		require.NoError(t, json.Unmarshal(raw, list))
		viewerName := "user-" + viewer.Identity.GetIdentifier()
		for _, item := range list.Items {
			require.NotEqual(t, adminName, item.Name, "another user's preferences are listed")
			require.True(t, item.Name == viewerName || item.Name == "namespace" || strings.HasPrefix(item.Name, "team-"),
				"unexpected preferences %q in the viewer's list", item.Name)
		}
	})

	t.Run("a list can select one object by name", func(t *testing.T) {
		admin := helper.Org1.Admin
		adminName := "user-" + admin.Identity.GetIdentifier()
		teamName := "team-" + helper.Org1.Staff.UID
		require.NoError(t, putUserPrefsK8s(t, helper, admin, adminName,
			fmt.Sprintf(`{"apiVersion": "preferences.grafana.app/v1", "kind": "Preferences", "metadata": {"name": "%s"}, "spec": {"theme":"dark"}}`, adminName)).Error())
		require.NoError(t, putOrgPrefsK8s(t, helper, `{"apiVersion": "preferences.grafana.app/v1", "kind": "Preferences", "metadata": {"name": "namespace"}, "spec": {"theme":"dark"}}`).Error())
		require.NoError(t, putTeamPrefsK8s(t, helper, helper.Org1.Staff.UID,
			fmt.Sprintf(`{"apiVersion": "preferences.grafana.app/v1", "kind": "Preferences", "metadata": {"name": "%s"}, "spec": {"theme":"light"}}`, teamName)).Error())

		listNamedRaw := func(user apis.User, name string) ([]byte, error) {
			client := user.RESTClient(t, &preferences.GroupVersion)
			return client.Get().AbsPath("apis", "preferences.grafana.app", "v1", "namespaces", "default", "preferences").
				Param("fieldSelector", "metadata.name="+name).Do(t.Context()).Raw()
		}
		listNamed := func(user apis.User, name string) []string {
			t.Helper()
			raw, err := listNamedRaw(user, name)
			require.NoError(t, err, string(raw))
			list := &preferences.PreferencesList{}
			require.NoError(t, json.Unmarshal(raw, list))
			names := make([]string, 0, len(list.Items))
			for _, item := range list.Items {
				names = append(names, item.Name)
			}
			return names
		}

		// An admin who also has their own preferences gets only the one asked for
		require.Equal(t, []string{"namespace"}, listNamed(admin, "namespace"))
		require.Equal(t, []string{adminName}, listNamed(admin, adminName))
		require.Equal(t, []string{teamName}, listNamed(admin, teamName))
		_, err := listNamedRaw(admin, "user-nobody")
		require.True(t, apierrors.IsForbidden(err), "another user's name: %v", err)

		// A viewer reads the org's, but not another user's
		viewer := helper.Org1.Viewer
		require.Equal(t, []string{"namespace"}, listNamed(viewer, "namespace"))
		_, err = listNamedRaw(viewer, adminName)
		require.True(t, apierrors.IsForbidden(err), "another user's name: %v", err)
	})

	t.Run("an invalid object is rejected with the fields at fault", func(t *testing.T) {
		admin := helper.Org1.Admin
		adminName := "user-" + admin.Identity.GetIdentifier()
		err := putUserPrefsK8s(t, helper, admin, adminName, fmt.Sprintf(`{"apiVersion": "preferences.grafana.app/v1", "kind": "Preferences", "metadata": {"name": "%s"}, "spec": {"theme":"not-a-real-theme","timezone":"Mars/Olympus_Mons"}}`, adminName)).Error()
		require.True(t, apierrors.IsInvalid(err), "got %v", err)
		var status apierrors.APIStatus
		require.ErrorAs(t, err, &status)
		causes := status.Status().Details.Causes
		fields := make([]string, 0, len(causes))
		for _, cause := range causes {
			fields = append(fields, cause.Field)
		}
		require.Equal(t, []string{"spec.timezone", "spec.theme"}, fields)
	})

	t.Run("merged preferences via resource-shaped GET", func(t *testing.T) {
		admin := helper.Org1.Admin
		adminName := "user-" + admin.Identity.GetIdentifier()
		putResult := putUserPrefsK8s(t, helper, admin, adminName, fmt.Sprintf(`{"apiVersion": "preferences.grafana.app/v1", "kind": "Preferences", "metadata": {"name": "%s"}, "spec": {"theme":"aubergine"}}`, adminName))
		require.NoError(t, putResult.Error())

		client := admin.RESTClient(t, &preferences.GroupVersion)
		raw, err := client.Get().AbsPath("apis", "preferences.grafana.app", "v1",
			"namespaces", "default",
			"preferences", "merged").Do(t.Context()).Raw()
		require.NoError(t, err, "GET preferences/merged: %s", string(raw))

		if routed {
			alpha, err := client.Get().AbsPath("apis", "preferences.grafana.app", "v1alpha1", "namespaces", "default", "preferences", "merged").Do(t.Context()).Raw()
			require.NoError(t, err)
			var meta preferences.Preferences
			require.NoError(t, json.Unmarshal(alpha, &meta))
			require.Equal(t, preferences.GroupVersion.String(), meta.APIVersion)
		}
		out := &preferences.Preferences{}
		require.NoError(t, json.Unmarshal(raw, out))
		require.NotNil(t, out.Spec.Theme)
		require.Equal(t, "aubergine", *out.Spec.Theme, "user preference must win in the merged view")
		require.Contains(t, out.Annotations[preferences.APIGroup+"/source"], adminName,
			"merged response must record the user preferences as a source")
	})
}

func putUserPrefsK8s(t *testing.T, helper *apis.K8sTestHelper, user apis.User, name string, body string) rest.Result {
	t.Helper()
	ctx := t.Context()
	client := user.RESTClient(t, &preferences.GroupVersion)
	resp := client.Put().AbsPath("apis", "preferences.grafana.app", "v1",
		"namespaces", "default",
		"preferences", name).Body([]byte(body)).Do(ctx)

	return resp
}

func patchUserPrefsK8s(t *testing.T, _ *apis.K8sTestHelper, user apis.User, body string) rest.Result {
	t.Helper()
	ctx := t.Context()
	name := "user-" + user.Identity.GetIdentifier()
	client := user.RESTClient(t, &preferences.GroupVersion)
	return client.Patch(types.MergePatchType).AbsPath("apis", "preferences.grafana.app", "v1",
		"namespaces", "default",
		"preferences", name).Body([]byte(body)).Do(ctx)
}

func getUserPrefsK8s(t *testing.T, _ *apis.K8sTestHelper, user apis.User, name string) *preferences.Preferences {
	t.Helper()
	ctx := t.Context()
	client := user.RESTClient(t, &preferences.GroupVersion)
	resp := client.Get().AbsPath("apis", "preferences.grafana.app", "v1",
		"namespaces", "default",
		"preferences", name).Do(ctx)

	raw, err := resp.Raw()
	require.NoError(t, err, "GET preferences/%s: %s", name, string(raw))

	out := &preferences.Preferences{}
	require.NoError(t, json.Unmarshal(raw, out))
	return out
}

func putOrgPrefsK8s(t *testing.T, helper *apis.K8sTestHelper, body string) rest.Result {
	t.Helper()
	ctx := t.Context()
	client := helper.Org1.Admin.RESTClient(t, &preferences.GroupVersion)
	return client.Put().AbsPath("apis", "preferences.grafana.app", "v1",
		"namespaces", "default",
		"preferences", "namespace").Body([]byte(body)).Do(ctx)
}

func patchOrgPrefsK8s(t *testing.T, helper *apis.K8sTestHelper, body string) rest.Result {
	t.Helper()
	ctx := t.Context()
	client := helper.Org1.Admin.RESTClient(t, &preferences.GroupVersion)
	return client.Patch(types.MergePatchType).AbsPath("apis", "preferences.grafana.app", "v1",
		"namespaces", "default",
		"preferences", "namespace").Body([]byte(body)).Do(ctx)
}

func getOrgPrefsK8s(t *testing.T, helper *apis.K8sTestHelper) *preferences.Preferences {
	t.Helper()
	ctx := t.Context()
	client := helper.Org1.Admin.RESTClient(t, &preferences.GroupVersion)
	resp := client.Get().AbsPath("apis", "preferences.grafana.app", "v1",
		"namespaces", "default",
		"preferences", "namespace").Do(ctx)
	raw, err := resp.Raw()
	require.NoError(t, err, "GET preferences/namespace: %s", string(raw))
	out := &preferences.Preferences{}
	require.NoError(t, json.Unmarshal(raw, out))
	return out
}

func putTeamPrefsK8s(t *testing.T, helper *apis.K8sTestHelper, teamUID string, body string) rest.Result {
	t.Helper()
	ctx := t.Context()
	client := helper.Org1.Admin.RESTClient(t, &preferences.GroupVersion)
	return client.Put().AbsPath("apis", "preferences.grafana.app", "v1",
		"namespaces", "default",
		"preferences", "team-"+teamUID).Body([]byte(body)).Do(ctx)
}

func getTeamPrefsK8s(t *testing.T, helper *apis.K8sTestHelper, teamUID string) *preferences.Preferences {
	t.Helper()
	ctx := t.Context()
	client := helper.Org1.Admin.RESTClient(t, &preferences.GroupVersion)
	resp := client.Get().AbsPath("apis", "preferences.grafana.app", "v1",
		"namespaces", "default",
		"preferences", "team-"+teamUID).Do(ctx)
	raw, err := resp.Raw()
	require.NoError(t, err, "GET preferences/team-%s: %s", teamUID, string(raw))
	out := &preferences.Preferences{}
	require.NoError(t, json.Unmarshal(raw, out))
	return out
}
