package librarypanels

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/cgi" // #nosec G504 -- Test-only Git CGI on loopback; the supported Go toolchain includes the Httpoxy fix.
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1beta1"
	provisioningapi "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/apis/provisioning/common"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/tests/testsuite"
)

// These tests start their own Mode 5 servers. Keep them separate from the
// long-lived provisioning test server because SQL test servers share a database.
func TestMain(m *testing.M) {
	testsuite.Run(m)
}

func TestIntegrationLibraryPanelBetaGitSyncMode5(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a local Grafana API server")
	}
	gitURL, git := runLibraryPanelGitServer(t)
	helper := common.RunGrafana(t, common.WithRepositoryTypes([]string{"git"}), func(opts *testinfra.GrafanaOpts) {
		opts.UnifiedStorageConfig[setting.LibraryPanelResource] = setting.UnifiedStorageConfig{DualWriterMode: grafanarest.Mode5}
		opts.ProvisioningResources = []string{
			"folder.grafana.app/Folder:folder", "dashboard.grafana.app/Dashboard:folder",
			"dashboard.grafana.app/LibraryPanel:folder",
		}
	})
	repo := helper.RenderObject(t, common.TestdataPath("git.json.tmpl"), map[string]any{
		"Name":          "panel-repo",
		"URL":           gitURL,
		"Branch":        "main",
		"TokenUser":     "test",
		"Token":         "local-test-placeholder",
		"SyncTarget":    "instance",
		"WorkflowsJSON": `["write"]`,
	})
	_, err := helper.Repositories.Resource.Create(t.Context(), repo, metav1.CreateOptions{})
	require.NoError(t, err)
	helper.WaitForHealthyRepository(t, "panel-repo")
	files := helper.NewFilesClient("panel-repo")
	beta := helper.GetResourceClient(apis.ResourceClientArgs{
		User: helper.Org1.Admin, Namespace: "default", GVR: dashv1beta1.LibraryPanelResourceInfo.GroupVersionResource(),
	})
	alpha := helper.GetResourceClient(apis.ResourceClientArgs{
		User: helper.Org1.Admin, Namespace: "default", GVR: dashv0.LibraryPanelResourceInfo.GroupVersionResource(),
	})
	var legacy unstructured.Unstructured
	require.NoError(t, json.Unmarshal([]byte(`{
		"apiVersion":"dashboard.grafana.app/v0alpha1", "kind":"LibraryPanel",
		"metadata":{"name":"legacy-panel"},
		"spec":{"title":"Library title","panelTitle":"Display title","type":"timeseries",
			"options":{"pluginConfig":{"enabled":false}},
			"fieldConfig":{"defaults":{"color":{"mode":"palette-categorical-next","reverse":true}},"overrides":[]},
			"datasource":{"type":"prometheus","uid":"prom","apiVersion":"datasource.grafana.app/v0alpha1"},
			"links":[{"title":"Docs","url":"/docs"}],
			"targets":[{"refId":"A","expr":"up"}]},
		"status":{"missing":{
			"aliasColors":{"series":"red"},
			"transformations":[{"id":"reduce","options":{}}],
			"maxDataPoints":null,"interval":null,"cacheTimeout":null,"queryCachingTTL":null,
			"timeFrom":null,"timeShift":null,"timeCompare":null,"hideTimeOverride":null,
			"futureCounter":9007199254740993,
			"repeat":"host","repeatDirection":"h","maxPerRow":3
		}}
	}`), &legacy))
	_, err = alpha.Resource.Create(t.Context(), &legacy, metav1.CreateOptions{})
	require.NoError(t, err)
	exported, err := beta.Resource.Get(t.Context(), legacy.GetName(), metav1.GetOptions{})
	require.NoError(t, err)
	legacyColors := map[string]any{"series": "red"}
	colors, found, err := unstructured.NestedMap(exported.Object, "spec", "panel", "aliasColors")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, legacyColors, colors)
	// Import a copy so Git Sync does not need to take ownership of the source.
	exported.Object["metadata"] = map[string]any{"name": "git-panel"}
	delete(exported.Object, "status")
	exportedJSON, err := json.Marshal(exported.Object)
	require.NoError(t, err)
	response := files.Post(t, "panel.json?message=Import+panel", exportedJSON)
	require.Equal(t, http.StatusOK, response.StatusCode, response.BodyString())

	readFile := func(name string) unstructured.Unstructured {
		t.Helper()
		raw := git("show", "main:"+name)
		var saved unstructured.Unstructured
		require.NoError(t, json.Unmarshal(raw, &saved))
		require.Equal(t, dashv1beta1.APIVERSION, saved.GetAPIVersion())
		require.NotContains(t, saved.Object, "status")
		return saved
	}
	saved := readFile("panel.json")
	savedPanel, found, err := unstructured.NestedMap(saved.Object, "spec", "panel")
	require.NoError(t, err)
	require.True(t, found)
	for _, key := range []string{"maxDataPoints", "interval", "cacheTimeout", "queryCachingTTL", "timeCompare", "hideTimeOverride"} {
		require.NotContains(t, savedPanel, key)
	}
	colors, found, err = unstructured.NestedMap(saved.Object, "spec", "panel", "aliasColors")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, legacyColors, colors)
	require.NoError(t, unstructured.SetNestedField(saved.Object, int64(200), "spec", "panel", "maxDataPoints"))
	require.NoError(t, unstructured.SetNestedField(saved.Object, false, "spec", "panel", "hideTimeOverride"))
	const queryID = int64(9007199254740993)
	target := map[string]any{
		"refId": "A", "expr": "up", "queryID": queryID,
		"resultAssertions": map[string]any{"maxFrames": int64(2), "futureOption": true},
		"pluginOptions":    map[string]any{"ids": []any{-queryID, queryID}},
	}
	fileTarget := maps.Clone(target)
	fileTarget["maxDataPoints"] = nil
	require.NoError(t, unstructured.SetNestedSlice(saved.Object, []any{fileTarget}, "spec", "panel", "targets"))
	updated, err := json.Marshal(saved.Object)
	require.NoError(t, err)
	response = files.Put(t, "panel.json?message=Update+panel", updated)
	require.Equal(t, http.StatusOK, response.StatusCode, response.BodyString())
	helper.SyncAndWait(t, "panel-repo", nil)

	getSettings := func() map[string]any {
		t.Helper()
		panel, err := beta.Resource.Get(t.Context(), "git-panel", metav1.GetOptions{})
		require.NoError(t, err)
		settings, found, err := unstructured.NestedMap(panel.Object, "spec", "panel")
		require.NoError(t, err)
		require.True(t, found)
		return settings
	}
	settings := getSettings()
	committed := readFile("panel.json")
	committedTargets, found, err := unstructured.NestedSlice(committed.Object, "spec", "panel", "targets")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, []any{fileTarget}, committedTargets, "file committed by the Files API")
	require.Equal(t, []any{target}, settings["targets"], "beta API after Git Sync")
	require.Equal(t, "Display title", settings["title"])
	require.Equal(t, int64(200), settings["maxDataPoints"])
	require.Equal(t, int64(9007199254740993), settings["futureCounter"])
	color, found, err := unstructured.NestedMap(settings, "fieldConfig", "defaults", "color")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, map[string]any{"mode": "palette-categorical-next", "reverse": true}, color)
	require.Equal(t, []any{map[string]any{"title": "Docs", "url": "/docs"}}, settings["links"])
	require.Equal(t, "datasource.grafana.app/v0alpha1", settings["datasource"].(map[string]any)["apiVersion"])
	require.NotContains(t, settings, "timeFrom")
	require.NotContains(t, settings, "timeShift")
	require.NotContains(t, settings, "timeCompare")
	require.Equal(t, false, settings["hideTimeOverride"])
	require.Equal(t, "host", settings["repeat"])
	require.Equal(t, legacyColors, settings["aliasColors"])
	require.Equal(t, []any{map[string]any{"id": "reduce", "options": map[string]any{}}}, settings["transformations"])

	oldShape, err := alpha.Resource.Get(t.Context(), "git-panel", metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, "Library title", oldShape.Object["spec"].(map[string]any)["title"])
	require.Equal(t, "Display title", oldShape.Object["spec"].(map[string]any)["panelTitle"])
	require.Equal(t, []any{target}, oldShape.Object["spec"].(map[string]any)["targets"], "alpha API after Git Sync")

	response = files.Post(t, "renamed.json?originalPath=panel.json&message=Rename+panel", nil)
	require.Equal(t, http.StatusOK, response.StatusCode, response.BodyString())
	saved = readFile("renamed.json")
	unstructured.RemoveNestedField(saved.Object, "spec", "panel", "transformations")
	cleared, err := json.Marshal(saved.Object)
	require.NoError(t, err)
	response = files.Put(t, "renamed.json?message=Clear+transformations", cleared)
	require.Equal(t, http.StatusOK, response.StatusCode, response.BodyString())
	helper.SyncAndWait(t, "panel-repo", nil)
	delete(settings, "transformations")
	require.Equal(t, settings, getSettings())

	response = files.Delete(t, "renamed.json?message=Delete+panel")
	require.Equal(t, http.StatusOK, response.StatusCode, response.BodyString())
	helper.SyncAndWait(t, "panel-repo", nil)
	require.Empty(t, git("ls-tree", "-r", "--name-only", "main"))
	_, err = beta.Resource.Get(t.Context(), "git-panel", metav1.GetOptions{})
	require.True(t, apierrors.IsNotFound(err), "expected a synced deletion: %v", err)
}

