package apistore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/snowflake"
	authlib "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"google.golang.org/grpc"
	grpccodes "google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/conversion"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/storage"

	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/storage/unified/apistore/versionpolicy"
	"github.com/grafana/grafana/pkg/storage/unified/resourceclient"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

func TestPrepareObjectForStorage(t *testing.T) {
	node, err := snowflake.NewNode(rand.Int64N(1024))
	require.NoError(t, err)
	s := &Storage{
		gr:         dashv1.DashboardResourceInfo.GroupResource(),
		serializer: &jsonSerializer{},
		snowflake:  node,
		store:      storedFolderStore(t, nil),
		opts: StorageOptions{
			GVK:                 dashv1.DashboardResourceInfo.GroupVersionKind(),
			EnableFolderSupport: true,
			MaximumNameLength:   100,
		},
	}

	ctx := authlib.WithAuthInfo(t.Context(),
		&identity.StaticRequester{UserID: 1, UserUID: "user-uid", Type: authlib.TypeUser},
	)

	t.Run("Error getting auth info from context", func(t *testing.T) {
		_, err := s.prepareObjectForStorage(t.Context(), nil)
		require.Error(t, err)
		require.True(t, apierrors.IsUnauthorized(err))
		require.Contains(t, err.Error(), "missing auth info")
	})

	t.Run("Error on missing name", func(t *testing.T) {
		dashboard := &dashv1.Dashboard{}
		_, err := s.prepareObjectForStorage(ctx, dashboard)
		require.Error(t, err)
		require.ErrorContains(t, err, "missing name")
	})

	t.Run("name is too long", func(t *testing.T) {
		dashboard := &dashv1.Dashboard{}
		dashboard.Name = strings.Repeat("a", 120)
		_, err := s.prepareObjectForStorage(ctx, dashboard)
		require.Error(t, err)
		require.ErrorContains(t, err, "name exceeds maximum length")
	})

	t.Run("Error on non-empty resource version", func(t *testing.T) {
		dashboard := dashv1.Dashboard{}
		dashboard.Name = "test-name"
		dashboard.ResourceVersion = "123"
		_, err := s.prepareObjectForStorage(ctx, dashboard.DeepCopyObject())
		require.Error(t, err)
		require.Equal(t, storage.ErrResourceVersionSetOnCreate, err)
	})

	t.Run("Generate UID and leave deprecated ID empty, if not required", func(t *testing.T) {
		dashboard := dashv1.Dashboard{}
		dashboard.Name = "test-name"

		v, err := s.prepareObjectForStorage(ctx, dashboard.DeepCopyObject())
		require.NoError(t, err)

		newObject, err := s.serializer.Decode(ctx, v.raw, &dashv1.Dashboard{})
		require.NoError(t, err)
		obj, err := utils.MetaAccessor(newObject)
		require.NoError(t, err)
		require.NotEmpty(t, obj.GetUID(), "")
		require.Empty(t, obj.GetDeprecatedInternalID()) // nolint:staticcheck
		require.Empty(t, obj.GetGenerateName())
		require.Empty(t, obj.GetResourceVersion())
		require.Empty(t, obj.GetSelfLink())
		require.Equal(t, "user:user-uid", obj.GetUpdatedBy())
		require.Equal(t, obj.GetCreatedBy(), "user:user-uid")
		updatedTS, err := obj.GetUpdatedTimestamp()
		require.NoError(t, err)
		require.Empty(t, updatedTS)
	})

	t.Run("Should keep manager info", func(t *testing.T) {
		ctx, _, err := identity.WithProvisioningIdentity(ctx, "default")
		require.NoError(t, err)

		dashboard := dashv1.Dashboard{}
		dashboard.Name = "test-name"
		obj := dashboard.DeepCopyObject()
		meta, err := utils.MetaAccessor(obj)
		require.NoError(t, err)
		now := time.Now()
		meta.SetManagerProperties(utils.ManagerProperties{
			Kind:     utils.ManagerKindRepo,
			Identity: "test-repo",
		})
		meta.SetSourceProperties(utils.SourceProperties{
			Path:            "test/path",
			Checksum:        "hash",
			TimestampMillis: now.UnixMilli(),
		})

		v, err := s.prepareObjectForStorage(ctx, obj)
		require.NoError(t, err)

		newObject, err := s.serializer.Decode(ctx, v.raw, &dashv1.Dashboard{})
		require.NoError(t, err)
		meta, err = utils.MetaAccessor(newObject)
		require.NoError(t, err)

		m, ok := meta.GetManagerProperties()
		require.True(t, ok)
		s, ok := meta.GetSourceProperties()
		require.True(t, ok)

		require.Equal(t, m.Identity, "test-repo")
		require.Equal(t, s.Checksum, "hash")
		require.Equal(t, s.Path, "test/path")
		require.Equal(t, s.TimestampMillis, now.UnixMilli())
	})

	t.Run("Update should manage incrementing generation and metadata", func(t *testing.T) {
		dashboard := dashv1.Dashboard{}
		dashboard.Name = "test-name"
		obj := dashboard.DeepCopyObject()
		meta, err := utils.MetaAccessor(obj)
		meta.SetFolder("aaa")
		require.NoError(t, err)

		v, err := s.prepareObjectForStorage(ctx, obj)
		require.NoError(t, err)

		insertedObject, err := s.serializer.Decode(ctx, v.raw, &dashv1.Dashboard{})
		require.NoError(t, err)
		meta, err = utils.MetaAccessor(insertedObject)
		require.NoError(t, err)
		require.Equal(t, int64(1), meta.GetGeneration())
		require.Equal(t, "user:user-uid", meta.GetCreatedBy())
		require.Equal(t, "user:user-uid", meta.GetUpdatedBy())
		ts, err := meta.GetUpdatedTimestamp()
		require.NoError(t, err)
		require.Nil(t, ts)

		// Change the user... and only update metadata
		updateCtx := authlib.WithAuthInfo(t.Context(),
			&identity.StaticRequester{UserID: 1, UserUID: "user2", Type: authlib.TypeUser},
		)

		// Change the status... but generation is the same
		updatedObject := insertedObject.DeepCopyObject()
		meta, err = utils.MetaAccessor(updatedObject)
		require.NoError(t, err)
		err = meta.SetStatus(dashv1.DashboardStatus{
			Conversion: &dashv1.DashboardConversionStatus{
				Failed: true,
				Error:  new("test"),
			},
		})
		require.NoError(t, err)
		meta.SetGeneration(123) // will be removed

		// Update status without changing generation or update metadata
		_, err = s.prepareObjectForUpdate(updateCtx, updatedObject, insertedObject)
		require.NoError(t, err)
		require.Equal(t, "user:user-uid", meta.GetUpdatedBy())
		require.Equal(t, int64(1), meta.GetGeneration())

		// Change the folder -- the generation should increase and the updatedBy metadata
		dashboard2 := &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{
			Name: dashboard.Name,
		}} // TODO... deep copy, See: https://github.com/grafana/grafana/pull/102258
		meta2, err := utils.MetaAccessor(dashboard2)
		require.NoError(t, err)
		meta2.SetFolder("xyz") // will bump generation
		_, err = s.prepareObjectForUpdate(updateCtx, dashboard2, updatedObject)
		require.NoError(t, err)
		require.Equal(t, "user:user2", meta2.GetUpdatedBy())
		require.Equal(t, int64(2), meta2.GetGeneration())
	})

	t.Run("Update can not change the deprecated internal ID", func(t *testing.T) {
		// The previously stored object owns internal ID 50
		previous := &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{Name: "test-name"}}
		prevMeta, err := utils.MetaAccessor(previous)
		require.NoError(t, err)
		prevMeta.SetDeprecatedInternalID(50) // nolint:staticcheck

		assertStoredID := func(t *testing.T, updated *dashv1.Dashboard) {
			t.Helper()
			v, err := s.prepareObjectForUpdate(ctx, updated, previous)
			require.NoError(t, err)
			stored, err := s.serializer.Decode(ctx, v.raw, &dashv1.Dashboard{})
			require.NoError(t, err)
			storedMeta, err := utils.MetaAccessor(stored)
			require.NoError(t, err)
			// The update is ignored: the internal ID stays pinned to the previous value
			require.Equal(t, int64(50), storedMeta.GetDeprecatedInternalID()) // nolint:staticcheck
		}

		// Attempting to change it to a different value is ignored
		changed := &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{Name: "test-name"}}
		changedMeta, err := utils.MetaAccessor(changed)
		require.NoError(t, err)
		changedMeta.SetDeprecatedInternalID(999) // nolint:staticcheck
		assertStoredID(t, changed)

		// Attempting to clear it is also ignored
		cleared := &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{Name: "test-name"}}
		assertStoredID(t, cleared)
	})

	t.Run("Update should skip incrementing generation when content is unchanged", func(t *testing.T) {
		dashboard := dashv1.Dashboard{
			ObjectMeta: v1.ObjectMeta{
				Name:       "test",
				Generation: 123,
				Annotations: map[string]string{
					"A":                           "B",
					utils.AnnoKeyUpdatedTimestamp: "2025-12-17T01:01:00Z",
				},
				UID: "XXX",
			},
			Spec: v0alpha1.Unstructured{
				Object: map[string]any{
					"hello": "world",
				},
			},
		}
		dashboard.Name = "test-name"
		obj := dashboard.DeepCopyObject()
		tmp, err := utils.MetaAccessor(obj)
		tmp.SetGeneration(2)
		tmp.SetUpdatedTimestampMillis(12345)
		require.NoError(t, err)

		v, err := s.prepareObjectForUpdate(ctx, obj, &dashboard)
		require.NoError(t, err)
		require.False(t, v.hasChanged, "no changes")

		out := &unstructured.Unstructured{}
		err = json.Unmarshal(v.raw, out)
		require.NoError(t, err)

		require.Equal(t, int64(123), tmp.GetGeneration())
		require.Equal(t, "2025-12-17T01:01:00Z", tmp.GetAnnotation(utils.AnnoKeyUpdatedTimestamp))
	})

	s.opts.DeprecatedInternalID = DeprecatedID_Required
	searchIndex := &fakeSearchIndex{inUse: map[string]bool{"100": true}}
	s.opts.Index = searchIndex

	t.Run("Should generate internal id", func(t *testing.T) {
		dashboard := dashv1.Dashboard{}
		dashboard.Name = "test-name"

		v, err := s.prepareObjectForStorage(ctx, dashboard.DeepCopyObject())
		require.NoError(t, err)
		newObject, err := s.serializer.Decode(ctx, v.raw, &dashv1.Dashboard{})
		require.NoError(t, err)
		obj, err := utils.MetaAccessor(newObject)
		require.NoError(t, err)
		require.NotEmpty(t, obj.GetDeprecatedInternalID()) // nolint:staticcheck
		// must be less than the max number value in javascript to avoid precision loss
		require.LessOrEqual(t, obj.GetDeprecatedInternalID(), int64(9007199254740991)) // nolint:staticcheck
	})

	t.Run("Should use deprecated ID if given it", func(t *testing.T) {
		dashboard := dashv1.Dashboard{}
		dashboard.Name = "test-name"
		obj := dashboard.DeepCopyObject()
		meta, err := utils.MetaAccessor(obj)
		require.NoError(t, err)
		meta.SetDeprecatedInternalID(1) // nolint:staticcheck

		v, err := s.prepareObjectForStorage(ctx, obj)
		require.NoError(t, err)
		newObject, err := s.serializer.Decode(ctx, v.raw, &dashv1.Dashboard{})
		require.NoError(t, err)
		meta, err = utils.MetaAccessor(newObject)
		require.NoError(t, err)
		require.Equal(t, meta.GetDeprecatedInternalID(), int64(1)) // nolint:staticcheck
		require.Equal(t, resourcepb.ResourceSearchRequest_FIELD_VALUES, searchIndex.lastRequest.GetResultFormat())
		require.Equal(t, []string{"name"}, searchIndex.lastRequest.GetFields())
	})

	t.Run("Should fail if deprecated ID if already in use", func(t *testing.T) {
		dashboard := dashv1.Dashboard{}
		dashboard.Name = "test-name"
		obj := dashboard.DeepCopyObject()
		meta, err := utils.MetaAccessor(obj)
		require.NoError(t, err)
		meta.SetDeprecatedInternalID(100) // nolint:staticcheck

		_, err = s.prepareObjectForStorage(ctx, obj)
		require.True(t, apierrors.IsConflict(err))
	})

	t.Run("Should remove grant permissions annotation", func(t *testing.T) {
		dashboard := dashv1.Dashboard{}
		dashboard.Name = "test-name"
		obj := dashboard.DeepCopyObject()
		meta, err := utils.MetaAccessor(obj)
		require.NoError(t, err)
		meta.SetAnnotation(utils.AnnoKeyGrantPermissions, "default")

		v, err := s.prepareObjectForStorage(ctx, obj)
		require.NoError(t, err)
		newObject, err := s.serializer.Decode(ctx, v.raw, &dashv1.Dashboard{})
		require.NoError(t, err)
		meta, err = utils.MetaAccessor(newObject)
		require.NoError(t, err)
		require.Empty(t, meta.GetAnnotation(utils.AnnoKeyGrantPermissions))
		require.Equal(t, v.grantPermissions, "default")
	})

	t.Run("calculate generation", func(t *testing.T) {
		dash := &dashv1.Dashboard{
			ObjectMeta: v1.ObjectMeta{
				Name: "test",
			},
			Spec: dashv1.DashboardSpec{
				Object: map[string]interface{}{
					"hello": "world",
				},
			},
		}
		out := getPreparedObject(t, ctx, s, dash, nil)
		require.Equal(t, int64(1), out.GetGeneration())
		require.NotEmpty(t, out.GetAnnotation(utils.AnnoKeyCreatedBy))
		require.Equal(t, out.GetAnnotation(utils.AnnoKeyCreatedBy), out.GetAnnotation(utils.AnnoKeyUpdatedBy))
		require.Equal(t, "", out.GetAnnotation(utils.AnnoKeyUpdatedTimestamp))

		t.Run("increment when the spec changes", func(t *testing.T) {
			b := dash.DeepCopy()
			b.Spec.Object["x"] = "y"
			out = getPreparedObject(t, ctx, s, b, dash)
			require.Equal(t, int64(2), out.GetGeneration())
			require.NotEmpty(t, out.GetAnnotation(utils.AnnoKeyUpdatedBy))
			require.NotEmpty(t, out.GetAnnotation(utils.AnnoKeyUpdatedTimestamp))
		})

		t.Run("increment when the folder changes", func(t *testing.T) {
			b := dash.DeepCopy()
			b.Annotations = map[string]string{
				utils.AnnoKeyFolder: "abc",
			}
			out = getPreparedObject(t, ctx, s, b, dash)
			require.Equal(t, int64(2), out.GetGeneration())
		})

		t.Run("increment when deleted", func(t *testing.T) {
			now := v1.Now()
			b := dash.DeepCopy()
			b.DeletionTimestamp = &now
			out = getPreparedObject(t, ctx, s, b, dash)
			require.Equal(t, int64(2), out.GetGeneration())
		})

		t.Run("keep when status, labels, or annotations change", func(t *testing.T) {
			b := dash.DeepCopy()
			b.Annotations = map[string]string{
				"x": "hello",
			}
			b.Labels = map[string]string{
				"a": "b",
			}
			b.Status = dashv1.DashboardStatus{
				Conversion: &dashv1.DashboardConversionStatus{
					Failed: true,
				},
			}
			out = getPreparedObject(t, ctx, s, b, dash)
			require.Equal(t, int64(1), out.GetGeneration()) // still 1
		})
	})

	t.Run("should fail invalid input", func(t *testing.T) {
		_, err := s.prepareObjectForStorage(t.Context(), &dashv1.Dashboard{})
		require.Error(t, err)
		require.Contains(t, err.Error(), "missing auth info")

		_, err = s.prepareObjectForUpdate(t.Context(), &dashv1.Dashboard{}, &dashv1.Dashboard{})
		require.Error(t, err)
		require.Contains(t, err.Error(), "missing auth info")

		_, err = s.prepareObjectForStorage(ctx, &dashv1.Dashboard{})
		require.Error(t, err)
		require.Contains(t, err.Error(), "missing name")

		_, err = s.prepareObjectForUpdate(ctx, &dashv1.Dashboard{}, &dashv1.Dashboard{})
		require.Error(t, err)
		require.True(t, apierrors.IsBadRequest(err))
		require.Contains(t, err.Error(), "updated object must have a name")

		_, err = s.prepareObjectForUpdate(ctx, &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{
			Name: "test-name",
		}}, &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{
			Name: "not-the-same-name",
		}})
		require.Error(t, err)
		require.True(t, apierrors.IsBadRequest(err))
		require.Contains(t, err.Error(), "name mismatch between")

		_, err = s.prepareObjectForStorage(ctx, &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{
			Name:            "test-name",
			ResourceVersion: "123", // RV must not be set
		}})
		require.Error(t, err)
		require.Equal(t, storage.ErrResourceVersionSetOnCreate, err)
	})
}

