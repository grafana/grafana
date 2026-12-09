package cascadedelete

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	grpc_retry "github.com/grpc-ecosystem/go-grpc-middleware/retry"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/grafana/grafana-app-sdk/logging"
	foldersv1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

type recordingObserver struct {
	calls   []string
	handled [][]string
}

func (o *recordingObserver) ObserveContents(_ context.Context, _, folderUID string, handled []string) {
	o.calls = append(o.calls, folderUID)
	o.handled = append(o.handled, handled)
}

func TestReconcile_ObservesContentsOnlyOnTheFirstPass(t *testing.T) {
	m := newMemStore()
	m.addFolder("a", "", foldersv1.CascadeDeleteFinalizer)
	m.addDashboards("a", "d1", "d2", "d3")
	m.userDelete("a")
	obs := &recordingObserver{}
	r := newRuleReconciler(m, 2)
	r.Contents = obs

	_, err := reconcileOnce(t, r, m, "a")
	require.NoError(t, err)
	_, err = reconcileOnce(t, r, m, "a")
	require.NoError(t, err)

	require.Equal(t, []string{"a"}, obs.calls, "the second pass already has a start time")
	require.ElementsMatch(t, []string{"folder.grafana.app/folders", "dashboard.grafana.app/dashboards"}, obs.handled[0],
		"alert rules live in the legacy database, so they name no group/resource")
}

type facetSearcher struct {
	resourcepb.ResourceIndexClient
	resp *resourcepb.ResourceSearchResponse
	err  error
	req  *resourcepb.ResourceSearchRequest
}

func (s *facetSearcher) Search(_ context.Context, req *resourcepb.ResourceSearchRequest, _ ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error) {
	s.req = req
	return s.resp, s.err
}

func TestContentsLogger_QueriesTheGlobalIndexByFolder(t *testing.T) {
	s := &facetSearcher{resp: &resourcepb.ResourceSearchResponse{
		TotalHits: 4,
		Facet: map[string]*resourcepb.ResourceSearchResponse_Facet{
			resource.SEARCH_FIELD_GROUP_RESOURCE: {Terms: []*resourcepb.ResourceSearchResponse_TermFacet{
				{Term: "dashboard.grafana.app/dashboards", Count: 3},
				{Term: "playlist.grafana.app/playlists", Count: 1},
			}},
		},
	}}

	(&contentsLogger{searcher: s}).ObserveContents(t.Context(), testNamespace, "a", []string{"dashboard.grafana.app/dashboards"})

	key := s.req.Options.Key
	require.Equal(t, resource.GlobalSearchGroup, key.Group)
	require.Equal(t, resource.GlobalSearchResource, key.Resource)
	require.Equal(t, testNamespace, key.Namespace)
	require.Equal(t, resource.SEARCH_FIELD_FOLDER, s.req.Options.Fields[0].Key)
	require.Equal(t, []string{"a"}, s.req.Options.Fields[0].Values)
	require.Contains(t, s.req.Facet, resource.SEARCH_FIELD_GROUP_RESOURCE)
}

func TestContentsLogger_NeverPanicsOnAFailingOrEmptySearch(t *testing.T) {
	for name, s := range map[string]*facetSearcher{
		"error":    {err: errors.New("index unavailable")},
		"no facet": {resp: &resourcepb.ResourceSearchResponse{}},
	} {
		t.Run(name, func(t *testing.T) {
			require.NotPanics(t, func() {
				(&contentsLogger{searcher: s}).ObserveContents(t.Context(), testNamespace, "a", nil)
			})
		})
	}
}

func TestContentsLogger_IgnoresKindsWithNothingInTheFolder(t *testing.T) {
	s := &facetSearcher{resp: &resourcepb.ResourceSearchResponse{
		TotalHits: 1,
		Facet: map[string]*resourcepb.ResourceSearchResponse_Facet{
			resource.SEARCH_FIELD_GROUP_RESOURCE: {Terms: []*resourcepb.ResourceSearchResponse_TermFacet{
				{Term: "dashboard.grafana.app/dashboards", Count: 1},
				{Term: "dashboard.grafana.app/variables", Count: 0},
			}},
		},
	}}
	var logs bytes.Buffer
	ctx := logging.Context(t.Context(), logging.NewSLogLogger(slog.NewJSONHandler(&logs, nil)))

	(&contentsLogger{searcher: s}).ObserveContents(ctx, testNamespace, "a", []string{"dashboard.grafana.app/dashboards"})

	require.Contains(t, logs.String(), "dashboard.grafana.app/dashboards=1")
	require.NotContains(t, logs.String(), "variables")
}

