package dashboards

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	k8srest "k8s.io/client-go/rest"

	dashboardV0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashboardV2 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/dashboards"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/tests/apiserver"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationSearchDevDashboards(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	runWithDashboardFeatureToggle(t, featuremgmt.FlagAuthzUseLegacyCheck, testIntegrationSearchDevDashboards)
}

func TestIntegrationSearchOwnerReferences(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	runWithDashboardFeatureToggle(t, featuremgmt.FlagAuthzUseLegacyCheck, testIntegrationSearchOwnerReferences)
}

func TestIntegrationSearchCreatedBy(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	runWithDashboardFeatureToggle(t, featuremgmt.FlagAuthzUseLegacyCheck, testIntegrationSearchCreatedBy)
}

func TestIntegrationSearchManagerAllowEdits(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	runWithDashboardFeatureToggle(t, featuremgmt.FlagAuthzUseLegacyCheck, testIntegrationSearchManagerAllowEdits)
}

func TestIntegrationSearchPermissionFiltering(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	runWithDashboardFeatureToggle(t, featuremgmt.FlagAuthzUseLegacyCheck, testIntegrationSearchPermissionFiltering)
}

func testIntegrationSearchDevDashboards(t *testing.T, configure func(*setting.Cfg)) {
	testutil.SkipIntegrationTestInShortMode(t)
	ctx := t.Context()

	helper := newDashboardEnvironment(t, apiserver.Options{Configure: configure})

	// Create the devenv dashboards. The on-disk files are full v2 resource
	// envelopes (dashboard.grafana.app/v2), so create them through the
	// dynamic resource client as unstructured objects rather than POSTing to
	// the legacy /api/dashboards/db endpoint.
	gvr := schema.GroupVersionResource{
		Group:    dashboardV2.GROUP,
		Version:  dashboardV2.VERSION,
		Resource: "dashboards",
	}
	dashboardClient := helper.GetResourceClient(t, apiserver.ResourceClientArgs{
		User: helper.Org1.Admin,
		GVR:  gvr,
	})

	fileCount := 0
	devenv := "../../../../devenv/dev-dashboards/panel-timeseries"
	err := filepath.WalkDir(devenv, func(p string, d fs.DirEntry, e error) error {
		require.NoError(t, e)
		if d.IsDir() || filepath.Ext(d.Name()) != ".json" {
			return nil
		}

		// use the filename as UID
		uid := strings.TrimSuffix(d.Name(), ".json")
		if len(uid) > 40 {
			uid = uid[:40] // avoid uid too long, max 40 characters
		}

		// nolint:gosec
		data, err := os.ReadFile(p)
		require.NoError(t, err)

		obj := &unstructured.Unstructured{}
		require.NoError(t, obj.UnmarshalJSON(data), "file: %s", d.Name())
		// Override the resource name with the filename-derived UID so the
		// search snapshots are keyed by a stable, readable identifier.
		obj.SetName(uid)
		obj.SetAPIVersion(gvr.GroupVersion().String())
		obj.SetKind("Dashboard")

		_, err = dashboardClient.Create(ctx, obj, metav1.CreateOptions{})
		require.NoError(t, err, "file: [%d] %s", fileCount, d.Name())
		fileCount++
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, 17, fileCount, "file count from %s", devenv)

	// Helper to call search
	callSearch := func(user apiserver.User, params map[string]string) dashboardV0.SearchResults {
		require.NotNil(t, user)
		ns := user.Identity.GetNamespace()
		cfg := dynamic.ConfigFor(helper.ClientConfig(user))
		cfg.GroupVersion = &dashboardV0.GroupVersion
		restClient, err := k8srest.RESTClientFor(cfg)
		require.NoError(t, err)

		var statusCode int
		req := restClient.Get().AbsPath("apis", "dashboard.grafana.app", "v0alpha1", "namespaces", ns, "search").
			Param("limit", "1000").
			Param("type", "dashboard") // Only search dashboards

		for k, v := range params {
			req = req.Param(k, v)
		}
		res := req.Do(ctx).StatusCode(&statusCode)
		require.NoError(t, res.Error())
		require.Equal(t, int(http.StatusOK), statusCode)
		var sr dashboardV0.SearchResults
		raw, err := res.Raw()
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &sr))

		// Relevance scores depend on index-wide statistics (document count, term
		// frequencies), which differ between environments, so they are not part of
		// the snapshot. The ranking is still covered by the order of the hits.
		for i := 1; i < len(sr.Hits); i++ {
			require.GreaterOrEqual(t, sr.Hits[i-1].Score, sr.Hits[i].Score, "hits must be ordered by descending score")
		}
		sr.QueryCost = 0 // this depends on the hardware
		sr.MaxScore = 0
		for i := range sr.Hits {
			sr.Hits[i].Score = 0
		}
		return sr
	}

	// debug helper
	testCase := ""

	// Compare a results to snapshots
	testCases := []struct {
		name   string
		user   apiserver.User
		params map[string]string
	}{
		{
			name: "all",
			user: helper.Org1.Admin,
		},
		{
			name: "query-single-word",
			user: helper.Org1.Admin,
			params: map[string]string{
				"query": "stacking",
			},
		},
		{
			name: "query-multiple-words",
			user: helper.Org1.Admin,
			params: map[string]string{
				"query": "graph softMin", // must match ALL terms
			},
		},
		{
			name: "with-text-panel",
			user: helper.Org1.Admin,
			params: map[string]string{
				"field":     "panel_types", // return panel types
				"panelType": "text",
			},
		},
		{
			name: "title-ngram-prefix",
			user: helper.Org1.Admin,
			params: map[string]string{
				"query": "zer", // should match "Zero Decimals Y Ticks"
			},
		},
		{
			name: "title-ngram-middle-word",
			user: helper.Org1.Admin,
			params: map[string]string{
				"query": "decim", // should match "Zero Decimals Y Ticks"
			},
		},
		{
			name: "panel-title-orange",
			user: helper.Org1.Admin,
			params: map[string]string{
				"query":            "orange",
				"panelTitleSearch": "true",
			},
		},
		{
			// Queries below the ngram minimum are matched as prefix wildcards, so
			// they find titles with a word starting with the query.
			name: "short-query-word-prefix",
			user: helper.Org1.Admin,
			params: map[string]string{
				"query": "ze", // should match "Zero Decimals Y Ticks"
			},
		},
		{
			// The same short query does not match inside a word: "ec" must not
			// find "Zero Decimals Y Ticks" via "decimals".
			name: "short-query-mid-word",
			user: helper.Org1.Admin,
			params: map[string]string{
				"query": "ec",
			},
		},
	}
	for i, tc := range testCases {
		if testCase != "" && testCase != tc.name {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			res := callSearch(tc.user, tc.params)
			jj, err := json.MarshalIndent(res, "", "  ")
			require.NoError(t, err)

			fname := fmt.Sprintf("testdata/searchV0/t%02d-%s.json", i, tc.name)
			// nolint:gosec
			snapshot, err := os.ReadFile(fname)
			if err != nil {
				assert.Failf(t, "Failed to read snapshot", "file: %s", fname)
				err = os.WriteFile(fname, jj, 0o644)
				require.NoErrorf(t, err, "Failed to write snapshot file %s", fname)
				return
			}

			if !assert.JSONEq(t, string(snapshot), string(jj)) {
				err = os.WriteFile(fname, jj, 0o644)
				require.NoErrorf(t, err, "Failed to write snapshot file %s", fname)
			}
		})
	}
}

