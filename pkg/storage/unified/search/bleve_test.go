package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/index/scorch"
	blevesearch "github.com/blevesearch/bleve/v2/search"
	"github.com/blevesearch/bleve/v2/search/query"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	bolterrors "go.etcd.io/bbolt/errors"
	"go.uber.org/goleak"
	"google.golang.org/protobuf/encoding/protojson"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/selection"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/app"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/infra/log"
	authzextv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
	foldermodel "github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/builders"
)

// This verifies that we close all indexes properly and shutdown all background goroutines from our tests.
// (Except for goroutines running specific functions. If possible we should fix this, esp. our own updateIndexSizeMetric.)
func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m,
		goleak.IgnoreTopFunction("github.com/open-feature/go-sdk/openfeature.(*eventExecutor).startEventListener.func1.1"),
		goleak.IgnoreTopFunction("github.com/patrickmn/go-cache.(*janitor).Run"),                   // KV storage cache stops via GC finalizer, not an explicit close.
		goleak.IgnoreTopFunction("github.com/blevesearch/bleve_index_api.AnalysisWorker"),          // These don't stop when index is closed.
		goleak.IgnoreTopFunction("github.com/hashicorp/golang-lru/v2/expirable.NewLRU[...].func1"), // Search-server expirable LRU cleanup goroutine.
		goleak.IgnoreAnyFunction("net/http.(*http2clientConnReadLoop).run"),                        // HTTP/2 keep-alive from cloud provider SDKs in integration tests.
	)
}

func assertSearchResultsSnapshot(t *testing.T, path string, response *resourcepb.ResourceSearchResponse) {
	t.Helper()

	actual, err := (protojson.MarshalOptions{Indent: "  ", UseProtoNames: true}).Marshal(&resourcepb.ResourceSearchResponse{
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		Fields:       response.Fields,
		Rows:         response.Rows,
	})
	require.NoError(t, err)

	expected, err := os.ReadFile(path) //nolint:gosec // Test snapshots use repository paths.
	if err == nil && assert.JSONEq(t, string(expected), string(actual)) {
		return
	}

	require.NoError(t, os.WriteFile(path, actual, 0o600)) //nolint:gosec // Test snapshots are not executable.
	t.Fatalf("updated search result snapshot: %s", path)
}

func TestBleveBackend(t *testing.T) {
	tmpdir, err := os.MkdirTemp("", "grafana-bleve-test")
	require.NoError(t, err)

	// Register the dashboard provider so the static fields.* mapping is built
	// from declared fields, as in production; without it custom fields drop.
	backend, err := NewBleveBackend(BleveOptions{
		Root:          tmpdir,
		FileThreshold: 5, // with more than 5 items we create a file on disk
		SearchFields: resource.NewSearchFieldsRegistry(nil, nil, map[resource.LowerGroupResource]resource.SearchFieldsProvider{
			resource.NewLowerGroupResource("dashboard.grafana.app", "dashboards"): DashboardSearchFieldsProviderForTest(),
		}),
	}, nil)
	require.NoError(t, err)
	t.Cleanup(backend.Stop)

	testBleveBackend(t, backend)
}

func TestBleveSearchRootFolderExpansion(t *testing.T) {
	tmpdir, err := os.MkdirTemp("", "grafana-bleve-test")
	require.NoError(t, err)

	// Register the dashboard provider so the index is built from declared
	// fields, as in production.
	backend, err := NewBleveBackend(BleveOptions{
		Root:          tmpdir,
		FileThreshold: 5,
		SearchFields: resource.NewSearchFieldsRegistry(nil, nil, map[resource.LowerGroupResource]resource.SearchFieldsProvider{
			resource.NewLowerGroupResource("dashboard.grafana.app", "dashboards"): DashboardSearchFieldsProviderForTest(),
		}),
	}, nil)
	require.NoError(t, err)
	t.Cleanup(backend.Stop)

	key := &resourcepb.ResourceKey{
		Namespace: "default",
		Group:     "dashboard.grafana.app",
		Resource:  "dashboards",
	}
	ctx := identity.WithRequester(context.Background(), &user.SignedInUser{Namespace: "ns"})

	// Index three dashboards: one at the root using the legacy empty sentinel,
	// one at the root using the canonical "general" sentinel, and one nested.
	doc := func(name, folder string) *resource.BulkIndexItem {
		return &resource.BulkIndexItem{
			Action: resource.ActionIndex,
			Doc: &resource.IndexableDocument{
				RV:     1,
				Name:   name,
				Key:    &resourcepb.ResourceKey{Name: name, Namespace: "ns", Group: key.Group, Resource: key.Resource},
				Title:  name,
				Folder: folder,
				Fields: map[string]any{},
			},
		}
	}
	index, err := backend.BuildIndex(ctx, resource.NamespacedResource{
		Namespace: key.Namespace,
		Group:     key.Group,
		Resource:  key.Resource,
	}, 3, "test", func(index resource.ResourceIndex) (int64, error) {
		if err := index.BulkIndex(&resource.BulkIndexRequest{
			Items: []*resource.BulkIndexItem{
				doc("legacy-root", ""),
				doc("general-root", foldermodel.GeneralFolderUID),
				doc("nested", "other"),
			},
		}); err != nil {
			return 0, err
		}
		return 1, nil
	}, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)

	searchFolder := func(operator string, values ...string) []string {
		rsp, err := index.Search(ctx, NewStubAccessClient(map[string]bool{"dashboards": true}), &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{
				Key: key,
				Fields: []*resourcepb.Requirement{{
					Key:      resource.SEARCH_FIELD_FOLDER,
					Operator: operator,
					Values:   values,
				}},
			},
			Limit: 100000,
		}, nil, nil)
		require.NoError(t, err)
		names := make([]string, 0, len(rsp.Rows))
		for _, row := range rsp.Rows {
			names = append(names, row.Key.Name)
		}
		return names
	}

	t.Run("querying the canonical root matches both root sentinels", func(t *testing.T) {
		names := searchFolder(string(selection.Equals), foldermodel.GeneralFolderUID)
		require.ElementsMatch(t, []string{"legacy-root", "general-root"}, names)
	})

	t.Run("querying the legacy root matches both root sentinels", func(t *testing.T) {
		names := searchFolder(string(selection.Equals), "")
		require.ElementsMatch(t, []string{"legacy-root", "general-root"}, names)
	})

	t.Run("a non-root folder is not expanded", func(t *testing.T) {
		names := searchFolder(string(selection.Equals), "other")
		require.ElementsMatch(t, []string{"nested"}, names)
	})

	t.Run("root is expanded inside an in-list alongside other folders", func(t *testing.T) {
		names := searchFolder(string(selection.In), "other", foldermodel.GeneralFolderUID)
		require.ElementsMatch(t, []string{"legacy-root", "general-root", "nested"}, names)
	})
}

func testBleveBackend(t *testing.T, backend *bleveBackend) {
	dashboardskey := &resourcepb.ResourceKey{
		Namespace: "default",
		Group:     "dashboard.grafana.app",
		Resource:  "dashboards",
	}
	folderKey := &resourcepb.ResourceKey{
		Namespace: dashboardskey.Namespace,
		Group:     "folder.grafana.app",
		Resource:  "folders",
	}

	rv := int64(10)
	ctx := identity.WithRequester(context.Background(), &user.SignedInUser{Namespace: "ns"})
	var dashboardsIndex resource.ResourceIndex
	var foldersIndex resource.ResourceIndex

	t.Run("build dashboards", func(t *testing.T) {
		key := dashboardskey

		index, err := backend.BuildIndex(ctx, resource.NamespacedResource{
			Namespace: key.Namespace,
			Group:     key.Group,
			Resource:  key.Resource,
		}, 2, "test", func(index resource.ResourceIndex) (int64, error) {
			err := index.BulkIndex(&resource.BulkIndexRequest{
				Items: []*resource.BulkIndexItem{
					{
						Action: resource.ActionIndex,
						Doc: &resource.IndexableDocument{
							RV:   1,
							Name: "aaa",
							Key: &resourcepb.ResourceKey{
								Name:      "aaa",
								Namespace: "ns",
								Group:     "dashboard.grafana.app",
								Resource:  "dashboards",
							},
							Title:  "aaa (dash)",
							Folder: "xxx",
							Fields: map[string]any{
								builders.DASHBOARD_PANEL_TYPES:       []string{"timeseries", "table"},
								builders.DASHBOARD_ERRORS_TODAY:      25,
								builders.DASHBOARD_VIEWS_LAST_1_DAYS: 50,
							},
							Labels: map[string]string{
								utils.LabelKeyDeprecatedInternalID: "10", // nolint:staticcheck
							},
							Tags:            []string{"aa", "bb"},
							OwnerReferences: []string{"iam.grafana.app/Team/engineering"},
							Manager: &utils.ManagerProperties{
								Kind:     utils.ManagerKindRepo,
								Identity: "repo-1",
							},
							Source: &utils.SourceProperties{
								Path:            "path/to/aaa.json",
								Checksum:        "xyz",
								TimestampMillis: 1609462800000, // 2021
							},
						},
					},
					{
						Action: resource.ActionIndex,
						Doc: &resource.IndexableDocument{
							RV:   2,
							Name: "bbb",
							Key: &resourcepb.ResourceKey{
								Name:      "bbb",
								Namespace: "ns",
								Group:     "dashboard.grafana.app",
								Resource:  "dashboards",
							},
							Title:  "bbb (dash)",
							Folder: "xxx",
							Fields: map[string]any{
								builders.DASHBOARD_PANEL_TYPES:       []string{"timeseries"},
								builders.DASHBOARD_ERRORS_TODAY:      40,
								builders.DASHBOARD_VIEWS_LAST_1_DAYS: 100,
							},
							Tags: []string{"aa"},
							Labels: map[string]string{
								"region":                           "east",
								utils.LabelKeyDeprecatedInternalID: "11", // nolint:staticcheck
							},
							OwnerReferences: []string{"iam.grafana.app/Team/marketing", "iam.grafana.app/User/admin"},
							Manager: &utils.ManagerProperties{
								Kind:     utils.ManagerKindRepo,
								Identity: "repo-1",
							},
							Source: &utils.SourceProperties{
								Path:            "path/to/bbb.json",
								Checksum:        "hijk",
								TimestampMillis: 1640998800000, // 2022
							},
						},
					},
					{
						Action: resource.ActionIndex,
						Doc: &resource.IndexableDocument{
							RV: 3,
							Key: &resourcepb.ResourceKey{
								Name:      "ccc",
								Namespace: "ns",
								Group:     "dashboard.grafana.app",
								Resource:  "dashboards",
							},
							Name:   "ccc",
							Title:  "ccc (dash)",
							Folder: "zzz",
							Manager: &utils.ManagerProperties{
								Kind:     utils.ManagerKindRepo,
								Identity: "repo2",
							},
							Source: &utils.SourceProperties{
								Path: "path/in/repo2.yaml",
							},
							Fields: map[string]any{},
							Tags:   []string{"aa"},
							Labels: map[string]string{
								"region": "west",
							},
						},
					},
				},
			})
			if err != nil {
				return 0, err
			}
			return rv, nil
		}, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
		require.NoError(t, err)
		require.NotNil(t, index)
		dashboardsIndex = index

		rsp, err := index.Search(ctx, NewStubAccessClient(map[string]bool{"dashboards": true}), &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{
				Key: key,
			},
			Limit:        100000,
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
			SortBy: []*resourcepb.ResourceSearchRequest_Sort{
				{Field: resource.SEARCH_FIELD_TITLE, Desc: true}, // ccc,bbb,aaa
			},
			Facet: map[string]*resourcepb.ResourceSearchRequest_Facet{
				"tags": {
					Field: "tags",
					Limit: 100,
				},
			},
		}, nil, nil)
		require.NoError(t, err)
		require.NotNil(t, rsp.Facet)

		assertSearchResultsSnapshot(t, filepath.Join("testdata", "manual-dashboard.json"), rsp)

		// Get the tags facets
		facet, ok := rsp.Facet["tags"]
		require.True(t, ok)
		disp, err := json.MarshalIndent(facet, "", "  ")
		require.NoError(t, err)
		//fmt.Printf("%s\n", disp)
		require.JSONEq(t, `{
			"field": "tags",
			"total": 4,
			"terms": [
				{
					"term": "aa",
					"count": 3
				},
				{
					"term": "bb",
					"count": 1
				}
			]
		}`, string(disp))

		count, _ := index.DocCount(ctx, "", nil)
		assert.Equal(t, int64(3), count)

		count, _ = index.DocCount(ctx, "zzz", nil)
		assert.Equal(t, int64(1), count)

		rsp, err = index.Search(ctx, NewStubAccessClient(map[string]bool{"dashboards": true}), &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{
				Key: key,
				Labels: []*resourcepb.Requirement{{
					Key:      utils.LabelKeyDeprecatedInternalID, // nolint:staticcheck
					Operator: "in",
					Values:   []string{"10", "11"},
				}},
			},
			Limit: 100000,
		}, nil, nil)
		require.NoError(t, err)
		require.Equal(t, int64(2), rsp.TotalHits)
		require.Equal(t, []string{"aaa", "bbb"}, []string{
			rsp.Rows[0].Key.Name,
			rsp.Rows[1].Key.Name,
		})

		// search by owner reference
		rsp, err = index.Search(ctx, NewStubAccessClient(map[string]bool{"dashboards": true}), &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{
				Key: key,
				Fields: []*resourcepb.Requirement{{
					Key:      resource.SEARCH_FIELD_OWNER_REFERENCES,
					Operator: "=",
					Values:   []string{"iam.grafana.app/Team/engineering"},
				}},
			},
			Limit: 100000,
		}, nil, nil)
		require.NoError(t, err)
		require.Equal(t, int64(1), rsp.TotalHits)
		require.Equal(t, "aaa", rsp.Rows[0].Key.Name)

		rsp, err = index.Search(ctx, NewStubAccessClient(map[string]bool{"dashboards": true}), &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{
				Key: key,
				Fields: []*resourcepb.Requirement{{
					Key:      resource.SEARCH_FIELD_OWNER_REFERENCES,
					Operator: "=",
					Values:   []string{"iam.grafana.app/Team/marketing"},
				}},
			},
			Limit: 100000,
		}, nil, nil)
		require.NoError(t, err)
		require.Equal(t, int64(1), rsp.TotalHits)
		require.Equal(t, "bbb", rsp.Rows[0].Key.Name)

		// search by owner reference - multiple values with Equals (AND)
		rsp, err = index.Search(ctx, NewStubAccessClient(map[string]bool{"dashboards": true}), &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{
				Key: key,
				Fields: []*resourcepb.Requirement{{
					Key:      resource.SEARCH_FIELD_OWNER_REFERENCES,
					Operator: "=",
					Values:   []string{"iam.grafana.app/Team/marketing", "iam.grafana.app/User/admin"},
				}},
			},
			Limit: 100000,
		}, nil, nil)
		require.NoError(t, err)
		require.Equal(t, int64(1), rsp.TotalHits)
		require.Equal(t, "bbb", rsp.Rows[0].Key.Name)

		// search by owner reference - multiple values (OR)
		rsp, err = index.Search(ctx, NewStubAccessClient(map[string]bool{"dashboards": true}), &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{
				Key: key,
				Fields: []*resourcepb.Requirement{{
					Key:      resource.SEARCH_FIELD_OWNER_REFERENCES,
					Operator: "in",
					Values:   []string{"iam.grafana.app/Team/engineering", "iam.grafana.app/User/admin"},
				}},
			},
			Limit: 100000,
		}, nil, nil)
		require.NoError(t, err)
		require.Equal(t, int64(2), rsp.TotalHits)
		names := []string{rsp.Rows[0].Key.Name, rsp.Rows[1].Key.Name}
		assert.Contains(t, names, "aaa")
		assert.Contains(t, names, "bbb")

		// can get sprinkles fields and sort by them
		rsp, err = index.Search(ctx, NewStubAccessClient(map[string]bool{"dashboards": true}), &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{
				Key: key,
			},
			Limit:        100000,
			Fields:       []string{builders.DASHBOARD_ERRORS_TODAY, builders.DASHBOARD_VIEWS_LAST_1_DAYS},
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
			SortBy: []*resourcepb.ResourceSearchRequest_Sort{
				{Field: "fields." + builders.DASHBOARD_VIEWS_LAST_1_DAYS, Desc: true},
			},
		}, nil, nil)
		require.NoError(t, err)
		require.Equal(t, 2, len(rsp.Fields))
		require.Equal(t, builders.DASHBOARD_ERRORS_TODAY, rsp.Fields[0].Name)
		require.Equal(t, builders.DASHBOARD_VIEWS_LAST_1_DAYS, rsp.Fields[1].Name)
		// sorted descending so should start with highest dashboard_views_last_1_days (100)
		values, err := resource.DecodeSearchValues(rsp.Fields, rsp.Rows[0])
		require.NoError(t, err)
		require.Equal(t, int64(100), values[builders.DASHBOARD_VIEWS_LAST_1_DAYS])

		// check auth will exclude results we don't have access to
		rsp, err = index.Search(ctx, NewStubAccessClient(map[string]bool{"dashboards": false}), &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{
				Key: key,
			},
			Limit:        100000,
			Fields:       []string{builders.DASHBOARD_ERRORS_TODAY, builders.DASHBOARD_VIEWS_LAST_1_DAYS},
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
			SortBy: []*resourcepb.ResourceSearchRequest_Sort{
				{Field: "fields." + builders.DASHBOARD_VIEWS_LAST_1_DAYS, Desc: true},
			},
		}, nil, nil)
		require.NoError(t, err)
		require.Equal(t, 0, len(rsp.Rows))

		// Now look for repositories
		found, err := index.ListManagedObjects(ctx, &resourcepb.ListManagedObjectsRequest{
			Kind: "repo",
			Id:   "repo-1",
		}, nil)
		require.NoError(t, err)
		jj, err := json.MarshalIndent(found, "", "  ")
		require.NoError(t, err)
		fmt.Printf("%s\n", string(jj))
		// NOTE "hash" -> "checksum" requires changing the protobuf
		require.JSONEq(t, `{
			"items": [
				{
					"object": {
						"namespace": "ns",
						"group": "dashboard.grafana.app",
						"resource": "dashboards",
						"name": "aaa"
					},
					"path": "path/to/aaa.json",
					"hash": "xyz",
					"time": 1609462800000,
					"title": "aaa (dash)",
					"folder": "xxx"
				},
				{
					"object": {
						"namespace": "ns",
						"group": "dashboard.grafana.app",
						"resource": "dashboards",
						"name": "bbb"
					},
					"path": "path/to/bbb.json",
					"hash": "hijk",
					"time": 1640998800000,
					"title": "bbb (dash)",
					"folder": "xxx"
				}
			]
		}`, string(jj))

		counts, err := index.CountManagedObjects(ctx, nil)
		require.NoError(t, err)
		jj, err = json.MarshalIndent(counts, "", "  ")
		require.NoError(t, err)
		fmt.Printf("%s\n", string(jj))
		require.JSONEq(t, `[
			{
				"kind": "repo",
				"id": "repo-1",
				"group": "dashboard.grafana.app",
				"resource": "dashboards",
				"count": 2
			},
			{
				"kind": "repo",
				"id": "repo2",
				"group": "dashboard.grafana.app",
				"resource": "dashboards",
				"count": 1
			}
		]`, string(jj))
	})

	t.Run("build folders", func(t *testing.T) {
		key := folderKey

		index, err := backend.BuildIndex(ctx, resource.NamespacedResource{
			Namespace: key.Namespace,
			Group:     key.Group,
			Resource:  key.Resource,
		}, 2, "test", func(index resource.ResourceIndex) (int64, error) {
			err := index.BulkIndex(&resource.BulkIndexRequest{
				Items: []*resource.BulkIndexItem{
					{
						Action: resource.ActionIndex,
						Doc: &resource.IndexableDocument{
							RV:   1,
							Name: "zzz",
							Key: &resourcepb.ResourceKey{
								Name:      "zzz",
								Namespace: "ns",
								Group:     "folder.grafana.app",
								Resource:  "folders",
							},
							Title: "zzz (folder)",
							Manager: &utils.ManagerProperties{
								Kind:     utils.ManagerKindRepo,
								Identity: "repo-1",
							},
							Source: &utils.SourceProperties{
								Path:            "path/to/folder.json",
								Checksum:        "xxxx",
								TimestampMillis: 300,
							},
							Labels: map[string]string{
								utils.LabelKeyDeprecatedInternalID: "123",
							},
						},
					},
					{
						Action: resource.ActionIndex,
						Doc: &resource.IndexableDocument{
							RV:   2,
							Name: "yyy",
							Key: &resourcepb.ResourceKey{
								Name:      "yyy",
								Namespace: "ns",
								Group:     "folder.grafana.app",
								Resource:  "folders",
							},
							Title: "yyy (folder)",
							Labels: map[string]string{
								"region":                           "west",
								utils.LabelKeyDeprecatedInternalID: "321",
							},
						},
					},
				},
			})
			if err != nil {
				return 0, err
			}
			return rv, nil
		}, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
		require.NoError(t, err)
		require.NotNil(t, index)
		foldersIndex = index

		rsp, err := index.Search(ctx, NewStubAccessClient(map[string]bool{"folders": true}), &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{
				Key: key,
			},
			Limit:        100000,
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		}, nil, nil)
		require.NoError(t, err)
		require.Nil(t, rsp.Facet)

		assertSearchResultsSnapshot(t, filepath.Join("testdata", "manual-folder.json"), rsp)
	})

	t.Run("folder NotIn field filter excludes matching names", func(t *testing.T) {
		require.NotNil(t, foldersIndex)
		key := folderKey

		// NotIn should exclude the named folder from results
		rsp, err := foldersIndex.Search(ctx, NewStubAccessClient(map[string]bool{"folders": true}), &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{
				Key: key,
				Fields: []*resourcepb.Requirement{{
					Key:      resource.SEARCH_FIELD_NAME,
					Operator: string(selection.NotIn),
					Values:   []string{"zzz"},
				}},
			},
			Limit: 100000,
		}, nil, nil)
		require.NoError(t, err)
		require.Equal(t, int64(1), rsp.TotalHits)
		require.Equal(t, "yyy", rsp.Rows[0].Key.Name)
	})

	t.Run("folder In and NotIn on same field compose correctly", func(t *testing.T) {
		require.NotNil(t, foldersIndex)
		key := folderKey

		// In selects both folders, NotIn excludes one — should return only the non-excluded one.
		// This is the exact query pattern used by GetChildren to exclude the k6 folder
		// while also filtering by allowed folder UIDs.
		rsp, err := foldersIndex.Search(ctx, NewStubAccessClient(map[string]bool{"folders": true}), &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{
				Key: key,
				Fields: []*resourcepb.Requirement{
					{
						Key:      resource.SEARCH_FIELD_NAME,
						Operator: string(selection.In),
						Values:   []string{"zzz", "yyy"},
					},
					{
						Key:      resource.SEARCH_FIELD_NAME,
						Operator: string(selection.NotIn),
						Values:   []string{"zzz"},
					},
				},
			},
			Limit: 100000,
		}, nil, nil)
		require.NoError(t, err)
		require.Equal(t, int64(1), rsp.TotalHits)
		require.Equal(t, "yyy", rsp.Rows[0].Key.Name)
	})

	t.Run("simple federation", func(t *testing.T) {
		// The other tests must run first to build the indexes
		require.NotNil(t, dashboardsIndex)
		require.NotNil(t, foldersIndex)

		// Use a federated query to get both results together, sorted by title
		rsp, err := dashboardsIndex.Search(ctx, NewStubAccessClient(map[string]bool{"dashboards": true, "folders": true}), &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{
				Key: dashboardskey,
			},
			Fields: []string{
				"title", "_id",
			},
			Federated: []*resourcepb.ResourceKey{
				folderKey, // This will join in the
			},
			Limit:        100000,
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
			SortBy: []*resourcepb.ResourceSearchRequest_Sort{
				{Field: "title", Desc: false},
			},
			Facet: map[string]*resourcepb.ResourceSearchRequest_Facet{
				"tags": {
					Field: resource.SEARCH_FIELD_TAGS,
					Limit: 100,
				},
			},
		}, &resource.SearchIndexes{Federated: []resource.ResourceIndex{foldersIndex}}, nil) // << note the folder index matches the federation request
		require.NoError(t, err)
		require.NotNil(t, rsp.Facet)

		// Sorted across two indexes
		sorted := make([]string, 0, len(rsp.Rows))
		for _, row := range rsp.Rows {
			values, err := resource.DecodeSearchValues(rsp.Fields, row)
			require.NoError(t, err)
			sorted = append(sorted, values[resource.SEARCH_FIELD_TITLE].(string))
		}
		require.Equal(t, []string{
			"aaa (dash)",
			"bbb (dash)",
			"ccc (dash)",
			"yyy (folder)",
			"zzz (folder)",
		}, sorted)

		assertSearchResultsSnapshot(t, filepath.Join("testdata", "manual-federated.json"), rsp)

		facet, ok := rsp.Facet["tags"]
		require.True(t, ok)
		disp, err := json.MarshalIndent(facet, "", "  ")
		require.NoError(t, err)
		require.JSONEq(t, `{
			"field": "tags",
			"total": 4,
			"missing": 2,
			"terms": [
				{
					"term": "aa",
					"count": 3
				},
				{
					"term": "bb",
					"count": 1
				}
			]
		}`, string(disp))

		// now only when we have permissions to see dashboards
		rsp, err = dashboardsIndex.Search(ctx, NewStubAccessClient(map[string]bool{"dashboards": true, "folders": false}), &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{
				Key: dashboardskey,
			},
			Fields: []string{
				"title", "_id",
			},
			Federated: []*resourcepb.ResourceKey{
				folderKey, // This will join in the
			},
			Limit:        100000,
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
			SortBy: []*resourcepb.ResourceSearchRequest_Sort{
				{Field: "title", Desc: false},
			},
			Facet: map[string]*resourcepb.ResourceSearchRequest_Facet{
				"tags": {
					Field: resource.SEARCH_FIELD_TAGS,
					Limit: 100,
				},
			},
		}, &resource.SearchIndexes{Federated: []resource.ResourceIndex{foldersIndex}}, nil) // << note the folder index matches the federation request

		require.NoError(t, err)
		require.Equal(t, 3, len(rsp.Rows))
		require.Equal(t, "dashboards", rsp.Rows[0].Key.Resource)
		require.Equal(t, "dashboards", rsp.Rows[1].Key.Resource)
		require.Equal(t, "dashboards", rsp.Rows[2].Key.Resource)

		// now only when we have permissions to see folders
		rsp, err = dashboardsIndex.Search(ctx, NewStubAccessClient(map[string]bool{"dashboards": false, "folders": true}), &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{
				Key: dashboardskey,
			},
			Fields: []string{
				"title", "_id",
			},
			Federated: []*resourcepb.ResourceKey{
				folderKey, // This will join in the
			},
			Limit:        100000,
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
			SortBy: []*resourcepb.ResourceSearchRequest_Sort{
				{Field: "title", Desc: false},
			},
			Facet: map[string]*resourcepb.ResourceSearchRequest_Facet{
				"tags": {
					Field: resource.SEARCH_FIELD_TAGS,
					Limit: 100,
				},
			},
		}, &resource.SearchIndexes{Federated: []resource.ResourceIndex{foldersIndex}}, nil) // << note the folder index matches the federation request

		require.NoError(t, err)
		require.Equal(t, 2, len(rsp.Rows))
		require.Equal(t, "folders", rsp.Rows[0].Key.Resource)
		require.Equal(t, "folders", rsp.Rows[1].Key.Resource)

		// now when we have permissions to see nothing
		rsp, err = dashboardsIndex.Search(ctx, NewStubAccessClient(map[string]bool{"dashboards": false, "folders": false}), &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{
				Key: dashboardskey,
			},
			Fields: []string{
				"title", "_id",
			},
			Federated: []*resourcepb.ResourceKey{
				folderKey, // This will join in the
			},
			Limit:        100000,
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
			SortBy: []*resourcepb.ResourceSearchRequest_Sort{
				{Field: "title", Desc: false},
			},
			Facet: map[string]*resourcepb.ResourceSearchRequest_Facet{
				"tags": {
					Field: resource.SEARCH_FIELD_TAGS,
					Limit: 100,
				},
			},
		}, &resource.SearchIndexes{Federated: []resource.ResourceIndex{foldersIndex}}, nil) // << note the folder index matches the federation request

		require.NoError(t, err)
		require.Equal(t, 0, len(rsp.Rows))
	})
}

