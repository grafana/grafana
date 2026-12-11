package resource

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// newDiscoveryTestSearchServer builds a searchServer wired to the given storage and
// search backends, with the minimal options the constructor requires.
func newDiscoveryTestSearchServer(t *testing.T, storage StorageBackend, search SearchBackend) *searchServer {
	t.Helper()
	opts := SearchOptions{
		Backend:      search,
		Resources:    &TestDocumentBuilderSupplier{GroupsResources: map[string]string{"group": "resource"}},
		InitMinCount: 1,
	}
	server, err := newSearchServer(opts, storage, nil, nil, nil, nil, nil, nil, nil, nil)
	require.NoError(t, err)
	require.NotNil(t, server)
	return server
}

type managedObjectsTestBackend struct {
	SearchBackend
	t *testing.T
}

func (b managedObjectsTestBackend) RemoteBackendForSearch(context.Context, KV, NamespacedResource, *resourcepb.ResourceSearchRequest) (SearchBackend, error) {
	b.t.Error("managed objects must not select the remote search backend")
	return nil, nil
}

var _ externalSearchBackend = managedObjectsTestBackend{}

func (b managedObjectsTestBackend) MaintainExternalIndex(context.Context, KVBackend, NamespacedResource, func(context.Context, ResourceIndex) (int64, error), func(context.Context, ResourceIndex, []string) error) error {
	b.t.Error("managed objects must not start an external search writer")
	return nil
}

func TestListManagedObjectsUsesDiscovery(t *testing.T) {
	const ns = "ns"
	gr := NamespacedResource{Namespace: ns, Group: "group", Resource: "dashboards"}

	storage := &mockStorageBackend{
		resourceStats: []ResourceStats{{NamespacedResource: gr, Count: 5}},
	}
	search := &mockSearchBackend{
		cache: map[NamespacedResource]ResourceIndex{
			gr: &MockResourceIndex{managedObjects: &resourcepb.ListManagedObjectsResponse{
				Items: []*resourcepb.ListManagedObjectsResponse_Item{{Path: "p1"}, {Path: "p2"}},
			}},
		},
	}
	server := newDiscoveryTestSearchServer(t, storage, managedObjectsTestBackend{SearchBackend: search, t: t})

	rsp, err := server.ListManagedObjects(t.Context(), &resourcepb.ListManagedObjectsRequest{Namespace: ns})
	require.NoError(t, err)
	require.Len(t, rsp.Items, 2)

	require.Zero(t, storage.statsCalls.Load(), "GetResourceStats must not be called")
	require.Positive(t, storage.listStoredCalls.Load(), "discovery must be used")
}

func TestCountManagedObjectsUsesDiscovery(t *testing.T) {
	const ns = "ns"
	gr := NamespacedResource{Namespace: ns, Group: "group", Resource: "dashboards"}

	storage := &mockStorageBackend{
		resourceStats: []ResourceStats{{NamespacedResource: gr, Count: 5}},
	}
	search := &mockSearchBackend{
		cache: map[NamespacedResource]ResourceIndex{
			gr: &MockResourceIndex{managedCounts: []*resourcepb.CountManagedObjectsResponse_ResourceCount{
				{Kind: "dashboard", Count: 4},
			}},
		},
	}
	server := newDiscoveryTestSearchServer(t, storage, managedObjectsTestBackend{SearchBackend: search, t: t})

	rsp, err := server.CountManagedObjects(t.Context(), &resourcepb.CountManagedObjectsRequest{Namespace: ns})
	require.NoError(t, err)
	require.Len(t, rsp.Items, 1)
	require.Equal(t, int64(4), rsp.Items[0].Count)

	require.Zero(t, storage.statsCalls.Load(), "GetResourceStats must not be called")
	require.Positive(t, storage.listStoredCalls.Load(), "discovery must be used")
}

// Discovery requires a namespace, so these RPCs must reject an empty one before
// reaching the backend.
func TestManagedObjectsRequireNamespace(t *testing.T) {
	storage := &mockStorageBackend{}
	server := newDiscoveryTestSearchServer(t, storage, &mockSearchBackend{})

	t.Run("ListManagedObjects", func(t *testing.T) {
		_, err := server.ListManagedObjects(t.Context(), &resourcepb.ListManagedObjectsRequest{})
		rspErr := rpcErrorResult(t, err)
		require.Equal(t, int32(http.StatusBadRequest), rspErr.Code)
	})

	t.Run("CountManagedObjects", func(t *testing.T) {
		_, err := server.CountManagedObjects(t.Context(), &resourcepb.CountManagedObjectsRequest{})
		rspErr := rpcErrorResult(t, err)
		require.Equal(t, int32(http.StatusBadRequest), rspErr.Code)
	})

	require.Zero(t, storage.listStoredCalls.Load(), "discovery must not run without a namespace")
}

func TestCountManagedObjectsFiltersByKindAndId(t *testing.T) {
	const ns = "ns"
	gr := NamespacedResource{Namespace: ns, Group: "group", Resource: "dashboards"}

	// A manager identity is only unique inside its kind, so the same name can appear
	// under two kinds at once.
	counts := []*resourcepb.CountManagedObjectsResponse_ResourceCount{
		{Kind: "file-provisioning", Id: "bootstrap", Count: 1},
		{Kind: "repo", Id: "bootstrap", Count: 4},
		{Kind: "repo", Id: "team-dashboards", Count: 7},
	}

	tests := []struct {
		name string
		kind string
		id   string
		want []*resourcepb.CountManagedObjectsResponse_ResourceCount
	}{
		{
			name: "no filter returns everything",
			want: counts,
		},
		{
			name: "kind only",
			kind: "repo",
			want: []*resourcepb.CountManagedObjectsResponse_ResourceCount{counts[1], counts[2]},
		},
		{
			name: "id only matches every kind",
			id:   "bootstrap",
			want: []*resourcepb.CountManagedObjectsResponse_ResourceCount{counts[0], counts[1]},
		},
		{
			name: "kind and id",
			kind: "repo",
			id:   "bootstrap",
			want: []*resourcepb.CountManagedObjectsResponse_ResourceCount{counts[1]},
		},
		{
			name: "no match",
			kind: "terraform",
			id:   "bootstrap",
			want: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			search := &mockSearchBackend{
				cache: map[NamespacedResource]ResourceIndex{
					gr: &MockResourceIndex{managedCounts: counts},
				},
			}
			storage := &mockStorageBackend{
				resourceStats: []ResourceStats{{NamespacedResource: gr, Count: 5}},
			}
			server := newDiscoveryTestSearchServer(t, storage, search)

			rsp, err := server.CountManagedObjects(t.Context(), &resourcepb.CountManagedObjectsRequest{
				Namespace: ns,
				Kind:      tt.kind,
				Id:        tt.id,
			})
			require.NoError(t, err)
			require.Equal(t, tt.want, rsp.Items)
		})
	}
}
