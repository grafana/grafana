package dashboards

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	k8srest "k8s.io/client-go/rest"
	"k8s.io/kube-openapi/pkg/spec3"

	dashboardV1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	searchV0 "github.com/grafana/grafana/pkg/apis/search/v0alpha1"
	"github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/tests/apiserver"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationSearchAPI(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	runWithDashboardFeatureToggle(t, featuremgmt.FlagAuthzUseLegacyCheck, testIntegrationSearchAPI)
}

func TestIntegrationSearchAndTrashIgnoreRemovedSettings(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	runWithDashboardFeatureToggle(t, featuremgmt.FlagAuthzUseLegacyCheck, testIntegrationSearchAndTrashIgnoreRemovedSettings)
}

// Covers the endpoint end to end: the envelope, paging, and which items a
// non-admin sees.
//
// It deliberately does not claim to cover the verb restatement (a search POST
// parses as a create, and the chain restates it as a list). Dashboards authorize
// through NewServiceAuthorizer, whose coarse gate checks token permissions and
// leaves user permissions to the per-item check, so a search succeeds here with
// or without the restatement. That rule is covered by unit tests on the chain.
func testIntegrationSearchAPI(t *testing.T, configure func(*setting.Cfg)) {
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

	gvr := schema.GroupVersionResource{
		Group:    dashboardV1.GROUP,
		Version:  dashboardV1.VERSION,
		Resource: "dashboards",
	}
	admin := helper.GetResourceClient(t, apiserver.ResourceClientArgs{User: helper.Org1.Admin, GVR: gvr})

	// The dashboards live in a folder the Viewer is granted View on. Without a
	// grant the search is still authorized, but every item is filtered out by
	// per-item authz, which would hide the thing this asserts.
	const folderUID = "searchapi-folder"
	createFolder(t, ctx, helper, folderUID, "Search API folder")
	viewerID, err := identity.UserIdentifier(helper.Org1.Viewer.Identity.GetID())
	require.NoError(t, err)
	setFolderPermissions(t, helper, helper.Org1.Admin, folderUID, []ResourcePermissionSetting{
		{UserID: &viewerID, Level: ResourcePermissionLevelView},
	})

	// Titles share a word so a text query matches the set, and differ so sorting
	// and paging are observable.
	titles := map[string]string{
		"searchapi-cpu":    "CPU saturation",
		"searchapi-memory": "Memory saturation",
		"searchapi-disk":   "Disk saturation",
	}
	for name, title := range titles {
		obj := &unstructured.Unstructured{Object: map[string]any{
			"spec": map[string]any{"title": title, "schemaVersion": 41},
		}}
		obj.SetName(name)
		obj.SetAPIVersion(gvr.GroupVersion().String())
		obj.SetKind("Dashboard")
		obj.SetAnnotations(map[string]string{utils.AnnoKeyFolder: folderUID})
		_, err := admin.Create(ctx, obj, metav1.CreateOptions{})
		require.NoError(t, err)
	}

	// One dashboard carries both tags and one only the first, so the difference
	// between "any of these tags" and "all of them" shows up in the results.
	tags := map[string][]any{
		"searchapi-tags-both": {"prod", "eu-west"},
		"searchapi-tags-prod": {"prod"},
	}
	for name, list := range tags {
		obj := &unstructured.Unstructured{Object: map[string]any{
			"spec": map[string]any{"title": name, "schemaVersion": 41, "tags": list},
		}}
		obj.SetName(name)
		obj.SetAPIVersion(gvr.GroupVersion().String())
		obj.SetKind("Dashboard")
		obj.SetAnnotations(map[string]string{utils.AnnoKeyFolder: folderUID})
		_, err := admin.Create(ctx, obj, metav1.CreateOptions{})
		require.NoError(t, err)
	}

	// Per-item authorization decides what a non-admin sees, so a viewer granted
	// View on the folder gets the dashboards in it.
	t.Run("a viewer sees what they were granted", func(t *testing.T) {
		results, code := search(t, ctx, helper, helper.Org1.Viewer, gvr, searchV0.SearchQuery{
			Where: &searchV0.WhereNode{
				Text: &searchV0.TextPredicate{Value: "saturation"},
			},
			Limit: 10,
		})
		require.Equal(t, http.StatusOK, code)
		assert.Subset(t, names(results), []string{"searchapi-cpu", "searchapi-memory", "searchapi-disk"})
	})

	t.Run("returns the search envelope", func(t *testing.T) {
		results, code := search(t, ctx, helper, helper.Org1.Admin, gvr, searchV0.SearchQuery{
			Where: &searchV0.WhereNode{
				Text: &searchV0.TextPredicate{Value: "saturation"},
			},
			Fields: []string{"title", "folder"},
			Limit:  10,
		})
		require.Equal(t, http.StatusOK, code)

		assert.Equal(t, searchV0.APIVERSION, results.APIVersion)
		assert.Equal(t, searchV0.KindSearchResults, results.Kind)
		require.NotEmpty(t, results.Items)

		item := results.Items[0]
		assert.Equal(t, gvr.Group, item.Resource.Group)
		assert.Equal(t, "dashboards", item.Resource.Resource)
		assert.Equal(t, "Dashboard", item.Resource.Kind)
		assert.NotEmpty(t, item.Resource.Name)

		// Ranked by a text query, so every item carries a score.
		require.NotNil(t, item.Score, "a text query should produce a score")

		require.NotNil(t, item.Fields)
		assert.Contains(t, item.Fields.Object, "title")

		assert.GreaterOrEqual(t, results.Metadata.TotalHits, int64(len(titles)))
		assert.Contains(t, []searchV0.TotalHitsRelation{"eq", "lte"}, results.Metadata.TotalHitsRelation)
	})

	t.Run("pages with the continue token", func(t *testing.T) {
		query := searchV0.SearchQuery{
			Where: &searchV0.WhereNode{
				Text: &searchV0.TextPredicate{Value: "saturation"},
			},
			Limit: 1,
		}

		seen := map[string]bool{}
		for page := 0; page < len(titles)+1; page++ {
			results, code := search(t, ctx, helper, helper.Org1.Admin, gvr, query)
			require.Equal(t, http.StatusOK, code)
			for _, n := range names(results) {
				require.False(t, seen[n], "%s returned on more than one page", n)
				seen[n] = true
			}
			if results.Metadata.Continue == "" {
				break
			}
			query.Continue = results.Metadata.Continue
		}

		// Every dashboard seen exactly once, and paging terminated rather than
		// offering a token forever.
		for name := range titles {
			assert.True(t, seen[name], "%s never appeared across pages", name)
		}
	})

	// Field validation failures come back as Invalid, which carries the offending
	// field, rather than a bare bad request.
	t.Run("rejects a field the kind does not declare", func(t *testing.T) {
		_, code := search(t, ctx, helper, helper.Org1.Admin, gvr, searchV0.SearchQuery{
			Sort:  []searchV0.SortField{{Field: "not-a-field"}},
			Limit: 10,
		})
		assert.Equal(t, http.StatusUnprocessableEntity, code)
	})

	// Folders declare no search fields of their own, so this exercises a kind that
	// has only the standard set.
	t.Run("searches folders too", func(t *testing.T) {
		folderGVR := schema.GroupVersionResource{
			Group:    "folder.grafana.app",
			Version:  "v1beta1",
			Resource: "folders",
		}
		results, code := search(t, ctx, helper, helper.Org1.Admin, folderGVR, searchV0.SearchQuery{
			Where: &searchV0.WhereNode{
				Text: &searchV0.TextPredicate{Value: "Search API folder"},
			},
			Fields: []string{"title"},
			Limit:  10,
		})
		require.Equal(t, http.StatusOK, code)
		require.NotEmpty(t, results.Items, "the folder created above should be found")

		item := results.Items[0]
		assert.Equal(t, "folder.grafana.app", item.Resource.Group)
		assert.Equal(t, "folders", item.Resource.Resource)
		assert.Equal(t, "Folder", item.Resource.Kind)
		assert.Equal(t, folderUID, item.Resource.Name)
	})

	// All is the only way to ask for every value in one leaf; In asks for any of
	// them, which is the mistake this operator exists to prevent.
	t.Run("All requires every value", func(t *testing.T) {
		all, code := search(t, ctx, helper, helper.Org1.Admin, gvr, searchV0.SearchQuery{
			Where: &searchV0.WhereNode{
				Filter: &searchV0.FilterPredicate{Field: "tags", Operator: "All", Values: []string{"prod", "eu-west"}},
			},
			Limit: 10,
		})
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, []string{"searchapi-tags-both"}, names(all))

		// One leaf per value inside an and is the older way to write the same thing,
		// and stays valid.
		perLeaf, code := search(t, ctx, helper, helper.Org1.Admin, gvr, searchV0.SearchQuery{
			Where: &searchV0.WhereNode{And: []searchV0.WhereNode{
				{Filter: &searchV0.FilterPredicate{Field: "tags", Operator: "In", Values: []string{"prod"}}},
				{Filter: &searchV0.FilterPredicate{Field: "tags", Operator: "In", Values: []string{"eu-west"}}},
			}},
			Limit: 10,
		})
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, names(all), names(perLeaf))

		anyValue, code := search(t, ctx, helper, helper.Org1.Admin, gvr, searchV0.SearchQuery{
			Where: &searchV0.WhereNode{
				Filter: &searchV0.FilterPredicate{Field: "tags", Operator: "In", Values: []string{"prod", "eu-west"}},
			},
			Limit: 10,
		})
		require.Equal(t, http.StatusOK, code)
		assert.ElementsMatch(t, []string{"searchapi-tags-both", "searchapi-tags-prod"}, names(anyValue))
	})

	t.Run("All with one value behaves like In", func(t *testing.T) {
		all, code := search(t, ctx, helper, helper.Org1.Admin, gvr, searchV0.SearchQuery{
			Where: &searchV0.WhereNode{
				Filter: &searchV0.FilterPredicate{Field: "tags", Operator: "All", Values: []string{"eu-west"}},
			},
			Limit: 10,
		})
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, []string{"searchapi-tags-both"}, names(all))
	})

	// A folder holds one value, so asking for two can never match. Rejecting it is
	// better than an empty result the caller cannot explain.
	t.Run("rejects All with several values on a field holding a single value", func(t *testing.T) {
		_, code := search(t, ctx, helper, helper.Org1.Admin, gvr, searchV0.SearchQuery{
			Where: &searchV0.WhereNode{
				Filter: &searchV0.FilterPredicate{Field: "folder", Operator: "All", Values: []string{folderUID, "other"}},
			},
			Limit: 10,
		})
		assert.Equal(t, http.StatusUnprocessableEntity, code)
	})

	// A regex leaf on a keyword field matches the way a Prometheus =~ matcher
	// does on the same values: whole-term and case-sensitive. It does not claim
	// full parity (empty-value and missing-field semantics differ).
	t.Run("regex matches whole-term and case-sensitive", func(t *testing.T) {
		eu, code := search(t, ctx, helper, helper.Org1.Admin, gvr, searchV0.SearchQuery{
			Where: &searchV0.WhereNode{
				Regex: &searchV0.RegexPredicate{Field: "tags", Pattern: "eu.*"},
			},
			Limit: 10,
		})
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, []string{"searchapi-tags-both"}, names(eu))

		prod, code := search(t, ctx, helper, helper.Org1.Admin, gvr, searchV0.SearchQuery{
			Where: &searchV0.WhereNode{
				Regex: &searchV0.RegexPredicate{Field: "tags", Pattern: "pro(d|dy)"},
			},
			Limit: 10,
		})
		require.Equal(t, http.StatusOK, code)
		assert.ElementsMatch(t, []string{"searchapi-tags-both", "searchapi-tags-prod"}, names(prod))

		// notregex also matches documents that have no such tag at all, so the
		// negation includes the tag-less dashboards, not just the mismatching one.
		notEu, code := search(t, ctx, helper, helper.Org1.Admin, gvr, searchV0.SearchQuery{
			Where: &searchV0.WhereNode{
				Regex: &searchV0.RegexPredicate{Field: "tags", Pattern: "eu.*", Negate: true},
			},
			Limit: 20,
		})
		require.Equal(t, http.StatusOK, code)
		assert.Contains(t, names(notEu), "searchapi-tags-prod")
		assert.NotContains(t, names(notEu), "searchapi-tags-both")
	})

	// The backend owns the regex subset and the case-preservation rule, and reports
	// a violation as a plain bad request, never a 500 and never an empty 200.
	t.Run("rejects a pattern the backend cannot honour", func(t *testing.T) {
		// Lazy quantifiers are outside the supported subset.
		_, code := search(t, ctx, helper, helper.Org1.Admin, gvr, searchV0.SearchQuery{
			Where: &searchV0.WhereNode{
				Regex: &searchV0.RegexPredicate{Field: "tags", Pattern: "prod.*?"},
			},
			Limit: 10,
		})
		assert.Equal(t, http.StatusBadRequest, code)

		// title is indexed lowercased, so a case-sensitive regex cannot be honoured.
		_, code = search(t, ctx, helper, helper.Org1.Admin, gvr, searchV0.SearchQuery{
			Where: &searchV0.WhereNode{
				Regex: &searchV0.RegexPredicate{Field: "title", Pattern: "CPU.*"},
			},
			Limit: 10,
		})
		assert.Equal(t, http.StatusBadRequest, code)
	})

	// A malformed body cannot be validated at all, so it is a bad request.
	t.Run("rejects an unknown top-level field", func(t *testing.T) {
		code := postRaw(t, ctx, helper, helper.Org1.Admin, gvr,
			[]byte(`{"apiVersion":"`+searchV0.APIVERSION+`","kind":"`+searchV0.KindSearchQuery+`","nope":1}`))
		assert.Equal(t, http.StatusBadRequest, code)
	})
}