func TestGetSortFields(t *testing.T) {
	dashboardFields, err := resource.SearchableFieldsFromProvider(DashboardSearchFieldsProviderForTest(), "dashboard.grafana.app", "dashboards")
	require.NoError(t, err)
	idx := &bleveIndex{
		fields:       dashboardFields,
		searchFields: newKindSearchFields(DashboardSearchFieldsProviderForTest(), "dashboard.grafana.app", "dashboards", nil),
	}

	t.Run("will prepend 'fields.' to sort fields when they are dashboard fields", func(t *testing.T) {
		searchReq := &resourcepb.ResourceSearchRequest{
			SortBy: []*resourcepb.ResourceSearchRequest_Sort{
				{Field: "views_total", Desc: false},
			},
		}
		sortFields := idx.getSortFields(searchReq)
		assert.Equal(t, []string{"fields.views_total", resource.SEARCH_FIELD_NAME}, sortFields)
	})
	t.Run("will prepend sort fields with a '-' when sort is Desc", func(t *testing.T) {
		searchReq := &resourcepb.ResourceSearchRequest{
			SortBy: []*resourcepb.ResourceSearchRequest_Sort{
				{Field: "views_total", Desc: true},
			},
		}
		sortFields := idx.getSortFields(searchReq)
		assert.Equal(t, []string{"-fields.views_total", resource.SEARCH_FIELD_NAME}, sortFields)
	})
	t.Run("will not prepend 'fields.' to common fields", func(t *testing.T) {
		searchReq := &resourcepb.ResourceSearchRequest{
			SortBy: []*resourcepb.ResourceSearchRequest_Sort{
				{Field: "description", Desc: false},
			},
		}
		sortFields := idx.getSortFields(searchReq)
		assert.Equal(t, []string{"description", resource.SEARCH_FIELD_NAME}, sortFields)
	})
	t.Run("will use title_phrase for title and append name as tie-breaker", func(t *testing.T) {
		searchReq := &resourcepb.ResourceSearchRequest{
			SortBy: []*resourcepb.ResourceSearchRequest_Sort{
				{Field: resource.SEARCH_FIELD_TITLE, Desc: false},
			},
		}
		sortFields := idx.getSortFields(searchReq)
		assert.Equal(t, []string{resource.SEARCH_FIELD_TITLE_PHRASE, resource.SEARCH_FIELD_NAME}, sortFields)
	})
	t.Run("will not append a duplicate name sort", func(t *testing.T) {
		searchReq := &resourcepb.ResourceSearchRequest{
			SortBy: []*resourcepb.ResourceSearchRequest_Sort{
				{Field: resource.SEARCH_FIELD_NAME, Desc: true},
			},
		}
		sortFields := idx.getSortFields(searchReq)
		assert.Equal(t, []string{"-" + resource.SEARCH_FIELD_NAME}, sortFields)
	})
}

func TestBleveSearchRequestDefaultSortIncludesNameTieBreaker(t *testing.T) {
	idx := &bleveIndex{
		fields:       resource.StandardSearchFields(),
		searchFields: newKindSearchFields(nil, "", "", nil),
	}

	t.Run("sorts match-all by title then name", func(t *testing.T) {
		searchReq, errResult := idx.toBleveSearchRequest(t.Context(), &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{},
			Limit:   10,
		}, false, nil)
		require.Nil(t, errResult)
		require.Len(t, searchReq.Sort, 2)

		titleSort, ok := searchReq.Sort[0].(*blevesearch.SortField)
		require.True(t, ok)
		assert.Equal(t, resource.SEARCH_FIELD_TITLE_PHRASE, titleSort.Field)
		assert.False(t, titleSort.Desc)

		nameSort, ok := searchReq.Sort[1].(*blevesearch.SortField)
		require.True(t, ok)
		assert.Equal(t, resource.SEARCH_FIELD_NAME, nameSort.Field)
		assert.False(t, nameSort.Desc)
	})

	t.Run("sorts queries by score then name", func(t *testing.T) {
		searchReq, errResult := idx.toBleveSearchRequest(t.Context(), &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{},
			Limit:   10,
			Query:   "grafana",
		}, false, nil)
		require.Nil(t, errResult)
		require.Len(t, searchReq.Sort, 2)
		_, ok := searchReq.Sort[0].(*blevesearch.SortScore)
		require.True(t, ok)

		nameSort, ok := searchReq.Sort[1].(*blevesearch.SortField)
		require.True(t, ok)
		assert.Equal(t, resource.SEARCH_FIELD_NAME, nameSort.Field)
		assert.False(t, nameSort.Desc)
	})

	t.Run("uses declared keyword facet fields", func(t *testing.T) {
		searchReq, errResult := idx.toBleveSearchRequest(t.Context(), &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{},
			Limit:   10,
			Facet: map[string]*resourcepb.ResourceSearchRequest_Facet{
				"tagValues": {Field: resource.SEARCH_FIELD_TAGS, Limit: 10},
			},
		}, false, nil)
		require.Nil(t, errResult)
		require.Contains(t, searchReq.Facets, "tagValues")
		assert.Equal(t, resource.SEARCH_FIELD_TAGS, searchReq.Facets["tagValues"].Field)
	})

	t.Run("rejects fields without facet capability", func(t *testing.T) {
		searchReq, errResult := idx.toBleveSearchRequest(t.Context(), &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{},
			Limit:   10,
			Facet: map[string]*resourcepb.ResourceSearchRequest_Facet{
				"region": {Field: "labels.region", Limit: 10},
			},
		}, false, nil)
		require.Nil(t, searchReq)
		require.NotNil(t, errResult)
		assert.Contains(t, errResult.Message, `field "labels.region" does not support faceting`)
	})

	// Both the bleve term trimmer and the post-rank aggregator use the limit as
	// a slice bound, so a negative one has to be turned away before either runs.
	t.Run("rejects a negative facet limit", func(t *testing.T) {
		for _, postRankAuthz := range []bool{false, true} {
			searchReq, errResult := idx.toBleveSearchRequest(t.Context(), &resourcepb.ResourceSearchRequest{
				Options: &resourcepb.ListOptions{},
				Limit:   10,
				Facet: map[string]*resourcepb.ResourceSearchRequest_Facet{
					"tagValues": {Field: resource.SEARCH_FIELD_TAGS, Limit: -1},
				},
			}, postRankAuthz, nil)
			require.Nil(t, searchReq)
			require.NotNil(t, errResult)
			assert.Contains(t, errResult.Message, `facet "tagValues" has a negative limit`)
		}
	})
}

// An index built before deleted documents were kept cannot tell an empty trash
// from one it never indexed, so the search fails instead of returning nothing.
func TestBleveTrashSearchFailsWhenDeletedDocumentsAreNotIndexed(t *testing.T) {
	idx := &bleveIndex{
		fields:       resource.StandardSearchFields(),
		searchFields: newKindSearchFields(nil, "", "", nil),
	}
	searchReq, errResult := idx.toBleveSearchRequest(t.Context(), &resourcepb.ResourceSearchRequest{
		Options:   &resourcepb.ListOptions{},
		Limit:     10,
		IsDeleted: true,
	}, false, nil)

	require.Nil(t, searchReq)
	require.NotNil(t, errResult)
	assert.Equal(t, int32(http.StatusServiceUnavailable), errResult.Code)
	assert.Equal(t, "trash is not available for this resource until its search index has been rebuilt", errResult.Message)
}

// TestBleveSortCapabilityCheck covers both the counting and the rejecting mode.
func TestBleveTrashResourceVersionSortRequiresIndexFeature(t *testing.T) {
	oldFeatures := []resource.IndexFeature{
		resource.IndexFeatureDeletedMarker,
		resource.IndexFeatureHoldsDeletedDocuments,
		resource.IndexFeatureTrashFields,
	}
	newIndex := func(features []resource.IndexFeature) *bleveIndex {
		return &bleveIndex{
			features:              features,
			fields:                resource.StandardSearchFields(),
			searchFields:          newKindSearchFields(nil, "", "", nil),
			keepsDeletedDocuments: true,
		}
	}
	request := func(sort bool) *resourcepb.ResourceSearchRequest {
		req := &resourcepb.ResourceSearchRequest{
			Options:   &resourcepb.ListOptions{},
			Limit:     10,
			IsDeleted: true,
		}
		if sort {
			req.SortBy = []*resourcepb.ResourceSearchRequest_Sort{{Field: resource.SEARCH_FIELD_DELETED_RV}}
		}
		return req
	}

	t.Run("an older index still serves trash without the new sort", func(t *testing.T) {
		searchReq, errResult := newIndex(oldFeatures).toBleveSearchRequest(t.Context(), request(false), false, nil)
		require.NotNil(t, searchReq)
		require.Nil(t, errResult)
	})

	t.Run("an older index refuses the new sort", func(t *testing.T) {
		searchReq, errResult := newIndex(oldFeatures).toBleveSearchRequest(t.Context(), request(true), false, nil)
		require.Nil(t, searchReq)
		require.NotNil(t, errResult)
		assert.Equal(t, int32(http.StatusServiceUnavailable), errResult.Code)
		assert.Equal(t, "sorting trash by resource version is not available for this resource until its search index has been rebuilt", errResult.Message)
	})

	t.Run("a rebuilt index accepts the new sort", func(t *testing.T) {
		features := append(slices.Clone(oldFeatures), resource.IndexFeatureSortableTrashResourceVersion)
		searchReq, errResult := newIndex(features).toBleveSearchRequest(t.Context(), request(true), false, nil)
		require.NotNil(t, searchReq)
		require.Nil(t, errResult)
	})
}