func TestPrepareObjectForUpdateNamespace(t *testing.T) {
	s := &Storage{serializer: &jsonSerializer{}, opts: StorageOptions{GVK: dashv1.DashboardResourceInfo.GroupVersionKind()}}
	for _, namespace := range []string{"", "default", "other"} {
		t.Run(fmt.Sprintf("submitted namespace %q", namespace), func(t *testing.T) {
			ctx := request.WithNamespace(testContext(t), "default")
			previous := &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{
				Name: "test", Namespace: "default", UID: "original-uid", Generation: 5,
			}}
			updated := previous.DeepCopy()
			updated.Namespace = namespace
			result, err := s.prepareObjectForUpdate(ctx, updated, previous)
			require.NoError(t, err)
			require.False(t, result.hasChanged)
			stored := &dashv1.Dashboard{}
			require.NoError(t, json.Unmarshal(result.raw, stored))
			require.Equal(t, "default", stored.Namespace)
			require.Equal(t, int64(5), stored.Generation)
			require.Equal(t, "default", previous.Namespace)
		})
	}
}

func TestPrepareObjectMetadataIdentity(t *testing.T) {
	s := &Storage{serializer: &jsonSerializer{}, opts: StorageOptions{GVK: dashv1.DashboardResourceInfo.GroupVersionKind()}}
	ctx := authlib.WithAuthInfo(t.Context(), &identity.StaticRequester{UserID: 1, UserUID: "caller", Type: authlib.TypeUser})
	for _, tt := range []struct {
		name, originalUID, wantUID string
	}{
		{name: "original identity", originalUID: "user:original", wantUID: "user:original"},
		{name: "empty identity falls back to caller", wantUID: "user:caller"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := identity.WithOriginalIdentityUID(ctx, tt.originalUID)
			dashboard := &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{Name: "test"}}
			created := getPreparedObject(t, ctx, s, dashboard, nil)
			require.Equal(t, tt.wantUID, created.GetCreatedBy())
			require.Equal(t, tt.wantUID, created.GetUpdatedBy())

			previous := dashboard.DeepCopy()
			previous.Annotations[utils.AnnoKeyCreatedBy] = "user:creator"
			previous.Annotations[utils.AnnoKeyUpdatedBy] = "user:previous-editor"
			updated := previous.DeepCopy()
			updated.Spec = v0alpha1.Unstructured{Object: map[string]any{"title": "changed"}}
			stored := getPreparedObject(t, ctx, s, updated, previous)
			require.Equal(t, "user:creator", stored.GetCreatedBy())
			require.Equal(t, tt.wantUID, stored.GetUpdatedBy())
			require.Equal(t, previous.Generation+1, stored.GetGeneration())

			unchanged := getPreparedObject(t, ctx, s, previous.DeepCopy(), previous)
			require.Equal(t, "user:previous-editor", unchanged.GetUpdatedBy())
			require.Equal(t, previous.Generation, unchanged.GetGeneration())
		})
	}
}

func TestPrepareRejectsObjectsWithoutMetadata(t *testing.T) {
	s := &Storage{}
	ctx := testContext(t)
	valid := &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{Name: "test"}}
	t.Run("create", func(t *testing.T) {
		result, err := s.prepareObjectForStorage(ctx, &runtime.Unknown{})
		require.Error(t, err)
		require.Empty(t, result.raw)
	})
	t.Run("update", func(t *testing.T) {
		result, err := s.prepareObjectForUpdate(ctx, &runtime.Unknown{}, valid)
		require.Error(t, err)
		require.Empty(t, result.raw)
	})
	t.Run("previous object", func(t *testing.T) {
		result, err := s.prepareObjectForUpdate(ctx, valid, &runtime.Unknown{})
		require.Error(t, err)
		require.Empty(t, result.raw)
	})
}

func getPreparedObject(t *testing.T, ctx context.Context, s *Storage, obj runtime.Object, old runtime.Object) utils.GrafanaMetaAccessor {
	t.Helper()

	var v objectForStorage
	var err error

	if old == nil {
		v, err = s.prepareObjectForStorage(ctx, obj)
	} else {
		v, err = s.prepareObjectForUpdate(ctx, obj, old)
	}
	require.NoError(t, err)

	out := &unstructured.Unstructured{}
	err = out.UnmarshalJSON(v.raw)
	require.NoError(t, err)

	meta, err := utils.MetaAccessor(out)
	require.NoError(t, err)
	return meta
}

type folderReadStore struct {
	resourceclient.ResourceClient
	read func(ctx context.Context, req *resourcepb.ReadRequest) (*resourcepb.ReadResponse, error)
}

func (c *folderReadStore) Read(ctx context.Context, req *resourcepb.ReadRequest, _ ...grpc.CallOption) (*resourcepb.ReadResponse, error) {
	return c.read(ctx, req)
}

// storedFolderStore serves every read with one stored folder, managed by mgr when it is set.
func storedFolderStore(t *testing.T, mgr *utils.ManagerProperties) *folderReadStore {
	t.Helper()
	folder := &folders.Folder{ObjectMeta: v1.ObjectMeta{Name: "some-folder", Namespace: "default"}}
	folder.SetGroupVersionKind(folders.FolderResourceInfo.GroupVersionKind())
	if mgr != nil {
		meta, err := utils.MetaAccessor(folder)
		require.NoError(t, err)
		meta.SetManagerProperties(*mgr)
	}
	value, err := json.Marshal(folder)
	require.NoError(t, err)
	return &folderReadStore{read: func(context.Context, *resourcepb.ReadRequest) (*resourcepb.ReadResponse, error) {
		return &resourcepb.ReadResponse{Value: value, ResourceVersion: 1}, nil
	}}
}