func testIntegrationSearchAndTrashIgnoreRemovedSettings(t *testing.T, configure func(*setting.Cfg)) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := newDashboardEnvironment(t, apiserver.Options{
		Configure: func(cfg *setting.Cfg) {
			configure(cfg)
			section := cfg.Raw.Section("grafana-apiserver")
			section.Key("enable_search_api").SetValue("false")
			section.Key("enable_trash_api").SetValue("false")
		},
	})

	for _, tc := range []struct {
		groupVersion string
		resource     string
		trash        bool
	}{
		{dashboardV1.GROUP + "/" + dashboardV1.VERSION, "dashboards", true},
		{"folder.grafana.app/v1beta1", "folders", false},
	} {
		t.Run(tc.resource, func(t *testing.T) {
			rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
				User: helper.Org1.Admin,
				Path: "/openapi/v3/apis/" + tc.groupVersion,
			}, &spec3.OpenAPI{})
			require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
			require.NotNil(t, rsp.Result)
			root := "/apis/" + tc.groupVersion + "/namespaces/{namespace}/" + tc.resource
			require.Contains(t, rsp.Result.Paths.Paths, root+"/search")
			if !tc.trash {
				require.NotContains(t, rsp.Result.Paths.Paths, root+"/trash")
				return
			}
			require.Contains(t, rsp.Result.Paths.Paths, root+"/trash")

			// A malformed query checks that the handlers are mounted without depending on an index build.
			for _, endpoint := range []string{"search", "trash"} {
				response := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User:   helper.Org1.Admin,
					Method: http.MethodPost,
					Path:   "/apis/" + tc.groupVersion + "/namespaces/" + helper.Org1.Admin.Identity.GetNamespace() + "/" + tc.resource + "/" + endpoint,
					Body:   []byte("{"),
				}, &metav1.Status{})
				require.Equal(t, http.StatusBadRequest, response.Response.StatusCode, "%s: %s", endpoint, string(response.Body))
			}
		})
	}
}