func testIntegrationSearchOwnerReferences(t *testing.T, configure func(*setting.Cfg)) {
	testutil.SkipIntegrationTestInShortMode(t)
	ctx := t.Context()

	helper := newDashboardEnvironment(t, apiserver.Options{
		Configure: func(cfg *setting.Cfg) {
			configure(cfg)
			cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
				"dashboards.dashboard.grafana.app": {DualWriterMode: rest.Mode5},
				"folders.folder.grafana.app":       {DualWriterMode: rest.Mode5},
			}
		},
	})

	ns := helper.Org1.Admin.Identity.GetNamespace()
	gvr := schema.GroupVersionResource{
		Group:    dashboardV0.GROUP,
		Version:  dashboardV0.VERSION,
		Resource: "dashboards",
	}
	client := helper.GetResourceClient(t, apiserver.ResourceClientArgs{
		User: helper.Org1.Admin,
		GVR:  gvr,
	})

	// Create a dashboard with multiple owner references
	dashboardUID := "owner-ref-test-dash"
	ownerRefs := []metav1.OwnerReference{
		{
			APIVersion: "iam.grafana.app/v0alpha1",
			Kind:       "Team",
			Name:       "test-team",
			UID:        "test-team-uid",
		},
		{
			APIVersion: "iam.grafana.app/v0alpha1",
			Kind:       "User",
			Name:       "test-user",
			UID:        "test-user-uid",
		},
	}

	obj := &unstructured.Unstructured{
		Object: map[string]interface{}{
			"spec": map[string]any{
				"title":         "Dashboard with owner references",
				"schemaVersion": 42,
			},
		},
	}
	obj.SetName(dashboardUID)
	obj.SetAPIVersion(gvr.GroupVersion().String())
	obj.SetKind("Dashboard")
	obj.SetOwnerReferences(ownerRefs)

	_, err := client.Create(ctx, obj, metav1.CreateOptions{})
	require.NoError(t, err)

	// Search for the dashboard by one of the owner references and verify all refs are returned
	cfg := dynamic.ConfigFor(helper.ClientConfig(helper.Org1.Admin))
	cfg.GroupVersion = &dashboardV0.GroupVersion
	restClient, err := k8srest.RESTClientFor(cfg)
	require.NoError(t, err)

	var statusCode int
	req := restClient.Get().AbsPath("apis", "dashboard.grafana.app", "v0alpha1", "namespaces", ns, "search").
		Param("limit", "1000").
		Param("type", "dashboard").
		Param("ownerReference", "iam.grafana.app/Team/test-team") // Search by one owner reference

	res := req.Do(ctx).StatusCode(&statusCode)
	require.NoError(t, res.Error())
	require.Equal(t, http.StatusOK, statusCode)

	var sr dashboardV0.SearchResults
	raw, err := res.Raw()
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &sr))

	// Find our dashboard in the results
	var foundHit *dashboardV0.DashboardHit
	for i := range sr.Hits {
		if sr.Hits[i].Name == dashboardUID {
			foundHit = &sr.Hits[i]
			break
		}
	}

	require.NotNil(t, foundHit, "Dashboard should be found in search results when filtering by owner reference")
	require.Len(t, foundHit.OwnerReferences, 2, "Dashboard should have two owner references")
	// Owner references are stored in format {Group}/{Kind}/{Name}
	assert.Contains(t, foundHit.OwnerReferences, "iam.grafana.app/Team/test-team")
	assert.Contains(t, foundHit.OwnerReferences, "iam.grafana.app/User/test-user")
}