func failingFolderStore(err error) *folderReadStore {
	return &folderReadStore{read: func(context.Context, *resourcepb.ReadRequest) (*resourcepb.ReadResponse, error) {
		return nil, err
	}}
}

func TestEnsureRepoManagedByParentFolder(t *testing.T) {
	makeDashboard := func(t *testing.T, folder string, mgr *utils.ManagerProperties) utils.GrafanaMetaAccessor {
		t.Helper()
		obj := &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{Name: "test-dash", Namespace: "default"}}
		acc, err := utils.MetaAccessor(obj)
		require.NoError(t, err)
		if folder != "" {
			acc.SetFolder(folder)
		}
		if mgr != nil {
			acc.SetManagerProperties(*mgr)
		}
		return acc
	}

	t.Run("skips when folder support is disabled", func(t *testing.T) {
		s := &Storage{opts: StorageOptions{EnableFolderSupport: false}}
		obj := makeDashboard(t, "some-folder", nil)
		require.NoError(t, s.ensureRepoManagedByParentFolder(t.Context(), obj))
	})

	t.Run("skips when folder annotation is empty", func(t *testing.T) {
		s := &Storage{opts: StorageOptions{EnableFolderSupport: true}}
		obj := makeDashboard(t, "", nil)
		require.NoError(t, s.ensureRepoManagedByParentFolder(t.Context(), obj))
	})

	t.Run("reads the parent folder from storage as the caller and refuses an unmanaged resource in a repo-managed folder", func(t *testing.T) {
		store := storedFolderStore(t, &utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "my-repo"})
		serve := store.read
		var gotKey *resourcepb.ResourceKey
		store.read = func(ctx context.Context, req *resourcepb.ReadRequest) (*resourcepb.ReadResponse, error) {
			gotKey = req.GetKey()
			require.False(t, identity.IsServiceIdentity(ctx), "the folder should be read as the caller")
			caller, ok := authlib.AuthInfoFrom(ctx)
			require.True(t, ok)
			require.Equal(t, authlib.TypeUser, caller.GetIdentityType())
			require.Equal(t, "u1", caller.GetIdentifier())
			return serve(ctx, req)
		}
		s := &Storage{opts: StorageOptions{EnableFolderSupport: true}, store: store}
		ctx := authlib.WithAuthInfo(t.Context(),
			&identity.StaticRequester{UserID: 1, UserUID: "u1", Type: authlib.TypeUser, Namespace: "default"},
		)

		err := s.ensureRepoManagedByParentFolder(ctx, makeDashboard(t, "some-folder", nil))
		require.True(t, apierrors.IsForbidden(err), "want a forbidden error, got %v", err)
		require.ErrorContains(t, err, "folder is managed by repo:my-repo, but the resource is not managed")
		require.NotNil(t, gotKey, "the parent folder should be read from storage")
		require.Equal(t, folders.GROUP, gotKey.Group)
		require.Equal(t, folders.FolderResourceInfo.GroupResource().Resource, gotKey.Resource)
		require.Equal(t, "default", gotKey.Namespace)
		require.Equal(t, "some-folder", gotKey.Name)
	})

	t.Run("accepts a resource managed by the folder's repository", func(t *testing.T) {
		s := &Storage{
			opts:  StorageOptions{EnableFolderSupport: true},
			store: storedFolderStore(t, &utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "my-repo"}),
		}
		obj := makeDashboard(t, "some-folder", &utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "my-repo"})
		require.NoError(t, s.ensureRepoManagedByParentFolder(t.Context(), obj))
	})

	t.Run("returns a failed folder read with the status the API server sends", func(t *testing.T) {
		withErrorResult := func(code grpccodes.Code, res *resourcepb.ErrorResult) error {
			st, err := grpcstatus.New(code, res.Message).WithDetails(res)
			require.NoError(t, err)
			return st.Err()
		}
		for _, tc := range []struct {
			name        string
			rsp         *resourcepb.ReadResponse
			err         error
			wantCode    int32
			wantMessage string
		}{
			{
				name:        "gRPC detail: not found",
				err:         withErrorResult(grpccodes.NotFound, &resourcepb.ErrorResult{Code: http.StatusNotFound, Message: "folder not found"}),
				wantCode:    http.StatusNotFound,
				wantMessage: "folder not found",
			},
			{
				name:        "gRPC detail: not found without a message",
				err:         withErrorResult(grpccodes.NotFound, &resourcepb.ErrorResult{Code: http.StatusNotFound}),
				wantCode:    http.StatusNotFound,
				wantMessage: "failed to read folder some-folder",
			},
			{
				name:        "gRPC detail: forbidden",
				err:         withErrorResult(grpccodes.PermissionDenied, &resourcepb.ErrorResult{Code: http.StatusForbidden, Message: "not allowed to read folders"}),
				wantCode:    http.StatusForbidden,
				wantMessage: "not allowed to read folders",
			},
			{
				name:        "gRPC error: not found",
				err:         grpcstatus.Error(grpccodes.NotFound, "folder not found"),
				wantCode:    http.StatusNotFound,
				wantMessage: "folder not found",
			},
			{
				name:        "gRPC error: permission denied",
				err:         grpcstatus.Error(grpccodes.PermissionDenied, "not allowed to read folders"),
				wantCode:    http.StatusForbidden,
				wantMessage: "not allowed to read folders",
			},
			{
				name:        "gRPC error: unavailable",
				err:         grpcstatus.Error(grpccodes.Unavailable, "connection refused"),
				wantCode:    http.StatusServiceUnavailable,
				wantMessage: http.StatusText(http.StatusServiceUnavailable),
			},
			{
				name:        "transport error without a status",
				err:         errors.New("storage unavailable"),
				wantCode:    http.StatusInternalServerError,
				wantMessage: "storage unavailable",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				s := &Storage{
					opts: StorageOptions{EnableFolderSupport: true},
					store: &folderReadStore{read: func(context.Context, *resourcepb.ReadRequest) (*resourcepb.ReadResponse, error) {
						return tc.rsp, tc.err
					}},
				}
				err := s.ensureRepoManagedByParentFolder(t.Context(), makeDashboard(t, "some-folder", nil))
				require.Error(t, err)
				status := v1.Status{Code: http.StatusInternalServerError, Message: err.Error()}
				if apiStatus, ok := err.(apierrors.APIStatus); ok { //nolint:errorlint // the API server reads the status without unwrapping
					status = apiStatus.Status()
				}
				require.Equal(t, tc.wantCode, status.Code)
				require.True(t, strings.HasPrefix(status.Message, "failed to read folder some-folder"), status.Message)
				require.Contains(t, status.Message, tc.wantMessage)
			})
		}
	})

	t.Run("invalid folder responses fail closed", func(t *testing.T) {
		for _, rsp := range []*resourcepb.ReadResponse{nil, {}, {Value: []byte(`invalid JSON`)}} {
			s := &Storage{
				opts: StorageOptions{EnableFolderSupport: true},
				store: &folderReadStore{read: func(context.Context, *resourcepb.ReadRequest) (*resourcepb.ReadResponse, error) {
					return rsp, nil
				}},
			}
			err := s.ensureRepoManagedByParentFolder(t.Context(), makeDashboard(t, "some-folder", nil))
			require.ErrorContains(t, err, "failed to decode folder some-folder")
		}
	})

	t.Run("preserves folder error details", func(t *testing.T) {
		st, err := grpcstatus.New(grpccodes.InvalidArgument, "invalid folder").WithDetails(&resourcepb.ErrorResult{
			Code: http.StatusUnprocessableEntity, Reason: string(v1.StatusReasonInvalid), Message: "invalid folder",
			Details: &resourcepb.ErrorDetails{Group: folders.GROUP, Kind: "Folder", Name: "some-folder",
				Causes: []*resourcepb.ErrorCause{{Reason: string(v1.CauseTypeFieldValueInvalid), Field: "metadata.name", Message: "invalid name"}}},
		})
		require.NoError(t, err)
		s := &Storage{
			opts: StorageOptions{EnableFolderSupport: true},
			store: &folderReadStore{read: func(context.Context, *resourcepb.ReadRequest) (*resourcepb.ReadResponse, error) {
				return nil, st.Err()
			}},
		}
		err = s.ensureRepoManagedByParentFolder(t.Context(), makeDashboard(t, "some-folder", nil))
		require.Error(t, err)
		apiStatus, ok := err.(apierrors.APIStatus) //nolint:errorlint // the API server requires an unwrapped APIStatus
		require.True(t, ok)
		got := apiStatus.Status()
		require.Equal(t, int32(http.StatusUnprocessableEntity), got.Code)
		require.Equal(t, v1.StatusReasonInvalid, got.Reason)
		require.Equal(t, &v1.StatusDetails{Group: folders.GROUP, Kind: "Folder", Name: "some-folder",
			Causes: []v1.StatusCause{{Type: v1.CauseTypeFieldValueInvalid, Field: "metadata.name", Message: "invalid name"}}}, got.Details)
	})

	t.Run("create: dashboard in an unmanaged folder works", func(t *testing.T) {
		node, err := snowflake.NewNode(rand.Int64N(1024))
		require.NoError(t, err)

		s := &Storage{
			gr:         dashv1.DashboardResourceInfo.GroupResource(),
			serializer: &jsonSerializer{},
			snowflake:  node,
			store:      storedFolderStore(t, nil),
			opts: StorageOptions{
				GVK:                 dashv1.DashboardResourceInfo.GroupVersionKind(),
				EnableFolderSupport: true,
			},
		}

		ctx := authlib.WithAuthInfo(t.Context(),
			&identity.StaticRequester{UserID: 1, UserUID: "u1", Type: authlib.TypeUser},
		)

		dash := &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{Name: "dash-in-folder"}}
		meta, err := utils.MetaAccessor(dash)
		require.NoError(t, err)
		meta.SetFolder("my-folder")

		_, err = s.prepareObjectForStorage(ctx, dash)
		require.NoError(t, err, "create should succeed in an unmanaged folder")
	})

	t.Run("create: fails when folder read fails", func(t *testing.T) {
		node, err := snowflake.NewNode(rand.Int64N(1024))
		require.NoError(t, err)

		s := &Storage{
			gr:         dashv1.DashboardResourceInfo.GroupResource(),
			serializer: &jsonSerializer{},
			snowflake:  node,
			store:      failingFolderStore(errors.New("no config")),
			opts: StorageOptions{
				GVK:                 dashv1.DashboardResourceInfo.GroupVersionKind(),
				EnableFolderSupport: true,
			},
		}

		ctx := authlib.WithAuthInfo(t.Context(),
			&identity.StaticRequester{UserID: 1, UserUID: "u1", Type: authlib.TypeUser},
		)

		dash := &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{Name: "dash-in-folder"}}
		meta, err := utils.MetaAccessor(dash)
		require.NoError(t, err)
		meta.SetFolder("my-folder")

		_, err = s.prepareObjectForStorage(ctx, dash)
		require.Error(t, err)
		require.ErrorContains(t, err, "no config")
	})

	t.Run("update: manager removal in same folder triggers check", func(t *testing.T) {
		node, err := snowflake.NewNode(rand.Int64N(1024))
		require.NoError(t, err)

		s := &Storage{
			gr:         dashv1.DashboardResourceInfo.GroupResource(),
			serializer: &jsonSerializer{},
			snowflake:  node,
			store:      failingFolderStore(errors.New("no config")),
			opts: StorageOptions{
				GVK:                 dashv1.DashboardResourceInfo.GroupVersionKind(),
				EnableFolderSupport: true,
			},
		}

		ctx := authlib.WithAuthInfo(t.Context(),
			&identity.StaticRequester{UserID: 1, UserUID: "u1", Type: authlib.TypeUser},
		)

		oldDash := &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{
			Name: "dash",
			Annotations: map[string]string{
				utils.AnnoKeyManagerKind:     string(utils.ManagerKindKubectl),
				utils.AnnoKeyManagerIdentity: "my-kubectl",
			},
		}}
		oldMeta, err := utils.MetaAccessor(oldDash)
		require.NoError(t, err)
		oldMeta.SetFolder("same-folder")

		newDash := oldDash.DeepCopy()
		newMeta, err := utils.MetaAccessor(newDash)
		require.NoError(t, err)
		newMeta.SetAnnotation(utils.AnnoKeyManagerKind, "")
		newMeta.SetAnnotation(utils.AnnoKeyManagerIdentity, "")

		_, err = s.prepareObjectForUpdate(ctx, newDash, oldDash)
		require.Error(t, err, "manager removal in managed folder should be blocked")
		require.ErrorContains(t, err, "no config")
	})

	t.Run("update: manager addition in same folder triggers check", func(t *testing.T) {
		node, err := snowflake.NewNode(rand.Int64N(1024))
		require.NoError(t, err)

		s := &Storage{
			gr:         dashv1.DashboardResourceInfo.GroupResource(),
			serializer: &jsonSerializer{},
			snowflake:  node,
			store:      failingFolderStore(errors.New("no config")),
			opts: StorageOptions{
				GVK:                 dashv1.DashboardResourceInfo.GroupVersionKind(),
				EnableFolderSupport: true,
			},
		}

		ctx := authlib.WithAuthInfo(t.Context(),
			&identity.StaticRequester{UserID: 1, UserUID: "u1", Type: authlib.TypeUser},
		)

		oldDash := &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{Name: "dash"}}
		oldMeta, err := utils.MetaAccessor(oldDash)
		require.NoError(t, err)
		oldMeta.SetFolder("same-folder")

		newDash := oldDash.DeepCopy()
		newMeta, err := utils.MetaAccessor(newDash)
		require.NoError(t, err)
		newMeta.SetAnnotation(utils.AnnoKeyManagerKind, string(utils.ManagerKindKubectl))
		newMeta.SetAnnotation(utils.AnnoKeyManagerIdentity, "my-kubectl")

		_, err = s.prepareObjectForUpdate(ctx, newDash, oldDash)
		require.Error(t, err, "manager addition in same folder should trigger folder check")
		require.ErrorContains(t, err, "no config")
	})

	t.Run("update: no manager change in same folder skips check", func(t *testing.T) {
		node, err := snowflake.NewNode(rand.Int64N(1024))
		require.NoError(t, err)

		s := &Storage{
			gr:         dashv1.DashboardResourceInfo.GroupResource(),
			serializer: &jsonSerializer{},
			snowflake:  node,
			opts: StorageOptions{
				GVK:                 dashv1.DashboardResourceInfo.GroupVersionKind(),
				EnableFolderSupport: true,
			},
		}

		ctx := authlib.WithAuthInfo(t.Context(),
			&identity.StaticRequester{UserID: 1, UserUID: "u1", Type: authlib.TypeUser},
		)

		oldDash := &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{Name: "dash"}}
		oldMeta, err := utils.MetaAccessor(oldDash)
		require.NoError(t, err)
		oldMeta.SetFolder("same-folder")

		newDash := oldDash.DeepCopy()

		_, err = s.prepareObjectForUpdate(ctx, newDash, oldDash)
		require.NoError(t, err, "same manager and folder should not trigger folder check")
	})

	t.Run("update: folder change fails when folder read fails", func(t *testing.T) {
		node, err := snowflake.NewNode(rand.Int64N(1024))
		require.NoError(t, err)

		s := &Storage{
			gr:         dashv1.DashboardResourceInfo.GroupResource(),
			serializer: &jsonSerializer{},
			snowflake:  node,
			store:      failingFolderStore(errors.New("no config")),
			opts: StorageOptions{
				GVK:                 dashv1.DashboardResourceInfo.GroupVersionKind(),
				EnableFolderSupport: true,
			},
		}

		ctx := authlib.WithAuthInfo(t.Context(),
			&identity.StaticRequester{UserID: 1, UserUID: "u1", Type: authlib.TypeUser},
		)

		oldDash := &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{Name: "dash"}}
		oldMeta, err := utils.MetaAccessor(oldDash)
		require.NoError(t, err)
		oldMeta.SetFolder("folder-a")

		newDash := oldDash.DeepCopy()
		newMeta, err := utils.MetaAccessor(newDash)
		require.NoError(t, err)
		newMeta.SetFolder("folder-b")

		_, err = s.prepareObjectForUpdate(ctx, newDash, oldDash)
		require.Error(t, err)
		require.ErrorContains(t, err, "no config")
	})

	t.Run("create: unmanaged dashboard in a repo-managed folder is refused", func(t *testing.T) {
		node, err := snowflake.NewNode(rand.Int64N(1024))
		require.NoError(t, err)

		s := &Storage{
			gr:         dashv1.DashboardResourceInfo.GroupResource(),
			serializer: &jsonSerializer{},
			snowflake:  node,
			store:      storedFolderStore(t, &utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "my-repo"}),
			opts: StorageOptions{
				GVK:                 dashv1.DashboardResourceInfo.GroupVersionKind(),
				EnableFolderSupport: true,
			},
		}

		ctx := authlib.WithAuthInfo(t.Context(),
			&identity.StaticRequester{UserID: 1, UserUID: "u1", Type: authlib.TypeUser},
		)

		dash := &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{Name: "dash-in-folder"}}
		meta, err := utils.MetaAccessor(dash)
		require.NoError(t, err)
		meta.SetFolder("my-folder")

		_, err = s.prepareObjectForStorage(ctx, dash)
		require.True(t, apierrors.IsForbidden(err), "want a forbidden error, got %v", err)
		require.ErrorContains(t, err, "folder is managed by repo:my-repo")
	})

	t.Run("update: moving an unmanaged dashboard into a repo-managed folder is refused", func(t *testing.T) {
		node, err := snowflake.NewNode(rand.Int64N(1024))
		require.NoError(t, err)

		s := &Storage{
			gr:         dashv1.DashboardResourceInfo.GroupResource(),
			serializer: &jsonSerializer{},
			snowflake:  node,
			store:      storedFolderStore(t, &utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "my-repo"}),
			opts: StorageOptions{
				GVK:                 dashv1.DashboardResourceInfo.GroupVersionKind(),
				EnableFolderSupport: true,
			},
		}

		ctx := authlib.WithAuthInfo(t.Context(),
			&identity.StaticRequester{UserID: 1, UserUID: "u1", Type: authlib.TypeUser},
		)

		oldDash := &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{Name: "dash"}}
		oldMeta, err := utils.MetaAccessor(oldDash)
		require.NoError(t, err)
		oldMeta.SetFolder("folder-a")

		newDash := oldDash.DeepCopy()
		newMeta, err := utils.MetaAccessor(newDash)
		require.NoError(t, err)
		newMeta.SetFolder("folder-b")

		_, err = s.prepareObjectForUpdate(ctx, newDash, oldDash)
		require.True(t, apierrors.IsForbidden(err), "want a forbidden error, got %v", err)
		require.ErrorContains(t, err, "folder is managed by repo:my-repo")
	})

	t.Run("skips when folder annotation is 'general' (canonical root)", func(t *testing.T) {
		s := &Storage{
			opts: StorageOptions{EnableFolderSupport: true},
			store: &folderReadStore{read: func(context.Context, *resourcepb.ReadRequest) (*resourcepb.ReadResponse, error) {
				t.Fatal("storage should not be read for the root folder")
				return nil, nil
			}},
		}
		obj := makeDashboard(t, "general", nil)
		require.NoError(t, s.ensureRepoManagedByParentFolder(t.Context(), obj))
	})
}

