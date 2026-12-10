package router

import (
	"context"
	"testing"

	authlibtypes "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// recordingResourceClient records the identity each call reaches storage
// with. Calls it doesn't implement panic on the nil embedded client.
type recordingResourceClient struct {
	resource.ResourceClient
	caller  identity.Requester
	acting  string
	deleted *resourcepb.DeleteRequest
}

func (c *recordingResourceClient) record(ctx context.Context) {
	c.caller, _ = identity.GetRequester(ctx)
	c.acting, _ = identity.MetadataIdentityUIDFrom(ctx)
}

func (c *recordingResourceClient) Create(ctx context.Context, _ *resourcepb.CreateRequest, _ ...grpc.CallOption) (*resourcepb.CreateResponse, error) {
	c.record(ctx)
	return &resourcepb.CreateResponse{}, nil
}

func (c *recordingResourceClient) Delete(ctx context.Context, in *resourcepb.DeleteRequest, _ ...grpc.CallOption) (*resourcepb.DeleteResponse, error) {
	c.record(ctx)
	c.deleted = in
	return &resourcepb.DeleteResponse{}, nil
}

func (c *recordingResourceClient) List(ctx context.Context, _ *resourcepb.ListRequest, _ ...grpc.CallOption) (*resourcepb.ListResponse, error) {
	c.record(ctx)
	return &resourcepb.ListResponse{}, nil
}

func TestCustomAPIStoreCallsStorageAsTheRouter(t *testing.T) {
	inner := &recordingResourceClient{}
	store := customAPIStore{ResourceClient: inner}
	user := &identity.StaticRequester{Type: authlibtypes.TypeUser, UserUID: "u1", OrgID: 1, Namespace: "stacks-1"}
	ctx := identity.WithRequester(t.Context(), user)
	key := &resourcepb.ResourceKey{Namespace: "stacks-1", Group: "inventory.stacks-1.x.grafana.app", Resource: "things", Name: "a"}

	_, err := store.Create(ctx, &resourcepb.CreateRequest{Key: key})
	require.NoError(t, err)
	require.True(t, identity.IsServiceIdentityAuth(inner.caller), "storage has no roles for runtime groups")
	require.Equal(t, "stacks-1", inner.caller.GetNamespace())
	require.Equal(t, user.GetUID(), inner.acting, "the caller is still recorded")

	in := &resourcepb.DeleteRequest{Key: key}
	_, err = store.Delete(ctx, in)
	require.NoError(t, err)
	require.Equal(t, user.GetUID(), inner.deleted.GetActingUserUid(), "the caller is recorded as the deleter")
	require.Empty(t, in.GetActingUserUid(), "the caller's request is not changed")

	_, err = store.List(ctx, &resourcepb.ListRequest{Options: &resourcepb.ListOptions{Key: key}})
	require.NoError(t, err)
	require.True(t, identity.IsServiceIdentityAuth(inner.caller))
}

func TestCustomAPIStoreRefusesOtherNamespaces(t *testing.T) {
	inner := &recordingResourceClient{}
	store := customAPIStore{ResourceClient: inner}
	ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Type: authlibtypes.TypeUser, UserUID: "u2", OrgID: 2, Namespace: "stacks-2"})

	for name, key := range map[string]*resourcepb.ResourceKey{
		"another namespace": {Namespace: "stacks-1", Group: "inventory.stacks-1.x.grafana.app", Resource: "things"},
		"no namespace":      {Group: "inventory.stacks-1.x.grafana.app", Resource: "things"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := store.Create(ctx, &resourcepb.CreateRequest{Key: key})
			require.Equal(t, codes.PermissionDenied, status.Code(err))
			require.Nil(t, inner.caller, "storage is not called")
		})
	}

	_, err := store.Create(t.Context(), &resourcepb.CreateRequest{Key: &resourcepb.ResourceKey{Namespace: "stacks-1"}})
	require.Equal(t, codes.Unauthenticated, status.Code(err), "a requester is required")
}

func TestCustomAPIStoreKeepsServiceIdentities(t *testing.T) {
	inner := &recordingResourceClient{}
	store := customAPIStore{ResourceClient: inner}
	ctx, service := identity.WithServiceIdentity(t.Context(), 1)

	_, err := store.Create(ctx, &resourcepb.CreateRequest{Key: &resourcepb.ResourceKey{Namespace: "stacks-1"}})
	require.NoError(t, err)
	require.Same(t, service, inner.caller)
	require.Empty(t, inner.acting)
}
