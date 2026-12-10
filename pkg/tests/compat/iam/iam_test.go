package iam

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/extensions"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/compat"
	"github.com/grafana/grafana/pkg/tests/testinfra"
)

func TestMain(m *testing.M) { compat.Main(m) }

// Every phase writes through the preferred version of the binary that runs it and reads
// through every version that binary serves, so a version one side stops or starts serving
// is exercised without a change here. The fixtures use the spec of the versions served
// today; a version with another spec shape fails the reads until it has a fixture.

func TestCompatSetup(t *testing.T) {
	a := server(t)
	for _, f := range identities(a, false) {
		f.create(t, a)
	}
	createFolderGrant(t, a)
	a.recordWrites(t, append(resourcesOf(identities(a, false)), folderGR, dashboardGR)...)
}

func TestCompatUpdate(t *testing.T) {
	a := server(t)
	a.requireWrittenVersionsServed(t)
	checkGrant(t, a, "Edit", false)
	before, after := identities(a, false), identities(a, true)
	for _, f := range before {
		f.read(t, a)
	}
	for i, f := range before {
		f.update(t, a, after[i])
	}
	for _, f := range after {
		f.read(t, a)
	}
	setGrant(t, a, "Admin")
	a.recordWrites(t, resourcesOf(before)...)
}

func TestCompatVerify(t *testing.T) {
	a := server(t)
	a.requireWrittenVersionsServed(t)
	checkGrant(t, a, "Admin", true)
	fixtures := identities(a, true)
	for _, f := range fixtures {
		f.read(t, a)
	}
	for _, f := range fixtures {
		f.delete(t, a)
	}
	deleteFolderTree(t, a)
}

// api is the helper together with what the running binary serves.
type api struct {
	*apis.K8sTestHelper
	served map[schema.GroupResource]compat.Resource
	// dashboardVersion is the classic version the nested dashboard is written through.
	dashboardVersion string
}

func server(t *testing.T) api {
	t.Helper()
	compat.Dir(t)
	opts := testinfra.GrafanaOpts{
		RBACSingleOrganization: true,
		EnableFeatureToggles: []string{
			featuremgmt.FlagGrafanaAPIServerWithExperimentalAPIs,
			featuremgmt.FlagKubernetesUsersApi,
			featuremgmt.FlagKubernetesTeamsApi,
			featuremgmt.FlagKubernetesServiceAccountsApi,
		},
	}
	if extensions.IsEnterprise {
		// Listing Roles reads their built-in GlobalRole permission baselines.
		opts.EnableFeatureToggles = append(opts.EnableFeatureToggles,
			featuremgmt.FlagKubernetesAuthzRolesApi,
			featuremgmt.FlagKubernetesAuthzGlobalRolesApi,
		)
		opts.LicensePath = testinfra.FindTestLicense()
		require.NotEmpty(t, opts.LicensePath, "the enterprise IAM suite requires the test RBAC license")
	}
	h := compat.NewHelperWithOpts(t, opts)
	a := api{K8sTestHelper: h, served: compat.Served(t, h)}
	for _, f := range identities(a, false) {
		res := a.served[f.gr()]
		require.Equal(t, f.kind, res.Kind, "%s is not served", f.gr())
		require.NotEmpty(t, res.Versions, f.gr())
	}
	for _, gr := range []schema.GroupResource{folderGR, dashboardGR} {
		require.NotEmpty(t, a.served[gr].Versions, "%s is not served", gr)
	}
	a.dashboardVersion = classicDashboardVersion(a.served[dashboardGR].Versions)
	require.NotEmpty(t, a.dashboardVersion, "none of %v is served for the dashboards", classicDashboardVersions)
	return a
}

// writeVersion is the version the suite writes the resource through: the preferred
// version, except for the dashboard.
func (a api) writeVersion(gr schema.GroupResource) string {
	if gr == dashboardGR {
		return a.dashboardVersion
	}
	return a.preferred(gr)
}