func TestVerifyFolder(t *testing.T) {
	makeDash := func(t *testing.T, parent string) utils.GrafanaMetaAccessor {
		t.Helper()
		dash := &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{Name: "d1", Namespace: "default"}}
		dash.SetGroupVersionKind(dashv1.DashboardResourceInfo.GroupVersionKind())
		acc, err := utils.MetaAccessor(dash)
		require.NoError(t, err)
		if parent != "" {
			acc.SetFolder(parent)
		}
		return acc
	}

	for _, tt := range []struct {
		name          string
		enableSupport bool
		requireFolder bool
		folder        string
		cause         v1.CauseType
		message       string
	}{
		{name: "optional folder accepts root", enableSupport: true, folder: "general"},
		{name: "required folder accepts non-root", enableSupport: true, requireFolder: true, folder: "my-folder"},
		{name: "required folder rejects missing annotation", enableSupport: true, requireFolder: true,
			cause: v1.CauseTypeFieldValueRequired, message: "folder is required"},
		{name: "required folder rejects root", enableSupport: true, requireFolder: true, folder: "general",
			cause: v1.CauseTypeForbidden, message: "cannot be created in the root folder"},
		{name: "disabled support rejects root", folder: "general",
			cause: v1.CauseTypeForbidden, message: "folders are not supported"},
		{name: "disabled support takes precedence over required folder", requireFolder: true},
		{name: "disabled support rejects a required folder", requireFolder: true, folder: "my-folder",
			cause: v1.CauseTypeForbidden, message: "folders are not supported"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := &Storage{
				gr:   dashv1.DashboardResourceInfo.GroupResource(),
				opts: StorageOptions{EnableFolderSupport: tt.enableSupport, RequireFolder: tt.requireFolder},
			}
			obj := makeDash(t, tt.folder)
			err := s.verifyFolder(obj)
			require.Equal(t, tt.folder, obj.GetFolder())
			if tt.cause == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.True(t, apierrors.IsInvalid(err))
			var status *apierrors.StatusError
			require.ErrorAs(t, err, &status)
			require.Equal(t, int32(http.StatusUnprocessableEntity), status.ErrStatus.Code)
			details := status.ErrStatus.Details
			require.NotNil(t, details)
			require.Equal(t, obj.GetName(), details.Name)
			require.Equal(t, obj.GetGroupVersionKind().Group, details.Group)
			require.Equal(t, obj.GetGroupVersionKind().Kind, details.Kind)
			require.Len(t, details.Causes, 1)
			require.Equal(t, tt.cause, details.Causes[0].Type)
			require.Equal(t, "metadata.annotations[grafana.app/folder]", details.Causes[0].Field)
			require.Contains(t, details.Causes[0].Message, tt.message)
			require.Contains(t, details.Causes[0].Message, s.gr.String())
		})
	}

	t.Run("support enabled, empty folder passes", func(t *testing.T) {
		s := &Storage{
			gr:   dashv1.DashboardResourceInfo.GroupResource(),
			opts: StorageOptions{EnableFolderSupport: true},
		}
		obj := makeDash(t, "")
		require.NoError(t, s.verifyFolder(obj))
		require.Empty(t, obj.GetFolder())
	})

	t.Run("support enabled, folder set passes unchanged", func(t *testing.T) {
		s := &Storage{
			gr:   dashv1.DashboardResourceInfo.GroupResource(),
			opts: StorageOptions{EnableFolderSupport: true},
		}
		obj := makeDash(t, "my-folder")
		require.NoError(t, s.verifyFolder(obj))
		require.Equal(t, "my-folder", obj.GetFolder())
	})

	t.Run("support disabled, empty folder passes", func(t *testing.T) {
		s := &Storage{
			gr:   dashv1.DashboardResourceInfo.GroupResource(),
			opts: StorageOptions{EnableFolderSupport: false},
		}
		obj := makeDash(t, "")
		require.NoError(t, s.verifyFolder(obj))
	})

	t.Run("support disabled, folder set returns Invalid (422) with field cause", func(t *testing.T) {
		s := &Storage{
			gr:   dashv1.DashboardResourceInfo.GroupResource(),
			opts: StorageOptions{EnableFolderSupport: false},
		}
		obj := makeDash(t, "my-folder")
		err := s.verifyFolder(obj)
		require.Error(t, err)
		require.True(t, apierrors.IsInvalid(err), "expected Invalid (422), got %T: %v", err, err)

		status, ok := err.(apierrors.APIStatus)
		require.True(t, ok, "error should implement APIStatus")
		require.NotNil(t, status.Status().Details)
		require.NotEmpty(t, status.Status().Details.Causes)
		require.Equal(t,
			"metadata.annotations[grafana.app/folder]",
			status.Status().Details.Causes[0].Field,
		)
	})
}