// A managed hit must tell a manager that does not allow edits apart from an
// unmanaged resource, so clients can lock it without fetching it.
func testIntegrationSearchManagerAllowEdits(t *testing.T, configure func(*setting.Cfg)) {
	testutil.SkipIntegrationTestInShortMode(t)
	ctx := t.Context()

	helper := newDashboardEnvironment(t, apiserver.Options{
		Configure: func(cfg *setting.Cfg) {
			configure(cfg)
			cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
				"dashboards.dashboard.grafana.app": {DualWriterMode: rest.Mode5},
				"folders.folder.grafana.app":       {DualWriterMode: rest.Mode5},
			}
		},
	})

	folders := helper.GetResourceClient(t, apiserver.ResourceClientArgs{
		User: helper.Org1.Admin,
		GVR:  schema.GroupVersionResource{Group: "folder.grafana.app", Version: "v1beta1", Resource: "folders"},
	})
	plugin := string(utils.ManagerKindPlugin)
	annotations := map[string]map[string]string{
		"allow-edits-locked":    {utils.AnnoKeyManagerKind: plugin, utils.AnnoKeyManagerIdentity: "test-app"},
		"allow-edits-editable":  {utils.AnnoKeyManagerKind: plugin, utils.AnnoKeyManagerIdentity: "test-app", utils.AnnoKeyManagerAllowsEdits: "true"},
		"allow-edits-unmanaged": nil,
	}
	for name, anno := range annotations {
		obj := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"title": name}}}
		obj.SetName(name)
		obj.SetAPIVersion("folder.grafana.app/v1beta1")
		obj.SetKind("Folder")
		obj.SetAnnotations(anno)
		_, err := folders.Create(ctx, obj, metav1.CreateOptions{})
		require.NoError(t, err)
	}

	cfg := dynamic.ConfigFor(helper.ClientConfig(helper.Org1.Admin))
	cfg.GroupVersion = &dashboardV0.GroupVersion
	restClient, err := k8srest.RESTClientFor(cfg)
	require.NoError(t, err)

	req := restClient.Get().AbsPath("apis", "dashboard.grafana.app", "v0alpha1", "namespaces", helper.Org1.Admin.Identity.GetNamespace(), "search").
		Param("type", "folder").
		Param("limit", "100")
	for name := range annotations {
		req = req.Param("name", name)
	}
	var statusCode int
	res := req.Do(ctx).StatusCode(&statusCode)
	require.NoError(t, res.Error())
	require.Equal(t, http.StatusOK, statusCode)

	raw, err := res.Raw()
	require.NoError(t, err)
	var sr dashboardV0.SearchResults
	require.NoError(t, json.Unmarshal(raw, &sr))

	got := map[string]dashboardV0.ManagedBy{}
	for _, hit := range sr.Hits {
		got[hit.Name] = hit.ManagedBy
	}
	assert.Equal(t, map[string]dashboardV0.ManagedBy{
		"allow-edits-locked":    {Kind: utils.ManagerKindPlugin, ID: "test-app", AllowEdits: new(false)},
		"allow-edits-editable":  {Kind: utils.ManagerKindPlugin, ID: "test-app", AllowEdits: new(true)},
		"allow-edits-unmanaged": {},
	}, got)
}

