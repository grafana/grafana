package router

import (
	"context"

	authlibtypes "github.com/grafana/authlib/types"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// customAPIStore is a runtime group's unified storage client. It calls
// storage as the router's own service identity, since the router has already
// authorized the caller by basic role (authorizeCustomAPI) and storage has no
// roles for the runtime groups: with authorization exemptions enabled, it
// would refuse every user. Callers stay recorded as the objects' creators,
// updaters and deleters: createdBy and updatedBy are set from the request's
// identity before storage is called, and deletes name the caller as the
// acting user.
//
// Only the calls a runtime group's API server makes are covered; any other
// call keeps the caller's identity, so storage decides it.
type customAPIStore struct {
	resource.ResourceClient
}

var errCustomAPIStoreNamespace = status.Error(codes.PermissionDenied, "custom APIs: the storage namespace is not the caller's")

// asRouter returns ctx with the router's service identity in namespace, and
// the caller's UID. A service identity caller keeps its own. A caller from
// another namespace is refused, so the router's identity never reaches
// another namespace's objects.
func (s customAPIStore) asRouter(ctx context.Context, namespace string) (context.Context, string, error) {
	requester, err := identity.GetRequester(ctx)
	if err != nil || requester == nil {
		return nil, "", status.Error(codes.Unauthenticated, "custom APIs: a requester is required")
	}
	if identity.IsServiceIdentityAuth(requester) {
		return ctx, "", nil
	}
	if namespace == "" || !authlibtypes.NamespaceMatches(requester.GetNamespace(), namespace) {
		return nil, "", errCustomAPIStoreNamespace
	}
	uid := requester.GetUID()
	ctx = identity.WithServiceIdentityForSingleNamespaceContext(ctx, namespace)
	return identity.WithOriginalIdentityUID(ctx, uid), uid, nil
}

func (s customAPIStore) Read(ctx context.Context, in *resourcepb.ReadRequest, opts ...grpc.CallOption) (*resourcepb.ReadResponse, error) {
	ctx, _, err := s.asRouter(ctx, in.GetKey().GetNamespace())
	if err != nil {
		return nil, err
	}
	return s.ResourceClient.Read(ctx, in, opts...)
}

func (s customAPIStore) Create(ctx context.Context, in *resourcepb.CreateRequest, opts ...grpc.CallOption) (*resourcepb.CreateResponse, error) {
	ctx, _, err := s.asRouter(ctx, in.GetKey().GetNamespace())
	if err != nil {
		return nil, err
	}
	return s.ResourceClient.Create(ctx, in, opts...)
}

func (s customAPIStore) Update(ctx context.Context, in *resourcepb.UpdateRequest, opts ...grpc.CallOption) (*resourcepb.UpdateResponse, error) {
	ctx, _, err := s.asRouter(ctx, in.GetKey().GetNamespace())
	if err != nil {
		return nil, err
	}
	return s.ResourceClient.Update(ctx, in, opts...)
}

func (s customAPIStore) Delete(ctx context.Context, in *resourcepb.DeleteRequest, opts ...grpc.CallOption) (*resourcepb.DeleteResponse, error) {
	ctx, uid, err := s.asRouter(ctx, in.GetKey().GetNamespace())
	if err != nil {
		return nil, err
	}
	if uid != "" && in.GetActingUserUid() == "" {
		// Storage records the acting user as the deleter for a service caller.
		in = proto.CloneOf(in)
		in.ActingUserUid = uid
	}
	return s.ResourceClient.Delete(ctx, in, opts...)
}

func (s customAPIStore) List(ctx context.Context, in *resourcepb.ListRequest, opts ...grpc.CallOption) (*resourcepb.ListResponse, error) {
	ctx, _, err := s.asRouter(ctx, in.GetOptions().GetKey().GetNamespace())
	if err != nil {
		return nil, err
	}
	return s.ResourceClient.List(ctx, in, opts...)
}

func (s customAPIStore) Watch(ctx context.Context, in *resourcepb.WatchRequest, opts ...grpc.CallOption) (resourcepb.ResourceStore_WatchClient, error) {
	ctx, _, err := s.asRouter(ctx, in.GetOptions().GetKey().GetNamespace())
	if err != nil {
		return nil, err
	}
	return s.ResourceClient.Watch(ctx, in, opts...)
}

func (s customAPIStore) PutBlob(ctx context.Context, in *resourcepb.PutBlobRequest, opts ...grpc.CallOption) (*resourcepb.PutBlobResponse, error) {
	ctx, _, err := s.asRouter(ctx, in.GetResource().GetNamespace())
	if err != nil {
		return nil, err
	}
	return s.ResourceClient.PutBlob(ctx, in, opts...)
}

func (s customAPIStore) Search(ctx context.Context, in *resourcepb.ResourceSearchRequest, opts ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error) {
	ctx, _, err := s.asRouter(ctx, in.GetOptions().GetKey().GetNamespace())
	if err != nil {
		return nil, err
	}
	return s.ResourceClient.Search(ctx, in, opts...)
}