func TestBleveSortCapabilityCheck(t *testing.T) {
	const group, kindResource = "example.grafana.app", "widgets"
	// v1 and v2 declare different fields on purpose: a request naming no version
	// is validated against the union.
	provider := resource.NewMapProvider(map[schema.GroupVersionResource][]resource.SearchFieldDefinition{
		{Group: group, Version: "v1", Resource: kindResource}: {
			{
				Name:         "note",
				Type:         resource.SearchFieldTypeString,
				Capabilities: []resource.SearchCapability{resource.SearchCapabilityFilter, resource.SearchCapabilitySort},
			},
			{
				Name:         "category",
				Type:         resource.SearchFieldTypeString,
				Capabilities: []resource.SearchCapability{resource.SearchCapabilityFilter, resource.SearchCapabilityRetrieve},
			},
		},
		{Group: group, Version: "v2", Resource: kindResource}: {
			{
				Name:         "weight",
				Type:         resource.SearchFieldTypeInt64,
				Capabilities: []resource.SearchCapability{resource.SearchCapabilitySort, resource.SearchCapabilityRetrieve},
			},
		},
	}, map[schema.GroupResource]string{{Group: group, Resource: kindResource}: "v1"})

	newIndex := func() *bleveIndex {
		return &bleveIndex{
			key:          resource.NamespacedResource{Namespace: "ns", Group: group, Resource: kindResource},
			fields:       resource.StandardSearchFields(),
			searchFields: newKindSearchFields(provider, group, kindResource, []string{"spec.slug"}),
			logger:       log.NewNopLogger(),
			indexMetrics: resource.ProvideIndexMetrics(nil),
		}
	}

	sortBy := func(field string) *resourcepb.ResourceSearchRequest {
		return &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{},
			Limit:   10,
			SortBy:  []*resourcepb.ResourceSearchRequest_Sort{{Field: field}},
		}
	}

	accepted := []struct {
		name  string
		field string
	}{
		{"standard sortable field", resource.SEARCH_FIELD_TITLE},
		{"physical title variant", resource.SEARCH_FIELD_TITLE_PHRASE},
		{"name", resource.SEARCH_FIELD_NAME},
		{"folder", resource.SEARCH_FIELD_FOLDER},
		{"per-kind field, bare name", "note"},
		{"per-kind field, prefixed name", resource.SEARCH_FIELD_PREFIX + "note"},
		// Declared by v2 only.
		{"field declared by another version", resource.SEARCH_FIELD_PREFIX + "weight"},
	}
	for _, tc := range accepted {
		t.Run("accepts "+tc.name, func(t *testing.T) {
			searchReq, errResult := newIndex().toBleveSearchRequest(t.Context(), sortBy(tc.field), false, nil)
			require.Nil(t, errResult)
			require.NotNil(t, searchReq)
		})
	}

	rejected := []struct {
		name  string
		field string
	}{
		{"standard retrieve-only field", resource.SEARCH_FIELD_MANAGER_ALLOW_EDITS},
		{"per-kind field without sort", "category"},
		{"per-kind field without sort, prefixed", resource.SEARCH_FIELD_PREFIX + "category"},
		{"undeclared field", "nonexistent"},
		{"label", "labels.region"},
		// A standard field lives top-level, so nothing is indexed under this path.
		{"standard field under the per-kind prefix", resource.SEARCH_FIELD_PREFIX + resource.SEARCH_FIELD_TITLE},
		// Selectable fields exist to be filtered on; nothing sorts on them.
		{"selectable field", resource.SEARCH_SELECTABLE_FIELDS_PREFIX + "spec.slug"},
	}
	for _, tc := range rejected {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			searchReq, errResult := newIndex().toBleveSearchRequest(t.Context(), sortBy(tc.field), false, nil)
			require.Nil(t, searchReq)
			require.NotNil(t, errResult)
			assert.Equal(t, int32(http.StatusBadRequest), errResult.Code)
			assert.Contains(t, errResult.Message, fmt.Sprintf("field %q does not support sorting", tc.field))
		})
	}

	// Trash fields are refused on a live search, so they cannot go in the list above.
	t.Run("accepts a trash field when searching deleted resources", func(t *testing.T) {
		idx := newIndex()
		idx.keepsDeletedDocuments = true
		req := sortBy(resource.SEARCH_FIELD_DELETION_TIME)
		req.IsDeleted = true
		_, errResult := idx.toBleveSearchRequest(t.Context(), req, false, nil)
		require.Nil(t, errResult)
	})

	t.Run("an index without declarations still allows standard sortable fields", func(t *testing.T) {
		idx := &bleveIndex{
			fields:       resource.StandardSearchFields(),
			logger:       log.NewNopLogger(),
			indexMetrics: resource.ProvideIndexMetrics(nil),
		}
		_, errResult := idx.toBleveSearchRequest(t.Context(), sortBy(resource.SEARCH_FIELD_TITLE), false, nil)
		require.Nil(t, errResult)

		_, errResult = idx.toBleveSearchRequest(t.Context(), sortBy(resource.SEARCH_FIELD_CREATED), false, nil)
		require.Nil(t, errResult)

		_, errResult = idx.toBleveSearchRequest(t.Context(), sortBy(resource.SEARCH_FIELD_MANAGER_ALLOW_EDITS), false, nil)
		require.NotNil(t, errResult)
	})
}

var _ authlib.AccessClient = (*StubAccessClient)(nil)

func NewStubAccessClient(permissions map[string]bool) *StubAccessClient {
	return &StubAccessClient{resourceResponses: permissions}
}

type StubAccessClient struct {
	resourceResponses map[string]bool // key is the resource name, and bool if what the checker will return
}

func (nc *StubAccessClient) Check(ctx context.Context, id authlib.AuthInfo, req authlib.CheckRequest, folder string) (authlib.CheckResponse, error) {
	return authlib.CheckResponse{Allowed: nc.resourceResponses[req.Resource]}, nil
}

func (nc *StubAccessClient) Compile(ctx context.Context, id authlib.AuthInfo, req authlib.ListRequest) (authlib.ItemChecker, authlib.Zookie, error) {
	return func(name, folder string) bool {
		return nc.resourceResponses[req.Resource]
	}, authlib.NoopZookie{}, nil
}

func (nc *StubAccessClient) BatchCheck(ctx context.Context, id authlib.AuthInfo, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
	results := make(map[string]authlib.BatchCheckResult, len(req.Checks))
	for _, check := range req.Checks {
		results[check.CorrelationID] = authlib.BatchCheckResult{
			Allowed: nc.resourceResponses[check.Resource],
		}
	}
	return authlib.BatchCheckResponse{
		Results: results,
	}, nil
}

func (nc StubAccessClient) Read(ctx context.Context, req *authzextv1.ReadRequest) (*authzextv1.ReadResponse, error) {
	return nil, nil
}

func (nc StubAccessClient) Write(ctx context.Context, req *authzextv1.WriteRequest) error {
	return nil
}

func TestSafeInt64ToInt(t *testing.T) {
	tests := []struct {
		name    string
		input   int64
		want    int
		wantErr bool
	}{
		{
			name:  "Valid int64 within int range",
			input: 42,
			want:  42,
		},
		{
			name:    "Overflow int64 value",
			input:   math.MaxInt64,
			want:    0,
			wantErr: true,
		},
		{
			name:    "Underflow int64 value",
			input:   math.MinInt64,
			want:    0,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := safeInt64ToInt(tt.input)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.Equal(t, tt.want, got)
		})
	}
}

func Test_isPathWithinRoot(t *testing.T) {
	tests := []struct {
		name string
		dir  string
		root string
		want bool
	}{
		{
			name: "valid path",
			dir:  "/path/to/my-file/",
			root: "/path/to/",
			want: true,
		},
		{
			name: "valid path without trailing slash",
			dir:  "/path/to/my-file",
			root: "/path/to",
			want: true,
		},
		{
			name: "path with double slashes",
			dir:  "/path//to//my-file/",
			root: "/path/to/",
			want: true,
		},
		{
			name: "invalid path: ..",
			dir:  "/path/../above/",
			root: "/path/to/",
		},
		{
			name: "invalid path: \\",
			dir:  "\\path/to",
			root: "/path/to/",
		},
		{
			name: "invalid path: not under safe dir",
			dir:  "/path/to.txt",
			root: "/path/to/",
		},
		{
			name: "invalid path: empty paths",
			dir:  "",
			root: "/path/to/",
		},
		{
			name: "invalid path: different path",
			dir:  "/other/path/to/my-file/",
			root: "/Some/other/path",
		},
		{
			name: "invalid path: empty safe path",
			dir:  "/path/to/",
			root: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, isPathWithinRoot(tt.dir, tt.root))
		})
	}
}

const (
	buildVersion         = "12.3.45-789"
	defaultFileThreshold = 5
	defaultIndexCacheTTL = 1 * time.Minute
)

func setupBleveBackend(t *testing.T, options ...setupOption) (*bleveBackend, prometheus.Gatherer) {
	reg := prometheus.NewRegistry()
	metrics := resource.ProvideIndexMetrics(reg)

	opts := BleveOptions{
		FileThreshold: defaultFileThreshold,
		IndexCacheTTL: defaultIndexCacheTTL,
		Logger:        log.NewNopLogger(),
		BuildVersion:  buildVersion,
	}
	for _, opt := range options {
		opt(&opts)
	}
	if opts.Root == "" {
		opts.Root = t.TempDir()
	}

	backend, err := NewBleveBackend(opts, metrics)
	require.NoError(t, err)
	require.NotNil(t, backend)
	t.Cleanup(backend.Stop)
	return backend, reg
}

type setupOption func(options *BleveOptions)

func withIndexCacheTTL(ttl time.Duration) setupOption {
	return func(options *BleveOptions) {
		options.IndexCacheTTL = ttl
	}
}

func withIndexCacheTTLIdleOnly(enabled bool) setupOption {
	return func(options *BleveOptions) {
		options.IndexCacheTTLIdleOnly = enabled
	}
}

func withGlobalIndexIdleTimeout(timeout time.Duration) setupOption {
	return func(options *BleveOptions) {
		options.GlobalIndexIdleTimeout = timeout
	}
}

func withFileThreshold(threshold int) setupOption {
	return func(options *BleveOptions) {
		options.FileThreshold = int64(threshold)
	}
}

func withRootDir(root string) setupOption {
	return func(options *BleveOptions) {
		options.Root = root
	}
}

func withOwnsIndexFn(fn func(key resource.NamespacedResource) (bool, error)) setupOption {
	return func(options *BleveOptions) {
		options.OwnsIndex = fn
	}
}

func withSearchFields(reg *resource.SearchFieldsRegistry) setupOption {
	return func(options *BleveOptions) {
		options.SearchFields = reg
	}
}

func withRequiredIndexFeatures(features ...resource.IndexFeature) setupOption {
	return func(options *BleveOptions) {
		options.RequiredIndexFeatures = features
	}
}

func TestRequiredIndexFeaturesIncludeStoredFacets(t *testing.T) {
	backend, _ := setupBleveBackend(t)
	require.Contains(t, backend.requiredFeatures, resource.IndexFeatureStoredFacets)
}

// TestBuildIndexReuseChecksRequiredFeatures covers an on-disk index built before
// a mapping change: a binary requiring an index feature the index lacks rebuilds
// rather than serve wrong answers, and reuses the index when it requires none.
func TestBuildIndexReuseChecksRequiredFeatures(t *testing.T) {
	ns := resource.NamespacedResource{Namespace: "test", Group: "group", Resource: "resource"}

	const (
		firstIndexDocsCount  = 10
		secondIndexDocsCount = 20
	)

	for _, tc := range []struct {
		name             string
		required         []resource.IndexFeature
		expectedDocCount int64
	}{
		{
			name:             "no required feature reuses the index",
			expectedDocCount: firstIndexDocsCount,
		},
		{
			name:             "newly required feature rebuilds the index",
			required:         []resource.IndexFeature{"beta"},
			expectedDocCount: secondIndexDocsCount,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmpDir := t.TempDir()

			backend, _ := setupBleveBackend(t, withFileThreshold(5), withRootDir(tmpDir))
			_, err := backend.BuildIndex(t.Context(), ns, firstIndexDocsCount, "test", indexTestDocs(ns, firstIndexDocsCount, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
			require.NoError(t, err)
			backend.Stop()

			newBackend, _ := setupBleveBackend(t, withFileThreshold(5), withRootDir(tmpDir), withRequiredIndexFeatures(tc.required...))
			idx, err := newBackend.BuildIndex(t.Context(), ns, secondIndexDocsCount, "test", indexTestDocs(ns, secondIndexDocsCount, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
			require.NoError(t, err)

			cnt, err := idx.DocCount(t.Context(), "", nil)
			require.NoError(t, err)
			require.Equal(t, tc.expectedDocCount, cnt)
		})
	}
}

// An on-disk index whose field hash no longer matches is opened as it is, so a
// release changing the standard fields does not make startup rebuild every
// index. The rebuild scan replaces it in the background afterwards.
func TestBuildIndexReusesAnIndexWithAnOutdatedFieldsHash(t *testing.T) {
	ns := resource.NamespacedResource{Namespace: "test", Group: "group", Resource: "resource"}
	tmpDir := t.TempDir()
	hashes := func(h string) *resource.SearchFieldsRegistry {
		return resource.NewSearchFieldsRegistry(nil, map[resource.LowerGroupResource]string{resource.NewLowerGroupResource(ns.Group, ns.Resource): h}, nil)
	}

	backend, _ := setupBleveBackend(t, withFileThreshold(5), withRootDir(tmpDir), withSearchFields(hashes("old")))
	_, err := backend.BuildIndex(t.Context(), ns, 10, "test", indexTestDocs(ns, 10, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)
	backend.Stop()

	newBackend, _ := setupBleveBackend(t, withFileThreshold(5), withRootDir(tmpDir), withSearchFields(hashes("new")))
	idx, err := newBackend.BuildIndex(t.Context(), ns, 20, "test", indexTestDocs(ns, 20, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)

	cnt, err := idx.DocCount(t.Context(), "", nil)
	require.NoError(t, err)
	assert.Equal(t, int64(10), cnt, "the index on disk is served, not rebuilt")
	bi, err := idx.BuildInfo()
	require.NoError(t, err)
	assert.Equal(t, "old", bi.SearchFieldsHash, "so the rebuild scan still sees it as outdated")
}

// Indexes opened at startup, before the manifest watcher loads plugin manifests,
// lack the plugins' search fields. A reload that declares them rebuilds those
// indexes, so the fields can be queried without waiting for the periodic scan.
func TestManifestReloadRebuildsIndexesWithNewSearchFields(t *testing.T) {
	t.Run("index built before the manifest loads", func(t *testing.T) {
		env := newSearchFieldReloadEnv(t)
		server := env.start(t, t.TempDir(), env.storage)
		require.NoError(t, server.Init(env.ctx))
		_, err := server.Search(env.ctx, env.facetRequest)
		require.ErrorContains(t, err, "does not support faceting")

		env.loadPluginManifest(t)
		env.requireFacet(t, server)
	})

	t.Run("index reused from disk at a warm restart", func(t *testing.T) {
		env := newSearchFieldReloadEnv(t)
		root := t.TempDir()
		previous := env.start(t, root, env.storage)
		env.loadPluginManifest(t)
		require.NoError(t, previous.Init(env.ctx))
		env.requireFacet(t, previous)
		env.stop()

		server := env.start(t, root, env.storage)
		require.NoError(t, server.Init(env.ctx))
		bi, err := env.backend.GetIndex(env.nsKey).BuildInfo()
		require.NoError(t, err)
		require.NotEqual(t, resource.StandardSearchFieldsHash(), bi.SearchFieldsHash, "the index from the previous run is reused, with the plugin fields mapped")
		_, err = server.Search(env.ctx, env.facetRequest)
		require.ErrorContains(t, err, "does not support faceting")

		env.loadPluginManifest(t)
		env.requireFacet(t, server)
	})

	t.Run("manifest loads while startup builds indexes", func(t *testing.T) {
		env := newSearchFieldReloadEnv(t)
		release := make(chan struct{})
		paused := &pausedInitialListing{StorageBackend: env.storage, started: make(chan struct{}), release: release}
		server := env.start(t, t.TempDir(), paused)
		initDone := make(chan error, 1)
		go func() { initDone <- server.Init(env.ctx) }()
		<-paused.started

		env.loadPluginManifest(t)
		close(release)
		require.NoError(t, <-initDone)
		env.requireFacet(t, server)
	})
}

// searchFieldReloadEnv stores one ExternalResource link and runs a search
// server over it, which loads the plugin manifest declaring the link's
// externalType field only when asked.
type searchFieldReloadEnv struct {
	ctx          context.Context
	storage      resource.StorageBackend
	nsKey        resource.NamespacedResource
	facetRequest *resourcepb.ResourceSearchRequest
	opts         resource.SearchOptions
	backend      *bleveBackend
	stop         func()
}

func newSearchFieldReloadEnv(t *testing.T) *searchFieldReloadEnv {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	ctx = authlib.WithAuthInfo(ctx, &identity.StaticRequester{
		Type: authlib.TypeUser, Login: "testuser", UserID: 1, UserUID: "u1", Namespace: "default", IsGrafanaAdmin: true,
	})
	key := &resourcepb.ResourceKey{Namespace: "default", Group: "externalresource.ext.grafana.app", Resource: "externalresources"}

	storage, err := resource.NewKVStorageBackend(resource.KVBackendOptions{KvStore: newTestBadgerKV(t), DisableStorageServices: true})
	require.NoError(t, err)
	writer, err := resource.NewResourceServer(resource.ResourceServerOptions{Backend: storage})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, writer.Stop(t.Context())) })
	_, err = writer.Create(ctx, &resourcepb.CreateRequest{
		Key:   &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: "check-1"},
		Value: []byte(`{"apiVersion":"externalresource.ext.grafana.app/v1alpha1","kind":"ExternalResource","metadata":{"name":"check-1","namespace":"default"},"spec":{"title":"check 1","type":"synthetic-monitoring"}}`),
	})
	require.NoError(t, err)

	return &searchFieldReloadEnv{
		ctx:     ctx,
		storage: storage,
		nsKey:   resource.NamespacedResource{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource},
		facetRequest: &resourcepb.ResourceSearchRequest{
			Options:      &resourcepb.ListOptions{Key: key},
			Limit:        10,
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
			Facet:        map[string]*resourcepb.ResourceSearchRequest_Facet{"externalType": {Field: "externalType", Limit: 10}},
		},
	}
}

// start returns an uninitialized search server with only the built-in
// manifests loaded. Its indexes are kept on disk under root.
func (e *searchFieldReloadEnv) start(t *testing.T, root string, storage resource.StorageBackend) resource.SearchServer {
	t.Helper()
	fields := resource.NewSearchFieldsRegistry(nil, nil, nil)
	e.opts = resource.SearchOptions{SearchFields: fields, Resources: standardBuilderSupplier{}}
	require.NoError(t, e.opts.ReloadManifests(resource.AppManifests()))
	e.backend, _ = setupBleveBackend(t, withRootDir(root), withFileThreshold(1), withSearchFields(fields))
	e.opts.Backend = e.backend
	server, err := resource.NewUninitializedSearchServer(resource.ResourceServerOptions{
		Backend:      storage,
		Search:       e.opts,
		AccessClient: authlib.FixedAccessClient(true),
	})
	require.NoError(t, err)
	backend := e.backend
	var once sync.Once
	e.stop = func() {
		once.Do(func() {
			require.NoError(t, server.Stop(t.Context()))
			backend.Stop()
		})
	}
	t.Cleanup(e.stop)
	return server
}

func (e *searchFieldReloadEnv) loadPluginManifest(t *testing.T) {
	t.Helper()
	require.NoError(t, e.opts.ReloadManifests(resource.AppManifests(), []*app.ManifestData{{
		AppName: "externalresource",
		Group:   e.nsKey.Group,
		Versions: []app.ManifestVersion{{Name: "v1alpha1", Kinds: []app.ManifestVersionKind{{
			Kind:     "ExternalResource",
			Plural:   "ExternalResources",
			Resource: e.nsKey.Resource,
			SearchFields: []app.ManifestVersionKindSearchField{
				{Name: "externalType", Path: "spec.type", Type: "string", Capabilities: []string{"filter", "facet"}},
			},
		}}}},
	}}))
}

func (e *searchFieldReloadEnv) requireFacet(t *testing.T, server resource.SearchServer) {
	t.Helper()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		rsp, err := server.Search(e.ctx, e.facetRequest)
		if !assert.NoError(c, err) {
			return
		}
		if assert.Contains(c, rsp.Facet, "externalType") {
			assert.Equal(c, []*resourcepb.ResourceSearchResponse_TermFacet{{Term: "synthetic-monitoring", Count: 1}}, rsp.Facet["externalType"].Terms)
		}
	}, 5*time.Second, 20*time.Millisecond)
}

// standardBuilderSupplier builds every kind's documents from the search fields
// registry, as the default builder does in production.
type standardBuilderSupplier struct{}