// search posts a SearchQuery to the kind's search endpoint as user, returning the
// decoded envelope and the HTTP status. The status is returned rather than
// asserted so error cases can be checked too.
func search(
	t *testing.T,
	ctx context.Context,
	helper *dashboardEnvironment,
	user apiserver.User,
	gvr schema.GroupVersionResource,
	query searchV0.SearchQuery,
) (searchV0.SearchResults, int) {
	t.Helper()

	query.APIVersion = searchV0.APIVERSION
	query.Kind = searchV0.KindSearchQuery
	body, err := json.Marshal(query)
	require.NoError(t, err)

	cfg := dynamic.ConfigFor(helper.ClientConfig(user))
	cfg.GroupVersion = &schema.GroupVersion{Group: gvr.Group, Version: gvr.Version}
	restClient, err := k8srest.RESTClientFor(cfg)
	require.NoError(t, err)

	var code int
	res := restClient.Post().
		AbsPath("apis", gvr.Group, gvr.Version, "namespaces", user.Identity.GetNamespace(), gvr.Resource, "search").
		Body(body).
		SetHeader("Content-type", "application/json").
		Do(ctx).
		StatusCode(&code)

	raw, rawErr := res.Raw()
	if code != http.StatusOK {
		return searchV0.SearchResults{}, code
	}
	require.NoError(t, rawErr, "body: %s", string(raw))

	var results searchV0.SearchResults
	require.NoError(t, json.Unmarshal(raw, &results), "body: %s", string(raw))
	return results, code
}