func testIntegrationSearchCreatedBy(t *testing.T, configure func(*setting.Cfg)) {
	testutil.SkipIntegrationTestInShortMode(t)
	ctx := t.Context()

	helper := newDashboardEnvironment(t, apiserver.Options{
		Configure: func(cfg *setting.Cfg) {
			configure(cfg)
			cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
				"dashboards.dashboard.grafana.app": {DualWriterMode: rest.Mode5},
				"folders.folder.grafana.app":       {DualWriterMode: rest.Mode5},
			}
		},
	})

	ns := helper.Org1.Admin.Identity.GetNamespace()
	gvr := schema.GroupVersionResource{
		Group:    dashboardV0.GROUP,
		Version:  dashboardV0.VERSION,
		Resource: "dashboards",
	}
	client := helper.GetResourceClient(t, apiserver.ResourceClientArgs{
		User: helper.Org1.Admin,
		GVR:  gvr,
	})

	// Create a dashboard as admin user
	dashboardUID := "created-by-test-dash"
	obj := &unstructured.Unstructured{
		Object: map[string]interface{}{
			"spec": map[string]any{
				"title":         "Dashboard created by admin",
				"schemaVersion": 42,
			},
		},
	}
	obj.SetName(dashboardUID)
	obj.SetAPIVersion(gvr.GroupVersion().String())
	obj.SetKind("Dashboard")

	_, err := client.Create(ctx, obj, metav1.CreateOptions{})
	require.NoError(t, err)

	// The createdBy annotation is set automatically by the apistore (prepare.go)
	// to the identity UID of the user who created the resource.
	createdByUID := helper.Org1.Admin.Identity.GetUID()

	// Search for dashboards filtered by createdBy
	cfg := dynamic.ConfigFor(helper.ClientConfig(helper.Org1.Admin))
	cfg.GroupVersion = &dashboardV0.GroupVersion
	restClient, err := k8srest.RESTClientFor(cfg)
	require.NoError(t, err)

	var statusCode int
	req := restClient.Get().AbsPath("apis", "dashboard.grafana.app", "v0alpha1", "namespaces", ns, "search").
		Param("limit", "1000").
		Param("type", "dashboard").
		Param("createdBy", createdByUID)

	res := req.Do(ctx).StatusCode(&statusCode)
	require.NoError(t, res.Error())
	require.Equal(t, http.StatusOK, statusCode)

	var sr dashboardV0.SearchResults
	raw, err := res.Raw()
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &sr))

	// Find our dashboard in the results
	var foundHit *dashboardV0.DashboardHit
	for i := range sr.Hits {
		if sr.Hits[i].Name == dashboardUID {
			foundHit = &sr.Hits[i]
			break
		}
	}
	require.NotNil(t, foundHit, "Dashboard should be found when filtering by createdBy")
	assert.Equal(t, "Dashboard created by admin", foundHit.Title)

	// Verify that searching with a non-matching createdBy returns no match for this dashboard
	req2 := restClient.Get().AbsPath("apis", "dashboard.grafana.app", "v0alpha1", "namespaces", ns, "search").
		Param("limit", "1000").
		Param("type", "dashboard").
		Param("createdBy", "user:nonexistent-uid")

	res2 := req2.Do(ctx).StatusCode(&statusCode)
	require.NoError(t, res2.Error())
	require.Equal(t, http.StatusOK, statusCode)

	var sr2 dashboardV0.SearchResults
	raw2, err := res2.Raw()
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw2, &sr2))

	// The dashboard should not appear with a different createdBy filter
	for _, hit := range sr2.Hits {
		assert.NotEqual(t, dashboardUID, hit.Name, "Dashboard should not be found when filtering by a different createdBy")
	}
}