func (standardBuilderSupplier) GetDocumentBuilders(registry *resource.SearchFieldsRegistry) ([]resource.DocumentBuilderInfo, error) {
	return []resource.DocumentBuilderInfo{{Builder: resource.StandardDocumentBuilder(registry)}}, nil
}

// TestValidateDownloadedIndexChecksRequiredFeatures covers the other way an
// outdated index arrives: a snapshot from an older binary, which snapshot
// selection accepts on version alone.
func TestValidateDownloadedIndexChecksRequiredFeatures(t *testing.T) {
	newIndexWithoutFeatures := func(t *testing.T) bleve.Index {
		t.Helper()
		idx, err := newBleveIndex("", bleve.NewIndexMapping(), time.Now(), buildVersion, nil, "")
		require.NoError(t, err)
		t.Cleanup(func() { _ = idx.Close() })
		require.NoError(t, setRV(idx, 42))
		return idx
	}

	t.Run("accepted when no feature is required", func(t *testing.T) {
		backend, _ := setupBleveBackend(t, withRootDir(t.TempDir()))

		rv, err := backend.validateDownloadedIndex(newIndexWithoutFeatures(t))
		require.NoError(t, err)
		require.Equal(t, int64(42), rv)
	})

	t.Run("rejected when it lacks a required feature", func(t *testing.T) {
		backend, _ := setupBleveBackend(t, withRootDir(t.TempDir()), withRequiredIndexFeatures("alpha"))

		_, err := backend.validateDownloadedIndex(newIndexWithoutFeatures(t))
		require.ErrorContains(t, err, "missing required index features [alpha]")
	})
}

// Every index built now holds deleted documents, and says so, so a reader that
// cannot filter them refuses it rather than serving them as live.
func TestNewBleveIndexRecordsKeepsDeletedDocuments(t *testing.T) {
	idx, err := newBleveIndex("", bleve.NewIndexMapping(), time.Now(), buildVersion, nil, "")
	require.NoError(t, err)
	t.Cleanup(func() { _ = idx.Close() })

	bi, err := getBuildInfo(idx)
	require.NoError(t, err)
	require.Contains(t, bi.Features, resource.IndexFeatureHoldsDeletedDocuments)
	require.Contains(t, bi.resourceBuildInfo().Features, resource.IndexFeatureHoldsDeletedDocuments)
	require.Equal(t, []resource.IndexFeature{resource.IndexFeatureHoldsDeletedDocuments}, bi.ReaderRequirements)
}

// An in-memory index keeps every segment until it is evicted, so a segment
// written for one document must not hold room for other documents, nor be sized
// from what other indexes wrote.
func TestInMemoryIndexSegmentsOnlyHoldTheirOwnDocuments(t *testing.T) {
	large := strings.Repeat("panel title query expr datasource ", 150)
	small := "panel"
	newIndex := func(t *testing.T) bleve.Index {
		t.Helper()
		idx, err := newBleveIndex("", bleve.NewIndexMapping(), time.Now(), buildVersion, nil, "")
		require.NoError(t, err)
		t.Cleanup(func() { _ = idx.Close() })
		return idx
	}
	indexDocs := func(t *testing.T, idx bleve.Index, from, count int, body string) {
		t.Helper()
		batch := idx.NewBatch()
		for i := from; i < from+count; i++ {
			require.NoError(t, batch.Index(fmt.Sprintf("doc-%d", i), map[string]any{"title": fmt.Sprintf("title %d", i), "body": body}))
		}
		require.NoError(t, idx.Batch(batch))
	}
	memoryUsed := func(t *testing.T, idx bleve.Index) uint64 {
		t.Helper()
		advanced, err := idx.Advanced()
		require.NoError(t, err)
		scorchIndex, ok := advanced.(*scorch.Scorch)
		require.True(t, ok)
		return scorchIndex.MemoryUsed()
	}

	t.Run("no room reserved for more documents", func(t *testing.T) {
		indexDocs(t, newIndex(t), 0, 1000, large)

		idx := newIndex(t)
		before := memoryUsed(t, idx)
		for i := range 10 {
			indexDocs(t, idx, i, 1, large)
		}
		// A segment holding one of these documents takes about 16 KiB; reserving room
		// for a hundred more takes it over a MiB.
		require.Less(t, memoryUsed(t, idx)-before, uint64(10*64<<10))
	})

	t.Run("not sized from other indexes' documents", func(t *testing.T) {
		other := newIndex(t)
		idx := newIndex(t)
		before := memoryUsed(t, idx)
		for i := range 10 {
			// zapx sizes a new segment from the last segment any index wrote.
			indexDocs(t, other, i, 1, large)
			indexDocs(t, idx, i, 1, small)
		}
		// A segment holding one of these documents takes about 1.3 KiB; sized from
		// the other index's documents it takes over 13 KiB.
		require.Less(t, memoryUsed(t, idx)-before, uint64(10*4<<10))
	})
}

func TestOpenFileIndexWaitsForPersistence(t *testing.T) {
	for _, unsafeBatch := range []bool{false, true} {
		t.Run(fmt.Sprintf("unsafe_batch=%t", unsafeBatch), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "index")
			idx, err := bleve.NewUsing(path, bleve.NewIndexMapping(), scorch.Name, bleve.Config.DefaultKVStore, map[string]interface{}{"unsafe_batch": unsafeBatch})
			require.NoError(t, err)

			flush := func() {
				t.Helper()
				done := make(chan error, 1)
				batch := idx.NewBatch()
				batch.SetPersistedCallback(func(err error) { done <- err })
				require.NoError(t, idx.Batch(batch))
				select {
				case err := <-done:
					require.NoError(t, err)
				case <-time.After(10 * time.Second):
					t.Fatal("timed out waiting for test index to persist")
				}
			}

			require.NoError(t, idx.Index("doc", map[string]string{"title": "persisted document"}))
			flush()
			require.NoError(t, setRV(idx, 42))
			require.NoError(t, idx.SetInternal([]byte("test_metadata"), []byte("unchanged")))
			flush()
			advanced, err := idx.Advanced()
			require.NoError(t, err)
			epochs, err := advanced.(*scorch.Scorch).RootBoltSnapshotEpochs()
			require.NoError(t, err)
			previousEpoch := slices.Max(epochs)
			require.NoError(t, idx.Close())

			reopened, err := openFileIndex(path)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, reopened.Close()) })

			advanced, err = reopened.Advanced()
			require.NoError(t, err)
			epochs, err = advanced.(*scorch.Scorch).RootBoltSnapshotEpochs()
			require.NoError(t, err)
			// A new persisted epoch proves the barrier reached disk before open returned.
			require.Greater(t, slices.Max(epochs), previousEpoch)

			rv, err := getRV(reopened)
			require.NoError(t, err)
			require.Equal(t, int64(42), rv)
			metadata, err := reopened.GetInternal([]byte("test_metadata"))
			require.NoError(t, err)
			require.Equal(t, []byte("unchanged"), metadata)
			result, err := reopened.Search(bleve.NewSearchRequest(bleve.NewMatchQuery("persisted")))
			require.NoError(t, err)
			require.Equal(t, uint64(1), result.Total)
			require.Equal(t, "doc", result.Hits[0].ID)
		})
	}
}

// A local index whose build info cannot be read is discarded: there is no way to
// tell whether it declares a requirement this binary cannot meet.
func TestReuseFileIndexRejectsUnreadableBuildInfo(t *testing.T) {
	newIndexOnDisk := func(t *testing.T, rawBuildInfo []byte) string {
		t.Helper()
		resourceDir := t.TempDir()
		idx, err := newBleveIndex(filepath.Join(resourceDir, "index-dir"), bleve.NewIndexMapping(), time.Now(), buildVersion, nil, "")
		require.NoError(t, err)
		require.NoError(t, setRV(idx, 42))
		if rawBuildInfo != nil {
			require.NoError(t, idx.SetInternal([]byte(internalBuildInfoKey), rawBuildInfo))
		}
		require.NoError(t, idx.Close())
		return resourceDir
	}

	logger := log.New("bleve-test")

	t.Run("reused when build info is readable", func(t *testing.T) {
		backend, _ := setupBleveBackend(t, withRootDir(t.TempDir()))
		idx, _, rv, err := backend.tryReuseFileIndex(newIndexOnDisk(t, nil), time.Time{}, logger)
		require.NoError(t, err)
		require.NotNil(t, idx)
		require.Equal(t, int64(42), rv)
		require.NoError(t, idx.Close())
	})

	t.Run("discarded when build info cannot be parsed", func(t *testing.T) {
		backend, _ := setupBleveBackend(t, withRootDir(t.TempDir()))
		idx, _, _, err := backend.tryReuseFileIndex(newIndexOnDisk(t, []byte("{not json")), time.Time{}, logger)
		require.NoError(t, err)
		require.Nil(t, idx)
	})
}

func TestReuseFileIndexRequiresBuildAfterLastImport(t *testing.T) {
	buildTime := time.Unix(1_700_000_000, 0)
	logger := log.New("bleve-test")

	for _, tt := range []struct {
		name           string
		lastImportTime time.Time
		wantReuse      bool
	}{
		{name: "earlier import", lastImportTime: buildTime.Add(-time.Second), wantReuse: true},
		{name: "equal import", lastImportTime: buildTime},
		{name: "later import", lastImportTime: buildTime.Add(time.Second)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			backend, _ := setupBleveBackend(t, withRootDir(t.TempDir()))
			resourceDir := t.TempDir()
			index, err := newBleveIndex(filepath.Join(resourceDir, "index-dir"), bleve.NewIndexMapping(), buildTime, buildVersion, nil, "")
			require.NoError(t, err)
			require.NoError(t, setRV(index, 42))
			require.NoError(t, index.Close())

			reopened, _, rv, err := backend.tryReuseFileIndex(resourceDir, tt.lastImportTime, logger)
			require.NoError(t, err)
			if tt.wantReuse {
				require.NotNil(t, reopened)
				require.Equal(t, int64(42), rv)
				require.NoError(t, reopened.Close())
			} else {
				require.Nil(t, reopened)
			}
		})
	}
}

// Stands in for an index written by a newer binary.
func newIndexDeclaringRequirements(t *testing.T, requirements ...resource.IndexFeature) bleve.Index {
	t.Helper()
	idx, err := newBleveIndex("", bleve.NewIndexMapping(), time.Now(), buildVersion, nil, "")
	require.NoError(t, err)
	t.Cleanup(func() { _ = idx.Close() })
	require.NoError(t, setRV(idx, 42))

	bi, err := getBuildInfo(idx)
	require.NoError(t, err)
	bi.ReaderRequirements = requirements
	raw, err := json.Marshal(bi)
	require.NoError(t, err)
	require.NoError(t, idx.SetInternal([]byte(internalBuildInfoKey), raw))
	return idx
}

// Backstops selection, which can only check snapshots whose manifest carries the
// requirements.
func TestValidateDownloadedIndexChecksReaderRequirements(t *testing.T) {
	backend, _ := setupBleveBackend(t, withRootDir(t.TempDir()))

	t.Run("rejected for a requirement this binary does not know", func(t *testing.T) {
		_, err := backend.validateDownloadedIndex(newIndexDeclaringRequirements(t, "feature-from-the-future"))
		require.ErrorContains(t, err, "does not understand [feature-from-the-future]")
	})

	t.Run("accepted when every requirement is understood", func(t *testing.T) {
		rv, err := backend.validateDownloadedIndex(newIndexDeclaringRequirements(t, resource.IndexFeatureDeletedMarker))
		require.NoError(t, err)
		require.Equal(t, int64(42), rv)
	})

	t.Run("accepted when none are declared", func(t *testing.T) {
		rv, err := backend.validateDownloadedIndex(newIndexDeclaringRequirements(t))
		require.NoError(t, err)
		require.Equal(t, int64(42), rv)
	})
}
func TestMemoryBleveIndexCanBeCopiedToFilesystem(t *testing.T) {
	mapper, err := GetBleveMappings(nil, "", "", nil)
	require.NoError(t, err)

	buildTime := time.Date(2026, 5, 18, 10, 0, 0, 0, time.UTC)
	selectableFields := []string{"team"}
	source, err := newBleveIndex("", mapper, buildTime, buildVersion, selectableFields, "")
	require.NoError(t, err)
	defer func() { require.NoError(t, source.Close()) }()

	key := &resourcepb.ResourceKey{
		Namespace: "default",
		Group:     "dashboard.grafana.app",
		Resource:  "dashboards",
		Name:      "dash-1",
	}
	wrapped := &bleveIndex{index: source}
	require.NoError(t, wrapped.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{
		{
			Action: resource.ActionIndex,
			Doc: &resource.IndexableDocument{
				Key:   key,
				Name:  key.Name,
				Title: "Production Overview",
			},
		},
		{
			Action: resource.ActionIndex,
			Doc: &resource.IndexableDocument{
				Key: &resourcepb.ResourceKey{
					Namespace: key.Namespace,
					Group:     key.Group,
					Resource:  key.Resource,
					Name:      "dash-2",
				},
				Name:  "dash-2",
				Title: "Staging Overview",
			},
		},
	}}))
	require.NoError(t, setRV(source, 42))

	copyable, ok := source.(bleve.IndexCopyable)
	require.True(t, ok)

	destDir := filepath.Join(t.TempDir(), "filesystem-index")
	require.NoError(t, copyable.CopyTo(bleve.FileSystemDirectory(destDir)))

	copied, err := bleve.OpenUsing(destDir, map[string]interface{}{"bolt_timeout": boltTimeout})
	require.NoError(t, err)
	defer func() { require.NoError(t, copied.Close()) }()

	count, err := copied.DocCount()
	require.NoError(t, err)
	assert.Equal(t, uint64(2), count)

	query := bleve.NewTermQuery("production overview")
	query.SetField(resource.SEARCH_FIELD_TITLE_PHRASE)
	result, err := copied.Search(bleve.NewSearchRequest(query))
	require.NoError(t, err)
	require.Len(t, result.Hits, 1)
	assert.Equal(t, resource.SearchID(key), result.Hits[0].ID)

	rv, err := getRV(copied)
	require.NoError(t, err)
	assert.Equal(t, int64(42), rv)

	buildInfo, err := getBuildInfo(copied)
	require.NoError(t, err)
	assert.Equal(t, buildTime.Unix(), buildInfo.BuildTime)
	assert.Equal(t, buildVersion, buildInfo.BuildVersion)
	assert.Equal(t, selectableFields, buildInfo.SelectableFields)

	snapshotMutationCount, err := readSnapshotMutationCount(copied)
	require.NoError(t, err)
	assert.Equal(t, int64(2), snapshotMutationCount)
}

