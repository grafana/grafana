package user

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	authlib "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	genericapirequest "k8s.io/apiserver/pkg/endpoints/request"

	iamapis "github.com/grafana/grafana/apps/iam/pkg/apis"
	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/org/orgtest"
	legacyuser "github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	unifiedsearch "github.com/grafana/grafana/pkg/storage/unified/search"
	"github.com/grafana/grafana/pkg/storage/unified/search/builders"
)

func TestSearchFallback(t *testing.T) {
	tests := []struct {
		name          string
		mode          rest.DualWriterMode
		expectUnified bool
	}{
		{name: "should hit legacy search handler on mode 0", mode: rest.Mode0, expectUnified: false},
		{name: "should hit legacy search handler on mode 1", mode: rest.Mode1, expectUnified: false},
		{name: "should hit legacy search handler on mode 2", mode: rest.Mode2, expectUnified: false},
		{name: "should hit legacy search handler on mode 3", mode: rest.Mode3, expectUnified: false},
		{name: "should hit unified storage search handler on mode 4", mode: rest.Mode4, expectUnified: true},
		{name: "should hit unified storage search handler on mode 5", mode: rest.Mode5, expectUnified: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockClient := &MockClient{}
			legacyService := orgtest.NewMockService(t)
			if !tt.expectUnified {
				legacyService.On("SearchOrgUsers", mock.Anything, mock.Anything).
					Return(&org.SearchOrgUsersQueryResult{}, nil).Once()
			}

			cfg := &setting.Cfg{
				UnifiedStorage: map[string]setting.UnifiedStorageConfig{
					"users.iam.grafana.app": {DualWriterMode: tt.mode},
				},
			}
			dual := dualwrite.ProvideServiceForTests(cfg)

			searchClient := dualwrite.NewSelector[SearchBackend](dual, iamv0.UserResourceInfo.GroupResource(),
				NewUserLegacySearchClient(legacyService, tracing.NewNoopTracerService(), cfg, nil),
				NewUnifiedSearchClient(mockClient, cfg, nil))
			searchHandler := NewSearchHandler(tracing.NewNoopTracerService(), searchClient, nil, nil)

			rr := httptest.NewRecorder()
			req := httptest.NewRequest("GET", "/searchUsers", nil)
			req.Header.Add("content-type", "application/json")
			req = req.WithContext(identity.WithRequester(req.Context(), &legacyuser.SignedInUser{Namespace: "test"}))

			searchHandler.DoSearch(rr, req)

			require.Equal(t, 200, rr.Code)
			if !tt.expectUnified {
				require.Nil(t, mockClient.LastSearchRequest, "legacy search must not call the index")
				return
			}
			legacyService.AssertNotCalled(t, "SearchOrgUsers", mock.Anything, mock.Anything)
			searchRequest := mockClient.LastSearchRequest
			require.NotNil(t, searchRequest, "expected Unified Search to be called")
			require.Equal(t, resourcepb.ResourceSearchRequest_FIELD_VALUES, searchRequest.ResultFormat)
			require.Equal(t, []string{
				resource.SEARCH_FIELD_TITLE,
				builders.USER_EMAIL,
				builders.USER_LOGIN,
				builders.USER_LAST_SEEN_AT,
				builders.USER_ROLE,
				builders.USER_DISABLED,
				builders.USER_PROVISIONED,
				builders.USER_EXTERNAL_AUTH_MODULES,
				resource.SEARCH_FIELD_CREATED,
				resource.SEARCH_FIELD_LABELS + "." + resource.SEARCH_FIELD_LEGACY_ID,
			}, searchRequest.Fields)
		})
	}
}

func selectorForBackend(backend SearchBackend) *dualwrite.Selector[SearchBackend] {
	return dualwrite.NewSelector[SearchBackend](dualwrite.ProvideServiceForTests(&setting.Cfg{}),
		iamv0.UserResourceInfo.GroupResource(), backend, nil)
}