// preferred is the version clients write through.
func (a api) preferred(gr schema.GroupResource) string {
	return a.served[gr].Versions[0]
}

func (a api) client(gr schema.GroupResource, version string) dynamic.ResourceInterface {
	return a.GetResourceClient(apis.ResourceClientArgs{User: a.Org1.Admin, GVR: gr.WithVersion(version)}).Resource
}

func (a api) namespace() string {
	return a.Namespacer(a.Org1.Admin.Identity.GetOrgID())
}

// requireGone checks that no served version of the resource still finds the object.
func (a api) requireGone(t *testing.T, gr schema.GroupResource, name string) {
	t.Helper()
	for _, version := range a.served[gr].Versions {
		_, err := a.client(gr, version).Get(t.Context(), name, metav1.GetOptions{})
		require.True(t, apierrors.IsNotFound(err), "%s %s in %s: %v", gr, name, version, err)
	}
}

// recordWrites adds the preferred version of the resources a phase wrote through the
// Kubernetes API to the manifest. A phase that only changes them through another API,
// like the folder grant, does not record them.
func (a api) recordWrites(t *testing.T, resources ...schema.GroupResource) {
	t.Helper()
	written := readWritten(t)
	for _, gr := range resources {
		written.record(gr, a.writeVersion(gr))
	}
	raw, err := json.MarshalIndent(written, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(manifestPath(t), raw, 0o600))
}

// requireWrittenVersionsServed fails when the newer build no longer serves a version the
// other build wrote through. The reads of the phase then cover each of those versions,
// because they read every served version. The older build may lack versions the newer one
// wrote, which is not a regression.
func (a api) requireWrittenVersionsServed(t *testing.T) {
	t.Helper()
	written := readWritten(t)
	require.NotEmpty(t, written, "run TestCompatSetup first")
	missing := missingVersions(written, a.served)
	if compat.IsNewer() {
		require.Empty(t, missing, "the other build wrote through versions that this newer build no longer serves")
	} else if len(missing) > 0 {
		t.Logf("this build does not serve versions the other build wrote through: %v", missing)
	}
}

// requireConverted fails when a version served the object but reports that it could not
// convert it, which still reads successfully with a placeholder spec.
func requireConverted(t *testing.T, obj *unstructured.Unstructured, what string) {
	t.Helper()
	failed, _, _ := unstructured.NestedBool(obj.Object, "status", "conversion", "failed")
	require.False(t, failed, "%s: conversion failed", what)
}

func resourcesOf(fixtures []fixture) []schema.GroupResource {
	out := make([]schema.GroupResource, 0, len(fixtures))
	for _, f := range fixtures {
		out = append(out, f.gr())
	}
	return out
}

type fixture struct {
	kind, resource, name string
	spec                 map[string]any
}

const teamName = "compatteam"

var iamGroup = schema.GroupResource{Group: "iam.grafana.app"}

func identities(a api, updated bool) []fixture {
	user := fixture{"User", "users", "compatuser", map[string]any{"title": "Compat User", "login": "compat.user", "email": "compat@example.com", "role": "Viewer", "disabled": false}}
	member := func(u apis.User, perm string) map[string]any {
		return map[string]any{"kind": "User", "name": u.Identity.GetIdentifier(), "permission": perm, "external": false}
	}
	team := fixture{"Team", "teams", teamName, map[string]any{"title": "Compat Team", "email": "compat-team@example.com", "members": []any{member(a.Org1.Viewer, "member")}}}
	account := fixture{"ServiceAccount", "serviceaccounts", "compatsa", map[string]any{"title": "Compat Service", "role": "Viewer", "disabled": false}}
	if updated {
		user.spec = map[string]any{"title": "Updated User", "login": "compat.updated", "email": "updated@example.com", "role": "Editor", "disabled": true}
		team.spec["title"] = "Updated Team"
		team.spec["members"] = []any{member(a.Org1.Viewer, "admin"), member(a.Org1.Editor, "member")}
		account.spec = map[string]any{"title": "Updated Service", "role": "Editor", "disabled": true}
	}
	fixtures := []fixture{team, user, account}
	if extensions.IsEnterprise {
		action := "dashboards:read"
		if updated {
			action = "dashboards:write"
		}
		fixtures = append(fixtures, fixture{"Role", "roles", "compatrole", map[string]any{"title": "Compat Role", "permissions": []any{map[string]any{"action": action, "scope": "folders:uid:compat-root"}}}})
	}
	return fixtures
}