func TestBuildIndexExpiration(t *testing.T) {
	ns := resource.NamespacedResource{
		Namespace: "test",
		Group:     "group",
		Resource:  "resource",
	}

	type testCase struct {
		inMemory         bool
		owned            bool
		ownedCheckError  error
		expectedEviction bool
	}

	cacheTTL := time.Millisecond

	for name, tc := range map[string]testCase{
		"memory index should expire, if owned": {
			inMemory:         true,
			owned:            true,
			expectedEviction: true,
		},
		"memory index should expire, if not owned": {
			inMemory:         true,
			owned:            false,
			expectedEviction: true,
		},
		"memory index should expire, if ownership check fails": {
			inMemory:         true,
			ownedCheckError:  errors.New("error"),
			expectedEviction: true,
		},
		"file index should NOT expire, if owned": {
			inMemory:         false,
			owned:            true,
			expectedEviction: false,
		},
		"file index should expire, if not owned": {
			inMemory:         false,
			owned:            false,
			expectedEviction: true,
		},
		"file index should NOT expire, if ownership check fails": {
			inMemory:         false,
			ownedCheckError:  errors.New("error"),
			expectedEviction: false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			backend, reg := setupBleveBackend(t, withIndexCacheTTL(cacheTTL), withOwnsIndexFn(func(key resource.NamespacedResource) (bool, error) {
				return tc.owned, tc.ownedCheckError
			}))

			docs := 1
			if !tc.inMemory {
				docs = defaultFileThreshold
			}
			builtIndex, err := backend.BuildIndex(context.Background(), ns, int64(docs), "test", indexTestDocs(ns, docs, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
			require.NoError(t, err)

			require.Same(t, builtIndex, backend.GetIndex(ns))
			// Evict indexes.
			backend.runEvictExpiredOrUnownedIndexes(time.Now().Add(5 * time.Minute))

			if tc.expectedEviction {
				idx := backend.GetIndex(ns)
				require.Nil(t, idx)

				_, err = builtIndex.DocCount(context.Background(), "", nil)
				require.ErrorIs(t, err, bleve.ErrorIndexClosed)

				// Verify that there are no open indexes.
				checkOpenIndexes(t, reg, 0, 0)
			} else {
				idx := backend.GetIndex(ns)
				require.NotNil(t, idx)

				cnt, err := builtIndex.DocCount(context.Background(), "", nil)
				require.NoError(t, err)
				require.Equal(t, int64(docs), cnt)

				// Verify that index is still open
				if tc.inMemory {
					checkOpenIndexes(t, reg, 1, 0)
				} else {
					checkOpenIndexes(t, reg, 0, 1)
				}
			}
		})
	}
}

func TestMemoryIndexIdleOnlyExpiration(t *testing.T) {
	const ttl = 4 * time.Hour
	backend, reg := setupBleveBackend(t, withIndexCacheTTL(ttl), withIndexCacheTTLIdleOnly(true))
	key := resource.NamespacedResource{Namespace: "test", Group: "group", Resource: "resource"}
	build := func(rebuild bool) resource.ResourceIndex {
		idx, err := backend.BuildIndex(t.Context(), key, 1, "test", indexTestDocs(key, 1, 100), nil, rebuild, time.Time{}, 0, resource.BuildIndexOptions{})
		require.NoError(t, err)
		require.True(t, idx.(*bleveIndex).expiration.IsZero())
		return idx
	}
	build(false)

	searched := time.Now().Add(-2 * ttl).Truncate(time.Millisecond)
	require.NotNil(t, backend.getIndexForSearch(key, searched))
	backend.runEvictExpiredOrUnownedIndexes(searched.Add(ttl))
	require.NotNil(t, backend.PeekIndex(key), "the idle timeout has not been exceeded")

	searchedAgain := searched.Add(ttl / 2)
	require.NotNil(t, backend.getIndexForSearch(key, searchedAgain))
	backend.runEvictExpiredOrUnownedIndexes(searched.Add(ttl + time.Millisecond))
	require.NotNil(t, backend.PeekIndex(key), "a search must extend the lifetime beyond the original TTL")

	// Neither background access nor replacement should keep an unused index open.
	require.NotNil(t, backend.getCachedIndex(key, searchedAgain.Add(ttl)))
	rebuilt := build(true)
	_, err := indexTestDocs(key, 1, 101)(rebuilt)
	require.NoError(t, err)
	require.Equal(t, searchedAgain.UnixMilli(), rebuilt.(*bleveIndex).lastSearchedAt.Load())
	backend.runEvictExpiredOrUnownedIndexes(searchedAgain.Add(ttl))
	require.Same(t, rebuilt, backend.PeekIndex(key))

	backend.runEvictExpiredOrUnownedIndexes(searchedAgain.Add(ttl + time.Millisecond))
	require.Nil(t, backend.PeekIndex(key))
	_, err = rebuilt.DocCount(t.Context(), "", nil)
	require.ErrorIs(t, err, bleve.ErrorIndexClosed)
	checkOpenIndexes(t, reg, 0, 0)
}

func TestMemoryIndexIdleOnlyTTL(t *testing.T) {
	for _, tc := range []struct {
		name     string
		ttl      time.Duration
		deadline time.Duration
	}{
		{name: "disabled"},
		{name: "negative", ttl: -time.Second},
		{name: "sub-millisecond", ttl: time.Nanosecond, deadline: time.Millisecond},
		{name: "fractional millisecond", ttl: 1500 * time.Microsecond, deadline: 2 * time.Millisecond},
		{name: "short", ttl: time.Second, deadline: time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend, reg := setupBleveBackend(t, withIndexCacheTTL(tc.ttl), withIndexCacheTTLIdleOnly(true))
			key := resource.NamespacedResource{Namespace: "test", Group: "group", Resource: "resource"}
			idx, err := backend.BuildIndex(t.Context(), key, 1, "test", indexTestDocs(key, 1, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
			require.NoError(t, err)
			cached := idx.(*bleveIndex)
			require.True(t, cached.expiration.IsZero())
			built := time.UnixMilli(cached.lastSearchedAt.Load())

			if tc.ttl <= 0 {
				backend.runEvictExpiredOrUnownedIndexes(built.Add(24 * time.Hour))
				require.Same(t, idx, backend.PeekIndex(key))
				checkOpenIndexes(t, reg, 1, 0)
				return
			}
			backend.runEvictExpiredOrUnownedIndexes(built.Add(tc.deadline))
			require.Same(t, idx, backend.PeekIndex(key))
			backend.runEvictExpiredOrUnownedIndexes(built.Add(tc.deadline + time.Millisecond))
			require.Nil(t, backend.PeekIndex(key), "a never-searched index must also go idle")
			checkOpenIndexes(t, reg, 0, 0)
		})
	}
}

func TestIdleOnlyExpirationPreservesOtherCleanup(t *testing.T) {
	const ttl = 4 * time.Hour
	for _, tc := range []struct {
		name       string
		memory     bool
		global     bool
		owned      bool
		ownsError  error
		elapsed    time.Duration
		wantClosed bool
	}{
		{name: "owned file", owned: true, elapsed: ttl + time.Minute},
		{name: "unowned file", elapsed: unownedIndexIdleTimeout + time.Millisecond, wantClosed: true},
		{name: "unowned memory", memory: true, elapsed: unownedIndexIdleTimeout + time.Millisecond, wantClosed: true},
		{name: "idle global file", global: true, owned: true, elapsed: time.Hour + time.Millisecond, wantClosed: true},
		{name: "file ownership error", ownsError: errors.New("ownership unavailable"), elapsed: ttl + time.Minute},
		{name: "memory ownership error", memory: true, ownsError: errors.New("ownership unavailable"), elapsed: ttl + time.Millisecond, wantClosed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend, _ := setupBleveBackend(t, withIndexCacheTTL(ttl), withIndexCacheTTLIdleOnly(true), withGlobalIndexIdleTimeout(time.Hour),
				withOwnsIndexFn(func(resource.NamespacedResource) (bool, error) { return tc.owned, tc.ownsError }))
			docKey := resource.NamespacedResource{Namespace: "test", Group: "group", Resource: "resource"}
			key := docKey
			if tc.global {
				key = resource.GlobalSearchKey(key.Namespace)
			}
			docs := defaultFileThreshold
			if tc.memory {
				docs = 1
			}
			idx, err := backend.BuildIndex(t.Context(), key, int64(docs), "test", indexTestDocs(docKey, docs, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
			require.NoError(t, err)
			lastSearch := time.UnixMilli(idx.(*bleveIndex).lastSearchedAt.Load())
			backend.runEvictExpiredOrUnownedIndexes(lastSearch.Add(tc.elapsed))
			if tc.wantClosed {
				require.Nil(t, backend.PeekIndex(key))
				_, err := idx.DocCount(t.Context(), "", nil)
				require.ErrorIs(t, err, bleve.ErrorIndexClosed)
			} else {
				require.Same(t, idx, backend.PeekIndex(key))
			}
		})
	}
}

func TestUnownedIndexIdleTimeout(t *testing.T) {
	for _, tc := range []struct {
		name     string
		inMemory bool
		cacheTTL time.Duration
		timeout  time.Duration
	}{
		{name: "memory", inMemory: true, cacheTTL: 4 * time.Hour, timeout: 10 * time.Minute},
		{name: "file", cacheTTL: 4 * time.Hour, timeout: 10 * time.Minute},
		{name: "shorter cache TTL", cacheTTL: 5 * time.Minute, timeout: 5 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend, reg := setupBleveBackend(t, withIndexCacheTTL(tc.cacheTTL), withOwnsIndexFn(func(resource.NamespacedResource) (bool, error) {
				return false, nil
			}))
			key := resource.NamespacedResource{Namespace: "test", Group: "group", Resource: "resource"}
			docs := defaultFileThreshold
			if tc.inMemory {
				docs = 1
			}
			idx, err := backend.BuildIndex(t.Context(), key, int64(docs), "test", indexTestDocs(key, docs, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
			require.NoError(t, err)

			beforeUse := time.Now().Truncate(time.Millisecond)
			require.NotNil(t, backend.getCachedIndex(key, beforeUse.Add(-tc.timeout)))
			require.Same(t, idx, backend.GetIndex(key))
			now := time.UnixMilli(backend.peekCachedIndex(key).lastFetchedFromCache.Load())
			require.GreaterOrEqual(t, now.UnixMilli(), beforeUse.UnixMilli())
			accessedAt := now.Add(tc.timeout / 2)
			backend.runEvictExpiredOrUnownedIndexes(accessedAt)
			require.NotNil(t, backend.getCachedIndex(key, accessedAt))

			backend.runEvictExpiredOrUnownedIndexes(now.Add(tc.timeout + time.Millisecond))
			require.NotNil(t, backend.peekCachedIndex(key), "recent access must delay eviction")
			deadline := accessedAt.Add(tc.timeout)
			backend.runEvictExpiredOrUnownedIndexes(deadline)
			require.NotNil(t, backend.peekCachedIndex(key))

			backend.runEvictExpiredOrUnownedIndexes(deadline.Add(time.Millisecond))
			require.Nil(t, backend.peekCachedIndex(key))
			_, err = idx.DocCount(t.Context(), "", nil)
			require.ErrorIs(t, err, bleve.ErrorIndexClosed)
			checkOpenIndexes(t, reg, 0, 0)
		})
	}
}

// A global index nobody searches is closed, so its namespace stops paying for
// reconciles, watch writes and snapshots. Background reads and rebuilds do not
// count as searches, and per-resource indexes stay open.
func TestOwnedGlobalIndexIdleTimeout(t *testing.T) {
	const timeout = 6 * time.Hour
	backend, reg := setupBleveBackend(t, withIndexCacheTTL(4*time.Hour), withGlobalIndexIdleTimeout(timeout))
	global := resource.GlobalSearchKey("test")
	perResource := resource.NamespacedResource{Namespace: "test", Group: "group", Resource: "resource"}
	docs := defaultFileThreshold
	build := func(key resource.NamespacedResource, rebuild bool) resource.ResourceIndex {
		idx, err := backend.BuildIndex(t.Context(), key, int64(docs), "test", indexTestDocs(perResource, docs, 100), nil, rebuild, time.Time{}, 0, resource.BuildIndexOptions{})
		require.NoError(t, err)
		return idx
	}
	build(global, false)
	build(perResource, false)

	// In the past, so the rebuild below happens after the last search.
	searched := time.Now().Add(-2 * timeout)
	require.NotNil(t, backend.getIndexForSearch(global, searched))
	require.NotNil(t, backend.PeekIndex(global))
	backend.runEvictExpiredOrUnownedIndexes(searched.Add(timeout))
	require.NotNil(t, backend.peekCachedIndex(global), "not idle for longer than the timeout yet")

	// A search moves the deadline.
	searchedAgain := searched.Add(timeout / 2)
	require.NotNil(t, backend.getIndexForSearch(global, searchedAgain))
	backend.runEvictExpiredOrUnownedIndexes(searched.Add(timeout + time.Millisecond))
	require.NotNil(t, backend.peekCachedIndex(global), "a search must delay closing")

	// A rebuild after the last search does not.
	rebuilt := build(global, true)
	backend.runEvictExpiredOrUnownedIndexes(searchedAgain.Add(timeout + time.Millisecond))
	require.Nil(t, backend.peekCachedIndex(global))
	_, err := rebuilt.DocCount(t.Context(), "", nil)
	require.ErrorIs(t, err, bleve.ErrorIndexClosed)
	require.NotNil(t, backend.peekCachedIndex(perResource), "per-resource indexes are not closed for being idle")
	checkOpenIndexes(t, reg, 0, 1)
}

// A global index closed for being idle while it was being rebuilt is not
// reopened by the rebuild.
func TestRebuildDoesNotReopenAnIdleClosedGlobalIndex(t *testing.T) {
	backend, reg := setupBleveBackend(t)
	global := resource.GlobalSearchKey("test")
	docsKey := resource.NamespacedResource{Namespace: "test", Group: "group", Resource: "resource"}
	docs := defaultFileThreshold
	_, err := backend.BuildIndex(t.Context(), global, int64(docs), "test", indexTestDocs(docsKey, docs, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)

	listDirs := func() []string {
		entries, err := os.ReadDir(backend.getResourceDir(global))
		require.NoError(t, err)
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		return names
	}
	before := listDirs()

	var rebuilt resource.ResourceIndex
	_, err = backend.BuildIndex(t.Context(), global, int64(docs), "rebuild", func(index resource.ResourceIndex) (int64, error) {
		// The index goes idle and is closed while the rebuild lists documents.
		backend.cacheMx.Lock()
		idx := backend.cache[global]
		delete(backend.cache, global)
		backend.cacheMx.Unlock()
		backend.closeIndex(idx, global)
		rebuilt = index
		return indexTestDocs(docsKey, docs, 100)(index)
	}, nil, true, time.Time{}, 0, resource.BuildIndexOptions{})
	require.ErrorIs(t, err, resource.ErrIndexClosedDuringRebuild)
	require.Nil(t, backend.peekCachedIndex(global))
	checkOpenIndexes(t, reg, 0, 0)

	require.NotNil(t, rebuilt)
	_, err = rebuilt.DocCount(t.Context(), "", nil)
	require.ErrorIs(t, err, bleve.ErrorIndexClosed, "the discarded index is closed")
	require.Equal(t, before, listDirs(), "the discarded index's directory is removed; the closed one stays for a later search")
}

func TestRebuildAfterIndexEviction(t *testing.T) {
	const ttl = 4 * time.Hour
	for _, tc := range []struct {
		name        string
		idleOnly    bool
		memory      bool
		grow        bool
		owned       bool
		wantDiscard bool
	}{
		{name: "idle-only memory", idleOnly: true, memory: true, owned: true, wantDiscard: true},
		{name: "idle-only memory promoted to file", idleOnly: true, memory: true, grow: true, owned: true, wantDiscard: true},
		{name: "age-based memory", memory: true, owned: true},
		{name: "unowned file", idleOnly: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend, reg := setupBleveBackend(t, withIndexCacheTTL(ttl), withIndexCacheTTLIdleOnly(tc.idleOnly),
				withOwnsIndexFn(func(resource.NamespacedResource) (bool, error) { return tc.owned, nil }))
			key := resource.NamespacedResource{Namespace: "test", Group: "group", Resource: "resource"}
			docs := defaultFileThreshold
			if tc.memory {
				docs = 1
			}
			original, err := backend.BuildIndex(t.Context(), key, int64(docs), "test", indexTestDocs(key, docs, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
			require.NoError(t, err)

			if tc.grow {
				docs = defaultFileThreshold
				_, err := indexTestDocs(key, docs, 101)(original)
				require.NoError(t, err)
				count, err := original.DocCount(t.Context(), "", nil)
				require.NoError(t, err)
				require.EqualValues(t, docs, count)
				require.Equal(t, indexStorageMemory, original.(*bleveIndex).indexStorage)
			}

			var replacement resource.ResourceIndex
			rebuilt, err := backend.BuildIndex(t.Context(), key, int64(docs), "rebuild", func(index resource.ResourceIndex) (int64, error) {
				cached := backend.peekCachedIndex(key)
				require.NotNil(t, cached)
				var deadline time.Time
				switch {
				case tc.memory && tc.idleOnly:
					deadline = time.UnixMilli(cached.lastSearchedAt.Load()).Add(ttl)
				case tc.memory:
					deadline = cached.expiration
				default:
					deadline = time.UnixMilli(cached.lastFetchedFromCache.Load()).Add(unownedIndexIdleTimeout)
				}
				backend.runEvictExpiredOrUnownedIndexes(deadline.Add(time.Millisecond))
				require.Nil(t, backend.PeekIndex(key))
				replacement = index
				rv, err := indexTestDocs(key, docs, 102)(index)
				if tc.grow {
					require.NoError(t, err)
					promoted, _, _ := index.(*adaptiveBuildIndex).finalState()
					require.Equal(t, indexStorageFile, promoted.indexStorage)
				}
				return rv, err
			}, nil, true, time.Time{}, 0, resource.BuildIndexOptions{})

			if tc.wantDiscard {
				require.ErrorIs(t, err, resource.ErrIndexClosedDuringRebuild)
				require.Nil(t, backend.PeekIndex(key))
				_, err = replacement.DocCount(t.Context(), "", nil)
				require.ErrorIs(t, err, bleve.ErrorIndexClosed)
				checkOpenIndexes(t, reg, 0, 0)
				verifyDirEntriesCount(t, backend.getResourceDir(key), 0)
			} else {
				require.NoError(t, err)
				require.Same(t, rebuilt, backend.PeekIndex(key))
				if tc.memory {
					checkOpenIndexes(t, reg, 1, 0)
				} else {
					checkOpenIndexes(t, reg, 0, 1)
				}
			}
			_, err = original.DocCount(t.Context(), "", nil)
			require.ErrorIs(t, err, bleve.ErrorIndexClosed)
		})
	}
}

func TestRebuildSkipsMemoryIndexEvictedBeforeBackendLookup(t *testing.T) {
	const ttl = 4 * time.Hour
	backend, reg := setupBleveBackend(t, withIndexCacheTTL(ttl), withIndexCacheTTLIdleOnly(true))
	key := resource.NamespacedResource{Namespace: "test", Group: "group", Resource: "resource"}
	_, err := backend.BuildIndex(t.Context(), key, 1, "test", indexTestDocs(key, 1, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)
	original := backend.PeekIndex(key)
	require.NotNil(t, original)

	lastSearch := time.UnixMilli(original.(*bleveIndex).lastSearchedAt.Load())
	backend.runEvictExpiredOrUnownedIndexes(lastSearch.Add(ttl + time.Millisecond))
	require.Nil(t, backend.PeekIndex(key))

	builderCalled := false
	_, err = backend.BuildIndex(t.Context(), key, 1, "rebuild", func(index resource.ResourceIndex) (int64, error) {
		builderCalled = true
		return indexTestDocs(key, 1, 101)(index)
	}, nil, true, time.Time{}, 0, resource.BuildIndexOptions{RebuildFrom: original})
	require.ErrorIs(t, err, resource.ErrIndexClosedDuringRebuild)
	require.False(t, builderCalled)
	require.Nil(t, backend.PeekIndex(key))
	checkOpenIndexes(t, reg, 0, 0)
}

func TestNewUnownedIndexIdleTimeout(t *testing.T) {
	backend, reg := setupBleveBackend(t, withIndexCacheTTL(4*time.Hour), withOwnsIndexFn(func(resource.NamespacedResource) (bool, error) {
		return false, nil
	}))
	key := resource.NamespacedResource{Namespace: "test", Group: "group", Resource: "resource"}
	beforeBuild := time.Now().UnixMilli()
	idx, err := backend.BuildIndex(t.Context(), key, defaultFileThreshold, "test", indexTestDocs(key, defaultFileThreshold, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)
	cached := backend.peekCachedIndex(key)
	require.GreaterOrEqual(t, cached.lastFetchedFromCache.Load(), beforeBuild)

	deadline := time.UnixMilli(cached.lastFetchedFromCache.Load()).Add(unownedIndexIdleTimeout)
	backend.runEvictExpiredOrUnownedIndexes(deadline)
	require.Same(t, idx, backend.PeekIndex(key))
	backend.runEvictExpiredOrUnownedIndexes(deadline.Add(time.Millisecond))
	require.Nil(t, backend.PeekIndex(key))
	checkOpenIndexes(t, reg, 0, 0)
}

func TestBackgroundInspectionDoesNotPreventUnownedIndexEviction(t *testing.T) {
	for _, scan := range []struct {
		name string
		run  func(*testing.T, *bleveBackend, resource.NamespacedResource)
	}{
		{
			name: "cached lookup",
			run: func(t *testing.T, backend *bleveBackend, key resource.NamespacedResource) {
				require.NotNil(t, backend.PeekIndex(key))
			},
		},
		{
			name: "document counts",
			run: func(t *testing.T, backend *bleveBackend, _ resource.NamespacedResource) {
				require.Equal(t, int64(defaultFileThreshold), backend.TotalDocs())
			},
		},
	} {
		t.Run(scan.name, func(t *testing.T) {
			backend, reg := setupBleveBackend(t, withIndexCacheTTL(4*time.Hour), withOwnsIndexFn(func(resource.NamespacedResource) (bool, error) {
				return false, nil
			}))
			key := resource.NamespacedResource{Namespace: "test", Group: "group", Resource: "resource"}
			idx, err := backend.BuildIndex(t.Context(), key, defaultFileThreshold, "test", indexTestDocs(key, defaultFileThreshold, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
			require.NoError(t, err)
			lastAccess := time.Now().Add(-time.Minute).Truncate(time.Millisecond)
			cached := backend.getCachedIndex(key, lastAccess)
			require.Equal(t, indexStorageFile, cached.indexStorage)

			for i := range 3 {
				scan.run(t, backend, key)
				require.Equal(t, lastAccess.UnixMilli(), cached.lastFetchedFromCache.Load())
				backend.runEvictExpiredOrUnownedIndexes(lastAccess.Add(time.Duration(i) * 5 * time.Minute))
				require.Same(t, idx, backend.PeekIndex(key))
			}

			backend.runEvictExpiredOrUnownedIndexes(lastAccess.Add(unownedIndexIdleTimeout + time.Millisecond))
			require.Nil(t, backend.PeekIndex(key), "idle unowned file index must be evicted despite repeated scans")
			_, err = idx.DocCount(t.Context(), "", nil)
			require.ErrorIs(t, err, bleve.ErrorIndexClosed)
			checkOpenIndexes(t, reg, 0, 0)
		})
	}
}

func TestCloseAllIndexes(t *testing.T) {
	ns := resource.NamespacedResource{
		Namespace: "test",
		Group:     "group",
		Resource:  "resource",
	}
	ns2 := resource.NamespacedResource{
		Namespace: "test2",
		Group:     "group",
		Resource:  "resource",
	}

	tmpDir := t.TempDir()
	backend1, reg := setupBleveBackend(t, withRootDir(tmpDir))
	_, err := backend1.BuildIndex(context.Background(), ns, 10 /* file based */, "test", indexTestDocs(ns, 10, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)
	_, err = backend1.BuildIndex(context.Background(), ns2, 1 /* memory based */, "test", indexTestDocs(ns2, 1, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)

	// Verify two open indexes.
	checkOpenIndexes(t, reg, 1, 1)
	backend1.closeAllIndexes()

	// Verify that there are no open indexes after closeAllIndexes call.
	checkOpenIndexes(t, reg, 0, 0)
}

func TestBuildIndex(t *testing.T) {
	ns := resource.NamespacedResource{
		Namespace: "test",
		Group:     "group",
		Resource:  "resource",
	}

	for _, rebuild := range []bool{false, true} {
		testName := fmt.Sprintf("rebuild=%t", rebuild)

		t.Run(testName, func(t *testing.T) {
			tmpDir := t.TempDir()

			const (
				firstIndexDocsCount  = 10
				secondIndexDocsCount = 1000
			)

			{
				backend, _ := setupBleveBackend(t, withFileThreshold(5), withRootDir(tmpDir))
				_, err := backend.BuildIndex(context.Background(), ns, firstIndexDocsCount, "test", indexTestDocs(ns, firstIndexDocsCount, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
				require.NoError(t, err)
				backend.Stop()
			}

			var lastImportTime time.Time
			if rebuild {
				// The import must follow the first build to prevent index reuse.
				lastImportTime = time.Now()
			}

			newBackend, _ := setupBleveBackend(t, withFileThreshold(5), withRootDir(tmpDir))
			idx, err := newBackend.BuildIndex(context.Background(), ns, secondIndexDocsCount, "test", indexTestDocs(ns, secondIndexDocsCount, 100), nil, false, lastImportTime, 0, resource.BuildIndexOptions{})
			require.NoError(t, err)

			cnt, err := idx.DocCount(context.Background(), "", nil)
			require.NoError(t, err)
			if rebuild {
				require.Equal(t, int64(secondIndexDocsCount), cnt, "Index has been not rebuilt")
			} else {
				require.Equal(t, int64(firstIndexDocsCount), cnt, "Index has not been reused")
			}
		})
	}
}

func TestBuildIndexDoesNotReuseFileIndexWithoutResourceVersion(t *testing.T) {
	ns := resource.NamespacedResource{
		Namespace: "test",
		Group:     "group",
		Resource:  "resource",
	}
	tmpDir := t.TempDir()
	backend, _ := setupBleveBackend(t, withRootDir(tmpDir))

	mapper, err := GetBleveMappings(nil, ns.Group, ns.Resource, nil)
	require.NoError(t, err)
	resourceDir := backend.getResourceDir(ns)
	require.NoError(t, os.MkdirAll(resourceDir, 0o750))
	unfinished, err := newBleveIndex(filepath.Join(resourceDir, formatIndexName(time.Now())), mapper, time.Now(), buildVersion, nil, "")
	require.NoError(t, err)
	rv, err := getRV(unfinished)
	require.NoError(t, err)
	require.Zero(t, rv)
	require.NoError(t, unfinished.Close())

	buildCalls := 0
	builder := func(index resource.ResourceIndex) (int64, error) {
		buildCalls++
		return indexTestDocs(ns, 10, 100)(index)
	}
	idx, err := backend.BuildIndex(t.Context(), ns, 10, "test", builder, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)
	require.Equal(t, 1, buildCalls)

	count, err := idx.DocCount(t.Context(), "", nil)
	require.NoError(t, err)
	require.Equal(t, int64(10), count)
	require.Equal(t, int64(100), idx.(*bleveIndex).resourceVersion.Load())
	verifyDirEntriesCount(t, resourceDir, 1)
}

func TestBuildIndexAdaptivePromotion(t *testing.T) {
	ns := resource.NamespacedResource{
		Namespace: "test",
		Group:     "group",
		Resource:  "resource",
	}

	t.Run("small build stays in memory", func(t *testing.T) {
		backend, reg := setupBleveBackend(t, withFileThreshold(5))

		idx, err := backend.BuildIndex(t.Context(), ns, 100, "test", indexTestDocs(ns, 4, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
		require.NoError(t, err)

		bleveIdx := idx.(*bleveIndex)
		assert.Equal(t, indexStorageMemory, bleveIdx.indexStorage)
		assert.False(t, bleveIdx.expiration.IsZero())
		verifyDirEntriesCount(t, backend.getResourceDir(ns), 0)
		checkOpenIndexes(t, reg, 1, 0)
	})

	t.Run("build crossing threshold promotes to filesystem", func(t *testing.T) {
		backend, reg := setupBleveBackend(t, withFileThreshold(5))

		idx, err := backend.BuildIndex(t.Context(), ns, 1, "test", indexTestDocs(ns, 5, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
		require.NoError(t, err)

		bleveIdx := idx.(*bleveIndex)
		assert.Equal(t, indexStorageFile, bleveIdx.indexStorage)
		assert.True(t, bleveIdx.expiration.IsZero())
		verifyDirEntriesCount(t, backend.getResourceDir(ns), 1)
		checkOpenIndexes(t, reg, 0, 1)

		cnt, err := idx.DocCount(t.Context(), "", nil)
		require.NoError(t, err)
		assert.Equal(t, int64(5), cnt)

		resp := searchTitle(t, idx, "Document", 10, ns)
		assert.Equal(t, int64(5), resp.TotalHits)

		assert.Equal(t, int64(100), bleveIdx.resourceVersion.Load())
		rv, err := getRV(bleveIdx.index)
		require.NoError(t, err)
		assert.Equal(t, int64(100), rv)

		buildInfo, err := getBuildInfo(bleveIdx.index)
		require.NoError(t, err)
		assert.Equal(t, buildVersion, buildInfo.BuildVersion)
		assert.NotZero(t, buildInfo.BuildTime)

		mutationCount, err := bleveIdx.getSnapshotMutationCount()
		require.NoError(t, err)
		assert.Equal(t, int64(5), mutationCount)
	})

	t.Run("incremental update does not promote memory index", func(t *testing.T) {
		backend, reg := setupBleveBackend(t, withFileThreshold(5))

		idx, err := backend.BuildIndex(t.Context(), ns, 1, "test", indexTestDocs(ns, 1, 100), updateTestDocs(ns, 5), false, time.Time{}, 0, resource.BuildIndexOptions{})
		require.NoError(t, err)
		bleveIdx := idx.(*bleveIndex)
		require.Equal(t, indexStorageMemory, bleveIdx.indexStorage)

		_, err = idx.UpdateIndex(t.Context())
		require.NoError(t, err)

		assert.Equal(t, indexStorageMemory, bleveIdx.indexStorage)
		verifyDirEntriesCount(t, backend.getResourceDir(ns), 0)
		checkOpenIndexes(t, reg, 1, 0)

		cnt, err := idx.DocCount(t.Context(), "", nil)
		require.NoError(t, err)
		assert.Equal(t, int64(5), cnt)
	})

	t.Run("build failure before promotion leaves no filesystem directory", func(t *testing.T) {
		backend, _ := setupBleveBackend(t, withFileThreshold(5))

		idx, err := backend.BuildIndex(t.Context(), ns, 100, "test", func(resource.ResourceIndex) (int64, error) {
			return 0, errors.New("fail before promotion")
		}, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
		require.Error(t, err)
		require.Nil(t, idx)
		verifyDirEntriesCount(t, backend.getResourceDir(ns), 0)
		require.Empty(t, backend.inFlightBuildDirs)
	})

	t.Run("build failure after promotion removes filesystem directory", func(t *testing.T) {
		backend, _ := setupBleveBackend(t, withFileThreshold(5))

		idx, err := backend.BuildIndex(t.Context(), ns, 100, "test", func(index resource.ResourceIndex) (int64, error) {
			_, buildErr := indexTestDocs(ns, 5, 100)(index)
			require.NoError(t, buildErr)
			return 0, errors.New("fail after promotion")
		}, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
		require.Error(t, err)
		require.Nil(t, idx)
		verifyDirEntriesCount(t, backend.getResourceDir(ns), 0)
		require.Empty(t, backend.inFlightBuildDirs)
	})
}

func TestRebuildingIndexClosesPreviousCachedIndex(t *testing.T) {
	ns := resource.NamespacedResource{
		Namespace: "test",
		Group:     "group",
		Resource:  "resource",
	}

	for name, testCase := range map[string]struct {
		firstInMemory  bool
		secondInMemory bool
	}{
		"in-memory, in-memory": {true, true},
		"in-memory, file":      {true, false},
		"file, in-memory":      {false, true},
		"file, file":           {false, false},
	} {
		t.Run(name, func(t *testing.T) {
			backend, reg := setupBleveBackend(t, withIndexCacheTTL(time.Nanosecond))

			firstDocs := 100
			if testCase.firstInMemory {
				firstDocs = 1
			}
			firstIndex, err := backend.BuildIndex(context.Background(), ns, int64(firstDocs), "test", indexTestDocs(ns, firstDocs, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
			require.NoError(t, err)

			if testCase.firstInMemory {
				verifyDirEntriesCount(t, backend.getResourceDir(ns), 0)
			} else {
				verifyDirEntriesCount(t, backend.getResourceDir(ns), 1)
			}

			openInMemoryIndexes := 0

			secondDocs := 100
			if testCase.secondInMemory {
				secondDocs = 1
				openInMemoryIndexes = 1
			}
			secondIndex, err := backend.BuildIndex(context.Background(), ns, int64(secondDocs), "test", indexTestDocs(ns, secondDocs, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
			require.NoError(t, err)

			if testCase.secondInMemory {
				verifyDirEntriesCount(t, backend.getResourceDir(ns), 0)
			} else {
				verifyDirEntriesCount(t, backend.getResourceDir(ns), 1)
			}

			// Verify that first and second index are different, and first one is now closed.
			require.NotEqual(t, firstIndex, secondIndex)

			_, err = firstIndex.DocCount(context.Background(), "", nil)
			require.ErrorIs(t, err, bleve.ErrorIndexClosed)

			cnt, err := secondIndex.DocCount(context.Background(), "", nil)
			require.NoError(t, err)
			require.Equal(t, int64(secondDocs), cnt)

			checkOpenIndexes(t, reg, openInMemoryIndexes, 1-openInMemoryIndexes)
		})
	}
}

func TestOpenIndexesByKind(t *testing.T) {
	backend, reg := setupBleveBackend(t)
	dashboard := resource.NamespacedResource{Namespace: "test", Group: "dashboard.grafana.app", Resource: "dashboards"}
	otherNamespace := dashboard
	otherNamespace.Namespace = "other"
	fileDashboard := dashboard
	fileDashboard.Namespace = "file"
	folder := resource.NamespacedResource{Namespace: "test", Group: "folder.grafana.app", Resource: "folders"}
	global := resource.GlobalSearchKey("test")

	build := func(key resource.NamespacedResource, docs int, rebuild bool) {
		t.Helper()
		docsKey := key
		if key.IsGlobal() {
			docsKey = dashboard
		}
		_, err := backend.BuildIndex(t.Context(), key, int64(docs), "test", indexTestDocs(docsKey, docs, 100), nil, rebuild, time.Time{}, 0, resource.BuildIndexOptions{})
		require.NoError(t, err)
	}
	check := func(memoryDashboards, fileDashboards, memoryFolders, fileGlobal int) {
		t.Helper()
		require.NoError(t, testutil.GatherAndCompare(reg, strings.NewReader(fmt.Sprintf(`
			# HELP grafana_index_server_open_indexes Number of open indexes by storage type and kind. Global indexes use kind="global".
			# TYPE grafana_index_server_open_indexes gauge
			grafana_index_server_open_indexes{index_storage="memory",kind="dashboards"} %d
			grafana_index_server_open_indexes{index_storage="file",kind="dashboards"} %d
			grafana_index_server_open_indexes{index_storage="memory",kind="folders"} %d
			grafana_index_server_open_indexes{index_storage="file",kind="global"} %d
		`, memoryDashboards, fileDashboards, memoryFolders, fileGlobal)), "grafana_index_server_open_indexes"))
	}

	build(dashboard, 1, false)
	build(otherNamespace, 1, false)
	build(fileDashboard, defaultFileThreshold, false)
	build(folder, 1, false)
	build(global, defaultFileThreshold, false)
	check(2, 1, 1, 1)

	build(dashboard, 1, true)
	check(2, 1, 1, 1)

	build(dashboard, defaultFileThreshold, true)
	check(1, 2, 1, 1)

	backend.runEvictExpiredOrUnownedIndexes(time.Now().Add(2 * defaultIndexCacheTTL))
	check(0, 2, 0, 1)

	backend.closeAllIndexes()
	check(0, 0, 0, 0)
}

func checkOpenIndexes(t *testing.T, reg prometheus.Gatherer, memory, file int) {
	t.Helper()

	families, err := reg.Gather()
	require.NoError(t, err)
	counts := map[string]float64{}
	for _, family := range families {
		if family.GetName() != "grafana_index_server_open_indexes" {
			continue
		}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == "index_storage" {
					counts[label.GetValue()] += metric.GetGauge().GetValue()
				}
			}
		}
	}
	require.Equal(t, float64(memory), counts["memory"])
	require.Equal(t, float64(file), counts["file"])
}

func verifyDirEntriesCount(t *testing.T, dir string, count int) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			ents = nil
			// This is fine, if dir doesn't exist.
		} else {
			require.NoError(t, err)
		}
	}
	require.Len(t, ents, count)
}

func indexTestDocs(ns resource.NamespacedResource, docs int, listRV int64) resource.BuildFn {
	return func(index resource.ResourceIndex) (int64, error) {
		items := make([]*resource.BulkIndexItem, 0, docs)
		for i := range docs {
			items = append(items, &resource.BulkIndexItem{
				Action: resource.ActionIndex,
				Doc: &resource.IndexableDocument{
					Key: &resourcepb.ResourceKey{
						Namespace: ns.Namespace,
						Group:     ns.Group,
						Resource:  ns.Resource,
						Name:      fmt.Sprintf("doc%d", i),
					},
					Title: fmt.Sprintf("Document %d", i),
				},
			})
		}

		err := index.BulkIndex(&resource.BulkIndexRequest{Items: items})
		return listRV, err
	}
}

func updateTestDocs(ns resource.NamespacedResource, docs int) resource.UpdateFn {
	cnt := 0

	return func(context context.Context, index resource.ResourceIndex, sinceRV int64) (newRV int64, updatedDocs int, _ error) {
		cnt++

		items := make([]*resource.BulkIndexItem, 0, docs)
		for i := range docs {
			items = append(items, &resource.BulkIndexItem{
				Action: resource.ActionIndex,
				Doc: &resource.IndexableDocument{
					Key: &resourcepb.ResourceKey{
						Namespace: ns.Namespace,
						Group:     ns.Group,
						Resource:  ns.Resource,
						Name:      fmt.Sprintf("doc%d", i),
					},
					Title: fmt.Sprintf("Document %d (gen_%d)", i, cnt),
				},
			})
		}

		err := index.BulkIndex(&resource.BulkIndexRequest{Items: items})
		// Simulate RV increase
		return sinceRV + int64(docs), docs, err
	}
}

func TestCleanOldIndexes(t *testing.T) {
	dir := t.TempDir()

	b, _ := setupBleveBackend(t, withRootDir(dir))

	t.Run("with skip", func(t *testing.T) {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "index-1/a"), 0750))
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "index-2/b"), 0750))
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "index-3/c"), 0750))

		b.cleanOldIndexes(dir, "index-2")
		files, err := os.ReadDir(dir)
		require.NoError(t, err)
		require.Len(t, files, 1)
		require.Equal(t, "index-2", files[0].Name())
	})

	t.Run("without skip", func(t *testing.T) {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "index-1/a"), 0750))
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "index-2/b"), 0750))
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "index-3/c"), 0750))

		b.cleanOldIndexes(dir, "")
		files, err := os.ReadDir(dir)
		require.NoError(t, err)
		require.Len(t, files, 0)
	})

	t.Run("in-flight build directory is preserved", func(t *testing.T) {
		dir := t.TempDir()
		b, _ := setupBleveBackend(t, withRootDir(dir))

		require.NoError(t, os.MkdirAll(filepath.Join(dir, "index-1/a"), 0750))
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "index-2/b"), 0750))
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "index-3/c"), 0750))

		// Pretend a concurrent BuildIndex is using index-2.
		inFlightDir := filepath.Join(dir, "index-2")
		b.registerInFlightBuildDir(inFlightDir)
		t.Cleanup(func() { b.unregisterInFlightBuildDir(inFlightDir) })

		b.cleanOldIndexes(dir, "index-3")

		names := dirEntryNames(t, dir)
		require.ElementsMatch(t, []string{"index-2", "index-3"}, names,
			"in-flight directory and skipName must both survive cleanup")
	})
}