func TestIntegrationLibraryPanelGitExportPreservesLegacySettings(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a local Grafana API server")
	}
	const panelName = "legacy-export-panel"
	const invalidName = "legacy-invalid-panel"
	for _, tc := range []struct {
		name      string
		resources []provisioningapi.ResourceRef
	}{
		{name: "bulk export"},
		{name: "selective export", resources: []provisioningapi.ResourceRef{{Name: panelName, Kind: "LibraryPanel"}, {Name: invalidName, Kind: "LibraryPanel"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gitURL, git := runLibraryPanelGitServer(t)
			helper := common.RunGrafana(t, common.WithRepositoryTypes([]string{"git"}), func(opts *testinfra.GrafanaOpts) {
				opts.UnifiedStorageConfig[setting.LibraryPanelResource] = setting.UnifiedStorageConfig{DualWriterMode: grafanarest.Mode5}
				opts.ProvisioningResources = []string{"folder.grafana.app/Folder:folder", "dashboard.grafana.app/LibraryPanel:folder"}
			})
			const repoName = "export-panels"
			repo := helper.RenderObject(t, common.TestdataPath("git.json.tmpl"), map[string]any{
				"Name":          repoName,
				"URL":           gitURL,
				"Branch":        "main",
				"TokenUser":     "test",
				"Token":         "local-test-placeholder",
				"SyncTarget":    "instance",
				"WorkflowsJSON": `["write"]`,
			})
			_, err := helper.Repositories.Resource.Create(t.Context(), repo, metav1.CreateOptions{})
			require.NoError(t, err)
			helper.WaitForHealthyRepository(t, repoName)
			alpha := helper.GetResourceClient(apis.ResourceClientArgs{
				User: helper.Org1.Admin, Namespace: "default", GVR: dashv0.LibraryPanelResourceInfo.GroupVersionResource(),
			})
			var legacy unstructured.Unstructured
			require.NoError(t, json.Unmarshal([]byte(`{
				"apiVersion":"dashboard.grafana.app/v0alpha1","kind":"LibraryPanel",
				"spec":{"title":"Library title","panelTitle":"Display title","type":"text","options":{}},
				"status":{"missing":{"aliasColors":{"series":"red"},"maxDataPoints":200}}
			}`), &legacy))
			legacy.SetName(panelName)
			targets := []any{map[string]any{"refId": "A", "maxDataPoints": nil}}
			require.NoError(t, unstructured.SetNestedSlice(legacy.Object, targets, "spec", "targets"))
			_, err = alpha.Resource.Create(t.Context(), &legacy, metav1.CreateOptions{})
			require.NoError(t, err)
			legacy.SetName(invalidName)
			require.NoError(t, unstructured.SetNestedField(legacy.Object, "Historical library title", "spec", "title"))
			require.NoError(t, unstructured.SetNestedField(legacy.Object, "historical", "status", "missing", "maxPerRow"))
			const counter = int64(9007199254740993)
			require.NoError(t, unstructured.SetNestedField(legacy.Object, counter, "status", "missing", "pluginCounter"))
			_, err = alpha.Resource.Create(t.Context(), &legacy, metav1.CreateOptions{})
			require.NoError(t, err)

			helper.TriggerJobAndWaitForSuccess(t, repoName, provisioningapi.JobSpec{
				Action: provisioningapi.JobActionPush,
				Push:   &provisioningapi.ExportJobOptions{Resources: tc.resources},
			})
			paths := strings.Fields(string(git("ls-tree", "-r", "--name-only", "main")))
			require.Len(t, paths, 2)
			committed := map[string]*unstructured.Unstructured{}
			for _, path := range paths {
				var file unstructured.Unstructured
				require.NoError(t, json.Unmarshal(git("show", "main:"+path), &file))
				require.NotContains(t, file.Object, "status")
				committed[path] = &file
			}
			saved := committed["library-title.json"]
			require.NotNil(t, saved)
			require.Equal(t, "LibraryPanel", saved.GetKind())
			require.Equal(t, dashv1beta1.APIVERSION, saved.GetAPIVersion())
			require.NotContains(t, saved.Object, "status")
			settings, found, err := unstructured.NestedMap(saved.Object, "spec", "panel")
			require.NoError(t, err)
			require.True(t, found)
			require.Equal(t, int64(200), settings["maxDataPoints"])
			wantTargets := []any{map[string]any{"refId": "A"}}
			require.Equal(t, wantTargets, settings["targets"])
			require.Equal(t, map[string]any{"series": "red"}, settings["aliasColors"])

			// A fresh import checks portability, not just updating an existing object.
			fallback := committed["historical-library-title.json"]
			require.NotNil(t, fallback)
			require.Equal(t, wantTargets, fallback.Object["spec"].(map[string]any)["targets"])
			fallback.Object["metadata"] = map[string]any{"name": "reimported-panel"}
			body, err := json.Marshal(fallback.Object)
			require.NoError(t, err)
			response := helper.NewFilesClient(repoName).Post(t, "reimported.json?message=Roundtrip", body)
			require.Equal(t, http.StatusOK, response.StatusCode, response.BodyString())
			require.Equal(t, dashv0.APIVERSION, fallback.GetAPIVersion())
			helper.SyncAndWait(t, repoName, nil)
			beta := helper.GetResourceClient(apis.ResourceClientArgs{
				User: helper.Org1.Admin, Namespace: "default", GVR: dashv1beta1.LibraryPanelResourceInfo.GroupVersionResource(),
			})
			fresh, err := beta.Resource.Get(t.Context(), "reimported-panel", metav1.GetOptions{})
			require.NoError(t, err)
			copySettings, found, err := unstructured.NestedMap(fresh.Object, "spec", "panel")
			require.NoError(t, err)
			require.True(t, found)
			require.Equal(t, "historical", copySettings["maxPerRow"])
			require.Equal(t, counter, copySettings["pluginCounter"])
			require.Equal(t, int64(200), copySettings["maxDataPoints"])
			require.Equal(t, wantTargets, copySettings["targets"])
			require.Equal(t, map[string]any{"series": "red"}, copySettings["aliasColors"])
		})
	}
}