func (f fixture) gr() schema.GroupResource {
	return schema.GroupResource{Group: iamGroup.Group, Resource: f.resource}
}

func (f fixture) create(t *testing.T, a api) {
	t.Helper()
	version := a.preferred(f.gr())
	obj, err := a.client(f.gr(), version).Create(t.Context(), &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": f.gr().WithVersion(version).GroupVersion().String(), "kind": f.kind, "metadata": map[string]any{"name": f.name}, "spec": f.spec,
	}}, metav1.CreateOptions{})
	require.NoError(t, err, f.kind)
	require.Equal(t, f.name, obj.GetName(), f.kind)
}

// update merges the spec of next into the stored object, through the preferred version.
func (f fixture) update(t *testing.T, a api, next fixture) {
	t.Helper()
	c := a.client(f.gr(), a.preferred(f.gr()))
	obj, err := c.Get(t.Context(), f.name, metav1.GetOptions{})
	require.NoError(t, err, f.kind)
	maps.Copy(obj.Object["spec"].(map[string]any), next.spec)
	_, err = c.Update(t.Context(), obj, metav1.UpdateOptions{})
	require.NoError(t, err, f.kind)
}

// read checks the object through every served version.
func (f fixture) read(t *testing.T, a api) {
	t.Helper()
	for _, version := range a.served[f.gr()].Versions {
		c := a.client(f.gr(), version)
		what := f.kind + " in " + version
		obj, err := c.Get(t.Context(), f.name, metav1.GetOptions{})
		require.NoError(t, err, what)
		require.Equal(t, f.gr().WithVersion(version).GroupVersion().String(), obj.GetAPIVersion(), what)
		requireConverted(t, obj, what)
		f.check(t, obj, what)
		if f.kind == "Role" {
			list, err := c.List(t.Context(), metav1.ListOptions{})
			require.NoError(t, err, what)
			var matches int
			for _, item := range list.Items {
				if item.GetName() == f.name {
					f.check(t, &item, what+" (list)")
					matches++
				}
			}
			require.Equal(t, 1, matches, "custom role in the list of %s", version)
		}
	}
}

func (f fixture) check(t *testing.T, obj *unstructured.Unstructured, what string) {
	t.Helper()
	require.Equal(t, f.name, obj.GetName(), what)
	for key, want := range f.spec {
		got, found, err := unstructured.NestedFieldNoCopy(obj.Object, "spec", key)
		require.NoError(t, err, what)
		require.True(t, found, "%s: spec.%s", what, key)
		if key == "members" || key == "permissions" {
			require.ElementsMatch(t, want, got, "%s: spec.%s", what, key)
		} else {
			require.Equal(t, want, got, "%s: spec.%s", what, key)
		}
	}
}

// delete removes the object through the preferred version and checks that no served
// version finds it.
func (f fixture) delete(t *testing.T, a api) {
	t.Helper()
	require.NoError(t, a.client(f.gr(), a.preferred(f.gr())).Delete(t.Context(), f.name, metav1.DeleteOptions{}), f.kind)
	a.requireGone(t, f.gr(), f.name)
}

const (
	rootFolder      = "compat-root"
	nestedFolder    = "compat-nested"
	nestedDashboard = "compat-nested-dashboard"
)

var (
	folderGR    = schema.GroupResource{Group: "folder.grafana.app", Resource: "folders"}
	dashboardGR = schema.GroupResource{Group: "dashboard.grafana.app", Resource: "dashboards"}
)

