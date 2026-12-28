package apistore

import (
	"context"
	"errors"
	"net/http"
	"testing"

	authtypes "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	grpccodes "google.golang.org/grpc/codes"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/storage/unified/resourceclient"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// singleObjectClient keeps one object, so a test can see what a failed create leaves behind.
type singleObjectClient struct {
	resourceclient.ResourceClient
	value     []byte
	rv        int64
	deleteErr error
	deletedBy string
}

func (c *singleObjectClient) Create(_ context.Context, req *resourcepb.CreateRequest, _ ...grpc.CallOption) (*resourcepb.CreateResponse, error) {
	if c.value != nil {
		return nil, grpcErrorWithResult(grpccodes.AlreadyExists, &resourcepb.ErrorResult{
			Code:   http.StatusConflict,
			Reason: "AlreadyExists",
		})
	}
	c.rv++
	c.value = req.Value
	return &resourcepb.CreateResponse{ResourceVersion: c.rv}, nil
}

func (c *singleObjectClient) Read(context.Context, *resourcepb.ReadRequest, ...grpc.CallOption) (*resourcepb.ReadResponse, error) {
	if c.value == nil {
		return nil, grpcErrorWithResult(grpccodes.NotFound, &resourcepb.ErrorResult{Code: http.StatusNotFound, Reason: "NotFound"})
	}
	return &resourcepb.ReadResponse{Value: c.value, ResourceVersion: c.rv}, nil
}

func (c *singleObjectClient) Delete(ctx context.Context, req *resourcepb.DeleteRequest, _ ...grpc.CallOption) (*resourcepb.DeleteResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.deleteErr != nil {
		return nil, c.deleteErr
	}
	if req.ResourceVersion != c.rv {
		return nil, grpcErrorWithResult(grpccodes.Aborted, &resourcepb.ErrorResult{Code: http.StatusConflict, Reason: "Conflict"})
	}
	c.rv++
	c.value = nil
	c.deletedBy = req.ActingUserUid
	return &resourcepb.DeleteResponse{ResourceVersion: c.rv}, nil
}

func TestCreateRetryAfterDefaultPermissionsFail(t *testing.T) {
	client := &singleObjectClient{}
	s := testStorage(t, client)

	errPermissions := errors.New("permission write failed")
	setterCalls := 0
	permissionsSet := false
	s.opts.Permissions = func(context.Context, *resourcepb.ResourceKey, authtypes.AuthInfo, utils.GrafanaMetaAccessor) error {
		setterCalls++
		if setterCalls == 1 {
			return errPermissions
		}
		permissionsSet = true
		return nil
	}

	create := func() error {
		obj := &unstructured.Unstructured{}
		require.NoError(t, obj.UnmarshalJSON(testObject(t)))
		obj.SetAnnotations(map[string]string{utils.AnnoKeyGrantPermissions: utils.AnnoGrantPermissionsDefault})
		return s.Create(testContext(t), "example/test", obj, &unstructured.Unstructured{}, 0)
	}

	require.ErrorIs(t, create(), errPermissions)
	require.Equal(t, 1, setterCalls)

	require.NoError(t, create(), "retrying a create that failed on permissions must finish the job")
	require.True(t, permissionsSet, "the object must not be left without its default permissions")
}

func TestCreateRollback(t *testing.T) {
	errPermissions := errors.New("permission write failed")

	create := func(ctx context.Context, client *singleObjectClient, setter DefaultPermissionSetter) error {
		s := testStorage(t, client)
		s.opts.Permissions = setter
		obj := &unstructured.Unstructured{}
		require.NoError(t, obj.UnmarshalJSON(testObject(t)))
		obj.SetAnnotations(map[string]string{utils.AnnoKeyGrantPermissions: utils.AnnoGrantPermissionsDefault})
		return s.Create(ctx, "example/test", obj, &unstructured.Unstructured{}, 0)
	}

	t.Run("a failed rollback still returns the permission error", func(t *testing.T) {
		client := &singleObjectClient{deleteErr: errors.New("delete failed")}
		err := create(testContext(t), client, func(context.Context, *resourcepb.ResourceKey, authtypes.AuthInfo, utils.GrafanaMetaAccessor) error {
			return errPermissions
		})
		require.ErrorIs(t, err, errPermissions)
	})

	t.Run("the object is removed when the request is canceled", func(t *testing.T) {
		client := &singleObjectClient{}
		ctx, cancel := context.WithCancel(testContext(t))
		err := create(ctx, client, func(context.Context, *resourcepb.ResourceKey, authtypes.AuthInfo, utils.GrafanaMetaAccessor) error {
			cancel()
			return errPermissions
		})
		require.ErrorIs(t, err, errPermissions)
		require.Nil(t, client.value)
	})

	t.Run("the object is removed when it was updated after the create", func(t *testing.T) {
		client := &singleObjectClient{}
		err := create(testContext(t), client, func(context.Context, *resourcepb.ResourceKey, authtypes.AuthInfo, utils.GrafanaMetaAccessor) error {
			client.rv++
			return errPermissions
		})
		require.ErrorIs(t, err, errPermissions)
		require.Nil(t, client.value)
	})

	t.Run("the creator is recorded as the deleter", func(t *testing.T) {
		setter := func(context.Context, *resourcepb.ResourceKey, authtypes.AuthInfo, utils.GrafanaMetaAccessor) error {
			return errPermissions
		}
		ctx := identity.WithRequester(t.Context(), &identity.StaticRequester{Type: authtypes.TypeUser, UserUID: "alice"})

		client := &singleObjectClient{}
		require.ErrorIs(t, create(ctx, client, setter), errPermissions)
		require.Equal(t, "user:alice", client.deletedBy)

		client = &singleObjectClient{}
		require.ErrorIs(t, create(identity.WithOriginalIdentityUID(ctx, "user:bob"), client, setter), errPermissions)
		require.Equal(t, "user:bob", client.deletedBy)
	})

	t.Run("a different object with the same name is kept", func(t *testing.T) {
		client := &singleObjectClient{}
		err := create(testContext(t), client, func(context.Context, *resourcepb.ResourceKey, authtypes.AuthInfo, utils.GrafanaMetaAccessor) error {
			other := &unstructured.Unstructured{}
			require.NoError(t, other.UnmarshalJSON(testObject(t)))
			other.SetUID("other")
			value, err := other.MarshalJSON()
			require.NoError(t, err)
			client.value = value
			client.rv++
			return errPermissions
		})
		require.ErrorIs(t, err, errPermissions)
		require.NotNil(t, client.value)
	})
}