func TestUserSearchFieldsAcceptedByIndex(t *testing.T) {
	manifest := iamapis.LocalManifest()
	providers, err := resource.SearchFieldProviders(manifest.ManifestData)
	require.NoError(t, err)

	backend, err := unifiedsearch.NewBleveBackend(unifiedsearch.BleveOptions{
		Root:          t.TempDir(),
		FileThreshold: 100,
		SearchFields:  resource.NewSearchFieldsRegistry(nil, nil, providers),
	}, nil)
	require.NoError(t, err)
	t.Cleanup(backend.Stop)

	userGR := iamv0.UserResourceInfo.GroupResource()
	key := resource.NamespacedResource{Namespace: "test", Group: userGR.Group, Resource: userGR.Resource}
	index, err := backend.BuildIndex(t.Context(), key, 0, "test", func(resource.ResourceIndex) (int64, error) {
		return 0, nil
	}, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)

	const (
		lastSeenAt = int64(1_700_000_000)
		createdAt  = int64(1_700_000_000_000)
	)
	require.NoError(t, index.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{{
		Action: resource.ActionIndex,
		Doc: &resource.IndexableDocument{
			RV:      1,
			Name:    "user-1",
			Title:   "User One",
			Created: createdAt,
			Key: &resourcepb.ResourceKey{
				Namespace: key.Namespace,
				Group:     key.Group,
				Resource:  key.Resource,
				Name:      "user-1",
			},
			Labels: map[string]string{resource.SEARCH_FIELD_LEGACY_ID: "42"},
			Fields: map[string]any{
				builders.USER_EMAIL:                 "user@example.com",
				builders.USER_LOGIN:                 "user-one",
				builders.USER_LAST_SEEN_AT:          lastSeenAt,
				builders.USER_ROLE:                  "Admin",
				builders.USER_DISABLED:              true,
				builders.USER_PROVISIONED:           true,
				builders.USER_EXTERNAL_AUTH_MODULES: []string{"oauth", "saml"},
			},
		},
	}}}))

	fields := []string{
		resource.SEARCH_FIELD_TITLE,
		builders.USER_EMAIL,
		builders.USER_LOGIN,
		builders.USER_LAST_SEEN_AT,
		builders.USER_ROLE,
		builders.USER_DISABLED,
		builders.USER_PROVISIONED,
		builders.USER_EXTERNAL_AUTH_MODULES,
		resource.SEARCH_FIELD_CREATED,
		resource.SEARCH_FIELD_LABELS + "." + resource.SEARCH_FIELD_LEGACY_ID,
	}
	response, err := index.Search(t.Context(), nil, &resourcepb.ResourceSearchRequest{
		Options: &resourcepb.ListOptions{Key: &resourcepb.ResourceKey{
			Namespace: key.Namespace,
			Group:     key.Group,
			Resource:  key.Resource,
		}},
		Fields:       fields,
		Limit:        1,
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
	}, nil, nil)
	require.NoError(t, err)
	require.Equal(t, resourcepb.ResourceSearchRequest_FIELD_VALUES, response.GetResultFormat())

	parsed, err := parseResults(response)
	require.NoError(t, err)
	require.Len(t, parsed.Hits, 1)
	hit := parsed.Hits[0]
	require.Equal(t, "user-1", hit.Name)
	require.Equal(t, "User One", hit.Title)
	require.Equal(t, "user@example.com", hit.Email)
	require.Equal(t, "user-one", hit.Login)
	require.Equal(t, lastSeenAt, hit.LastSeenAt)
	require.Equal(t, "Admin", hit.Role)
	require.True(t, hit.Disabled)
	require.True(t, hit.Provisioned)
	require.Equal(t, []string{"oauth", "saml"}, hit.ExternalAuthModules)
	require.Equal(t, createdAt, hit.Created)
	require.Equal(t, int64(42), hit.InternalId)
}

// MockClient implements the ResourceIndexClient interface for testing
type MockClient struct {
	resourcepb.ResourceIndexClient
	resource.ResourceIndex

	LastSearchRequest *resourcepb.ResourceSearchRequest

	MockResponses []*resourcepb.ResourceSearchResponse
	MockError     error
	MockCalls     []*resourcepb.ResourceSearchRequest
	CallCount     int
}