func testIntegrationSearchPermissionFiltering(t *testing.T, configure func(*setting.Cfg)) {
	testutil.SkipIntegrationTestInShortMode(t)

	// Only run for Unified Storage modes that support search (Mode4+)
	modes := []rest.DualWriterMode{rest.Mode5}
	for _, mode := range modes {
		runSearchPermissionTest(t, mode, configure)
	}
}

func runSearchPermissionTest(t *testing.T, mode rest.DualWriterMode, configure func(*setting.Cfg)) {
	t.Run(fmt.Sprintf("search permission filtering with dual writer mode %d", mode), func(t *testing.T) {
		ctx := t.Context()

		helper := newDashboardEnvironment(t, apiserver.Options{
			Configure: func(cfg *setting.Cfg) {
				configure(cfg)
				cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
					"dashboards.dashboard.grafana.app": {DualWriterMode: mode},
					"folders.folder.grafana.app":       {DualWriterMode: mode},
				}
			},
		})

		// Create a folder via legacy API using Admin
		folderUID := "perm-test-folder"
		{
			cfg := dynamic.ConfigFor(helper.ClientConfig(helper.Org1.Admin))
			cfg.GroupVersion = &schema.GroupVersion{Group: "folder.grafana.app", Version: "v1beta1"}
			restClient, err := k8srest.RESTClientFor(cfg)
			require.NoError(t, err)

			var statusCode int
			body := fmt.Appendf(nil, `{"uid":"%s","title":"Permission Test Folder"}`, folderUID)
			result := restClient.Post().AbsPath("api", "folders").
				Body(body).
				SetHeader("Content-type", "application/json").
				Do(ctx).
				StatusCode(&statusCode)
			require.NoError(t, result.Error())
			require.Equal(t, int(http.StatusOK), statusCode)
		}

		// Set permissions: Viewer gets View, Editor gets Edit
		viewerID, err := identity.UserIdentifier(helper.Org1.Viewer.Identity.GetID())
		require.NoError(t, err)
		editorID, err := identity.UserIdentifier(helper.Org1.Editor.Identity.GetID())
		require.NoError(t, err)

		permissions := []ResourcePermissionSetting{
			{UserID: &viewerID, Level: ResourcePermissionLevelView},
			{UserID: &editorID, Level: ResourcePermissionLevelEdit},
		}
		setFolderPermissions(t, helper, helper.Org1.Admin, folderUID, permissions)

		// Helper to call search
		callSearch := func(user apiserver.User, params string) dashboardV0.SearchResults {
			ns := user.Identity.GetNamespace()
			cfg := dynamic.ConfigFor(helper.ClientConfig(user))
			cfg.GroupVersion = &schema.GroupVersion{Group: "dashboard.grafana.app", Version: "v0alpha1"}
			restClient, err := k8srest.RESTClientFor(cfg)
			require.NoError(t, err)

			var statusCode int
			req := restClient.Get().AbsPath("apis", "dashboard.grafana.app", "v0alpha1", "namespaces", ns, "search").
				Param("limit", "1000").
				Param("type", "folder") // Only search folders

			for kv := range strings.SplitSeq(params, "&") {
				if kv == "" {
					continue
				}
				parts := strings.SplitN(kv, "=", 2)
				if len(parts) == 2 {
					req = req.Param(parts[0], parts[1])
				}
			}
			res := req.Do(ctx).StatusCode(&statusCode)
			require.NoError(t, res.Error())
			require.Equal(t, int(http.StatusOK), statusCode)
			var sr dashboardV0.SearchResults
			raw, err := res.Raw()
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(raw, &sr))
			return sr
		}

		// 1. Viewer searching without permission parameter should find it (has View access)
		{
			res := callSearch(helper.Org1.Viewer, "")
			found := false
			for _, h := range res.Hits {
				if h.Name == folderUID { // Verify it's our folder
					found = true
					break
				}
			}
			require.True(t, found, "Viewer should find folder without permission parameter")
		}

		// 2. Viewer searching with permission=View should find it
		{
			res := callSearch(helper.Org1.Viewer, "permission=view")
			found := false
			for _, h := range res.Hits {
				if h.Name == folderUID { // Verify it's our folder
					found = true
					break
				}
			}
			require.True(t, found, "Viewer should find folder with permission=view")
		}

		// 3. Viewer searching with permission=Edit should NOT find it
		{
			res := callSearch(helper.Org1.Viewer, "permission=edit")
			found := false
			for _, h := range res.Hits {
				if h.Name == folderUID { // Verify it's our folder
					found = true
					break
				}
			}
			require.False(t, found, "Viewer should NOT find folder with permission=edit")
		}

		// 4. Editor searching with permission=Edit should find it
		{
			res := callSearch(helper.Org1.Editor, "permission=edit")
			found := false
			for _, h := range res.Hits {
				if h.Name == folderUID { // Verify it's our folder
					found = true
					break
				}
			}
			require.True(t, found, "Editor should find folder with permission=edit")
		}

		// 5. Editor searching with permission=View should find it (Edit permission includes View)
		{
			res := callSearch(helper.Org1.Editor, "permission=view")
			found := false
			for _, h := range res.Hits {
				if h.Name == folderUID { // Verify it's our folder
					found = true
					break
				}
			}
			require.True(t, found, "Editor should find folder with permission=view (Edit includes View)")
		}

		// 6. Editor searching without permission parameter should find it (has Edit access)
		{
			res := callSearch(helper.Org1.Editor, "")
			found := false
			for _, h := range res.Hits {
				if h.Name == folderUID { // Verify it's our folder
					found = true
					break
				}
			}
			require.True(t, found, "Editor should find folder without permission parameter")
		}

		// 7. Admin searching with permission=View should find it (Admin has full access)
		{
			res := callSearch(helper.Org1.Admin, "permission=view")
			found := false
			for _, h := range res.Hits {
				if h.Name == folderUID { // Verify it's our folder
					found = true
					break
				}
			}
			require.True(t, found, "Admin should find folder with permission=view")
		}

		// 8. Admin searching with permission=Edit should find it (Admin has full access)
		{
			res := callSearch(helper.Org1.Admin, "permission=edit")
			found := false
			for _, h := range res.Hits {
				if h.Name == folderUID { // Verify it's our folder
					found = true
					break
				}
			}
			require.True(t, found, "Admin should find folder with permission=edit")
		}

		// 9. Admin searching with permission=Admin should find it (Admin has full access)
		{
			res := callSearch(helper.Org1.Admin, "permission=admin")
			found := false
			for _, h := range res.Hits {
				if h.Name == folderUID { // Verify it's our folder
					found = true
					break
				}
			}
			require.True(t, found, "Admin should find folder with permission=admin")
		}

		// 10. Admin searching without permission parameter should find it (has Admin access)
		{
			res := callSearch(helper.Org1.Admin, "")
			found := false
			for _, h := range res.Hits {
				if h.Name == folderUID { // Verify it's our folder
					found = true
					break
				}
			}
			require.True(t, found, "Admin should find folder without permission parameter")
		}
	})
}