func TestReserveIndexDirSkipsInFlightReservation(t *testing.T) {
	dir := t.TempDir()
	b, _ := setupBleveBackend(t, withRootDir(dir))
	resourceDir := filepath.Join(dir, "resource")

	firstDir, firstName, err := b.reserveIndexDir(resourceDir)
	require.NoError(t, err)
	defer b.unregisterInFlightBuildDir(firstDir)

	secondDir, secondName, err := b.reserveIndexDir(resourceDir)
	require.NoError(t, err)
	defer b.unregisterInFlightBuildDir(secondDir)

	require.NotEqual(t, firstName, secondName)
	require.NotEqual(t, firstDir, secondDir)
	require.NoDirExists(t, firstDir)
	require.NoDirExists(t, secondDir)
	require.Len(t, b.inFlightBuildDirs, 2)
}

func dirEntryNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// TestBuildIndexConcurrentBuildsForSameKeyDoNotDeleteEachOthersDirs covers
// the case of two concurrent BuildIndex calls for the same key, the second
// finishing first and running cleanOldIndexes while the first is still
// building. cleanOldIndexes must skip the first build's directory, otherwise
// the still-running build's segments get wiped from disk and persists fail
// with ENOENT.
func TestBuildIndexConcurrentBuildsForSameKeyDoNotDeleteEachOthersDirs(t *testing.T) {
	backend, _ := setupBleveBackend(t, withFileThreshold(1))
	ns := resource.NamespacedResource{Namespace: "ns", Group: "group", Resource: "res"}
	resourceDir := backend.getResourceDir(ns)

	// Seed the cache with a file-based index so the subsequent rebuilds skip
	// the cold-start reuse path (which would otherwise collide on the bolt
	// lock of the already-open initial index).
	_, err := backend.BuildIndex(t.Context(), ns, 100, "init",
		indexTestDocs(ns, 1, 1),
		nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)
	initDirs := dirEntryNames(t, resourceDir)
	require.Len(t, initDirs, 1)

	// Start build A and park its builder after promotion, so A's directory is on
	// disk and registered as in-flight while B runs.
	aEntered := make(chan struct{})
	aRelease := make(chan struct{})
	aDone := make(chan struct{})
	go func() {
		defer close(aDone)
		_, _ = backend.BuildIndex(t.Context(), ns, 100, "build-a",
			func(index resource.ResourceIndex) (int64, error) {
				if err := index.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{{
					Action: resource.ActionIndex,
					Doc: &resource.IndexableDocument{
						Key:   &resourcepb.ResourceKey{Namespace: ns.Namespace, Group: ns.Group, Resource: ns.Resource, Name: "doc-a"},
						Title: "Document A",
					},
				}}}); err != nil {
					return 0, err
				}
				close(aEntered)
				<-aRelease
				return 1, nil
			}, nil, true, time.Time{}, 0, resource.BuildIndexOptions{})
	}()
	<-aEntered

	// A's directory is the new entry that appeared since the initial build.
	var aDir string
	for _, name := range dirEntryNames(t, resourceDir) {
		if name != initDirs[0] {
			aDir = name
			break
		}
	}
	require.NotEmpty(t, aDir)

	// Run B to completion. B's cleanOldIndexes runs while A is still in flight.
	_, err = backend.BuildIndex(t.Context(), ns, 100, "build-b",
		indexTestDocs(ns, 1, 2),
		nil, true, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)

	require.Contains(t, dirEntryNames(t, resourceDir), aDir,
		"A's directory was deleted by B's cleanOldIndexes while A was still in flight")

	// Let A finish so its goroutine cleans up before the test ends.
	close(aRelease)
	<-aDone

	require.Empty(t, backend.inFlightBuildDirs,
		"in-flight directory registrations leaked after both builds finished")
}