func (m *MockClient) Search(ctx context.Context, in *resourcepb.ResourceSearchRequest, opts ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error) {
	m.LastSearchRequest = in
	m.MockCalls = append(m.MockCalls, in)

	var response *resourcepb.ResourceSearchResponse
	if m.CallCount < len(m.MockResponses) {
		response = m.MockResponses[m.CallCount]
	}

	m.CallCount = m.CallCount + 1

	if response == nil {
		response = &resourcepb.ResourceSearchResponse{ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES}
	}

	if m.MockError != nil {
		return nil, m.MockError
	}

	return response, nil
}
func (m *MockClient) GetStats(ctx context.Context, in *resourcepb.ResourceStatsRequest, opts ...grpc.CallOption) (*resourcepb.ResourceStatsResponse, error) {
	return nil, nil
}
func (m *MockClient) CountManagedObjects(ctx context.Context, in *resourcepb.CountManagedObjectsRequest, opts ...grpc.CallOption) (*resourcepb.CountManagedObjectsResponse, error) {
	return nil, nil
}
func (m *MockClient) Watch(ctx context.Context, in *resourcepb.WatchRequest, opts ...grpc.CallOption) (resourcepb.ResourceStore_WatchClient, error) {
	return nil, nil
}
func (m *MockClient) Delete(ctx context.Context, in *resourcepb.DeleteRequest, opts ...grpc.CallOption) (*resourcepb.DeleteResponse, error) {
	return nil, nil
}
func (m *MockClient) Create(ctx context.Context, in *resourcepb.CreateRequest, opts ...grpc.CallOption) (*resourcepb.CreateResponse, error) {
	return nil, nil
}
func (m *MockClient) Update(ctx context.Context, in *resourcepb.UpdateRequest, opts ...grpc.CallOption) (*resourcepb.UpdateResponse, error) {
	return nil, nil
}
func (m *MockClient) Read(ctx context.Context, in *resourcepb.ReadRequest, opts ...grpc.CallOption) (*resourcepb.ReadResponse, error) {
	return nil, nil
}
func (m *MockClient) GetBlob(ctx context.Context, in *resourcepb.GetBlobRequest, opts ...grpc.CallOption) (*resourcepb.GetBlobResponse, error) {
	return nil, nil
}
func (m *MockClient) PutBlob(ctx context.Context, in *resourcepb.PutBlobRequest, opts ...grpc.CallOption) (*resourcepb.PutBlobResponse, error) {
	return nil, nil
}
func (m *MockClient) List(ctx context.Context, in *resourcepb.ListRequest, opts ...grpc.CallOption) (*resourcepb.ListResponse, error) {
	return nil, nil
}
func (m *MockClient) ListManagedObjects(ctx context.Context, in *resourcepb.ListManagedObjectsRequest, opts ...grpc.CallOption) (*resourcepb.ListManagedObjectsResponse, error) {
	return nil, nil
}

func (m *MockClient) ListStoredResources(ctx context.Context, in *resourcepb.ListStoredResourcesRequest, opts ...grpc.CallOption) (*resourcepb.ListStoredResourcesResponse, error) {
	return nil, nil
}
func (m *MockClient) IsHealthy(ctx context.Context, in *resourcepb.HealthCheckRequest, opts ...grpc.CallOption) (*resourcepb.HealthCheckResponse, error) {
	return nil, nil
}
func (m *MockClient) BulkProcess(ctx context.Context, opts ...grpc.CallOption) (resourcepb.BulkStore_BulkProcessClient, error) {
	return nil, nil
}
func (m *MockClient) UpdateIndex(ctx context.Context, reason string) error {
	return nil
}

func (m *MockClient) GetQuotaUsage(ctx context.Context, req *resourcepb.QuotaUsageRequest, opts ...grpc.CallOption) (*resourcepb.QuotaUsageResponse, error) {
	return nil, nil
}

func mockClientWithHits() *MockClient {
	return &MockClient{
		MockResponses: []*resourcepb.ResourceSearchResponse{
			{
				ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
				Fields:       []*resourcepb.ResourceSearchField{{Name: "title", Type: resourcepb.ResourceSearchField_STRING}},
				Rows: []*resourcepb.ResourceSearchRow{
					{Key: &resourcepb.ResourceKey{Name: "user-1"}, Values: []*resourcepb.ResourceSearchValue{{FieldIndex: 0, StringValues: []string{"User One"}}}},
					{Key: &resourcepb.ResourceKey{Name: "user-2"}, Values: []*resourcepb.ResourceSearchValue{{FieldIndex: 0, StringValues: []string{"User Two"}}}},
				},
				TotalHits: 2,
			},
		},
	}
}

