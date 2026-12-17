package apistore

import (
	"bytes"
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apiserver/pkg/storage"

	"github.com/grafana/grafana-app-sdk/resource"
	secret "github.com/grafana/grafana/pkg/storage/unified/apistore/securevalue"
	"github.com/grafana/grafana/pkg/storage/unified/resourceclient"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

type transactionClient struct {
	competingValue []byte
	resourceclient.ResourceClient
	value                     []byte
	revision                  int64
	writeError                error
	conflictRevision          int64
	creates, updates, deletes int
	expectedRevision          int64
}

func (c *transactionClient) Read(context.Context, *resourcepb.ReadRequest, ...grpc.CallOption) (*resourcepb.ReadResponse, error) {
	if c.value == nil {
		return nil, status.Error(codes.NotFound, "missing")
	}
	return &resourcepb.ReadResponse{Value: c.value, ResourceVersion: c.revision}, nil
}
func (c *transactionClient) write() error {
	if c.writeError != nil {
		c.revision = c.conflictRevision
		if c.competingValue != nil {
			c.value = c.competingValue
		}
		return c.writeError
	}
	c.revision++
	return nil
}
func (c *transactionClient) Create(_ context.Context, req *resourcepb.CreateRequest, _ ...grpc.CallOption) (*resourcepb.CreateResponse, error) {
	c.creates++
	if err := c.write(); err != nil {
		return nil, err
	}
	c.value = req.Value
	return &resourcepb.CreateResponse{ResourceVersion: c.revision}, nil
}
func (c *transactionClient) Update(_ context.Context, req *resourcepb.UpdateRequest, _ ...grpc.CallOption) (*resourcepb.UpdateResponse, error) {
	c.updates++
	c.expectedRevision = req.ResourceVersion
	if c.writeError == nil && bytes.Equal(req.Value, c.value) {
		return &resourcepb.UpdateResponse{ResourceVersion: c.revision}, nil
	}
	if err := c.write(); err != nil {
		return nil, err
	}
	c.value = req.Value
	return &resourcepb.UpdateResponse{ResourceVersion: c.revision}, nil
}
func (c *transactionClient) Delete(_ context.Context, req *resourcepb.DeleteRequest, _ ...grpc.CallOption) (*resourcepb.DeleteResponse, error) {
	c.deletes++
	c.expectedRevision = req.ResourceVersion
	if err := c.write(); err != nil {
		return nil, err
	}
	c.value = nil
	return &resourcepb.DeleteResponse{ResourceVersion: c.revision}, nil
}

func transactionFixture(t *testing.T) (*Storage, *transactionClient, *unstructured.Unstructured) {
	t.Helper()
	client := &transactionClient{value: testObject(t), revision: 1}
	s := testStorage(t, client)
	obj := &unstructured.Unstructured{}
	require.NoError(t, obj.UnmarshalJSON(client.value))
	// Match the metadata normalization applied to objects already persisted by Grafana.
	prepared, err := s.prepareObjectForUpdate(testContext(t), obj, obj.DeepCopy())
	require.NoError(t, err)
	client.value = prepared.raw
	require.NoError(t, obj.UnmarshalJSON(client.value))
	obj.SetResourceVersion("1")
	return s, client, obj
}

func TestSingleAttemptMutations(t *testing.T) {
	for _, operation := range []string{"update", "delete"} {
		t.Run(operation, func(t *testing.T) {
			for _, scenario := range []string{"success", "stale", "conflict", "lease conflict", "forbidden", "deleted"} {
				t.Run(scenario, func(t *testing.T) {
					s, client, obj := transactionFixture(t)
					obj.SetLabels(map[string]string{"changed": "true"})
					original := &storage.ObjState{Rev: 1, Obj: obj.DeepCopy()}
					switch scenario {
					case "stale":
						client.revision = 3
					case "conflict":
						client.writeError = grpcErrorWithResult(codes.Aborted, &resourcepb.ErrorResult{Code: http.StatusConflict, Message: "conflict"})
						client.conflictRevision = 3
					case "lease conflict":
						client.writeError = status.Error(codes.Aborted, "busy")
						client.conflictRevision = 1
					case "forbidden":
						client.writeError = status.Error(codes.PermissionDenied, "denied")
					case "deleted":
						client.value = nil
						client.revision = 0
					}
					out := &unstructured.Unstructured{}
					var err error
					if operation == "update" {
						var state *storage.ObjState
						state, err = s.UpdateOnce(testContext(t), "key", original, obj, 0, out, true)
						require.Nil(t, state)
					} else {
						err = s.DeleteOnce(testContext(t), "key", original, out)
					}
					switch scenario {
					case "success":
						require.NoError(t, err)
						require.Equal(t, "2", out.GetResourceVersion())
					case "lease conflict":
						require.True(t, apierrors.IsConflict(err))
						require.False(t, storage.IsConflict(err))
					case "forbidden":
						require.True(t, apierrors.IsForbidden(err), "%v", err)
					default:
						require.True(t, storage.IsConflict(err), "%v", err)
						rv, ok := storage.ResourceVersion(err)
						if scenario == "deleted" {
							require.False(t, ok)
						} else {
							require.True(t, ok)
							require.Equal(t, "3", rv)
						}
					}
					writes := client.updates + client.deletes
					if scenario == "stale" || scenario == "deleted" {
						require.Zero(t, writes)
					} else {
						require.Equal(t, 1, writes)
						require.Equal(t, int64(1), client.expectedRevision)
					}
					require.Equal(t, "1", obj.GetResourceVersion(), "caller object must not be mutated")
				})
			}
		})
	}
}

func TestUpdateOnceNoop(t *testing.T) {
	for _, denied := range []bool{false, true} {
		t.Run(map[bool]string{false: "unchanged", true: "update denied"}[denied], func(t *testing.T) {
			s, client, obj := transactionFixture(t)
			if denied {
				client.writeError = status.Error(codes.PermissionDenied, "update denied")
			}
			out := &unstructured.Unstructured{}
			_, err := s.UpdateOnce(testContext(t), "key", &storage.ObjState{Rev: 1}, obj, 0, out, false)
			if denied {
				require.True(t, apierrors.IsForbidden(err))
			} else {
				require.NoError(t, err)
				require.Equal(t, "1", out.GetResourceVersion())
			}
			require.Equal(t, 1, client.updates, "no-op writes must still check update permissions on the server")
		})
	}
}

func TestUpdateOnceCreate(t *testing.T) {
	for _, scenario := range []string{"create", "not allowed", "concurrent create", "create race", "lease conflict"} {
		t.Run(scenario, func(t *testing.T) {
			s, client, obj := transactionFixture(t)
			client.value = nil
			client.revision = 0
			obj.SetResourceVersion("")
			if scenario == "concurrent create" {
				client.value = testObject(t)
				client.revision = 2
			}
			if scenario == "create race" {
				client.writeError = status.Error(codes.AlreadyExists, "exists")
				client.conflictRevision = 2
				client.competingValue = testObject(t)
			}
			if scenario == "lease conflict" {
				client.writeError = status.Error(codes.Aborted, "lease held")
			}
			_, err := s.UpdateOnce(testContext(t), "key", &storage.ObjState{}, obj, 0, &unstructured.Unstructured{}, scenario != "not allowed")
			switch scenario {
			case "create":
				require.NoError(t, err)
				require.Equal(t, 1, client.creates)
			case "not allowed":
				require.True(t, apierrors.IsNotFound(err))
				require.Zero(t, client.creates)
			case "concurrent create":
				require.True(t, storage.IsConflict(err))
				require.Zero(t, client.creates)
			case "create race":
				require.True(t, storage.IsConflict(err))
				require.Equal(t, 1, client.creates)
				rv, ok := storage.ResourceVersion(err)
				require.True(t, ok)
				require.Equal(t, "2", rv)
			case "lease conflict":
				require.True(t, apierrors.IsConflict(err))
				require.False(t, storage.IsConflict(err))
				require.Equal(t, 1, client.creates)
			}
		})
	}
}

func TestUpdateOnceConflictCleansNewSecrets(t *testing.T) {
	s, client, obj := transactionFixture(t)
	secure := secret.NewMockInlineSecureValueSupport(t)
	secure.On("CreateInline", mock.Anything, mock.Anything, resource.RawSecureValue("secret"), (*string)(nil)).Return("new-secret", nil).Once()
	secure.On("DeleteWhenOwnedByResource", mock.Anything, mock.Anything, "new-secret").Return(nil).Once()
	s.opts.SecureValues = secure
	obj.Object["secure"] = map[string]any{"token": map[string]any{"name": "old-secret"}}
	var err error
	client.value, err = obj.MarshalJSON()
	require.NoError(t, err)
	obj.Object["secure"] = map[string]any{"token": map[string]any{"create": "secret"}}
	client.writeError = status.Error(codes.Aborted, "conflict")
	client.conflictRevision = 2
	_, err = s.UpdateOnce(testContext(t), "key", &storage.ObjState{Rev: 1}, obj, 0, &unstructured.Unstructured{}, false)
	require.True(t, storage.IsConflict(err), "%v", err)
	require.Equal(t, 1, client.updates)
}

func TestDeleteOnceUsesCurrentManagerChecks(t *testing.T) {
	s, client, obj := transactionFixture(t)
	obj.SetAnnotations(map[string]string{"grafana.app/managedBy": "repo", "grafana.app/managerId": "test-repo"})
	raw, err := obj.MarshalJSON()
	require.NoError(t, err)
	client.value = raw
	err = s.DeleteOnce(testContext(t), "key", &storage.ObjState{Rev: 1, Obj: &unstructured.Unstructured{}}, &unstructured.Unstructured{})
	require.ErrorIs(t, err, errResourceIsManagedInRepository)
	require.Zero(t, client.deletes)
}

func TestSingleAttemptConflictErrorShapes(t *testing.T) {
	for name, conflict := range map[string]error{
		"bare aborted":   status.Error(codes.Aborted, "conflict"),
		"reason only":    grpcErrorWithResult(codes.Aborted, &resourcepb.ErrorResult{Reason: "Conflict", Message: "conflict"}),
		"HTTP details":   grpcErrorWithResult(codes.Aborted, &resourcepb.ErrorResult{Code: 409, Message: "conflict"}),
		"already exists": grpcErrorWithResult(codes.AlreadyExists, &resourcepb.ErrorResult{Reason: "AlreadyExists", Message: "exists"}),
	} {
		t.Run(name, func(t *testing.T) {
			s, client, obj := transactionFixture(t)
			obj.SetLabels(map[string]string{"changed": "true"})
			client.writeError = conflict
			client.conflictRevision = 2
			_, err := s.UpdateOnce(testContext(t), "key", &storage.ObjState{Rev: 1}, obj, 0, &unstructured.Unstructured{}, false)
			require.True(t, storage.IsConflict(err), "%v", err)
			require.Equal(t, 1, client.updates)
		})
	}
}
