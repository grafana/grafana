package pluginroute

import (
	"context"

	"google.golang.org/grpc"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// The offline clients stand in for dependencies BuildOpenAPI needs to register
// routes but that are only called while serving requests.

var _ clientv3.Client = offlineClientV3{}

// offlineClientV3 satisfies dependencies used by admission, conversion, and
// custom routes without starting the plugin backend.
type offlineClientV3 struct{}

func (offlineClientV3) AdmissionReview(context.Context, *pluginproto.AdmissionReviewRequest) (*pluginproto.AdmissionReviewResponse, error) {
	return nil, errOffline
}

func (offlineClientV3) CallRoute(context.Context, *pluginproto.CallRouteRequest) (grpc.ServerStreamingClient[pluginproto.CallRouteResponse], error) {
	return nil, errOffline
}

func (offlineClientV3) ConvertObjects(context.Context, *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
	return nil, errOffline
}

func (offlineClientV3) QueryChunkedData(context.Context, *pluginproto.QueryChunkedDataRequest) (grpc.ServerStreamingClient[pluginproto.QueryChunkedDataResponse], error) {
	return nil, errOffline
}

func (offlineClientV3) CheckHealth(context.Context, *pluginproto.CheckHealthRequest) (*pluginproto.CheckHealthResponse, error) {
	return nil, errOffline
}

func (offlineClientV3) CollectMetrics(context.Context, *pluginproto.CollectMetricsRequest) (*pluginproto.CollectMetricsResponse, error) {
	return nil, errOffline
}

var errOffline = apierrors.NewServiceUnavailable("the plugin backend is not running")

var _ resourcepb.ResourceIndexClient = offlineSearchClient{}
var _ resourcepb.ResourceStoreClient = offlineStoreClient{}

// offlineStoreClient allows list-keys routes to be registered without connecting
// to the resource store.
type offlineStoreClient struct{}

func (offlineStoreClient) Read(context.Context, *resourcepb.ReadRequest, ...grpc.CallOption) (*resourcepb.ReadResponse, error) {
	return nil, errOffline
}

func (offlineStoreClient) Create(context.Context, *resourcepb.CreateRequest, ...grpc.CallOption) (*resourcepb.CreateResponse, error) {
	return nil, errOffline
}

func (offlineStoreClient) Update(context.Context, *resourcepb.UpdateRequest, ...grpc.CallOption) (*resourcepb.UpdateResponse, error) {
	return nil, errOffline
}

func (offlineStoreClient) Delete(context.Context, *resourcepb.DeleteRequest, ...grpc.CallOption) (*resourcepb.DeleteResponse, error) {
	return nil, errOffline
}

func (offlineStoreClient) List(context.Context, *resourcepb.ListRequest, ...grpc.CallOption) (*resourcepb.ListResponse, error) {
	return nil, errOffline
}

func (offlineStoreClient) Watch(context.Context, *resourcepb.WatchRequest, ...grpc.CallOption) (resourcepb.ResourceStore_WatchClient, error) {
	return nil, errOffline
}

func (offlineStoreClient) ListStoredResources(context.Context, *resourcepb.ListStoredResourcesRequest, ...grpc.CallOption) (*resourcepb.ListStoredResourcesResponse, error) {
	return nil, errOffline
}

// offlineSearchClient allows search, trash and hybrid routes to be registered without
// connecting to the search index.
type offlineSearchClient struct{}

func (offlineSearchClient) Search(context.Context, *resourcepb.ResourceSearchRequest, ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error) {
	return nil, errOffline
}

func (offlineSearchClient) GetStats(context.Context, *resourcepb.ResourceStatsRequest, ...grpc.CallOption) (*resourcepb.ResourceStatsResponse, error) {
	return nil, errOffline
}

func (offlineSearchClient) RebuildIndexes(context.Context, *resourcepb.RebuildIndexesRequest, ...grpc.CallOption) (*resourcepb.RebuildIndexesResponse, error) {
	return nil, errOffline
}

func (offlineSearchClient) VectorSearch(context.Context, *resourcepb.VectorSearchRequest, ...grpc.CallOption) (*resourcepb.VectorSearchResponse, error) {
	return nil, errOffline
}

func (offlineSearchClient) HybridSearch(context.Context, *resourcepb.HybridSearchRequest, ...grpc.CallOption) (*resourcepb.HybridSearchResponse, error) {
	return nil, errOffline
}