func TestSearchSort(t *testing.T) {
	loginField := builders.USER_LOGIN
	emailField := builders.USER_EMAIL

	tests := []struct {
		name     string
		url      string
		expected []*resourcepb.ResourceSearchRequest_Sort
	}{
		{
			name:     "no sort param defaults to login ascending",
			url:      "/searchUsers",
			expected: []*resourcepb.ResourceSearchRequest_Sort{{Field: loginField, Desc: false}},
		},
		{
			name:     "explicit ascending sort is respected",
			url:      "/searchUsers?sort=email",
			expected: []*resourcepb.ResourceSearchRequest_Sort{{Field: emailField, Desc: false}},
		},
		{
			name:     "explicit descending sort is respected",
			url:      "/searchUsers?sort=-login",
			expected: []*resourcepb.ResourceSearchRequest_Sort{{Field: loginField, Desc: true}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mockClient := mockClientWithHits()
			searchHandler := NewSearchHandler(
				tracing.NewNoopTracerService(),
				selectorForBackend(NewUnifiedSearchClient(mockClient, &setting.Cfg{}, nil)),
				authlib.FixedAccessClient(true),
				nil,
			)

			rr := httptest.NewRecorder()
			req := httptest.NewRequest("GET", tc.url, nil)
			req.Header.Add("content-type", "application/json")
			req = req.WithContext(identity.WithRequester(req.Context(), &legacyuser.SignedInUser{Namespace: "default"}))

			searchHandler.DoSearch(rr, req)

			require.Equal(t, 200, rr.Code)
			require.NotNil(t, mockClient.LastSearchRequest)
			require.Equal(t, tc.expected, mockClient.LastSearchRequest.SortBy)
		})
	}
}

// The authz model's "user" type defines only get/update/delete relations
// (schema_core.fga). A check whose verb maps to any other relation fails the
// whole batch check at the authz server, blanking out all metadata, so guard
// against re-adding one for the "users" resource.
func TestUserAccessControlChecksUseSupportedVerbs(t *testing.T) {
	supportedUserVerbs := map[string]bool{
		utils.VerbGet:    true,
		utils.VerbList:   true,
		utils.VerbWatch:  true,
		utils.VerbUpdate: true,
		utils.VerbPatch:  true,
		utils.VerbDelete: true,
	}
	for _, c := range userAccessControlChecks {
		if c.resource != "users" {
			continue
		}
		assert.True(t, supportedUserVerbs[c.verb],
			"check %q uses verb %q whose relation is not defined on the authz \"user\" type", c.action, c.verb)
	}
}