// createFolderGrant creates a folder with a nested folder and dashboard, and gives the
// team Edit on the root folder, which the nested folder and dashboard inherit.
func createFolderGrant(t *testing.T, a api) {
	t.Helper()
	createFolder(t, a, rootFolder, "")
	createFolder(t, a, nestedFolder, rootFolder)
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": dashboardGR.WithVersion(a.dashboardVersion).GroupVersion().String(),
		"kind":       a.served[dashboardGR].Kind,
		"metadata":   map[string]any{"name": nestedDashboard},
		"spec":       map[string]any{"title": nestedDashboard, "schemaVersion": int64(41)},
	}}
	obj.SetAnnotations(map[string]string{utils.AnnoKeyFolder: nestedFolder})
	_, err := a.client(dashboardGR, a.dashboardVersion).Create(t.Context(), obj, metav1.CreateOptions{})
	require.NoError(t, err, nestedDashboard)
	setGrant(t, a, "Edit")
}

func createFolder(t *testing.T, a api, name, parent string) {
	t.Helper()
	version := a.preferred(folderGR)
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": folderGR.WithVersion(version).GroupVersion().String(),
		"kind":       a.served[folderGR].Kind,
		"metadata":   map[string]any{"name": name},
		"spec":       map[string]any{"title": name},
	}}
	if parent != "" {
		obj.SetAnnotations(map[string]string{utils.AnnoKeyFolder: parent})
	}
	_, err := a.client(folderGR, version).Create(t.Context(), obj, metav1.CreateOptions{})
	require.NoError(t, err, name)
}

func setGrant(t *testing.T, a api, permission string) {
	t.Helper()
	body, err := json.Marshal(map[string]string{"permission": permission})
	require.NoError(t, err)
	rsp := apis.DoRequest(a.K8sTestHelper, apis.RequestParams{User: a.Org1.Admin, Method: http.MethodPost, Path: "/api/access-control/folders/" + rootFolder + "/teams/" + teamName, Body: body, ContentType: "application/json"}, &json.RawMessage{})
	require.Equal(t, http.StatusOK, rsp.Response.StatusCode, "%s", rsp.Body)
}

