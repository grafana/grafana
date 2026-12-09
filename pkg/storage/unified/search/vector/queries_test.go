package vector

import (
	"database/sql"
	"encoding/json"
	"testing"
	"text/template"
	"time"

	pgvector "github.com/pgvector/pgvector-go"

	"github.com/grafana/grafana/pkg/storage/unified/sql/sqltemplate"
	"github.com/grafana/grafana/pkg/storage/unified/sql/sqltemplate/mocks"
)

func TestVectorQueries(t *testing.T) {
	mocks.CheckQuerySnapshots(t, mocks.TemplateTestSetup{
		RootDir:        "testdata",
		SQLTemplatesFS: sqlTemplatesFS,
		Dialects:       []sqltemplate.Dialect{sqltemplate.PostgreSQL},
		Templates: map[*template.Template][]mocks.TemplateTestCase{
			sqlVectorCollectionUpsert: {
				{
					Name: "simple",
					Data: &sqlVectorCollectionUpsertRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Resource:    "dashboards",
						Vector: &Vector{
							Namespace:       "stacks-123",
							Resource:        "dashboards",
							UID:             "abc-uid",
							Title:           "CPU Dashboard",
							Subresource:     "panel/5",
							ResourceVersion: 42,
							Folder:          "folder-uid",
							Content:         "panel title with queries",
							Metadata:        json.RawMessage(`{"datasource_uids":["ds1"]}`),
							Embedding:       []float32{0.1, 0.2, 0.3},
							Model:           "text-embedding-005",
							ContentVersion:  3,
						},
						Embedding: pgvector.NewHalfVector([]float32{0.1, 0.2, 0.3}),
					},
				},
				{
					Name: "external_with_ts",
					Data: &sqlVectorCollectionUpsertRequest{
						ComputeTS:   true,
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Resource:    "alertrules_external",
						Vector: &Vector{
							Namespace:   "stacks-123",
							Resource:    "alertrules_external",
							UID:         "rule-1",
							Title:       "CPU Alert",
							Subresource: "chunk/0",
							Content:     "cpu usage high",
							Metadata:    json.RawMessage(`{"kind":"alert_rule"}`),
							Embedding:   []float32{0.1, 0.2, 0.3},
							Model:       "text-embedding-005",
						},
						Embedding: pgvector.NewHalfVector([]float32{0.1, 0.2, 0.3}),
					},
				},
			},
			sqlVectorCollectionLexicalSearch: {
				{
					Name: "dashboard_published",
					Data: &sqlVectorCollectionLexicalSearchRequest{SQLTemplate: mocks.NewTestingSQLTemplate(), Resource: "dashboards", Namespace: "stacks-123", Model: "text-embedding-005", Query: "cpu", Limit: 40, vectorSearchFilterArgs: vectorSearchFilterArgs{DashboardLifecycle: DashboardPublished}, Response: &sqlVectorCollectionLexicalSearchResponse{}},
				},
				{
					Name: "dashboard_draft",
					Data: &sqlVectorCollectionLexicalSearchRequest{SQLTemplate: mocks.NewTestingSQLTemplate(), Resource: "dashboards", Namespace: "stacks-123", Model: "text-embedding-005", Query: "cpu", Limit: 40, vectorSearchFilterArgs: vectorSearchFilterArgs{DashboardLifecycle: DashboardDraft}, Response: &sqlVectorCollectionLexicalSearchResponse{}},
				},
				{
					Name: "no_filters",
					Data: &sqlVectorCollectionLexicalSearchRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Resource:    "alertrules_external",
						Namespace:   "stacks-123",
						Model:       "text-embedding-005",
						Query:       `mimir "high latency" -staging`,
						Limit:       40,
						Response:    &sqlVectorCollectionLexicalSearchResponse{},
					},
				},
				{
					Name: "with_uid_filter",
					Data: &sqlVectorCollectionLexicalSearchRequest{
						SQLTemplate:            mocks.NewTestingSQLTemplate(),
						Resource:               "alertrules_external",
						Namespace:              "stacks-123",
						Model:                  "text-embedding-005",
						Query:                  "cpu",
						Limit:                  40,
						vectorSearchFilterArgs: vectorSearchFilterArgs{UIDValues: []string{"u1", "u2"}},
						Response:               &sqlVectorCollectionLexicalSearchResponse{},
					},
				},
				{
					Name: "with_folder_filter",
					Data: &sqlVectorCollectionLexicalSearchRequest{
						SQLTemplate:            mocks.NewTestingSQLTemplate(),
						Resource:               "alertrules_external",
						Namespace:              "stacks-123",
						Model:                  "text-embedding-005",
						Query:                  "cpu",
						Limit:                  40,
						vectorSearchFilterArgs: vectorSearchFilterArgs{FolderValues: []string{"f1", "f2"}},
						Response:               &sqlVectorCollectionLexicalSearchResponse{},
					},
				},
				{
					Name: "with_metadata_filters",
					Data: &sqlVectorCollectionLexicalSearchRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Resource:    "alertrules_external",
						Namespace:   "stacks-123",
						Model:       "text-embedding-005",
						Query:       "cpu",
						Limit:       40,
						vectorSearchFilterArgs: vectorSearchFilterArgs{MetadataFilterGroups: []MetadataFilterGroup{
							{JSONs: []string{`{"folderUid":"f1"}`, `{"folderUid":["f1"]}`}},
							{JSONs: []string{`{"kind":"alert_rule"}`, `{"kind":["alert_rule"]}`}},
						}},
						Response: &sqlVectorCollectionLexicalSearchResponse{},
					},
				},
			},
			sqlVectorCollectionRefreshMeta: {
				{
					Name: "simple",
					Data: &sqlVectorCollectionRefreshMetaRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Resource:    "things_external",
						Namespace:   "stacks-123",
						Model:       "text-embedding-005",
						UID:         "abc-uid",
						Rows: []VectorMeta{
							{Subresource: "chunk/1", Title: "Thing One", Folder: "folder-uid", Metadata: json.RawMessage(`{"embeddedAt":1750000000}`)},
							{Subresource: "chunk/2", Title: "Thing Two", Folder: "folder-uid", Metadata: json.RawMessage(`{"embeddedAt":1750000000}`)},
						},
					},
				},
			},
			sqlVectorCollectionDeleteUIDs: {
				{
					Name: "simple",
					Data: &sqlVectorCollectionDeleteUIDsRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Resource:    "dashboards",
						Namespace:   "stacks-123",
						Model:       "text-embedding-005",
						UIDs:        []string{"u1", "u2"},
					},
				},
				{
					Name: "all_models",
					Data: &sqlVectorCollectionDeleteUIDsRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Resource:    "dashboards",
						Namespace:   "stacks-123",
						AllModels:   true,
						UIDs:        []string{"u1", "u2"},
					},
				},
			},
			sqlVectorCollectionDeleteAll: {
				{
					Name: "simple",
					Data: &sqlVectorCollectionDeleteAllRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Resource:    "dashboards",
						Namespace:   "stacks-123",
						Model:       "text-embedding-005",
						Limit:       10000,
					},
				},
				{
					Name: "all_models",
					Data: &sqlVectorCollectionDeleteAllRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Resource:    "dashboards",
						Namespace:   "stacks-123",
						AllModels:   true,
						Limit:       10000,
					},
				},
			},
			sqlVectorCollectionDeleteSubresource: {
				{
					Name: "simple",
					Data: &sqlVectorCollectionDeleteSubresourcesRequest{
						SQLTemplate:  mocks.NewTestingSQLTemplate(),
						Resource:     "dashboards",
						Namespace:    "stacks-123",
						Model:        "text-embedding-005",
						UID:          "abc-uid",
						Subresources: []string{"panel/1", "panel/2"},
					},
				},
			},
			sqlVectorNamespaceDeleteEmbeddings: {
				{
					Name: "simple",
					Data: &sqlVectorNamespaceDeleteRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Namespace:   "stacks-123",
					},
				},
			},
			sqlVectorNamespaceDeleteQueryCache: {
				{
					Name: "simple",
					Data: &sqlVectorNamespaceDeleteRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Namespace:   "stacks-123",
					},
				},
			},
			sqlVectorNamespaceDeleteRateBuckets: {
				{
					Name: "simple",
					Data: &sqlVectorNamespaceDeleteRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Namespace:   "stacks-123",
					},
				},
			},
			sqlVectorNamespaceDeletePromoted: {
				{
					Name: "simple",
					Data: &sqlVectorNamespaceDeleteRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Namespace:   "stacks-123",
					},
				},
			},
			sqlVectorCollectionGetContent: {
				{
					Name: "simple",
					Data: &sqlVectorCollectionGetContentRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Resource:    "dashboards",
						Namespace:   "stacks-123",
						Model:       "text-embedding-005",
						UID:         "abc-uid",
						Response:    &sqlVectorCollectionGetContentResponse{},
					},
				},
				{
					Name: "with_metadata",
					Data: &sqlVectorCollectionGetContentRequest{
						SQLTemplate:     mocks.NewTestingSQLTemplate(),
						Resource:        "dashboards",
						Namespace:       "stacks-123",
						Model:           "text-embedding-005",
						UID:             "abc-uid",
						IncludeMetadata: true,
						Response:        &sqlVectorCollectionGetContentResponse{},
					},
				},
			},
			sqlVectorCollectionExists: {
				{
					Name: "simple",
					Data: &sqlVectorCollectionExistsRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Resource:    "dashboards",
						Namespace:   "stacks-123",
						Model:       "text-embedding-005",
						UID:         "abc-uid",
						Response:    &sqlVectorCollectionExistsResponse{},
					},
				},
			},
			sqlVectorCollectionContentVersion: {
				{
					Name: "simple",
					Data: &sqlVectorCollectionContentVersionRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Resource:    "dashboards",
						Namespace:   "stacks-123",
						Model:       "text-embedding-005",
						UID:         "abc-uid",
						Response:    &sqlVectorCollectionContentVersionResponse{},
					},
				},
			},
			sqlVectorCollectionUpdateFolder: {
				{
					Name: "simple",
					Data: &sqlVectorCollectionUpdateFolderRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Resource:    "dashboards",
						Namespace:   "stacks-123",
						Model:       "text-embedding-005",
						UID:         "abc-uid",
						Folder:      "folder-b",
					},
				},
			},
			sqlVectorCollectionUpdateVersion: {
				{
					Name: "simple",
					Data: &sqlVectorCollectionUpdateVersionRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Resource:    "dashboards",
						Namespace:   "stacks-123",
						Model:       "text-embedding-005",
						UID:         "abc-uid",
						Version:     2,
					},
				},
			},
			sqlVectorBackfillJobsList: {
				{
					Name: "simple",
					Data: &sqlVectorBackfillJobsListRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Model:       "text-embedding-005",
						Response:    &sqlVectorBackfillJobsListResponse{},
					},
				},
			},
			sqlVectorBackfillJobsCreate: {
				{
					Name: "simple",
					Data: &sqlVectorBackfillJobsCreateRequest{
						SQLTemplate:    mocks.NewTestingSQLTemplate(),
						Model:          "text-embedding-005",
						Resource:       "dashboards",
						StoppingRV:     12345,
						ContentVersion: 1,
					},
				},
			},
			sqlVectorBackfillJobsReopen: {
				{
					Name: "simple",
					Data: &sqlVectorBackfillJobsReopenRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Model:       "text-embedding-005",
						Resource:    "dashboards",
						Version:     2,
						StoppingRV:  12345,
					},
				},
			},
			sqlVectorBackfillJobsUpdate: {
				{
					Name: "simple",
					Data: &sqlVectorBackfillJobsUpdateRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						ID:          7,
						LastSeenKey: sql.NullString{String: "tok-42", Valid: true},
						LastError:   sql.NullString{},
					},
				},
			},
			sqlVectorBackfillJobsSetError: {
				{
					Name: "simple",
					Data: &sqlVectorBackfillJobsSetErrorRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						ID:          7,
						LastError:   sql.NullString{String: "boom", Valid: true},
					},
				},
			},
			sqlVectorBackfillJobsComplete: {
				{
					Name: "simple",
					Data: &sqlVectorBackfillJobsCompleteRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						ID:          7,
					},
				},
			},
			sqlQueryCacheGet: {
				{
					Name: "simple",
					Data: &sqlQueryCacheGetRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Namespace:   "stacks-123",
						Model:       "text-embedding-005",
						QueryHash:   "deadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef",
						Response:    &sqlQueryCacheGetResponse{},
					},
				},
			},
			sqlQueryCacheCount: {
				{
					Name: "simple",
					Data: &sqlQueryCacheCountRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Namespace:   "stacks-123",
						Response:    &sqlQueryCacheCountResponse{},
					},
				},
			},
			sqlQueryCacheEvictOldest: {
				{
					Name: "simple",
					Data: &sqlQueryCacheEvictOldestRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Namespace:   "stacks-123",
						Limit:       5,
					},
				},
			},
			sqlQueryCacheInsert: {
				{
					Name: "simple",
					Data: &sqlQueryCacheInsertRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Namespace:   "stacks-123",
						Model:       "text-embedding-005",
						QueryHash:   "deadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef",
						Embedding:   pgvector.NewHalfVector([]float32{0.1, 0.2, 0.3}),
					},
				},
			},
			sqlRateBucketIncrement: {
				{
					Name: "simple",
					Data: &sqlRateBucketIncrementRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Namespace:   "stacks-123",
						WindowStart: time.Date(2026, 5, 20, 12, 0, 0, 0, time.UTC),
						Response:    &sqlRateBucketIncrementResponse{},
					},
				},
			},
			sqlRateBucketSweep: {
				{
					Name: "simple",
					Data: &sqlRateBucketSweepRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Cutoff:      time.Date(2026, 5, 20, 11, 58, 0, 0, time.UTC),
					},
				},
			},
			sqlVectorCatalogLookup: {
				{
					Name: "simple",
					Data: &sqlVectorCatalogLookupRequest{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						GroupName:   "ext.example.com",
						Resource:    "my-things",
						Response:    &sqlVectorCatalogLookupResponse{},
					},
				},
				{
					Name: "key",
					Data: &sqlVectorCatalogLookupRequest{
						SQLTemplate:  mocks.NewTestingSQLTemplate(),
						PartitionKey: "my_things_external",
						Response:     &sqlVectorCatalogLookupResponse{},
					},
				},
			},
			sqlVectorCatalogInsert: {
				{
					Name: "simple",
					Data: &sqlVectorCatalogInsertRequest{
						SQLTemplate:  mocks.NewTestingSQLTemplate(),
						GroupName:    "ext.example.com",
						Resource:     "my-things",
						PartitionKey: "my_things_external",
						IsExternal:   true,
						Scope:        ScopeTenant,
					},
				},
			},
			sqlVectorCollectionSearch: {
				{
					Name: "dashboard published",
					Data: &sqlVectorCollectionSearchRequest{SQLTemplate: mocks.NewTestingSQLTemplate(), Resource: "dashboards", Namespace: "stacks-123", Model: "text-embedding-005", QueryEmbedding: []float32{0.1, 0.2, 0.3}, Limit: 10, vectorSearchFilterArgs: vectorSearchFilterArgs{DashboardLifecycle: DashboardPublished}, Response: &sqlVectorCollectionSearchResponse{}},
				},
				{
					Name: "dashboard draft",
					Data: &sqlVectorCollectionSearchRequest{SQLTemplate: mocks.NewTestingSQLTemplate(), Resource: "dashboards", Namespace: "stacks-123", Model: "text-embedding-005", QueryEmbedding: []float32{0.1, 0.2, 0.3}, Limit: 10, vectorSearchFilterArgs: vectorSearchFilterArgs{DashboardLifecycle: DashboardDraft}, Response: &sqlVectorCollectionSearchResponse{}},
				},
				{
					Name: "no filters",
					Data: &sqlVectorCollectionSearchRequest{
						SQLTemplate:    mocks.NewTestingSQLTemplate(),
						Resource:       "dashboards",
						Namespace:      "stacks-123",
						Model:          "text-embedding-005",
						QueryEmbedding: []float32{0.1, 0.2, 0.3},
						Limit:          10,
						Response:       &sqlVectorCollectionSearchResponse{},
					},
				},
				{
					Name: "with uid filter",
					Data: &sqlVectorCollectionSearchRequest{
						SQLTemplate:            mocks.NewTestingSQLTemplate(),
						Resource:               "dashboards",
						Namespace:              "stacks-123",
						Model:                  "text-embedding-005",
						QueryEmbedding:         []float32{0.1, 0.2, 0.3},
						Limit:                  10,
						vectorSearchFilterArgs: vectorSearchFilterArgs{UIDValues: []string{"dash-1", "dash-2"}},
						Response:               &sqlVectorCollectionSearchResponse{},
					},
				},
				{
					Name: "with all filters",
					Data: &sqlVectorCollectionSearchRequest{
						SQLTemplate:    mocks.NewTestingSQLTemplate(),
						Resource:       "dashboards",
						Namespace:      "stacks-123",
						Model:          "text-embedding-005",
						QueryEmbedding: []float32{0.1, 0.2, 0.3},
						Limit:          5,
						vectorSearchFilterArgs: vectorSearchFilterArgs{
							UIDValues:    []string{"dash-1"},
							FolderValues: []string{"folder-a", "folder-b"},
							// Two groups: OR within a group, AND across groups. JSON
							// pairs mirror pgvector.Search's scalar+array shapes.
							MetadataFilterGroups: []MetadataFilterGroup{
								{JSONs: []string{`{"datasourceUid":"ds1"}`, `{"datasourceUid":["ds1"]}`, `{"datasourceUid":"ds2"}`, `{"datasourceUid":["ds2"]}`}},
								{JSONs: []string{`{"language":"promql"}`, `{"language":["promql"]}`}},
							},
						},
						Response: &sqlVectorCollectionSearchResponse{},
					},
				},
			},
		},
	})
}