func TestAccessControl(t *testing.T) {
	partialClient := &mockAccessClient{
		batchCheckFunc: func(_ context.Context, _ authlib.AuthInfo, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
			allowed := map[string]bool{
				"org.users:read":   true,
				"users.roles:read": true,
			}
			results := make(map[string]authlib.BatchCheckResult, len(req.Checks))
			for _, check := range req.Checks {
				for _, c := range userAccessControlChecks {
					if c.group == check.Group && c.resource == check.Resource && c.verb == check.Verb {
						results[check.CorrelationID] = authlib.BatchCheckResult{Allowed: allowed[c.action]}
						break
					}
				}
			}
			return authlib.BatchCheckResponse{Results: results}, nil
		},
	}

	perUserClient := &mockAccessClient{
		batchCheckFunc: func(_ context.Context, _ authlib.AuthInfo, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
			results := make(map[string]authlib.BatchCheckResult, len(req.Checks))
			for _, check := range req.Checks {
				allowed := false
				for _, c := range userAccessControlChecks {
					if c.group == check.Group && c.resource == check.Resource && c.verb == check.Verb {
						if check.Name == "user-1" {
							allowed = c.action == "org.users:read" || c.action == "org.users:write"
						}
						break
					}
				}
				results[check.CorrelationID] = authlib.BatchCheckResult{Allowed: allowed}
			}
			return authlib.BatchCheckResponse{Results: results}, nil
		},
	}

	errorClient := &mockAccessClient{
		batchCheckFunc: func(_ context.Context, _ authlib.AuthInfo, _ authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
			return authlib.BatchCheckResponse{}, fmt.Errorf("access service unavailable")
		},
	}

	tests := []struct {
		name      string
		url       string
		client    authlib.AccessClient
		checkHits func(t *testing.T, hits []iamv0.GetSearchUsersUserHit)
	}{
		{
			name:   "param absent - no access control on hits",
			url:    "/searchUsers",
			client: authlib.FixedAccessClient(true),
			checkHits: func(t *testing.T, hits []iamv0.GetSearchUsersUserHit) {
				t.Helper()
				for _, hit := range hits {
					assert.Nil(t, hit.AccessControl)
				}
			},
		},
		{
			name:   "param false - no access control on hits",
			url:    "/searchUsers?accesscontrol=false",
			client: authlib.FixedAccessClient(true),
			checkHits: func(t *testing.T, hits []iamv0.GetSearchUsersUserHit) {
				t.Helper()
				for _, hit := range hits {
					assert.Nil(t, hit.AccessControl)
				}
			},
		},
		{
			name:   "all allowed",
			url:    "/searchUsers?accesscontrol=true",
			client: authlib.FixedAccessClient(true),
			checkHits: func(t *testing.T, hits []iamv0.GetSearchUsersUserHit) {
				t.Helper()
				for _, hit := range hits {
					require.NotNil(t, hit.AccessControl)
					for _, c := range userAccessControlChecks {
						assert.True(t, hit.AccessControl[c.action], "expected %s to be allowed", c.action)
					}
				}
			},
		},
		{
			name:   "all denied - empty map on hits",
			url:    "/searchUsers?accesscontrol=true",
			client: authlib.FixedAccessClient(false),
			checkHits: func(t *testing.T, hits []iamv0.GetSearchUsersUserHit) {
				t.Helper()
				for _, hit := range hits {
					assert.Empty(t, hit.AccessControl)
				}
			},
		},
		{
			name:   "partial permissions",
			url:    "/searchUsers?accesscontrol=true",
			client: partialClient,
			checkHits: func(t *testing.T, hits []iamv0.GetSearchUsersUserHit) {
				t.Helper()
				for _, hit := range hits {
					require.NotNil(t, hit.AccessControl)
					assert.True(t, hit.AccessControl["org.users:read"])
					assert.True(t, hit.AccessControl["users.roles:read"])
					assert.False(t, hit.AccessControl["org.users:remove"])
					assert.False(t, hit.AccessControl["org.users:write"])
				}
			},
		},
		{
			name:   "per-user scoped permissions",
			url:    "/searchUsers?accesscontrol=true",
			client: perUserClient,
			checkHits: func(t *testing.T, hits []iamv0.GetSearchUsersUserHit) {
				t.Helper()
				for _, hit := range hits {
					if hit.Name == "user-1" {
						require.NotNil(t, hit.AccessControl)
						assert.True(t, hit.AccessControl["org.users:read"])
						assert.True(t, hit.AccessControl["org.users:write"])
						assert.False(t, hit.AccessControl["org.users:add"])
						assert.False(t, hit.AccessControl["org.users:remove"])
					} else {
						assert.Empty(t, hit.AccessControl, "user-2 should have no permissions")
					}
				}
			},
		},
		{
			name:   "access service error - graceful degradation, empty map on hits",
			url:    "/searchUsers?accesscontrol=true",
			client: errorClient,
			checkHits: func(t *testing.T, hits []iamv0.GetSearchUsersUserHit) {
				t.Helper()
				for _, hit := range hits {
					assert.Empty(t, hit.AccessControl)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			searchHandler := NewSearchHandler(
				tracing.NewNoopTracerService(),
				selectorForBackend(NewUnifiedSearchClient(mockClientWithHits(), &setting.Cfg{}, nil)),
				tc.client,
				nil,
			)

			rr := httptest.NewRecorder()
			req := httptest.NewRequest("GET", tc.url, nil)
			req.Header.Add("content-type", "application/json")
			req = req.WithContext(identity.WithRequester(req.Context(), &legacyuser.SignedInUser{Namespace: "default"}))

			searchHandler.DoSearch(rr, req)

			require.Equal(t, 200, rr.Code)

			var resp iamv0.GetSearchUsersResponse
			require.NoError(t, json.NewDecoder(rr.Body).Decode(&resp))
			require.Len(t, resp.Hits, 2)
			tc.checkHits(t, resp.Hits)
		})
	}
}

type mockAccessClient struct {
	batchCheckFunc func(ctx context.Context, info authlib.AuthInfo, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error)
}

func (m *mockAccessClient) Check(_ context.Context, _ authlib.AuthInfo, req authlib.CheckRequest, _ string) (authlib.CheckResponse, error) {
	return authlib.CheckResponse{}, nil
}

func (m *mockAccessClient) Compile(_ context.Context, _ authlib.AuthInfo, _ authlib.ListRequest) (authlib.ItemChecker, authlib.Zookie, error) {
	return nil, nil, nil
}

func (m *mockAccessClient) BatchCheck(ctx context.Context, info authlib.AuthInfo, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
	if m.batchCheckFunc != nil {
		return m.batchCheckFunc(ctx, info, req)
	}
	return authlib.BatchCheckResponse{}, nil
}

func TestEscapeBleveQuery(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{input: "normal", expected: "normal"},
		{input: "*", expected: "\\*"},
		{input: "?", expected: "\\?"},
		{input: "\\", expected: "\\\\"},
		{input: "\\*", expected: "\\\\\\*"},
		{input: "*\\?", expected: "\\*\\\\\\?"},
		{input: "foo*bar", expected: "foo\\*bar"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := escapeBleveQuery(tt.input)
			if got != tt.expected {
				t.Errorf("escapeBleveQuery(%q) = %q, want %q", tt.input, got, tt.expected)
			}
		})
	}
}