func TestPrepareObjectForStorage_FolderSupportDisabled(t *testing.T) {
	node, err := snowflake.NewNode(rand.Int64N(1024))
	require.NoError(t, err)

	s := &Storage{
		gr:         dashv1.DashboardResourceInfo.GroupResource(),
		serializer: &jsonSerializer{},
		snowflake:  node,
		opts: StorageOptions{
			GVK:                 dashv1.DashboardResourceInfo.GroupVersionKind(),
			EnableFolderSupport: false,
		},
	}

	ctx := authlib.WithAuthInfo(t.Context(),
		&identity.StaticRequester{UserID: 1, UserUID: "u1", Type: authlib.TypeUser},
	)

	t.Run("create: folder annotation returns Invalid (422)", func(t *testing.T) {
		dash := &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{Name: "d1"}}
		meta, err := utils.MetaAccessor(dash)
		require.NoError(t, err)
		meta.SetFolder("nope")

		_, err = s.prepareObjectForStorage(ctx, dash)
		require.Error(t, err)
		require.True(t, apierrors.IsInvalid(err), "expected Invalid (422), got %T: %v", err, err)
	})

	t.Run("update: introducing a folder annotation returns Invalid (422)", func(t *testing.T) {
		oldDash := &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{Name: "d1"}}
		newDash := oldDash.DeepCopy()
		meta, err := utils.MetaAccessor(newDash)
		require.NoError(t, err)
		meta.SetFolder("nope")

		_, err = s.prepareObjectForUpdate(ctx, newDash, oldDash)
		require.Error(t, err)
		require.True(t, apierrors.IsInvalid(err), "expected Invalid (422), got %T: %v", err, err)
	})

	t.Run("create: no folder annotation succeeds", func(t *testing.T) {
		dash := &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{Name: "d2"}}
		_, err := s.prepareObjectForStorage(ctx, dash)
		require.NoError(t, err)
	})
}

// fakeSearchIndex is a minimal resourcepb.ResourceIndexClient for tests. Search
// reports a hit when the request filters on a deprecatedInternalID label whose
// value is listed in inUse, and reports no hits otherwise.
type fakeSearchIndex struct {
	resourcepb.ResourceIndexClient
	inUse       map[string]bool // deprecatedInternalID label values that already exist
	lastRequest *resourcepb.ResourceSearchRequest
}

func (f *fakeSearchIndex) Search(_ context.Context, req *resourcepb.ResourceSearchRequest, _ ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error) {
	f.lastRequest = req
	rsp := &resourcepb.ResourceSearchResponse{ResultFormat: req.GetResultFormat()}
	for _, label := range req.GetOptions().GetLabels() {
		if label.GetKey() != utils.LabelKeyDeprecatedInternalID {
			continue
		}
		for _, v := range label.GetValues() {
			if !f.inUse[v] {
				continue
			}
			rsp.Rows = append(rsp.Rows, &resourcepb.ResourceSearchRow{})
		}
	}
	return rsp, nil
}