func TestContentsLogger_ReportsUnhandledAndUnsearchedKinds(t *testing.T) {
	s := &facetSearcher{resp: &resourcepb.ResourceSearchResponse{
		TotalHits:    3,
		SkippedTypes: []string{"playlist.grafana.app/playlists"},
		Facet: map[string]*resourcepb.ResourceSearchResponse_Facet{
			resource.SEARCH_FIELD_GROUP_RESOURCE: {Terms: []*resourcepb.ResourceSearchResponse_TermFacet{
				{Term: "dashboard.grafana.app/dashboards", Count: 2},
				{Term: "dashboard.grafana.app/variables", Count: 1},
			}},
		},
	}}
	var logs bytes.Buffer
	ctx := logging.Context(t.Context(), logging.NewSLogLogger(slog.NewJSONHandler(&logs, nil)))

	(&contentsLogger{searcher: s}).ObserveContents(ctx, testNamespace, "a", []string{"dashboard.grafana.app/dashboards"})

	var entry struct {
		NotDeleted  []string `json:"notDeleted"`
		NotSearched []string `json:"notSearched"`
	}
	require.NoError(t, json.Unmarshal(logs.Bytes(), &entry))
	require.Equal(t, []string{"dashboard.grafana.app/variables"}, entry.NotDeleted)
	require.Equal(t, []string{"playlist.grafana.app/playlists"}, entry.NotSearched)
}

func TestContentsLogger_SaysWhetherTheCountsAreExact(t *testing.T) {
	for _, exact := range []bool{true, false} {
		s := &facetSearcher{resp: &resourcepb.ResourceSearchResponse{
			TotalHits:      10000,
			TotalHitsExact: exact,
			Facet: map[string]*resourcepb.ResourceSearchResponse_Facet{
				resource.SEARCH_FIELD_GROUP_RESOURCE: {Terms: []*resourcepb.ResourceSearchResponse_TermFacet{
					{Term: "dashboard.grafana.app/dashboards", Count: 10000},
				}},
			},
		}}
		var logs bytes.Buffer
		ctx := logging.Context(t.Context(), logging.NewSLogLogger(slog.NewJSONHandler(&logs, nil)))

		(&contentsLogger{searcher: s}).ObserveContents(ctx, testNamespace, "a", nil)

		var entry struct {
			Exact bool `json:"exact"`
		}
		require.NoError(t, json.Unmarshal(logs.Bytes(), &entry))
		require.Equal(t, exact, entry.Exact)
	}
}

// retryingSearcher runs Search through the retry interceptor the unified storage client uses, over a
// server that answers Unavailable, as the global index does while it is disabled.
type retryingSearcher struct {
	resourcepb.ResourceIndexClient
	attempts int
}

func (s *retryingSearcher) Search(ctx context.Context, req *resourcepb.ResourceSearchRequest, opts ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error) {
	retry := grpc_retry.UnaryClientInterceptor(
		grpc_retry.WithMax(3),
		grpc_retry.WithBackoff(grpc_retry.BackoffLinear(time.Millisecond)),
		grpc_retry.WithCodes(codes.Unavailable),
	)
	err := retry(ctx, "/resource.ResourceIndex/Search", req, nil, nil,
		func(context.Context, string, any, any, *grpc.ClientConn, ...grpc.CallOption) error {
			s.attempts++
			return status.Error(codes.Unavailable, "the global search index is not enabled")
		}, opts...)
	return nil, err
}

func TestContentsLogger_DoesNotRetryAnUnavailableIndex(t *testing.T) {
	s := &retryingSearcher{}

	(&contentsLogger{searcher: s}).ObserveContents(t.Context(), testNamespace, "a", nil)

	require.Equal(t, 1, s.attempts)
}