func TestParseResults(t *testing.T) {
	created := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC).UnixMilli()
	lastSeen := time.Date(2025, 6, 1, 10, 0, 0, 0, time.UTC).Unix()

	t.Run("nil response returns empty result", func(t *testing.T) {
		sr, err := parseResults(nil)
		require.NoError(t, err)
		assert.Empty(t, sr.Hits)
		assert.Zero(t, sr.TotalHits)
	})

	t.Run("missing rows preserve totals and scores", func(t *testing.T) {
		sr, err := parseResults(&resourcepb.ResourceSearchResponse{
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES, TotalHits: 5, QueryCost: 1.5, MaxScore: 2.5,
		})
		require.NoError(t, err)
		assert.Empty(t, sr.Hits)
		assert.NotNil(t, sr.Hits)
		assert.Equal(t, int64(5), sr.TotalHits)
		assert.Equal(t, 1.5, sr.QueryCost)
		assert.Equal(t, 2.5, sr.MaxScore)
	})

	t.Run("rejects unsupported result formats", func(t *testing.T) {
		for _, format := range []resourcepb.ResourceSearchRequest_ResultFormat{
			resourcepb.ResourceSearchRequest_UNSPECIFIED,
			resourcepb.ResourceSearchRequest_RESOURCE_TABLE,
			99,
		} {
			t.Run(format.String(), func(t *testing.T) {
				_, err := parseResults(&resourcepb.ResourceSearchResponse{ResultFormat: format})
				require.ErrorContains(t, err, "unsupported search result format")
			})
		}
	})

	t.Run("maps all field-value results and carries totals/score", func(t *testing.T) {
		resp := &resourcepb.ResourceSearchResponse{
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
			TotalHits:    1,
			QueryCost:    1.5,
			MaxScore:     2.5,
			Fields: []*resourcepb.ResourceSearchField{
				{Name: resource.SEARCH_FIELD_TITLE, Type: resourcepb.ResourceSearchField_STRING},
				{Name: builders.USER_EMAIL, Type: resourcepb.ResourceSearchField_STRING},
				{Name: builders.USER_LOGIN, Type: resourcepb.ResourceSearchField_STRING},
				{Name: builders.USER_LAST_SEEN_AT, Type: resourcepb.ResourceSearchField_INT64},
				{Name: builders.USER_ROLE, Type: resourcepb.ResourceSearchField_STRING},
				{Name: builders.USER_DISABLED, Type: resourcepb.ResourceSearchField_BOOLEAN},
				{Name: builders.USER_EXTERNAL_AUTH_MODULES, Type: resourcepb.ResourceSearchField_STRING, IsArray: true},
				{Name: resource.SEARCH_FIELD_CREATED, Type: resourcepb.ResourceSearchField_INT64},
				{Name: legacyIDField, Type: resourcepb.ResourceSearchField_STRING},
				{Name: builders.USER_PROVISIONED, Type: resourcepb.ResourceSearchField_BOOLEAN},
			},
			Rows: []*resourcepb.ResourceSearchRow{{
				Key: &resourcepb.ResourceKey{Name: "uid-1"},
				Values: []*resourcepb.ResourceSearchValue{
					{FieldIndex: 0, StringValues: []string{"John Doe"}},
					{FieldIndex: 1, StringValues: []string{"jdoe@example.com"}},
					{FieldIndex: 2, StringValues: []string{"jdoe"}},
					{FieldIndex: 3, Int64Values: []int64{lastSeen}},
					{FieldIndex: 4, StringValues: []string{"Admin"}},
					{FieldIndex: 5, BooleanValues: []bool{true}},
					{FieldIndex: 6, StringValues: []string{"authproxy", "ldap"}},
					{FieldIndex: 7, Int64Values: []int64{created}},
					{FieldIndex: 8, StringValues: []string{"42"}},
					{FieldIndex: 9, BooleanValues: []bool{true}},
				},
			}},
		}

		sr, err := parseResults(resp)
		require.NoError(t, err)
		require.Len(t, sr.Hits, 1)
		assert.Equal(t, int64(1), sr.TotalHits)
		assert.Equal(t, 1.5, sr.QueryCost)
		assert.Equal(t, 2.5, sr.MaxScore)

		hit := sr.Hits[0]
		assert.Equal(t, "uid-1", hit.Name)
		assert.Equal(t, "John Doe", hit.Title)
		assert.Equal(t, "jdoe@example.com", hit.Email)
		assert.Equal(t, "jdoe", hit.Login)
		assert.Equal(t, "Admin", hit.Role)
		assert.Equal(t, lastSeen, hit.LastSeenAt)
		assert.NotEmpty(t, hit.LastSeenAtAge)
		assert.True(t, hit.Disabled)
		assert.True(t, hit.Provisioned)
		assert.Equal(t, []string{"authproxy", "ldap"}, hit.ExternalAuthModules)
		assert.Equal(t, created, hit.Created)
		assert.Equal(t, int64(42), hit.InternalId)
	})

	t.Run("only requested fields are populated", func(t *testing.T) {
		sr, err := parseResults(&resourcepb.ResourceSearchResponse{
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
			TotalHits:    1,
			Fields:       []*resourcepb.ResourceSearchField{{Name: builders.USER_LOGIN, Type: resourcepb.ResourceSearchField_STRING}},
			Rows: []*resourcepb.ResourceSearchRow{
				{Key: &resourcepb.ResourceKey{Name: "uid-3"}, Values: []*resourcepb.ResourceSearchValue{{FieldIndex: 0, StringValues: []string{"viewer"}}}},
			},
		})
		require.NoError(t, err)
		require.Len(t, sr.Hits, 1)
		assert.Equal(t, "uid-3", sr.Hits[0].Name)
		assert.Equal(t, "viewer", sr.Hits[0].Login)
		assert.Empty(t, sr.Hits[0].Title)
		assert.Empty(t, sr.Hits[0].Email)
		assert.Empty(t, sr.Hits[0].Role)
		assert.Zero(t, sr.Hits[0].LastSeenAt)
		assert.Empty(t, sr.Hits[0].LastSeenAtAge)
		assert.False(t, sr.Hits[0].Disabled)
		assert.False(t, sr.Hits[0].Provisioned)
		assert.Empty(t, sr.Hits[0].ExternalAuthModules)
		assert.Zero(t, sr.Hits[0].Created)
		assert.Zero(t, sr.Hits[0].InternalId)
	})

	t.Run("rejects a field value with an invalid index", func(t *testing.T) {
		_, err := parseResults(&resourcepb.ResourceSearchResponse{
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
			Rows: []*resourcepb.ResourceSearchRow{
				{Key: &resourcepb.ResourceKey{Name: "uid-4"}, Values: []*resourcepb.ResourceSearchValue{{FieldIndex: 0}}},
			},
		})
		require.ErrorContains(t, err, "field index 0 is out of range")
	})
}