func TestSearchResponseHasRows(t *testing.T) {
	for name, tc := range map[string]struct {
		response *resourcepb.ResourceSearchResponse
		want     bool
		wantErr  bool
	}{
		"nil response": {wantErr: true},
		"unspecified format": {
			response: &resourcepb.ResourceSearchResponse{},
			wantErr:  true,
		},
		"table format": {
			response: &resourcepb.ResourceSearchResponse{ResultFormat: resourcepb.ResourceSearchRequest_RESOURCE_TABLE},
			wantErr:  true,
		},
		"field values without rows": {
			response: &resourcepb.ResourceSearchResponse{ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES},
		},
		"field values": {
			response: &resourcepb.ResourceSearchResponse{
				ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
				Rows:         []*resourcepb.ResourceSearchRow{{}},
			},
			want: true,
		},
		"unsupported format": {
			response: &resourcepb.ResourceSearchResponse{ResultFormat: resourcepb.ResourceSearchRequest_ResultFormat(99)},
			wantErr:  true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := searchResponseHasRows(tc.response)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

// fakeOrder builds an immutable version-order snapshot for a single group (highest first).
func fakeOrder(group string, order ...string) map[string][]string {
	return map[string][]string{group: order}
}

// dashboardAt returns a dashboard with TypeMeta set to version so checkGVK takes the resolved-GVK path.
func dashboardAt(version string) *dashv1.Dashboard {
	d := &dashv1.Dashboard{}
	d.Name = "test-name"
	d.APIVersion = dashv1.DashboardResourceInfo.GroupResource().Group + "/" + version
	d.Kind = "Dashboard"
	return d
}

// newGlobalCapRegistry builds a registry whose global (ini) layer caps group at maxVersion.
func newGlobalCapRegistry(group string, order []string, maxVersion string) *versionpolicy.VersionPolicyRegistry {
	return versionpolicy.NewVersionPolicyRegistry(
		versionpolicy.NewResolver(fakeOrder(group, order...)),
		nil,
		map[string]versionpolicy.VersionPolicy{group: {MaxAllowedVersion: maxVersion}},
	)
}

func TestEncodeMaxVersionEnforcement(t *testing.T) {
	group := dashv1.DashboardResourceInfo.GroupResource().Group

	newStorage := func(gr schema.GroupResource, vp *versionpolicy.VersionPolicyRegistry) *Storage {
		return &Storage{
			gr:         gr,
			serializer: &jsonSerializer{},
			opts: StorageOptions{
				GVK:           dashv1.DashboardResourceInfo.GroupVersionKind(),
				VersionPolicy: vp,
			},
		}
	}

	t.Run("max=v1 + object v2 is rejected with a 4xx naming the ceiling", func(t *testing.T) {
		reg := newGlobalCapRegistry(group, []string{"v2", "v1"}, "v1")
		s := newStorage(dashv1.DashboardResourceInfo.GroupResource(), reg)

		raw, err := s.encode(t.Context(), dashboardAt("v2"), true)

		require.Error(t, err)
		require.True(t, apierrors.IsBadRequest(err) || apierrors.IsConflict(err), "expected a 4xx, got %v", err)
		require.Contains(t, err.Error(), "v1", "message should name the ceiling version")
		require.Nil(t, raw)
	})

	t.Run("max=v2 + object v1 is stored as v1, unchanged (regression guard)", func(t *testing.T) {
		reg := newGlobalCapRegistry(group, []string{"v2", "v1"}, "v2")
		s := newStorage(dashv1.DashboardResourceInfo.GroupResource(), reg)

		raw, err := s.encode(t.Context(), dashboardAt("v1"), true)
		require.NoError(t, err)

		out := &unstructured.Unstructured{}
		require.NoError(t, json.Unmarshal(raw, out))
		require.Equal(t, group+"/v1", out.GetAPIVersion(), "no down/up-conversion: stored version must be exactly what was written")
	})

	t.Run("no policy set for the group leaves encode unchanged", func(t *testing.T) {
		s := newStorage(dashv1.DashboardResourceInfo.GroupResource(), nil)

		raw, err := s.encode(t.Context(), dashboardAt("v2"), true)
		require.NoError(t, err)
		require.NotEmpty(t, raw)
	})

	customSerializerStorage := func(reg *versionpolicy.VersionPolicyRegistry, persistAs string) *Storage {
		return &Storage{
			gr: dashv1.DashboardResourceInfo.GroupResource(),
			serializer: versionedSerializer{
				Serializer: &jsonSerializer{},
				apiVersion: group + "/" + persistAs,
			},
			opts: StorageOptions{VersionPolicy: reg},
		}
	}

	t.Run("custom serializer: cap enforced against the persisted version, not the declared one", func(t *testing.T) {
		// The custom serializer converts up (persists v2) while the request declared v1 (<= cap). The old check read the
		// declared version and let this through; the fix rejects against the persisted v2.
		reg := newGlobalCapRegistry(group, []string{"v2", "v1"}, "v1")
		raw, err := customSerializerStorage(reg, "v2").encode(t.Context(), dashboardAt("v1"), true)

		require.Error(t, err)
		require.True(t, apierrors.IsBadRequest(err), "expected a 4xx, got %v", err)
		require.Contains(t, err.Error(), "v1", "message should name the ceiling version")
		require.Nil(t, raw, "rejected write must not return a payload")
	})

	t.Run("custom serializer: persisted version at/under cap is allowed", func(t *testing.T) {
		reg := newGlobalCapRegistry(group, []string{"v2", "v1"}, "v2")
		raw, err := customSerializerStorage(reg, "v1").encode(t.Context(), dashboardAt("v1"), true)
		require.NoError(t, err)
		require.NotEmpty(t, raw)
		out := &unstructured.Unstructured{}
		require.NoError(t, json.Unmarshal(raw, out))
		require.Equal(t, group+"/v1", out.GetAPIVersion())
	})

	t.Run("custom serializer: uncapped group encodes directly", func(t *testing.T) {
		reg := newGlobalCapRegistry(group, []string{"v2", "v1"}, "") // no cap for the group
		raw, err := customSerializerStorage(reg, "v2").encode(t.Context(), dashboardAt("v2"), true)
		require.NoError(t, err)
		require.NotEmpty(t, raw)
	})

	t.Run("custom serializer: real LegacyCodec down-converts to the cap version (preferred==cap)", func(t *testing.T) {
		// Real LegacyCodec, not a fake, with cap version first (as ReorderGroupVersionsForLegacyCodec does).
		capGroup := "captest.grafana.app"
		capGV := schema.GroupVersion{Group: capGroup, Version: "v1"}
		higherGV := schema.GroupVersion{Group: capGroup, Version: "v2"}
		codec := newCapCodec(t, capGV, higherGV)

		reg := newGlobalCapRegistry(capGroup, []string{"v2", "v1"}, "v1")
		s := &Storage{
			gr:         schema.GroupResource{Group: capGroup, Resource: "widgets"},
			serializer: &codecSerializer{codec: codec},
			opts:       StorageOptions{VersionPolicy: reg},
		}

		raw, err := s.encode(t.Context(), &capWidget{Value: "hi"}, true)
		require.NoError(t, err)
		require.NotEmpty(t, raw)

		out := &unstructured.Unstructured{}
		require.NoError(t, json.Unmarshal(raw, out))
		require.Equal(t, capGroup+"/v1", out.GetAPIVersion(), "preferred==cap: codec must persist the cap version")
	})

	t.Run("custom serializer: a persisted version from another group is rejected, not silently allowed", func(t *testing.T) {
		// The custom serializer picks a GVK outside the resource's group. That version cannot be ranked against the
		// group's cap, so it must be rejected rather than slip through as unregistered.
		reg := newGlobalCapRegistry(group, []string{"v2", "v1"}, "v1")
		s := &Storage{
			gr: dashv1.DashboardResourceInfo.GroupResource(),
			serializer: versionedSerializer{
				Serializer: &jsonSerializer{},
				apiVersion: "other.grafana.app/v1",
			},
			opts: StorageOptions{VersionPolicy: reg},
		}
		raw, err := s.encode(t.Context(), dashboardAt("v1"), true)
		require.True(t, apierrors.IsBadRequest(err), "expected a 4xx, got %v", err)
		require.Contains(t, err.Error(), "does not match storage group")
		require.Nil(t, raw)
	})

	t.Run("enforceCap=false (deletion path) allows an over-cap write", func(t *testing.T) {
		reg := newGlobalCapRegistry(group, []string{"v2", "v1"}, "v1")
		s := newStorage(dashv1.DashboardResourceInfo.GroupResource(), reg)
		// enforceCap=false is used for deletion-related updates: a v2 write (over the v1 cap) is allowed.
		raw, err := s.encode(t.Context(), dashboardAt("v2"), false)
		require.NoError(t, err)
		require.NotEmpty(t, raw)
		out := &unstructured.Unstructured{}
		require.NoError(t, json.Unmarshal(raw, out))
		require.Equal(t, group+"/v2", out.GetAPIVersion())
	})
}

// versionedSerializer always writes a fixed apiVersion, simulating a serializer
// that converts to a higher-priority storage version than the request declared. Decode is inherited.
type versionedSerializer struct {
	Serializer
	apiVersion string
}

func (c versionedSerializer) Encode(_ context.Context, _ runtime.Object) (json.RawMessage, error) {
	return json.RawMessage(fmt.Sprintf(`{"apiVersion":%q,"kind":"Dashboard","metadata":{"name":"x"}}`, c.apiVersion)), nil
}

// capWidget is a hub (internal) test type; capWidgetV1/capWidgetV2 are its external versions.
type capWidget struct {
	v1.TypeMeta   `json:",inline"`
	v1.ObjectMeta `json:"metadata,omitempty"`
	Value         string `json:"value"`
}

func (in *capWidget) DeepCopyObject() runtime.Object {
	out := &capWidget{TypeMeta: in.TypeMeta, Value: in.Value}
	in.DeepCopyInto(&out.ObjectMeta)
	return out
}

type capWidgetV1 struct {
	v1.TypeMeta   `json:",inline"`
	v1.ObjectMeta `json:"metadata,omitempty"`
	Value         string `json:"value"`
}

func (in *capWidgetV1) DeepCopyObject() runtime.Object {
	out := &capWidgetV1{TypeMeta: in.TypeMeta, Value: in.Value}
	in.DeepCopyInto(&out.ObjectMeta)
	return out
}

type capWidgetV2 struct {
	v1.TypeMeta   `json:",inline"`
	v1.ObjectMeta `json:"metadata,omitempty"`
	Value         string `json:"value"`
}

func (in *capWidgetV2) DeepCopyObject() runtime.Object {
	out := &capWidgetV2{TypeMeta: in.TypeMeta, Value: in.Value}
	in.DeepCopyInto(&out.ObjectMeta)
	return out
}

// newCapCodec registers capWidget as the hub and versions[0]/[1] as its spokes, returning a real
// serializer.CodecFactory.LegacyCodec(versions...).
func newCapCodec(t *testing.T, versions ...schema.GroupVersion) runtime.Codec {
	t.Helper()
	require.Len(t, versions, 2, "newCapCodec takes exactly the two external spokes, cap version first")

	s := runtime.NewScheme()
	internalGV := schema.GroupVersion{Group: versions[0].Group, Version: runtime.APIVersionInternal}
	s.AddKnownTypeWithName(internalGV.WithKind("Widget"), &capWidget{})
	s.AddKnownTypeWithName(versions[0].WithKind("Widget"), &capWidgetV1{})
	s.AddKnownTypeWithName(versions[1].WithKind("Widget"), &capWidgetV2{})

	require.NoError(t, s.AddConversionFunc((*capWidget)(nil), (*capWidgetV1)(nil), func(a, b interface{}, _ conversion.Scope) error {
		in, out := a.(*capWidget), b.(*capWidgetV1)
		out.ObjectMeta, out.Value = in.ObjectMeta, in.Value
		return nil
	}))
	require.NoError(t, s.AddConversionFunc((*capWidget)(nil), (*capWidgetV2)(nil), func(a, b interface{}, _ conversion.Scope) error {
		in, out := a.(*capWidget), b.(*capWidgetV2)
		out.ObjectMeta, out.Value = in.ObjectMeta, in.Value
		return nil
	}))

	require.NoError(t, s.AddConversionFunc((*capWidgetV1)(nil), (*capWidget)(nil), func(a, b interface{}, _ conversion.Scope) error {
		in, out := a.(*capWidgetV1), b.(*capWidget)
		out.ObjectMeta, out.Value = in.ObjectMeta, in.Value
		return nil
	}))
	require.NoError(t, s.AddConversionFunc((*capWidgetV2)(nil), (*capWidget)(nil), func(a, b interface{}, _ conversion.Scope) error {
		in, out := a.(*capWidgetV2), b.(*capWidget)
		out.ObjectMeta, out.Value = in.ObjectMeta, in.Value
		return nil
	}))

	return serializer.NewCodecFactory(s).LegacyCodec(versions...)
}

// TestUpdateCapExemptsDeletion covers the drain-only policy: an object stored above the cap cannot be
// mutated by a regular update, but soft delete and the writes that complete deletion still go through.
func TestUpdateCapExemptsDeletion(t *testing.T) {
	group := dashv1.DashboardResourceInfo.GroupResource().Group
	node, err := snowflake.NewNode(1)
	require.NoError(t, err)
	s := &Storage{
		gr:         dashv1.DashboardResourceInfo.GroupResource(),
		serializer: &jsonSerializer{},
		snowflake:  node,
		opts: StorageOptions{
			GVK:               dashv1.DashboardResourceInfo.GroupVersionKind(),
			MaximumNameLength: 100,
			VersionPolicy:     newGlobalCapRegistry(group, []string{"v2", "v1"}, "v1"),
		},
	}
	ctx := authlib.WithAuthInfo(t.Context(),
		&identity.StaticRequester{UserID: 1, UserUID: "u1", Type: authlib.TypeUser})

	// previous is stored above the v1 cap.
	prev := func() *dashv1.Dashboard {
		d := dashboardAt("v2")
		d.UID = "uid-1"
		return d
	}

	t.Run("a regular update to an over-cap object is rejected", func(t *testing.T) {
		_, err := s.prepareObjectForUpdate(ctx, dashboardAt("v2"), prev())
		require.True(t, apierrors.IsBadRequest(err), "expected a 4xx, got %v", err)
	})

	t.Run("a soft delete (sets deletionTimestamp) on an over-cap object is allowed", func(t *testing.T) {
		now := v1.Now()
		upd := dashboardAt("v2")
		upd.DeletionTimestamp = &now
		_, err := s.prepareObjectForUpdate(ctx, upd, prev())
		require.NoError(t, err)
	})

	t.Run("a write while deletionTimestamp is already set is allowed (finalizer/status)", func(t *testing.T) {
		now := v1.Now()
		p := prev()
		p.DeletionTimestamp = &now
		upd := dashboardAt("v2")
		upd.DeletionTimestamp = &now
		_, err := s.prepareObjectForUpdate(ctx, upd, p)
		require.NoError(t, err)
	})
}

// checkGVK decides the version an object is persisted as, and only a declared GVK
// settles it. A Go type registered under several versions -- the shape the
// v1beta1/v1 dashboard and folder aliases have -- cannot be told apart from the
// type alone, which is why the version has to be configured rather than guessed.
func TestCheckGVK(t *testing.T) {
	const group = "gvktest.grafana.app"
	gr := schema.GroupResource{Group: group, Resource: "widgets"}
	v1GVK := schema.GroupVersionKind{Group: group, Version: "v1", Kind: "Widget"}
	v2GVK := schema.GroupVersionKind{Group: group, Version: "v2", Kind: "Widget"}

	t.Run("a declared GVK completes an object that carries none", func(t *testing.T) {
		s := &Storage{gr: gr, serializer: &jsonSerializer{}, opts: StorageOptions{GVK: v2GVK}}
		obj := &capWidget{}
		s.checkGVK(obj)
		require.Equal(t, v2GVK, obj.GetObjectKind().GroupVersionKind())
	})

	t.Run("an object's own complete GVK is left alone", func(t *testing.T) {
		s := &Storage{gr: gr, serializer: &jsonSerializer{}, opts: StorageOptions{GVK: v2GVK}}
		obj := &capWidget{}
		obj.GetObjectKind().SetGroupVersionKind(v1GVK)
		s.checkGVK(obj)
		require.Equal(t, v1GVK, obj.GetObjectKind().GroupVersionKind(),
			"a write that named its own version keeps it")
	})

	t.Run("a declared GVK fills in only what is missing", func(t *testing.T) {
		s := &Storage{gr: gr, serializer: &jsonSerializer{}, opts: StorageOptions{GVK: v2GVK}}
		obj := &capWidget{}
		obj.GetObjectKind().SetGroupVersionKind(schema.GroupVersionKind{Group: group, Version: "v1"})
		s.checkGVK(obj)
		require.Equal(t, v1GVK, obj.GetObjectKind().GroupVersionKind(),
			"the kind is completed, the version already on the object is kept")
	})

	t.Run("no declared GVK leaves the object untouched for the serializer", func(t *testing.T) {
		s := &Storage{gr: gr}
		obj := &capWidget{}
		s.checkGVK(obj)
		require.True(t, obj.GetObjectKind().GroupVersionKind().Empty())
	})

	// encode writes the object's own GVK, so a declared one is all it takes to
	// persist a correct apiVersion.
	t.Run("encode persists the declared version", func(t *testing.T) {
		s := &Storage{gr: gr, serializer: &jsonSerializer{}, opts: StorageOptions{GVK: v2GVK}}
		raw, err := s.encode(t.Context(), &capWidget{Value: "hi"}, true)
		require.NoError(t, err)
		require.NotEmpty(t, raw)

		out := &unstructured.Unstructured{}
		require.NoError(t, json.Unmarshal(raw, out))
		require.Equal(t, group+"/v2", out.GetAPIVersion())
		require.Equal(t, "Widget", out.GetKind())
	})
}

func TestSemanticComparesTimes(t *testing.T) {
	type spec struct {
		Start *time.Time
	}
	start := time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC)
	sameInstant := start.In(time.FixedZone("CET", 3600))
	later := start.Add(time.Minute)

	require.True(t, apiequality.Semantic.DeepEqual(spec{Start: &start}, spec{Start: &sameInstant}))
	require.False(t, apiequality.Semantic.DeepEqual(spec{Start: &start}, spec{Start: &later}))
	require.False(t, apiequality.Semantic.DeepEqual(spec{Start: &start}, spec{}))
}

type folderRead struct {
	name      string
	asService bool
}

// folderTreeStore serves the folders of tree by name, NotFound otherwise, and records every read.
func folderTreeStore(t *testing.T, tree ...*folders.Folder) (*folderReadStore, *[]folderRead) {
	t.Helper()
	values := map[string][]byte{}
	for _, f := range tree {
		f.SetGroupVersionKind(folders.FolderResourceInfo.GroupVersionKind())
		f.Namespace = "default"
		value, err := json.Marshal(f)
		require.NoError(t, err)
		values[f.Name] = value
	}
	var reads []folderRead
	return &folderReadStore{read: func(ctx context.Context, req *resourcepb.ReadRequest) (*resourcepb.ReadResponse, error) {
		reads = append(reads, folderRead{name: req.Key.Name, asService: identity.IsServiceIdentity(ctx)})
		value, ok := values[req.Key.Name]
		if !ok {
			return nil, grpcstatus.Error(grpccodes.NotFound, "folder not found")
		}
		return &resourcepb.ReadResponse{Value: value, ResourceVersion: 1}, nil
	}}, &reads
}

func TestEnsureParentFolderWritable(t *testing.T) {
	node, err := snowflake.NewNode(rand.Int64N(1024))
	require.NoError(t, err)
	ctx := authlib.WithAuthInfo(t.Context(),
		&identity.StaticRequester{UserID: 1, UserUID: "user-uid", Type: authlib.TypeUser},
	)
	folder := func(name, parent string) *folders.Folder {
		f := &folders.Folder{ObjectMeta: v1.ObjectMeta{Name: name}}
		if parent != "" {
			f.Annotations = map[string]string{utils.AnnoKeyFolder: parent}
		}
		return f
	}
	labelled := func(f *folders.Folder) *folders.Folder {
		f.Labels = map[string]string{utils.LabelKeyFolderTerminating: utils.LabelValueFolderTerminating}
		return f
	}
	finalizing := func(f *folders.Folder) *folders.Folder {
		now := v1.Now()
		f.DeletionTimestamp = &now
		f.Finalizers = []string{folders.CascadeDeleteFinalizer}
		return f
	}
	// newStorage stores dashboards over a folder store holding a (top) <- b <- c, plus x at the top.
	newStorage := func(t *testing.T, a, b, c *folders.Folder) (*Storage, *[]folderRead) {
		tree := []*folders.Folder{folder("x", "")}
		for _, f := range []*folders.Folder{a, b, c} {
			if f != nil {
				tree = append(tree, f)
			}
		}
		store, reads := folderTreeStore(t, tree...)
		return &Storage{
			gr:         dashv1.DashboardResourceInfo.GroupResource(),
			serializer: &jsonSerializer{},
			snowflake:  node,
			store:      store,
			opts: StorageOptions{
				GVK:                 dashv1.DashboardResourceInfo.GroupVersionKind(),
				EnableFolderSupport: true,
			},
		}, reads
	}
	dashboardIn := func(t *testing.T, folderUID string) *dashv1.Dashboard {
		d := &dashv1.Dashboard{ObjectMeta: v1.ObjectMeta{Name: "dash", Namespace: "default", UID: "dash-uid"}}
		meta, err := utils.MetaAccessor(d)
		require.NoError(t, err)
		meta.SetFolder(folderUID)
		return d
	}
	requireTerminating := func(t *testing.T, err error, folderUID string, inherited bool) {
		t.Helper()
		require.True(t, apierrors.IsConflict(err), "want a conflict, got %v", err)
		want := fmt.Sprintf("folder %q is being deleted", folderUID)
		if inherited {
			want = fmt.Sprintf("folder %q is inside a folder that is being deleted", folderUID)
		}
		require.ErrorContains(t, err, want)
	}

	t.Run("create into a folder whose grandparent has the terminating label is rejected", func(t *testing.T) {
		s, _ := newStorage(t, labelled(folder("a", "")), folder("b", "a"), folder("c", "b"))
		_, err := s.prepareObjectForStorage(ctx, dashboardIn(t, "c"))
		requireTerminating(t, err, "c", true)
		var status apierrors.APIStatus
		require.ErrorAs(t, err, &status)
		require.Equal(t, dashv1.DashboardResourceInfo.GroupResource().Group, status.Status().Details.Group, "the conflict is for the resource written")
		require.Equal(t, "dash", status.Status().Details.Name)
	})

	t.Run("create into a folder whose parent has a deletion timestamp and the cascade finalizer is rejected", func(t *testing.T) {
		s, _ := newStorage(t, folder("a", ""), finalizing(folder("b", "a")), folder("c", "b"))
		_, err := s.prepareObjectForStorage(ctx, dashboardIn(t, "c"))
		requireTerminating(t, err, "c", true)
	})

	t.Run("create into the terminating folder itself is rejected", func(t *testing.T) {
		s, _ := newStorage(t, folder("a", ""), folder("b", "a"), labelled(folder("c", "b")))
		_, err := s.prepareObjectForStorage(ctx, dashboardIn(t, "c"))
		requireTerminating(t, err, "c", false)
	})

	t.Run("create outside the terminating tree is allowed", func(t *testing.T) {
		s, _ := newStorage(t, labelled(folder("a", "")), folder("b", "a"), folder("c", "b"))
		_, err := s.prepareObjectForStorage(ctx, dashboardIn(t, "x"))
		require.NoError(t, err)
	})

	t.Run("move into a terminating tree is rejected", func(t *testing.T) {
		s, _ := newStorage(t, labelled(folder("a", "")), folder("b", "a"), folder("c", "b"))
		_, err := s.prepareObjectForUpdate(ctx, dashboardIn(t, "c"), dashboardIn(t, "x"))
		requireTerminating(t, err, "c", true)
	})

	t.Run("the direct parent is read as the caller and ancestors as the service identity", func(t *testing.T) {
		s, reads := newStorage(t, folder("a", ""), folder("b", "a"), folder("c", "b"))
		_, err := s.prepareObjectForStorage(ctx, dashboardIn(t, "c"))
		require.NoError(t, err)
		require.Equal(t, []folderRead{{"c", false}, {"b", true}, {"a", true}}, *reads)
	})

	t.Run("a missing ancestor ends the walk and allows the write", func(t *testing.T) {
		s, _ := newStorage(t, labelled(folder("a", "")), nil, folder("c", "b"))
		_, err := s.prepareObjectForStorage(ctx, dashboardIn(t, "c"))
		require.NoError(t, err)
	})

	t.Run("move out of a terminating tree is rejected", func(t *testing.T) {
		s, _ := newStorage(t, labelled(folder("a", "")), folder("b", "a"), folder("c", "b"))
		_, err := s.prepareObjectForUpdate(ctx, dashboardIn(t, "x"), dashboardIn(t, "c"))
		requireTerminating(t, err, "c", true)
	})

	t.Run("move between two folders of the same terminating tree is rejected", func(t *testing.T) {
		s, _ := newStorage(t, labelled(folder("a", "")), folder("b", "a"), folder("c", "b"))
		_, err := s.prepareObjectForUpdate(ctx, dashboardIn(t, "b"), dashboardIn(t, "c"))
		requireTerminating(t, err, "b", true)
	})

	t.Run("move out of a folder that no longer exists is allowed", func(t *testing.T) {
		s, _ := newStorage(t, folder("a", ""), folder("b", "a"), folder("c", "b"))
		_, err := s.prepareObjectForUpdate(ctx, dashboardIn(t, "x"), dashboardIn(t, "gone"))
		require.NoError(t, err)
	})

	t.Run("move from the root reads nothing for the old side", func(t *testing.T) {
		s, reads := newStorage(t, folder("a", ""), folder("b", "a"), folder("c", "b"))
		_, err := s.prepareObjectForUpdate(ctx, dashboardIn(t, "x"), dashboardIn(t, ""))
		require.NoError(t, err)
		require.Equal(t, []folderRead{{"x", false}}, *reads)
	})

	t.Run("the old folder is read as the service identity", func(t *testing.T) {
		s, reads := newStorage(t, folder("a", ""), folder("b", "a"), folder("c", "b"))
		_, err := s.prepareObjectForUpdate(ctx, dashboardIn(t, "x"), dashboardIn(t, "c"))
		require.NoError(t, err)
		require.Equal(t, []folderRead{{"x", false}, {"c", true}, {"b", true}, {"a", true}}, *reads)
	})

	t.Run("a dual-write mirror of a move legacy storage accepted is not rejected", func(t *testing.T) {
		// Legacy is the source of truth in these modes; rejecting the copy would leave the stores apart.
		s, reads := newStorage(t, labelled(folder("a", "")), folder("b", "a"), folder("c", "b"))
		_, err := s.prepareObjectForUpdate(grafanarest.WithMirroredUpdate(ctx), dashboardIn(t, "x"), dashboardIn(t, "c"))
		require.NoError(t, err)
		require.Equal(t, []folderRead{{"x", false}}, *reads, "only the existing parent read runs")
	})

	t.Run("a move between sibling folders reads each folder once", func(t *testing.T) {
		s, reads := newStorage(t, folder("a", ""), folder("b", "a"), folder("c", "b"))
		_, err := s.prepareObjectForUpdate(ctx, dashboardIn(t, "b"), dashboardIn(t, "c"))
		require.NoError(t, err)
		require.Equal(t, []folderRead{{"b", false}, {"a", true}, {"c", true}}, *reads)
	})

	t.Run("moving a folder that is itself being deleted is rejected", func(t *testing.T) {
		s, _ := newStorage(t, folder("a", ""), nil, nil)
		s.gr = folders.FolderResourceInfo.GroupResource()
		s.opts.GVK = folders.FolderResourceInfo.GroupVersionKind()
		moving := func(parent string) *folders.Folder {
			f := folder("f", parent)
			f.Namespace = "default"
			f.UID = "f-uid"
			return f
		}
		_, err := s.prepareObjectForUpdate(ctx, moving("x"), labelled(moving("a")))
		requireTerminating(t, err, "f", false)
	})

	unavailableOn := func(store *folderReadStore, name string) {
		read := store.read
		store.read = func(ctx context.Context, req *resourcepb.ReadRequest) (*resourcepb.ReadResponse, error) {
			if req.Key.Name == name {
				return nil, grpcstatus.Error(grpccodes.Unavailable, "storage unavailable")
			}
			return read(ctx, req)
		}
	}

	t.Run("one span per write records the reads the check added", func(t *testing.T) {
		recorder := tracetest.NewSpanRecorder()
		previousTracer := tracer
		provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
		tracer = provider.Tracer("test")
		t.Cleanup(func() {
			tracer = previousTracer
			require.NoError(t, provider.Shutdown(context.WithoutCancel(t.Context())))
		})
		attrs := func(span sdktrace.ReadOnlySpan) map[string]any {
			out := map[string]any{}
			for _, kv := range span.Attributes() {
				out[string(kv.Key)] = kv.Value.AsInterface()
			}
			return out
		}
		checkSpans := func() []sdktrace.ReadOnlySpan {
			var out []sdktrace.ReadOnlySpan
			for _, span := range recorder.Ended() {
				if span.Name() == "apistore.checkFolderTreesNotTerminating" {
					out = append(out, span)
				}
			}
			return out
		}

		s, _ := newStorage(t, folder("a", ""), folder("b", "a"), folder("c", "b"))
		_, err := s.prepareObjectForUpdate(ctx, dashboardIn(t, "x"), dashboardIn(t, "c"))
		require.NoError(t, err)
		spans := checkSpans()
		require.Len(t, spans, 1, "a move checks both sides in one span")
		require.Equal(t, map[string]any{
			"resource":     "dashboards.dashboard.grafana.app",
			"operation":    "move",
			"folder_reads": int64(3), // c, b and a: x was already read for the repo-manager check
			"outcome":      "allowed",
		}, attrs(spans[0]))

		s, _ = newStorage(t, labelled(folder("a", "")), folder("b", "a"), folder("c", "b"))
		_, err = s.prepareObjectForStorage(ctx, dashboardIn(t, "c"))
		require.Error(t, err)
		spans = checkSpans()
		require.Len(t, spans, 2)
		require.Equal(t, map[string]any{
			"resource":           "dashboards.dashboard.grafana.app",
			"operation":          "create",
			"folder_reads":       int64(2),
			"outcome":            "rejected",
			"terminating_folder": "a",
		}, attrs(spans[1]))

		s, _ = newStorage(t, folder("a", ""), folder("b", "a"), folder("c", "b"))
		unavailableOn(s.store.(*folderReadStore), "b")
		_, err = s.prepareObjectForStorage(ctx, dashboardIn(t, "c"))
		require.True(t, apierrors.IsServiceUnavailable(err), "got %v", err)
		spans = checkSpans()
		require.Len(t, spans, 3)
		require.Equal(t, "unavailable", attrs(spans[2])["outcome"])
		require.Equal(t, codes.Error, spans[2].Status().Code, "a check that could not finish is an error")
		require.Len(t, spans[2].Events(), 1, "the read's error is recorded on the span")
		require.Equal(t, "exception", spans[2].Events()[0].Name)

		s, _ = newStorage(t, folder("a", ""), folder("b", "a"), folder("c", "b"))
		requestCtx, cancel := context.WithCancel(ctx)
		read := s.store.(*folderReadStore).read
		s.store.(*folderReadStore).read = func(ctx context.Context, req *resourcepb.ReadRequest) (*resourcepb.ReadResponse, error) {
			if req.Key.Name == "b" {
				// The client goes away mid-walk; a remote read then fails with a gRPC Canceled status.
				cancel()
				return nil, grpcstatus.Error(grpccodes.Canceled, "context canceled")
			}
			return read(ctx, req)
		}
		_, err = s.prepareObjectForStorage(requestCtx, dashboardIn(t, "c"))
		require.ErrorIs(t, err, context.Canceled)
		spans = checkSpans()
		require.Len(t, spans, 4)
		require.Equal(t, "canceled", attrs(spans[3])["outcome"], "a request that ended is not a storage failure")

		s, _ = newStorage(t, folder("a", ""), folder("b", "a"), folder("c", "b"))
		denyRead := s.store.(*folderReadStore).read
		s.store.(*folderReadStore).read = func(ctx context.Context, req *resourcepb.ReadRequest) (*resourcepb.ReadResponse, error) {
			if req.Key.Name == "b" {
				return nil, grpcstatus.Error(grpccodes.PermissionDenied, "denied")
			}
			return denyRead(ctx, req)
		}
		_, err = s.prepareObjectForStorage(ctx, dashboardIn(t, "c"))
		require.True(t, apierrors.IsInternalError(err), "got %v", err)
		spans = checkSpans()
		require.Len(t, spans, 5)
		require.Equal(t, "denied", attrs(spans[4])["outcome"])
	})

	t.Run("a dual-write copy of a create legacy storage accepted is not rejected", func(t *testing.T) {
		s, _ := newStorage(t, labelled(folder("a", "")), folder("b", "a"), folder("c", "b"))
		_, err := s.prepareObjectForStorage(grafanarest.WithMirroredCreate(ctx), dashboardIn(t, "c"))
		require.NoError(t, err)
	})

	t.Run("a backend error reading the folder moved out of returns a retryable error", func(t *testing.T) {
		s, _ := newStorage(t, folder("a", ""), folder("b", "a"), folder("c", "b"))
		unavailableOn(s.store.(*folderReadStore), "c")
		_, err := s.prepareObjectForUpdate(ctx, dashboardIn(t, "x"), dashboardIn(t, "c"))
		require.True(t, apierrors.IsServiceUnavailable(err), "got %v", err)
	})

	t.Run("a missing folder on one side of a move does not hide a backend error on the other", func(t *testing.T) {
		// Destination c sits under a missing b; the source folder x cannot be read.
		s, _ := newStorage(t, nil, nil, folder("c", "b"))
		unavailableOn(s.store.(*folderReadStore), "x")
		_, err := s.prepareObjectForUpdate(ctx, dashboardIn(t, "c"), dashboardIn(t, "x"))
		require.True(t, apierrors.IsServiceUnavailable(err), "got %v", err)
	})

	t.Run("a refused service-identity read of a folder above fails the write", func(t *testing.T) {
		s, _ := newStorage(t, folder("a", ""), folder("b", "a"), folder("c", "b"))
		read := s.store.(*folderReadStore).read
		s.store.(*folderReadStore).read = func(ctx context.Context, req *resourcepb.ReadRequest) (*resourcepb.ReadResponse, error) {
			if req.Key.Name == "b" {
				return nil, grpcstatus.Error(grpccodes.PermissionDenied, "denied")
			}
			return read(ctx, req)
		}
		_, err := s.prepareObjectForUpdate(ctx, dashboardIn(t, "c"), dashboardIn(t, "x"))
		require.True(t, apierrors.IsInternalError(err), "a refusal says nothing about a delete in progress, got %v", err)
	})

	t.Run("a repo-managed create into a terminating tree is rejected before it is routed to the repository", func(t *testing.T) {
		// A routed create would commit the file before the write is refused.
		repo := utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "my-repo"}
		managed := func(f *folders.Folder) *folders.Folder {
			meta, err := utils.MetaAccessor(f)
			require.NoError(t, err)
			meta.SetManagerProperties(repo)
			return f
		}
		s, _ := newStorage(t, labelled(managed(folder("a", ""))), managed(folder("b", "a")), managed(folder("c", "b")))
		d := dashboardIn(t, "c")
		meta, err := utils.MetaAccessor(d)
		require.NoError(t, err)
		meta.SetManagerProperties(repo)
		meta.SetSourceProperties(utils.SourceProperties{Path: "dash.json"})

		_, err = s.prepareObjectForStorage(ctx, d)
		require.NotErrorIs(t, err, errResourceIsManagedInRepository)
		requireTerminating(t, err, "c", true)
	})

	routedDashboardIn := func(t *testing.T, folderUID string) *dashv1.Dashboard {
		d := dashboardIn(t, folderUID)
		meta, err := utils.MetaAccessor(d)
		require.NoError(t, err)
		meta.SetManagerProperties(utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "my-repo"})
		meta.SetSourceProperties(utils.SourceProperties{Path: "dash.json"})
		return d
	}

	t.Run("a repo-managed create into a folder that does not exist yet is still routed", func(t *testing.T) {
		// The repository creates the folder from the file's path.
		s, _ := newStorage(t, folder("a", ""), nil, nil)
		_, err := s.prepareObjectForStorage(ctx, routedDashboardIn(t, "new-folder"))
		require.ErrorIs(t, err, errResourceIsManagedInRepository)
	})

	t.Run("a repo-managed create reads its folder as the service identity before it is routed", func(t *testing.T) {
		// The repository write does not depend on the caller reading the folder.
		s, reads := newStorage(t, folder("a", ""), folder("b", "a"), folder("c", "b"))
		_, err := s.prepareObjectForStorage(ctx, routedDashboardIn(t, "c"))
		require.ErrorIs(t, err, errResourceIsManagedInRepository)
		require.Equal(t, []folderRead{{"c", true}, {"b", true}, {"a", true}}, *reads)
	})

	for name, mirrored := range map[string]func(context.Context) context.Context{
		"create": grafanarest.WithMirroredCreate,
		// An update copy creates the object when unified storage does not have it yet.
		"upsert": grafanarest.WithMirroredUpdate,
	} {
		t.Run("a dual-write copy of a repo-managed "+name+" is routed without reading its folder", func(t *testing.T) {
			// Legacy storage already accepted the write, so a failed folder read must not reject the copy.
			s, reads := newStorage(t, folder("a", ""), folder("b", "a"), folder("c", "b"))
			unavailableOn(s.store.(*folderReadStore), "c")
			_, err := s.prepareObjectForStorage(mirrored(ctx), routedDashboardIn(t, "c"))
			require.ErrorIs(t, err, errResourceIsManagedInRepository)
			require.Empty(t, *reads)
		})
	}

	t.Run("a move between folders under the same missing folder is allowed", func(t *testing.T) {
		// The first walk's failed read must not be reused as a folder by the second.
		s, _ := newStorage(t, nil, folder("b", "a"), folder("c", "b"))
		_, err := s.prepareObjectForUpdate(ctx, dashboardIn(t, "b"), dashboardIn(t, "c"))
		require.NoError(t, err)
	})

	t.Run("a dashboard carrying the terminating label can still move", func(t *testing.T) {
		// Only a folder being deleted is held in place; the label means nothing on a dashboard.
		s, _ := newStorage(t, folder("a", ""), folder("b", "a"), folder("c", "b"))
		previous := dashboardIn(t, "c")
		previous.Labels = map[string]string{utils.LabelKeyFolderTerminating: utils.LabelValueFolderTerminating}
		_, err := s.prepareObjectForUpdate(ctx, dashboardIn(t, "x"), previous)
		require.NoError(t, err)
	})

	t.Run("a create into the general folder reads nothing", func(t *testing.T) {
		s, reads := newStorage(t, folder("a", ""), nil, nil)
		_, err := s.prepareObjectForStorage(ctx, dashboardIn(t, "general"))
		require.NoError(t, err)
		require.Empty(t, *reads)
	})

	t.Run("a cycle above ends the walk and allows the write", func(t *testing.T) {
		s, _ := newStorage(t, folder("a", "c"), folder("b", "a"), folder("c", "b"))
		_, err := s.prepareObjectForStorage(ctx, dashboardIn(t, "c"))
		require.NoError(t, err)
	})

	t.Run("an update that keeps the folder does not walk", func(t *testing.T) {
		s, reads := newStorage(t, labelled(folder("a", "")), folder("b", "a"), folder("c", "b"))
		updated := dashboardIn(t, "c")
		updated.Spec.Object = map[string]any{"title": "changed"}
		_, err := s.prepareObjectForUpdate(ctx, updated, dashboardIn(t, "c"))
		require.NoError(t, err)
		require.Empty(t, *reads)
	})
}