// Types and helpers for permission setting

type ResourcePermissionLevel int

const (
	ResourcePermissionLevelView  ResourcePermissionLevel = 1
	ResourcePermissionLevelEdit  ResourcePermissionLevel = 2
	ResourcePermissionLevelAdmin ResourcePermissionLevel = 4
)

type ResourcePermissionSetting struct {
	UserID *int64                  `json:"userId,omitempty"`
	TeamID *int64                  `json:"teamId,omitempty"`
	Role   *string                 `json:"role,omitempty"`
	Level  ResourcePermissionLevel `json:"permission"`
}

type permissionRequest struct {
	Items []ResourcePermissionSetting `json:"items"`
}

func setFolderPermissions(t *testing.T, helper *dashboardEnvironment, actingUser apiserver.User, folderUID string, permissions []ResourcePermissionSetting) {
	reqBody := permissionRequest{
		Items: permissions,
	}

	jsonBody, err := json.Marshal(reqBody)
	require.NoError(t, err, "Failed to marshal permissions to JSON")

	path := fmt.Sprintf("/api/folders/%s/permissions", folderUID)

	resp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
		User:   actingUser,
		Method: http.MethodPost,
		Path:   path,
		Body:   jsonBody,
	}, &struct{}{})

	require.Equal(t, http.StatusOK, resp.Response.StatusCode, "Failed to set permissions for folder %s", folderUID)
}