// Serve a disposable real Git repository over HTTP without Docker or an
// external provider. Grafana uses its normal Git client for commits and pulls.
func runLibraryPanelGitServer(t *testing.T) (string, func(...string) []byte) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git is required for the Git Sync round trip")
	}
	run := func(args ...string) []byte {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), git, args...).CombinedOutput() // #nosec G204 -- Only the test supplies Git commands and arguments.
		require.NoError(t, err, "%v: %s", args, out)
		return out
	}
	root := t.TempDir()
	bare := filepath.Join(root, "panels.git")
	work := filepath.Join(root, "work")
	run("init", "--bare", "-b", "main", bare)
	run("init", "-b", "main", work)
	run("-C", work, "-c", "user.name=Grafana Test", "-c", "user.email=example@example.test", "-c", "commit.gpgsign=false",
		"commit", "--allow-empty", "-m", "Initialize test repository")
	run("-C", work, "push", bare, "main")
	run("--git-dir", bare, "config", "http.receivepack", "true")
	run("--git-dir", bare, "config", "uploadpack.allowFilter", "true")
	backend := &cgi.Handler{
		Path: git,
		Args: []string{"http-backend"},
		Env:  []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.TransferEncoding) > 0 {
			// net/http/cgi needs a content length, including for Git's streamed
			// push. Only small synthetic fixture packs go through this server.
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			r.ContentLength = int64(len(body))
			r.TransferEncoding = nil
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server.URL + "/panels.git", func(args ...string) []byte {
		return run(append([]string{"--git-dir", bare}, args...)...)
	}
}
