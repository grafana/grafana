package resourcepermission

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apiserver/pkg/endpoints/request"

	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/builders"
)

func TestUnifiedSearchBackend_ListDirectPermissionsForSubject(t *testing.T) {
	userSubject := Subject{Kind: iamv0.ResourcePermissionSpecPermissionKindUser, Name: "user-1"}
	objects := map[string]*iamv0.ResourcePermission{
		"folder.grafana.app-folders-f1": newTestRP("folder.grafana.app", "folders", "f1",
			iamv0.ResourcePermissionspecPermission{Kind: "User", Name: "user-1", Verb: "edit"},
			iamv0.ResourcePermissionspecPermission{Kind: "Team", Name: "team-1", Verb: "admin"},
			// A team with the same name as the user: not the subject searched for.
			iamv0.ResourcePermissionspecPermission{Kind: "Team", Name: "user-1", Verb: "admin"},
		),
		"dashboard.grafana.app-dashboards-d1": newTestRP("dashboard.grafana.app", "dashboards", "d1",
			iamv0.ResourcePermissionspecPermission{Kind: "User", Name: "user-1", Verb: "view"},
		),
		// No mapper is registered for this resource: dropped, as the SQL backend only reads enabled action sets.
		"unknown.grafana.app-things-t1": newTestRP("unknown.grafana.app", "things", "t1",
			iamv0.ResourcePermissionspecPermission{Kind: "User", Name: "user-1", Verb: "view"},
		),
	}
	index := &fakeIndex{pages: [][]string{{
		"dashboard.grafana.app-dashboards-d1",
		"deleted-after-indexing",
		"folder.grafana.app-folders-f1",
		"unknown.grafana.app-things-t1",
	}}}
	getter := &fakeGetter{objects: objects}
	backend := NewUnifiedSearchBackend(index, getter, NewMappersRegistry())

	got, err := backend.ListDirectPermissionsForSubject(t.Context(), "default", userSubject)
	require.NoError(t, err)
	require.Equal(t, []iamv0.PermissionSpec{
		{Action: "dashboards:view", Scope: "dashboards:uid:d1"},
		{Action: "folders:edit", Scope: "folders:uid:f1"},
	}, got)

	req := index.requests[0]
	require.Equal(t, &resourcepb.ResourceKey{Namespace: "default", Group: iamv0.GROUP, Resource: "resourcepermissions"}, req.Options.Key)
	require.Equal(t, []*resourcepb.Requirement{{
		Key: builders.RESOURCE_PERMISSION_SUBJECTS, Operator: string(selection.Equals), Values: []string{"user-1"},
	}}, req.Options.Fields)
	require.True(t, index.asService, "the index must be searched as the service; the handler filters by the caller's access")
	require.True(t, getter.asService, "objects must be read as the service")
	require.Equal(t, "default", getter.namespace)

	t.Run("a subject with no permissions gets an empty list", func(t *testing.T) {
		backend := NewUnifiedSearchBackend(&fakeIndex{}, &fakeGetter{}, NewMappersRegistry())
		got, err := backend.ListDirectPermissionsForSubject(t.Context(), "default", Subject{Kind: iamv0.ResourcePermissionSpecPermissionKindUser, Name: "nobody"})
		require.NoError(t, err)
		require.Equal(t, []iamv0.PermissionSpec{}, got)
	})

	t.Run("reads every page of hits", func(t *testing.T) {
		first := make([]string, unifiedSearchPageSize)
		objects := map[string]*iamv0.ResourcePermission{}
		for i := range first {
			first[i] = fmt.Sprintf("folder.grafana.app-folders-f%03d", i)
			objects[first[i]] = newTestRP("folder.grafana.app", "folders", fmt.Sprintf("f%03d", i),
				iamv0.ResourcePermissionspecPermission{Kind: "BasicRole", Name: "Viewer", Verb: "view"})
		}
		objects["folder.grafana.app-folders-last"] = newTestRP("folder.grafana.app", "folders", "last",
			iamv0.ResourcePermissionspecPermission{Kind: "BasicRole", Name: "Viewer", Verb: "view"})
		index := &fakeIndex{pages: [][]string{first, {"folder.grafana.app-folders-last"}}}
		backend := NewUnifiedSearchBackend(index, &fakeGetter{objects: objects}, NewMappersRegistry())

		got, err := backend.ListDirectPermissionsForSubject(t.Context(), "default", Subject{Kind: iamv0.ResourcePermissionSpecPermissionKindBasicRole, Name: "Viewer"})
		require.NoError(t, err)
		require.Len(t, got, unifiedSearchPageSize+1)
		require.Len(t, index.requests, 2)
		require.Equal(t, []string{first[len(first)-1]}, index.requests[1].SearchAfter)
	})

	t.Run("returns read errors", func(t *testing.T) {
		boom := errors.New("boom")
		backend := NewUnifiedSearchBackend(&fakeIndex{pages: [][]string{{"x"}}}, &fakeGetter{err: boom}, NewMappersRegistry())
		_, err := backend.ListDirectPermissionsForSubject(t.Context(), "default", userSubject)
		require.ErrorIs(t, err, boom)
	})
}

func newTestRP(group, resource, name string, perms ...iamv0.ResourcePermissionspecPermission) *iamv0.ResourcePermission {
	return &iamv0.ResourcePermission{Spec: iamv0.ResourcePermissionSpec{
		Resource:    iamv0.ResourcePermissionspecResource{ApiGroup: group, Resource: resource, Name: name},
		Permissions: perms,
	}}
}

// fakeIndex returns one page of hit names per Search call.
type fakeIndex struct {
	resourcepb.ResourceIndexClient
	pages     [][]string
	requests  []*resourcepb.ResourceSearchRequest
	asService bool
}

func (f *fakeIndex) Search(ctx context.Context, req *resourcepb.ResourceSearchRequest, _ ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error) {
	// The backend reuses the request for the next page.
	f.requests = append(f.requests, proto.Clone(req).(*resourcepb.ResourceSearchRequest))
	f.asService = identity.IsServiceIdentity(ctx)
	resp := &resourcepb.ResourceSearchResponse{ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES}
	if page := len(f.requests) - 1; page < len(f.pages) {
		for _, name := range f.pages[page] {
			resp.Rows = append(resp.Rows, &resourcepb.ResourceSearchRow{Key: &resourcepb.ResourceKey{Name: name}, SortFields: []string{name}})
		}
	}
	return resp, nil
}

type fakeGetter struct {
	objects   map[string]*iamv0.ResourcePermission
	err       error
	mu        sync.Mutex
	asService bool
	namespace string
}

func (f *fakeGetter) Get(ctx context.Context, name string, _ *metav1.GetOptions) (runtime.Object, error) {
	f.mu.Lock()
	f.asService = identity.IsServiceIdentity(ctx)
	f.namespace = request.NamespaceValue(ctx)
	f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	obj, ok := f.objects[name]
	if !ok {
		return nil, apierrors.NewNotFound(iamv0.ResourcePermissionInfo.GroupResource(), name)
	}
	return obj, nil
}