func TestIntegrationSearchCreatePermissionSharedWithMe(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	for _, enabled := range []bool{true, false} {
		t.Run(fmt.Sprintf("folderPickerCreatePermission=%t", enabled), func(t *testing.T) {
			opts := apiserver.Options{
				Configure: func(cfg *setting.Cfg) {
					cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
						"dashboards.dashboard.grafana.app": {DualWriterMode: rest.Mode5},
						"folders.folder.grafana.app":       {DualWriterMode: rest.Mode5},
					}
				},
			}
			if enabled {
				opts.FeatureFlags = []string{featuremgmt.FlagFolderPickerCreatePermission}
			}
			helper := newDashboardEnvironment(t, opts)

			createFolder := func(uid, parent string) {
				body, err := json.Marshal(map[string]string{"uid": uid, "title": uid, "parentUid": parent})
				require.NoError(t, err)
				resp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User: helper.Org1.Admin, Method: http.MethodPost, Path: "/api/folders", Body: body,
				}, &struct{}{})
				require.Equal(t, http.StatusOK, resp.Response.StatusCode)
			}
			createFolder("create-parent", "")
			createFolder("create-child", "create-parent")

			// Only dashboards:create on the child: no read on it, and no access to its parent.
			createOnly := helper.CreateUser(t, &user.CreateUserCommand{Login: "create-only", Password: "test-password", OrgID: helper.Org1.OrgID, DefaultOrgRole: string(org.RoleNone)})
			helper.SetPermissions(t, createOnly, []resourcepermissions.SetResourcePermissionCommand{{
				Actions:           []string{dashboards.ActionDashboardsCreate},
				Resource:          "folders",
				ResourceAttribute: "uid",
				ResourceID:        "create-child",
			}})

			path := fmt.Sprintf("/apis/dashboard.grafana.app/v0alpha1/namespaces/%s/search?type=folder&folder=sharedwithme&permission=create", createOnly.Identity.GetNamespace())
			resp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{User: createOnly, Method: http.MethodGet, Path: path}, &dashboardV0.SearchResults{})
			require.Equal(t, http.StatusOK, resp.Response.StatusCode)

			found := false
			for _, hit := range resp.Result.Hits {
				found = found || hit.Name == "create-child"
			}
			// With the toggle off, create falls back to edit, which this user does not have.
			assert.Equal(t, enabled, found)
		})
	}
}