// TestBuildIndexColdStartReuseRejectionDoesNotLeakInFlightDir guards against
// a leak in the path where findPreviousFileBasedIndex registers the reused
// directory but tryReuseFileIndex then rejects it because its BuildTime
// predates lastImportTime. Without unregistering on the reject path, the
// stale directory would remain registered for the lifetime of the process,
// causing cleanOldIndexes to skip it forever.
func TestBuildIndexColdStartReuseRejectionDoesNotLeakInFlightDir(t *testing.T) {
	backend, _ := setupBleveBackend(t, withFileThreshold(1))
	ns := resource.NamespacedResource{Namespace: "ns", Group: "group", Resource: "res"}

	// Build an initial file-based index so a directory exists on disk.
	_, err := backend.BuildIndex(t.Context(), ns, 100, "init",
		func(_ resource.ResourceIndex) (int64, error) { return 1, nil },
		nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)

	// Drop the cached entry and close the index, simulating a fresh process
	// boot that finds an out-of-date persisted index on disk.
	backend.cacheMx.Lock()
	prev := backend.cache[ns]
	delete(backend.cache, ns)
	backend.cacheMx.Unlock()
	require.NotNil(t, prev)
	require.NoError(t, prev.stopUpdaterAndCloseIndex())

	// Call BuildIndex with lastImportTime > the existing index's BuildTime.
	// tryReuseFileIndex opens the on-disk dir, sees the build is stale, and
	// closes + rejects it; createEmptyFileIndex then builds a fresh one.
	_, err = backend.BuildIndex(t.Context(), ns, 100, "rebuild-after-import",
		func(_ resource.ResourceIndex) (int64, error) { return 2, nil },
		nil, false, time.Now().Add(time.Hour), 0, resource.BuildIndexOptions{})
	require.NoError(t, err)

	require.Empty(t, backend.inFlightBuildDirs,
		"in-flight directory registrations leaked after cold-start reuse rejection")
}

func TestBleveIndexWithFailures(t *testing.T) {
	t.Run("in-memory index", func(t *testing.T) {
		testBleveIndexWithFailures(t, false)
	})
	t.Run("file-based index", func(t *testing.T) {
		testBleveIndexWithFailures(t, true)
	})
}

func testBleveIndexWithFailures(t *testing.T, fileBased bool) {
	backend, _ := setupBleveBackend(t)

	ns := resource.NamespacedResource{
		Namespace: "test",
		Group:     "group",
		Resource:  "resource",
	}

	docs := 1
	if fileBased {
		docs = defaultFileThreshold
	}
	_, err := backend.BuildIndex(context.Background(), ns, int64(docs), "test", func(index resource.ResourceIndex) (int64, error) {
		if fileBased {
			_, buildErr := indexTestDocs(ns, docs, 100)(index)
			require.NoError(t, buildErr)
		}
		return 0, fmt.Errorf("fail")
	}, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.Error(t, err)

	// Even though previous build of the index failed, new building of the index should work.
	_, err = backend.BuildIndex(context.Background(), ns, int64(docs), "test", indexTestDocs(ns, docs, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)
}

func TestIndexUpdate(t *testing.T) {
	ns := resource.NamespacedResource{
		Namespace: "test",
		Group:     "group",
		Resource:  "resource",
	}

	be, _ := setupBleveBackend(t)
	idx, err := be.BuildIndex(t.Context(), ns, defaultFileThreshold*2 /* file based */, "test", indexTestDocs(ns, 10, 100), updateTestDocs(ns, 5), false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)

	resp := searchTitle(t, idx, "gen", 10, ns)
	require.Equal(t, int64(0), resp.TotalHits)

	// Update index.
	_, err = idx.UpdateIndex(context.Background())
	require.NoError(t, err)

	// Verify that index was updated -- number of docs didn't change, but we can search "gen_1" documents now.
	require.Equal(t, 10, docCount(t, idx))
	require.Equal(t, int64(5), searchTitle(t, idx, "gen_1", 10, ns).TotalHits)

	// Update index again.
	_, err = idx.UpdateIndex(context.Background())
	require.NoError(t, err)
	// Verify that index was updated again -- we can search "gen_2" now. "gen_1" documents are gone.
	require.Equal(t, 10, docCount(t, idx))
	require.Equal(t, int64(0), searchTitle(t, idx, "gen_1", 10, ns).TotalHits)
	require.Equal(t, int64(5), searchTitle(t, idx, "gen_2", 10, ns).TotalHits)
}

func TestIndexUpdateRVPersistInterval(t *testing.T) {
	tests := []struct {
		name          string
		interval      time.Duration
		docs          int
		wantPersisted bool
	}{
		{name: "no interval persists every update", interval: 0, docs: 0, wantPersisted: true},
		{name: "no changes inside interval stay in memory", interval: time.Hour, docs: 0, wantPersisted: false},
		{name: "changes inside interval persist", interval: time.Hour, docs: 3, wantPersisted: true},
		{name: "no changes after interval persist", interval: time.Nanosecond, docs: 0, wantPersisted: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "index")
			index, err := bleve.New(dir, bleve.NewIndexMapping())
			require.NoError(t, err)

			idx := &bleveIndex{
				index:             index,
				logger:            log.NewNopLogger(),
				rvPersistInterval: tc.interval,
				updaterFn: func(context.Context, resource.ResourceIndex, int64) (int64, int, error) {
					return 20, tc.docs, nil
				},
			}
			idx.updaterCond = sync.NewCond(&idx.updaterMu)
			require.NoError(t, idx.updateResourceVersion(10))

			rv, err := idx.UpdateIndex(t.Context())
			require.NoError(t, err)
			require.Equal(t, int64(20), rv)
			require.Equal(t, int64(20), idx.resourceVersion.Load())

			persisted, err := getRV(index)
			require.NoError(t, err)
			if tc.wantPersisted {
				require.Equal(t, int64(20), persisted)
			} else {
				require.Equal(t, int64(10), persisted)
			}

			// Close leaves the RV as persisted; a reopen replays from there.
			require.NoError(t, idx.stopUpdaterAndCloseIndex())
			reopened, err := bleve.Open(dir)
			require.NoError(t, err)
			defer func() { require.NoError(t, reopened.Close()) }()
			reopenedRV, err := getRV(reopened)
			require.NoError(t, err)
			require.Equal(t, persisted, reopenedRV)
		})
	}
}

func TestReopenedIndexDoesNotPersistItsFirstUnchangedUpdate(t *testing.T) {
	key := resource.NamespacedResource{Namespace: "ns", Group: "group", Resource: "resource"}
	root := t.TempDir()
	updater := func(context.Context, resource.ResourceIndex, int64) (int64, int, error) {
		return 200, 0, nil
	}
	build := func() (*bleveBackend, *bleveIndex) {
		backend, err := NewBleveBackend(BleveOptions{Root: root, FileThreshold: 1, Logger: log.NewNopLogger()}, nil)
		require.NoError(t, err)
		idx, err := backend.BuildIndex(t.Context(), key, 3, "test", indexTestDocs(key, 3, 100), updater, false, time.Time{}, 0, resource.BuildIndexOptions{})
		require.NoError(t, err)
		return backend, idx.(*bleveIndex)
	}
	first, _ := build()
	first.Stop()

	// A restart reopens many indexes at once; their first updates should not each write a checkpoint.
	second, reopened := build()
	t.Cleanup(second.Stop)
	_, err := reopened.UpdateIndex(t.Context())
	require.NoError(t, err)
	persisted, err := getRV(reopened.index)
	require.NoError(t, err)
	require.Equal(t, int64(100), persisted)
}

func TestConcurrentIndexUpdateAndBuildIndex(t *testing.T) {
	ns := resource.NamespacedResource{
		Namespace: "test",
		Group:     "group",
		Resource:  "resource",
	}

	be, _ := setupBleveBackend(t)

	updaterFn := func(context context.Context, index resource.ResourceIndex, sinceRV int64) (newRV int64, updatedDocs int, _ error) {
		items := make([]*resource.BulkIndexItem, 0, 5)
		for i := range 5 {
			items = append(items, &resource.BulkIndexItem{
				Action: resource.ActionIndex,
				Doc: &resource.IndexableDocument{
					Key: &resourcepb.ResourceKey{
						Namespace: ns.Namespace,
						Group:     ns.Group,
						Resource:  ns.Resource,
						Name:      fmt.Sprintf("doc%d", i),
					},
					Title: fmt.Sprintf("Document %d (gen_%d)", i, 5),
				},
			})
		}

		err := index.BulkIndex(&resource.BulkIndexRequest{Items: items})
		// Simulate RV increase
		return sinceRV + int64(5), 5, err
	}

	idx, err := be.BuildIndex(t.Context(), ns, 10 /* file based */, "test", indexTestDocs(ns, 10, 100), updaterFn, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)

	ctx := t.Context()
	_, err = idx.UpdateIndex(ctx)
	require.NoError(t, err)

	_, err = be.BuildIndex(t.Context(), ns, 10 /* file based */, "test", indexTestDocs(ns, 10, 100), updaterFn, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)

	_, err = idx.UpdateIndex(ctx)
	require.Contains(t, err.Error(), bleve.ErrorIndexClosed.Error())
}

func TestConcurrentIndexUpdateSearchAndRebuild(t *testing.T) {
	ns := resource.NamespacedResource{
		Namespace: "test",
		Group:     "group",
		Resource:  "resource",
	}

	be, _ := setupBleveBackend(t)

	_, err := be.BuildIndex(t.Context(), ns, 10, "test", indexTestDocs(ns, 10, 100), updateTestDocs(ns, 5), false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)

	wg := sync.WaitGroup{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var rebuilds, updates, searches atomic.Int64
	const searchConcurrency = 25
	for i := range searchConcurrency {
		wg.Go(func() {
			for ctx.Err() == nil {
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Duration(i) * time.Millisecond): // introduce small jitter
				}

				idx := be.GetIndex(ns)
				_, err := idx.UpdateIndex(ctx)
				if err != nil {
					if errors.Is(err, bleve.ErrorIndexClosed) || errors.Is(err, context.Canceled) {
						continue
					}
					require.NoError(t, err)
				}
				updates.Add(1)

				resp, err := idx.Search(ctx, nil, &resourcepb.ResourceSearchRequest{
					Options: &resourcepb.ListOptions{
						Key: &resourcepb.ResourceKey{
							Namespace: ns.Namespace,
							Group:     ns.Group,
							Resource:  ns.Resource,
						},
					},
					Fields: []string{"title"},
					Query:  "Document",
					Limit:  10,
				}, nil, nil)
				if err != nil {
					if errors.Is(err, bleve.ErrorIndexClosed) || errors.Is(err, context.Canceled) {
						continue
					}
					require.NoError(t, err)
				}
				require.Equal(t, int64(10), resp.TotalHits)
				searches.Add(1)
			}
		})
	}

	wg.Go(func() {
		for ctx.Err() == nil {
			_, err := be.BuildIndex(t.Context(), ns, 10, "test", indexTestDocs(ns, 10, 100), updateTestDocs(ns, 5), false, time.Time{}, 0, resource.BuildIndexOptions{})
			require.NoError(t, err)
			rebuilds.Add(1)
		}
	})

	time.Sleep(5 * time.Second)
	cancel()
	wg.Wait()

	t.Log("Updates:", updates.Load(), "searches:", searches.Load(), "rebuilds:", rebuilds.Load())
}

// Verify concurrent updates and searches work as expected.
func TestConcurrentIndexUpdateAndSearch(t *testing.T) {
	ns := resource.NamespacedResource{
		Namespace: "test",
		Group:     "group",
		Resource:  "resource",
	}

	be, _ := setupBleveBackend(t)

	updateStarted := make(chan struct{})
	releaseUpdate := make(chan struct{})
	release := sync.OnceFunc(func() { close(releaseUpdate) })
	t.Cleanup(release)
	var firstUpdate sync.Once
	updateDocs := updateTestDocs(ns, 5)
	updaterFn := func(ctx context.Context, index resource.ResourceIndex, sinceRV int64) (int64, int, error) {
		firstUpdate.Do(func() {
			close(updateStarted)
			<-releaseUpdate
		})
		return updateDocs(ctx, index, sinceRV)
	}
	idx, err := be.BuildIndex(t.Context(), ns, 10 /* file based */, "test", indexTestDocs(ns, 10, 100), updaterFn, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)

	wg := sync.WaitGroup{}
	mu := sync.Mutex{}
	updatedRVs := map[int64]int{}

	search := func() {
		prevRV := int64(0)
		for range 10 {
			rv, err := idx.UpdateIndex(t.Context())
			require.NoError(t, err)
			require.Greater(t, rv, prevRV)
			require.Equal(t, int64(10), searchTitle(t, idx, "Document", 10, ns).TotalHits)
			prevRV = rv

			mu.Lock()
			updatedRVs[rv]++
			mu.Unlock()
		}
	}
	wg.Go(search)
	<-updateStarted

	const searchConcurrency = 25
	for range searchConcurrency - 1 {
		wg.Go(search)
	}

	// Queue the remaining callers before releasing the first update so batching does not depend on scheduling.
	bleveIdx := idx.(*bleveIndex)
	bleveIdx.updaterMu.Lock()
	for len(bleveIdx.updaterQueue) < searchConcurrency-1 {
		bleveIdx.updaterCond.Wait()
	}
	bleveIdx.updaterMu.Unlock()
	release()
	wg.Wait()

	var rvUpdatedByMultipleGoroutines int64
	for rv, count := range updatedRVs {
		if count > 1 {
			rvUpdatedByMultipleGoroutines = rv
			break
		}
	}
	require.Greater(t, rvUpdatedByMultipleGoroutines, int64(0))
}

func newTestBleveUpdater(t *testing.T, updater resource.UpdateFn) *bleveIndex {
	t.Helper()
	index, err := bleve.NewMemOnly(bleve.NewIndexMapping())
	require.NoError(t, err)
	idx := &bleveIndex{
		index:     index,
		logger:    log.NewNopLogger(),
		updaterFn: updater,
	}
	idx.updaterCond = sync.NewCond(&idx.updaterMu)
	t.Cleanup(func() { require.NoError(t, idx.stopUpdaterAndCloseIndex()) })
	return idx
}

func TestConcurrentIndexUpdateWithIndexMinUpdateInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const minInterval = 100 * time.Millisecond
		var updateCalls int64
		idx := newTestBleveUpdater(t, func(_ context.Context, _ resource.ResourceIndex, sinceRV int64) (int64, int, error) {
			updateCalls++
			return sinceRV + 1, 0, nil
		})
		idx.minUpdateInterval = minInterval

		updateConcurrently := func(wantRV int64) {
			t.Helper()
			const concurrency = 10
			results := make([]updateResult, concurrency)
			var wg sync.WaitGroup
			for i := range concurrency {
				wg.Go(func() {
					results[i].rv, results[i].err = idx.UpdateIndex(t.Context())
				})
			}
			wg.Wait()
			for _, result := range results {
				require.NoError(t, result.err)
				require.Equal(t, wantRV, result.rv)
			}
			require.Equal(t, wantRV, updateCalls)
		}

		for i := range 3 {
			rv := int64(i + 1)
			updateConcurrently(rv)
			updateConcurrently(rv)

			// Requests before the boundary must reuse the last update, even by one nanosecond.
			synctest.Sleep(minInterval - time.Nanosecond)
			updateConcurrently(rv)
			synctest.Sleep(time.Nanosecond)
		}
		updateConcurrently(4)
	})
}

func TestIndexUpdateWithErrors(t *testing.T) {
	updateErr := errors.New("failed to update index")
	for _, tc := range []struct {
		name     string
		timeout  time.Duration
		canceled bool
		wantErr  error
	}{
		{name: "update fail", wantErr: updateErr},
		{name: "update timeout", timeout: time.Millisecond, wantErr: context.DeadlineExceeded},
		{name: "context canceled", canceled: true, wantErr: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				idx := newTestBleveUpdater(t, func(context.Context, resource.ResourceIndex, int64) (int64, int, error) {
					time.Sleep(100 * time.Millisecond)
					return 0, 0, updateErr
				})
				ctx := t.Context()
				if tc.timeout > 0 {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, tc.timeout)
					defer cancel()
				}
				if tc.canceled {
					var cancel context.CancelFunc
					ctx, cancel = context.WithCancel(ctx)
					cancel()
				}

				_, err := idx.UpdateIndex(ctx)
				require.ErrorIs(t, err, tc.wantErr)
			})
		})
	}
}

func TestIndexUpdatePacesRetriesAfterFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const initialRV int64 = 10
		const minInterval = 100 * time.Millisecond
		updateErr := errors.New("KV unavailable")
		var attempts []int64
		idx := newTestBleveUpdater(t, func(_ context.Context, _ resource.ResourceIndex, sinceRV int64) (int64, int, error) {
			attempts = append(attempts, sinceRV)
			if len(attempts) == 1 {
				return sinceRV + 1, 1, updateErr
			}
			return sinceRV + 2, 1, nil
		})
		idx.resourceVersion.Store(initialRV)
		idx.minUpdateInterval = minInterval

		_, err := idx.UpdateIndex(t.Context())
		require.ErrorIs(t, err, updateErr)
		synctest.Sleep(minInterval - time.Nanosecond)
		_, err = idx.UpdateIndex(t.Context())
		require.ErrorIs(t, err, updateErr)
		require.Equal(t, []int64{initialRV}, attempts)

		synctest.Sleep(time.Nanosecond)
		rv, err := idx.UpdateIndex(t.Context())
		require.NoError(t, err)
		require.Equal(t, initialRV+2, rv)
		require.Equal(t, []int64{initialRV, initialRV}, attempts)

		rv, err = idx.UpdateIndex(t.Context())
		require.NoError(t, err)
		require.Equal(t, initialRV+2, rv)
		require.Len(t, attempts, 2)
	})
}

func TestIndexUpdateRemovesCanceledQueuedCallers(t *testing.T) {
	updateErr := errors.New("KV unavailable")
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "success"},
		{name: "error", err: updateErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				finish := make(chan struct{})
				idx := newTestBleveUpdater(t, func(ctx context.Context, _ resource.ResourceIndex, sinceRV int64) (int64, int, error) {
					if sinceRV == 0 {
						select {
						case <-ctx.Done():
							return 0, 0, ctx.Err()
						case <-finish:
							return 1, 1, nil
						}
					}
					if tc.err != nil {
						return 0, 0, tc.err
					}
					return 2, 1, nil
				})
				update := func(ctx context.Context) <-chan updateResult {
					result := make(chan updateResult, 1)
					go func() {
						rv, err := idx.UpdateIndex(ctx)
						result <- updateResult{rv: rv, err: err}
					}()
					return result
				}
				queueLen := func() int {
					idx.updaterMu.Lock()
					defer idx.updaterMu.Unlock()
					return len(idx.updaterQueue)
				}

				first := update(t.Context())
				synctest.Wait()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				canceled := []<-chan updateResult{update(ctx), update(ctx)}
				live := update(t.Context())
				synctest.Wait()
				require.Equal(t, 3, queueLen())

				cancel()
				for _, result := range canceled {
					require.ErrorIs(t, (<-result).err, context.Canceled)
				}
				require.Equal(t, 1, queueLen(), "canceled callers must be removed before the first update finishes")
				close(finish)
				require.Equal(t, updateResult{rv: 1}, <-first)
				result := <-live
				require.ErrorIs(t, result.err, tc.err)
				if tc.err == nil {
					require.Equal(t, int64(2), result.rv)
				}
			})
		})
	}
}