func TestRequestNamespace(t *testing.T) {
	requester := &legacyuser.SignedInUser{Namespace: "*"}

	t.Run("prefers the namespace the route was called on", func(t *testing.T) {
		ctx := genericapirequest.WithNamespace(t.Context(), "stacks-12435")
		require.Equal(t, "stacks-12435", requestNamespace(ctx, requester))
	})

	t.Run("falls back to the requester's namespace", func(t *testing.T) {
		require.Equal(t, "*", requestNamespace(t.Context(), requester))
	})
}

type compileAccessClient struct {
	mockAccessClient
	check authlib.ItemChecker
}

func (c *compileAccessClient) Compile(context.Context, authlib.AuthInfo, authlib.ListRequest) (authlib.ItemChecker, authlib.Zookie, error) {
	return c.check, nil, nil
}

// pagedBackend serves a fixed list of hits with the offset and limit it is asked for.
type pagedBackend struct {
	hits  []iamv0.GetSearchUsersUserHit
	calls int
}

func (b *pagedBackend) Search(_ context.Context, q SearchQuery) (*iamv0.GetSearchUsersResponse, error) {
	b.calls++
	start := min(q.Offset, int64(len(b.hits)))
	end := min(start+q.Limit, int64(len(b.hits)))
	res := iamv0.NewGetSearchUsersResponse()
	res.TotalHits = int64(len(b.hits))
	res.Hits = b.hits[start:end]
	return res, nil
}