func names(results searchV0.SearchResults) []string {
	out := make([]string, 0, len(results.Items))
	for _, item := range results.Items {
		out = append(out, item.Resource.Name)
	}
	return out
}

// createFolder makes a folder through the legacy endpoint, which is what the
// other tests here use and what the permission endpoint expects to exist.
func createFolder(t *testing.T, ctx context.Context, helper *dashboardEnvironment, uid, title string) {
	t.Helper()
	cfg := dynamic.ConfigFor(helper.ClientConfig(helper.Org1.Admin))
	cfg.GroupVersion = &schema.GroupVersion{Group: "folder.grafana.app", Version: "v1beta1"}
	restClient, err := k8srest.RESTClientFor(cfg)
	require.NoError(t, err)

	var code int
	res := restClient.Post().AbsPath("api", "folders").
		Body(fmt.Appendf(nil, `{"uid":%q,"title":%q}`, uid, title)).
		SetHeader("Content-type", "application/json").
		Do(ctx).
		StatusCode(&code)
	require.NoError(t, res.Error())
	require.Equal(t, http.StatusOK, code)
}

// postRaw sends a body the typed helper could not produce, for cases where the
// point is that the request never decodes.
func postRaw(t *testing.T, ctx context.Context, helper *dashboardEnvironment, user apiserver.User, gvr schema.GroupVersionResource, body []byte) int {
	t.Helper()
	cfg := dynamic.ConfigFor(helper.ClientConfig(user))
	cfg.GroupVersion = &schema.GroupVersion{Group: gvr.Group, Version: gvr.Version}
	restClient, err := k8srest.RESTClientFor(cfg)
	require.NoError(t, err)

	var code int
	restClient.Post().
		AbsPath("apis", gvr.Group, gvr.Version, "namespaces", user.Identity.GetNamespace(), gvr.Resource, "search").
		Body(body).
		SetHeader("Content-type", "application/json").
		Do(ctx).
		StatusCode(&code)
	return code
}