// checkGrant checks the tree, the team's grant, and what the grant gives each user, through
// every served version of the folders and dashboards. The viewer is a member from the start
// and the editor only after the other version added them. The org role of an editor grants
// editing but not administering, so only the team's grant can give CanAdmin, and a second
// editor who is never a member shows that it depends on the membership.
func checkGrant(t *testing.T, a api, permission string, editorIsMember bool) {
	t.Helper()
	for _, version := range a.served[folderGR].Versions {
		for folder, parent := range map[string]string{rootFolder: "", nestedFolder: rootFolder} {
			obj, err := a.client(folderGR, version).Get(t.Context(), folder, metav1.GetOptions{})
			require.NoError(t, err, "%s in %s", folder, version)
			require.Equal(t, parent, obj.GetAnnotations()[utils.AnnoKeyFolder], "parent of %s in %s", folder, version)
		}
	}
	for _, version := range a.served[dashboardGR].Versions {
		obj, err := a.client(dashboardGR, version).Get(t.Context(), nestedDashboard, metav1.GetOptions{})
		require.NoError(t, err, "dashboard in %s", version)
		requireConverted(t, obj, "dashboard in "+version)
		require.Equal(t, nestedFolder, obj.GetAnnotations()[utils.AnnoKeyFolder], "folder of the dashboard in %s", version)
	}

	type teamGrant struct {
		TeamUID    string `json:"teamUid"`
		Permission string `json:"permission"`
		Inherited  bool   `json:"isInherited"`
	}
	for _, folder := range []string{rootFolder, nestedFolder} {
		var grants []teamGrant
		get(t, a, a.Org1.Admin, "/api/access-control/folders/"+folder, &grants)
		var matching []teamGrant
		for _, grant := range grants {
			if grant.TeamUID == teamName {
				matching = append(matching, grant)
			}
		}
		require.Equal(t, []teamGrant{{TeamUID: teamName, Permission: permission, Inherited: folder == nestedFolder}}, matching, folder)
	}

	for _, user := range []struct {
		name              string
		user              apis.User
		canEdit, canAdmin bool
	}{
		{"viewer", a.Org1.Viewer, true, permission == "Admin"},
		{"editor", a.Org1.Editor, true, editorIsMember && permission == "Admin"},
		{"editor outside the team", a.CreateUser("compatoutsider", apis.Org1, org.RoleEditor, nil), true, false},
		{"viewer outside the team", a.CreateUser("compatoutsideviewer", apis.Org1, org.RoleViewer, nil), false, false},
	} {
		for _, version := range a.served[folderGR].Versions {
			var access struct{ CanEdit, CanAdmin bool }
			get(t, a, user.user, fmt.Sprintf("/apis/%s/namespaces/%s/folders/%s/access", folderGR.WithVersion(version).GroupVersion(), a.namespace(), nestedFolder), &access)
			require.Equal(t, user.canEdit, access.CanEdit, "%s edits the nested folder in %s", user.name, version)
			require.Equal(t, user.canAdmin, access.CanAdmin, "%s administers the nested folder in %s", user.name, version)
		}
		var dashboard struct {
			Meta struct{ CanEdit, CanAdmin bool }
		}
		get(t, a, user.user, "/api/dashboards/uid/"+nestedDashboard, &dashboard)
		require.Equal(t, user.canEdit, dashboard.Meta.CanEdit, "%s edits the nested dashboard", user.name)
		require.Equal(t, user.canAdmin, dashboard.Meta.CanAdmin, "%s administers the nested dashboard", user.name)
		// The Kubernetes API calculates the same access of the user itself, in every version.
		for _, version := range a.served[dashboardGR].Versions {
			var dto struct {
				Access struct{ CanEdit, CanAdmin bool }
			}
			get(t, a, user.user, fmt.Sprintf("/apis/%s/namespaces/%s/dashboards/%s/dto", dashboardGR.WithVersion(version).GroupVersion(), a.namespace(), nestedDashboard), &dto)
			require.Equal(t, user.canEdit, dto.Access.CanEdit, "%s edits the nested dashboard in %s", user.name, version)
			require.Equal(t, user.canAdmin, dto.Access.CanAdmin, "%s administers the nested dashboard in %s", user.name, version)
		}
	}
}

// deleteFolderTree deletes the root folder, which removes its subtree.
func deleteFolderTree(t *testing.T, a api) {
	t.Helper()
	rsp := apis.DoRequest(a.K8sTestHelper, apis.RequestParams{User: a.Org1.Admin, Path: "/api/folders/" + rootFolder, Method: http.MethodDelete}, &json.RawMessage{})
	require.Equal(t, http.StatusOK, rsp.Response.StatusCode, "%s", rsp.Body)
	a.requireGone(t, dashboardGR, nestedDashboard)
	a.requireGone(t, folderGR, nestedFolder)
	a.requireGone(t, folderGR, rootFolder)
}

func get[T any](t *testing.T, a api, user apis.User, path string, out *T) {
	t.Helper()
	rsp := apis.DoRequest(a.K8sTestHelper, apis.RequestParams{User: user, Path: path}, out)
	require.Equal(t, http.StatusOK, rsp.Response.StatusCode, "%s: %s", path, rsp.Body)
	require.NoError(t, json.Unmarshal(rsp.Body, out), path)
}

// versionsWritten maps each resource, as "<resource>.<group>", to the API versions the
// phases wrote it through. The other build reads them back through the manifest, so a
// version the newer build stopped serving cannot hide behind the version that replaced it.
type versionsWritten map[string][]string

func (w versionsWritten) record(gr schema.GroupResource, version string) {
	if !slices.Contains(w[gr.String()], version) {
		w[gr.String()] = append(w[gr.String()], version)
	}
}