func TestSearchFilterByReadScope(t *testing.T) {
	newBackend := func(n int) *pagedBackend {
		b := &pagedBackend{}
		for i := range n {
			b.hits = append(b.hits, iamv0.GetSearchUsersUserHit{Name: fmt.Sprintf("user-%d", i)})
		}
		return b
	}
	// readable allows the names for which allow returns true and counts the batches it sees.
	readable := func(allow func(name string) bool, batches *int) *mockAccessClient {
		return &mockAccessClient{
			batchCheckFunc: func(_ context.Context, _ authlib.AuthInfo, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
				*batches++
				results := make(map[string]authlib.BatchCheckResult, len(req.Checks))
				for _, c := range req.Checks {
					results[c.CorrelationID] = authlib.BatchCheckResult{Allowed: allow(c.Name)}
				}
				return authlib.BatchCheckResponse{Results: results}, nil
			},
		}
	}
	even := func(name string) bool {
		var n int
		_, err := fmt.Sscanf(name, "user-%d", &n)
		return err == nil && n%2 == 0
	}
	search := func(t *testing.T, backend SearchBackend, ac authlib.AccessClient, enabled bool, url string) (int, *iamv0.GetSearchUsersResponse) {
		handler := NewSearchHandler(tracing.NewNoopTracerService(), selectorForBackend(backend), ac, nil)
		if enabled {
			handler = handler.FilterByReadScope()
		}
		rr := httptest.NewRecorder()
		req := httptest.NewRequest("GET", url, nil)
		req = req.WithContext(identity.WithRequester(req.Context(), &legacyuser.SignedInUser{Namespace: "default"}))
		handler.DoSearch(rr, req)
		var resp iamv0.GetSearchUsersResponse
		if rr.Code == 200 {
			require.NoError(t, json.NewDecoder(rr.Body).Decode(&resp))
		}
		return rr.Code, &resp
	}

	t.Run("fills the page from later matches when some are dropped", func(t *testing.T) {
		var batches int
		code, resp := search(t, newBackend(100), readable(even, &batches), true, "/searchUsers?limit=3&page=2")
		require.Equal(t, 200, code)
		require.Len(t, resp.Hits, 3)
		require.Equal(t, "user-6", resp.Hits[0].Name)
		require.Equal(t, "user-8", resp.Hits[1].Name)
		require.Equal(t, "user-10", resp.Hits[2].Name)
		// 100 matches are checked in batches, not one by one.
		require.Positive(t, batches)
		require.Less(t, batches, 100)
	})

	t.Run("total never includes users the caller cannot read", func(t *testing.T) {
		// 300 matches, 150 readable: stops once it knows there is a next page.
		_, resp := search(t, newBackend(300), readable(even, new(int)), true, "/searchUsers?limit=2")
		require.Equal(t, int64(3), resp.TotalHits)
		require.Len(t, resp.Hits, 2)
	})

	t.Run("total is exact on the last page", func(t *testing.T) {
		_, resp := search(t, newBackend(10), readable(even, new(int)), true, "/searchUsers?limit=2&page=2")
		require.Equal(t, int64(5), resp.TotalHits)
		require.Len(t, resp.Hits, 2)
		require.Equal(t, "user-4", resp.Hits[0].Name)
	})

	t.Run("returns an empty page past the readable users", func(t *testing.T) {
		_, resp := search(t, newBackend(10), readable(even, new(int)), true, "/searchUsers?limit=2&page=9")
		require.Empty(t, resp.Hits)
		require.Equal(t, int64(5), resp.TotalHits)
	})

	t.Run("rejects the search when there are too many matches to read", func(t *testing.T) {
		none := func(string) bool { return false }
		code, _ := search(t, newBackend(maxReadableScanned+1), readable(none, new(int)), true, "/searchUsers")
		require.Equal(t, 400, code)
	})

	t.Run("treats page zero and negative offsets as the first page", func(t *testing.T) {
		for _, url := range []string{"/searchUsers?limit=2&page=0", "/searchUsers?limit=2&offset=-5"} {
			code, resp := search(t, newBackend(10), readable(even, new(int)), true, url)
			require.Equal(t, 200, code, url)
			require.Len(t, resp.Hits, 2, url)
			require.Equal(t, "user-0", resp.Hits[0].Name, url)
		}
	})

	t.Run("fails closed when the access check fails", func(t *testing.T) {
		ac := &mockAccessClient{batchCheckFunc: func(context.Context, authlib.AuthInfo, authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
			return authlib.BatchCheckResponse{}, fmt.Errorf("access service unavailable")
		}}
		code, _ := search(t, newBackend(2), ac, true, "/searchUsers")
		require.NotEqual(t, 200, code)
	})

	t.Run("does not filter unless enabled", func(t *testing.T) {
		var batches int
		_, resp := search(t, newBackend(2), readable(func(string) bool { return false }, &batches), false, "/searchUsers")
		require.Len(t, resp.Hits, 2)
		require.Zero(t, batches)
	})
}