func TestIndexUpdateCallerCancellationDoesNotCancelSharedUpdate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		finish := make(chan struct{})
		idx := newTestBleveUpdater(t, func(ctx context.Context, _ resource.ResourceIndex, sinceRV int64) (int64, int, error) {
			select {
			case <-ctx.Done():
				return 0, 0, ctx.Err()
			case <-finish:
				return sinceRV + 1, 1, ctx.Err()
			}
		})

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		callerErr := make(chan error, 1)
		go func() {
			_, err := idx.UpdateIndex(ctx)
			callerErr <- err
		}()
		synctest.Wait()

		cancel()
		require.ErrorIs(t, <-callerErr, context.Canceled)
		close(finish)
		synctest.Wait()

		require.Equal(t, int64(1), idx.resourceVersion.Load())
	})
}

func TestIndexBuildInfo(t *testing.T) {
	ns := resource.NamespacedResource{
		Namespace: "test",
		Group:     "group",
		Resource:  "resource",
	}

	be, _ := setupBleveBackend(t, withFileThreshold(100))
	index, err := be.BuildIndex(t.Context(), ns, 10, "test", indexTestDocs(ns, 10, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)

	buildInfo, err := getBuildInfo(index.(*bleveIndex).index)
	require.NoError(t, err)
	require.NotNil(t, buildInfo)
	require.Equal(t, buildVersion, buildInfo.BuildVersion)
	require.InDelta(t, float64(time.Now().Unix()), buildInfo.BuildTime, 30) // allow 30 seconds of drift
}

func TestIndexBuildInfoSearchFieldsHashRoundTrip(t *testing.T) {
	ns := resource.NamespacedResource{
		Namespace: "test",
		Group:     "group",
		Resource:  "resource",
	}
	hash := "deadbeefcafef00d"
	hashes := map[resource.LowerGroupResource]string{
		resource.NewLowerGroupResource(ns.Group, ns.Resource): hash,
	}

	be, _ := setupBleveBackend(t, withFileThreshold(100), withSearchFields(resource.NewSearchFieldsRegistry(nil, hashes, nil)))
	index, err := be.BuildIndex(t.Context(), ns, 10, "test", indexTestDocs(ns, 10, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)

	buildInfo, err := index.BuildInfo()
	require.NoError(t, err)
	assert.Equal(t, hash, buildInfo.SearchFieldsHash)

	// A kind declaring no fields records the standard fields' hash, so it is
	// rebuilt when they change.
	nsOther := resource.NamespacedResource{Namespace: "test", Group: "other", Resource: "things"}
	indexOther, err := be.BuildIndex(t.Context(), nsOther, 10, "test", indexTestDocs(nsOther, 10, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)

	buildInfoOther, err := indexOther.BuildInfo()
	require.NoError(t, err)
	assert.Equal(t, resource.StandardSearchFieldsHash(), buildInfoOther.SearchFieldsHash)
}

func TestInvalidBuildVersion(t *testing.T) {
	opts := BleveOptions{
		Root:         t.TempDir(),
		BuildVersion: "invalid",
	}
	_, err := NewBleveBackend(opts, nil)
	require.ErrorContains(t, err, "cannot parse build version")
}

func searchTitle(t *testing.T, idx resource.ResourceIndex, query string, limit int, ns resource.NamespacedResource) *resourcepb.ResourceSearchResponse {
	resp, err := idx.Search(t.Context(), nil, &resourcepb.ResourceSearchRequest{
		Options: &resourcepb.ListOptions{
			Key: &resourcepb.ResourceKey{
				Namespace: ns.Namespace,
				Group:     ns.Group,
				Resource:  ns.Resource,
			},
		},
		Fields: []string{"title"},
		Query:  query,
		Limit:  int64(limit),
	}, nil, nil)
	require.NoError(t, err)
	return resp
}

func docCount(t *testing.T, idx resource.ResourceIndex) int {
	cnt, err := idx.DocCount(context.Background(), "", nil)
	require.NoError(t, err)
	return int(cnt)
}

func TestBuildIndexReturnsErrorWhenIndexLocked(t *testing.T) {
	ns := resource.NamespacedResource{
		Namespace: "test",
		Group:     "group",
		Resource:  "resource",
	}

	tmpDir := t.TempDir()

	// First, create a file-based index with one backend and keep it open
	backend1, reg1 := setupBleveBackend(t, withRootDir(tmpDir))
	index1, err := backend1.BuildIndex(context.Background(), ns, 100 /* file based */, "test", indexTestDocs(ns, 10, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)
	require.NotNil(t, index1)

	// Verify first index is file-based
	bleveIdx1, ok := index1.(*bleveIndex)
	require.True(t, ok)
	require.Equal(t, indexStorageFile, bleveIdx1.indexStorage)
	checkOpenIndexes(t, reg1, 0, 1)

	// Now create a second backend using the same directory
	// This simulates another instance trying to open the same index
	backend2, _ := setupBleveBackend(t, withRootDir(tmpDir))

	// BuildIndex should detect the file is locked and return an error after timeout
	now := time.Now()
	timeout, err := time.ParseDuration(boltTimeout)
	require.NoError(t, err)
	index2, err := backend2.BuildIndex(context.Background(), ns, 100 /* file based */, "test", indexTestDocs(ns, 10, 100), nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.Error(t, err)
	require.ErrorIs(t, err, bolterrors.ErrTimeout)
	require.Nil(t, index2)
	require.GreaterOrEqual(t, time.Since(now).Milliseconds(), timeout.Milliseconds()-500, "BuildIndex should have waited for approximately boltTimeout duration")

	// Clean up: close first backend to release the file lock
	backend1.Stop()
}

// TestBleveTextFieldFilterAndSort covers a per-kind field that is both searched
// as text and used for exact filters and sorting. Those three uses need
// different index fields, and only the keyword copy can answer the last two.
func TestBleveTextFieldFilterAndSort(t *testing.T) {
	group, kindResource := "example.grafana.app", "widgets"
	gvr := schema.GroupVersionResource{Group: group, Version: "v1", Resource: kindResource}
	provider := resource.NewMapProvider(map[schema.GroupVersionResource][]resource.SearchFieldDefinition{
		gvr: {{
			Name: "note",
			Type: resource.SearchFieldTypeString,
			Capabilities: []resource.SearchCapability{
				resource.SearchCapabilityText,
				resource.SearchCapabilityFilter,
				resource.SearchCapabilitySort,
			},
		}},
	}, nil)

	backend, err := NewBleveBackend(BleveOptions{
		Root:          t.TempDir(),
		FileThreshold: 5,
		SearchFields: resource.NewSearchFieldsRegistry(nil, nil, map[resource.LowerGroupResource]resource.SearchFieldsProvider{
			resource.NewLowerGroupResource(group, kindResource): provider,
		}),
	}, nil)
	require.NoError(t, err)
	t.Cleanup(backend.Stop)

	key := &resourcepb.ResourceKey{Namespace: "ns", Group: group, Resource: kindResource}
	ctx := identity.WithRequester(context.Background(), &user.SignedInUser{Namespace: "ns"})

	doc := func(name, note string) *resource.BulkIndexItem {
		return &resource.BulkIndexItem{
			Action: resource.ActionIndex,
			Doc: &resource.IndexableDocument{
				RV:     1,
				Name:   name,
				Key:    &resourcepb.ResourceKey{Name: name, Namespace: "ns", Group: group, Resource: kindResource},
				Title:  name,
				Fields: map[string]any{"note": note},
			},
		}
	}
	index, err := backend.BuildIndex(ctx, resource.NamespacedResource{
		Namespace: key.Namespace, Group: key.Group, Resource: key.Resource,
	}, 3, "test", func(index resource.ResourceIndex) (int64, error) {
		if err := index.BulkIndex(&resource.BulkIndexRequest{
			Items: []*resource.BulkIndexItem{
				doc("one", "Zeta Apple"),
				doc("two", "beta gamma"),
				doc("three", "Cherry Tart"),
			},
		}); err != nil {
			return 0, err
		}
		return 1, nil
	}, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)

	names := func(req *resourcepb.ResourceSearchRequest) []string {
		req.Limit = 100
		req.Options.Key = key
		rsp, err := index.Search(ctx, NewStubAccessClient(map[string]bool{kindResource: true}), req, nil, nil)
		require.NoError(t, err)
		out := make([]string, 0, len(rsp.Rows))
		for _, row := range rsp.Rows {
			out = append(out, row.Key.Name)
		}
		return out
	}

	t.Run("filter matches the whole value, ignoring case", func(t *testing.T) {
		got := names(&resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{Fields: []*resourcepb.Requirement{{
				Key: "note", Operator: string(selection.Equals), Values: []string{"zeta apple"},
			}}},
		})
		assert.Equal(t, []string{"one"}, got)
	})

	t.Run("filter does not match a single word of the value", func(t *testing.T) {
		got := names(&resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{Fields: []*resourcepb.Requirement{{
				Key: "note", Operator: string(selection.Equals), Values: []string{"Zeta"},
			}}},
		})
		assert.Empty(t, got)
	})

	// Sorting on the analyzed field would order by each value's first token
	// ("apple" before "beta"), which is not the order a user asked for.
	t.Run("sort orders by the whole value, ignoring case", func(t *testing.T) {
		got := names(&resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{},
			SortBy:  []*resourcepb.ResourceSearchRequest_Sort{{Field: "note"}},
		})
		assert.Equal(t, []string{"two", "three", "one"}, got)
	})

	t.Run("text search still matches single words", func(t *testing.T) {
		got := names(&resourcepb.ResourceSearchRequest{
			Options:     &resourcepb.ListOptions{},
			Query:       "apple",
			QueryFields: []*resourcepb.ResourceSearchRequest_QueryField{{Name: "fields.note"}},
		})
		assert.Equal(t, []string{"one"}, got)
	})
}

// TestIsDeletedMarkerIndexing pins how the marker reaches the index. A document
// that does not carry it must leave no trace under that field, which is what
// lets documents written before the marker existed count as live.
func TestIsDeletedMarkerIndexing(t *testing.T) {
	const group, kindResource = "example.test", "widgets"
	key := resource.NamespacedResource{Namespace: "default", Group: group, Resource: kindResource}

	backend, err := NewBleveBackend(BleveOptions{
		Root:          t.TempDir(),
		FileThreshold: 5, // stay in memory
	}, nil)
	require.NoError(t, err)
	t.Cleanup(backend.Stop)

	doc := func(name string, deleted, provisioned *bool) *resource.BulkIndexItem {
		return &resource.BulkIndexItem{
			Action: resource.ActionIndex,
			Doc: &resource.IndexableDocument{
				Key:           &resourcepb.ResourceKey{Namespace: key.Namespace, Group: group, Resource: kindResource, Name: name},
				Title:         name,
				IsDeleted:     deleted,
				IsProvisioned: provisioned,
			},
		}
	}

	index, err := backend.BuildIndex(t.Context(), key, 3, "test", func(index resource.ResourceIndex) (int64, error) {
		return 1, index.BulkIndex(&resource.BulkIndexRequest{
			Items: []*resource.BulkIndexItem{
				doc("live-unset", nil, nil),
				doc("live-explicit", new(false), nil),
				doc("trashed", new(true), new(true)),
			},
		})
	}, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)

	bi, ok := index.(*bleveIndex)
	require.True(t, ok)

	markerHits := func(t *testing.T, field string, value bool) []string {
		t.Helper()
		q := bleve.NewBoolFieldQuery(value)
		q.SetField(field)
		res, err := bi.index.Search(bleve.NewSearchRequest(q))
		require.NoError(t, err)
		names := make([]string, 0, len(res.Hits))
		for _, hit := range res.Hits {
			names = append(names, hit.ID)
		}
		slices.Sort(names)
		return names
	}

	assert.Equal(t, []string{"default/example.test/widgets/trashed"}, markerHits(t, resource.SEARCH_FIELD_IS_DELETED, true))
	assert.Equal(t, []string{"default/example.test/widgets/trashed"}, markerHits(t, resource.SEARCH_FIELD_IS_PROVISIONED, true))
	assert.Equal(t, []string{"default/example.test/widgets/live-explicit"}, markerHits(t, resource.SEARCH_FIELD_IS_DELETED, false))

	// The marker is not a declared field, so callers cannot ask for it and it
	// stays out of the hash that forces reindexing.
	for _, field := range []string{resource.SEARCH_FIELD_IS_DELETED, resource.SEARCH_FIELD_IS_PROVISIONED} {
		assert.Nil(t, resource.StandardSearchFields().Field(field))
		assert.False(t, bi.isDeclaredField(field))
	}
}

// An index built before these fields were mapped drops them silently, which would
// leave a deleted document looking live. BulkIndex removes such a document
// instead, so trash is missing from search rather than leaking into it, until the
// index is rebuilt.
func TestBulkIndexRemovesMarkedDocumentsWhenTrashFieldsAreNotMapped(t *testing.T) {
	mapper, err := GetBleveMappings(nil, "", "", nil)
	require.NoError(t, err)
	raw, err := newBleveIndex("", mapper, time.Now(), buildVersion, nil, "")
	require.NoError(t, err)
	t.Cleanup(func() { _ = raw.Close() })

	key := &resourcepb.ResourceKey{Namespace: "default", Group: "g", Resource: "r", Name: "dash-1"}
	doc := func(deleted *bool) *resource.BulkIndexItem {
		return &resource.BulkIndexItem{
			Action: resource.ActionIndex,
			Doc:    &resource.IndexableDocument{Key: key, Title: "Production Overview", IsDeleted: deleted},
		}
	}

	// features left empty: an index whose mapping predates the marker.
	legacy := &bleveIndex{index: raw, logger: log.NewNopLogger()}
	require.NoError(t, legacy.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{doc(nil)}}))
	count, err := raw.DocCount()
	require.NoError(t, err)
	require.Equal(t, uint64(1), count)

	require.NoError(t, legacy.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{doc(new(true))}}))
	count, err = raw.DocCount()
	require.NoError(t, err)
	assert.Equal(t, uint64(0), count, "marked document should be removed, not indexed as live")

	// An index mapping the markers but not the trash fields is no better: the
	// document would be served without a deleter and in arbitrary order. The
	// producer refuses such an index too, so both writers agree.
	partial := &bleveIndex{index: raw, features: []resource.IndexFeature{resource.IndexFeatureDeletedMarker}, logger: log.NewNopLogger()}
	require.NoError(t, partial.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{doc(new(true))}}))
	count, err = raw.DocCount()
	require.NoError(t, err)
	assert.Equal(t, uint64(0), count, "a partially mapped index should not keep the document either")

	// An index that maps everything a deleted document needs keeps it.
	current := &bleveIndex{index: raw, features: resource.CurrentIndexFeatures(), logger: log.NewNopLogger()}
	require.NoError(t, current.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{doc(new(true))}}))
	count, err = raw.DocCount()
	require.NoError(t, err)
	assert.Equal(t, uint64(1), count)
}

// TestScopeQueryTrashBrowseDrivesOffTheMarker pins the shape for a trash browse
// with nothing to match on. Bleve only ever drives iteration from the Must side,
// so leaving match-all there and testing the marker as a Filter would read every
// document in the index to find the few deleted ones.
func TestScopeQueryTrashBrowseDrivesOffTheMarker(t *testing.T) {
	scoped, ok := scopeQuery(bleve.NewMatchAllQuery(), true, 0).(*query.BooleanQuery)
	require.True(t, ok)

	assert.Equal(t, []string{resource.SEARCH_FIELD_IS_DELETED}, boolFieldsOf(t, scoped.Must),
		"the marker has to drive iteration, not sit in Filter")
	assert.Equal(t, []string{resource.SEARCH_FIELD_IS_PROVISIONED}, boolFieldsOf(t, scoped.MustNot))
	assert.Nil(t, scoped.Filter)

	// A real query drives iteration itself, so the marker moves to Filter where it
	// does not score.
	textQuery := bleve.NewMatchQuery("hello")
	scoped, ok = scopeQuery(textQuery, true, 0).(*query.BooleanQuery)
	require.True(t, ok)
	assert.Equal(t, []string{resource.SEARCH_FIELD_IS_DELETED}, boolFieldsOf(t, scoped.Filter))
	assert.Equal(t, []string{resource.SEARCH_FIELD_IS_PROVISIONED}, boolFieldsOf(t, scoped.MustNot))

	// Live searches only exclude the marker; provisioning is irrelevant to them.
	scoped, ok = scopeQuery(bleve.NewMatchAllQuery(), false, 0).(*query.BooleanQuery)
	require.True(t, ok)
	assert.Equal(t, []string{resource.SEARCH_FIELD_IS_DELETED}, boolFieldsOf(t, scoped.MustNot))
	assert.Nil(t, scoped.Filter)
}

// boolFieldsOf returns the fields of the boolean-field queries in a clause,
// looking through the conjunction or disjunction bleve wraps clauses in.
func boolFieldsOf(t *testing.T, clause query.Query) []string {
	t.Helper()
	var fields []string
	var walk func(query.Query)
	walk = func(q query.Query) {
		switch typed := q.(type) {
		case *query.BoolFieldQuery:
			fields = append(fields, typed.FieldVal)
		case *query.ConjunctionQuery:
			for _, sub := range typed.Conjuncts {
				walk(sub)
			}
		case *query.DisjunctionQuery:
			for _, sub := range typed.Disjuncts {
				walk(sub)
			}
		}
	}
	walk(clause)
	return fields
}

// TestScopeQueryKeepsScores pins both scopes to the unscoped query's scores. The
// marker has to sit in a non-scoring position, or absolute scores move with the
// amount of trash in the index.
func TestScopeQueryKeepsScores(t *testing.T) {
	key := resource.NamespacedResource{Namespace: "default", Group: "example.test", Resource: "widgets"}

	backend, err := NewBleveBackend(BleveOptions{Root: t.TempDir(), FileThreshold: 5}, nil)
	require.NoError(t, err)
	t.Cleanup(backend.Stop)

	docs := []struct {
		name    string
		title   string
		deleted bool
	}{
		{name: "live-1", title: "hello world"},
		{name: "live-2", title: "hello hello world of hello"},
		{name: "trashed-1", title: "hello there", deleted: true},
		{name: "trashed-2", title: "hello hello there", deleted: true},
	}
	index, err := backend.BuildIndex(t.Context(), key, 5, "test", func(index resource.ResourceIndex) (int64, error) {
		items := make([]*resource.BulkIndexItem, 0, len(docs))
		for _, d := range docs {
			doc := &resource.IndexableDocument{
				Key:   &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: d.name},
				Title: d.title,
			}
			if d.deleted {
				doc.IsDeleted = new(true)
			}
			items = append(items, &resource.BulkIndexItem{Action: resource.ActionIndex, Doc: doc})
		}
		return 1, index.BulkIndex(&resource.BulkIndexRequest{Items: items})
	}, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)
	bi, ok := index.(*bleveIndex)
	require.True(t, ok)

	textQuery := bleve.NewMatchQuery("hello")
	textQuery.SetField(resource.SEARCH_FIELD_TITLE)

	scores := func(q query.Query) map[string]float64 {
		req := bleve.NewSearchRequest(q)
		req.Size = 10
		res, err := bi.index.Search(req)
		require.NoError(t, err)
		out := map[string]float64{}
		for _, hit := range res.Hits {
			out[hit.ID] = hit.Score
		}
		return out
	}

	id := func(name string) string { return key.Namespace + "/" + key.Group + "/" + key.Resource + "/" + name }

	unscoped := scores(textQuery)
	require.Len(t, unscoped, len(docs))

	assert.Equal(t, map[string]float64{
		id("live-1"): unscoped[id("live-1")],
		id("live-2"): unscoped[id("live-2")],
	}, scores(scopeQuery(textQuery, false, 0)))

	assert.Equal(t, map[string]float64{
		id("trashed-1"): unscoped[id("trashed-1")],
		id("trashed-2"): unscoped[id("trashed-2")],
	}, scores(scopeQuery(textQuery, true, 0)))
}