// missingVersions lists the written versions the served resources no longer include.
func missingVersions(written versionsWritten, served map[schema.GroupResource]compat.Resource) []string {
	var missing []string
	for _, key := range slices.Sorted(maps.Keys(written)) {
		for _, version := range written[key] {
			if !slices.Contains(served[schema.ParseGroupResource(key)].Versions, version) {
				missing = append(missing, fmt.Sprintf("%s: %s", key, version))
			}
		}
	}
	return missing
}

func manifestPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(compat.Dir(t), "iam.json")
}

func readWritten(t *testing.T) versionsWritten {
	t.Helper()
	raw, err := os.ReadFile(manifestPath(t))
	if errors.Is(err, fs.ErrNotExist) {
		return versionsWritten{}
	}
	require.NoError(t, err)
	written := versionsWritten{}
	require.NoError(t, json.Unmarshal(raw, &written))
	return written
}

// classicDashboardVersions are the dashboard API versions with the classic JSON model as
// spec, best first. The preferred version of the dashboards is a v2 one, whose spec differs,
// and the nested dashboard only has to carry the inherited permission.
var classicDashboardVersions = []string{"v1", "v1beta1", "v0alpha1"}

// classicDashboardVersion picks the version to create the nested dashboard through, from
// the served versions of the dashboards, or "" when none is served.
func classicDashboardVersion(served []string) string {
	for _, version := range classicDashboardVersions {
		if slices.Contains(served, version) {
			return version
		}
	}
	return ""
}

func TestClassicDashboardVersion(t *testing.T) {
	for _, tc := range []struct {
		name   string
		served []string
		want   string
	}{
		{"prefers v1 over the preferred v2", []string{"v2", "v2beta1", "v0alpha1", "v1", "v1beta1"}, "v1"},
		{"falls back to v1beta1", []string{"v2", "v1beta1", "v0alpha1"}, "v1beta1"},
		{"falls back to v0alpha1", []string{"v2", "v2beta1", "v0alpha1"}, "v0alpha1"},
		{"none of the classic versions", []string{"v2", "v2beta1"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, classicDashboardVersion(tc.served))
		})
	}
}

func TestMissingVersions(t *testing.T) {
	users := schema.GroupResource{Group: "iam.grafana.app", Resource: "users"}
	teams := schema.GroupResource{Group: "iam.grafana.app", Resource: "teams"}
	served := func(versions ...string) compat.Resource { return compat.Resource{Kind: "Kind", Versions: versions} }

	written := versionsWritten{}
	written.record(users, "v0alpha1")
	written.record(users, "v0alpha1")
	written.record(teams, "v0alpha1")
	written.record(teams, "v0beta1")

	for _, tc := range []struct {
		name   string
		served map[schema.GroupResource]compat.Resource
		want   []string
	}{
		{"every written version is still served", map[schema.GroupResource]compat.Resource{users: served("v0beta1", "v0alpha1"), teams: served("v0beta1", "v0alpha1")}, nil},
		{"a version was replaced", map[schema.GroupResource]compat.Resource{users: served("v0beta1"), teams: served("v0beta1", "v0alpha1")}, []string{"users.iam.grafana.app: v0alpha1"}},
		{"a resource is gone", map[schema.GroupResource]compat.Resource{users: served("v0alpha1")}, []string{"teams.iam.grafana.app: v0alpha1", "teams.iam.grafana.app: v0beta1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, missingVersions(written, tc.served))
		})
	}
}

func TestVersionsWrittenRecordsEachVersionOnce(t *testing.T) {
	users := schema.GroupResource{Group: "iam.grafana.app", Resource: "users"}
	written := versionsWritten{}
	written.record(users, "v0alpha1")
	written.record(users, "v0beta1")
	written.record(users, "v0alpha1")
	require.Equal(t, []string{"v0alpha1", "v0beta1"}, written[users.String()])
}
