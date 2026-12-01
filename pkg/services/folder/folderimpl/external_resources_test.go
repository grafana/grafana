package folderimpl

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/apiserver/client"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/store/entity"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

var (
	testClaimGVR = schema.GroupVersionResource{Group: "externalresource.ext.grafana.app", Version: "v1alpha1", Resource: "externalresourceclaims"}
	// The label the plugin sets on a claim to name the folder it targets.
	testClaimFolderLabel = "externalresource.grafana.app/folder"
)

// subtreeStore serves a fixed set of descendants and records whether any folder was deleted.
type subtreeStore struct {
	*dashboardDeleteStore
	descendants []*folder.Folder
}

func (s *subtreeStore) GetDescendants(context.Context, int64, string) ([]*folder.Folder, error) {
	return s.descendants, nil
}

// linkCounts answers folder stats with the number of external resource links in the requested folders.
type linkCounts struct {
	resourcepb.ResourceIndexClient
	byFolder map[string]int64
	err      error
	kinds    [][]string
}

func (l *linkCounts) GetStats(_ context.Context, in *resourcepb.ResourceStatsRequest, _ ...grpc.CallOption) (*resourcepb.ResourceStatsResponse, error) {
	l.kinds = append(l.kinds, in.Kinds)
	if l.err != nil {
		return nil, l.err
	}
	var n int64
	for _, uid := range in.Folder {
		n += l.byFolder[uid]
	}
	return &resourcepb.ResourceStatsResponse{Stats: []*resourcepb.ResourceStatsResponse_Stats{
		{Group: "externalresource.ext.grafana.app", Resource: "externalresources", Count: n},
	}}, nil
}

// deletedFolders records the folders whose contents a registry service was asked to delete.
type deletedFolders struct {
	emptyFolderRegistry
	calls int
}

func (d *deletedFolders) DeleteInFolders(context.Context, int64, []string, identity.Requester) error {
	d.calls++
	return nil
}

func newTestClaim(name, folderUID string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(testClaimGVR.GroupVersion().WithKind("ExternalResourceClaim"))
	u.SetNamespace("default")
	u.SetName(name)
	u.SetLabels(map[string]string{testClaimFolderLabel: folderUID})
	return u
}

func newTestClaimClient(claims ...runtime.Object) (func(context.Context) (*dynamic.NamespaceableResourceInterface, error), *dynamicfake.FakeDynamicClient) {
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{testClaimGVR: "ExternalResourceClaimList"}, claims...)
	return func(context.Context) (*dynamic.NamespaceableResourceInterface, error) {
		c := dyn.Resource(testClaimGVR)
		return &c, nil
	}, dyn
}

// A folder delete that the folder API would refuse for external resources must be refused before
// anything in the subtree is deleted: the refusal comes from the final folder deletes, which run
// after the dashboards, alert rules and library panels are gone.
func TestDeleteRefusedForExternalResourcesDeletesNothing(t *testing.T) {
	subtree := []*folder.Folder{{UID: "child", OrgID: 1}, {UID: "grandchild", OrgID: 1}}

	for _, forced := range []bool{false, true} {
		for _, tc := range []struct {
			name    string
			links   map[string]int64
			claims  []runtime.Object
			claimFn func(*dynamicfake.FakeDynamicClient)
			stats   error
			wantErr error
			wantAny bool
		}{
			{name: "a link in a nested folder", links: map[string]int64{"grandchild": 2}, wantErr: folder.ErrFolderNotEmpty},
			{name: "a pending claim in a nested folder", claims: []runtime.Object{newTestClaim("claim", "grandchild")}, wantErr: folder.ErrFolderHasPendingExternalResources},
			{name: "a claim lookup that fails", claimFn: func(d *dynamicfake.FakeDynamicClient) {
				d.PrependReactor("list", testClaimGVR.Resource, func(k8stesting.Action) (bool, runtime.Object, error) {
					return true, nil, apierrors.NewInternalError(errors.New("plugin unavailable"))
				})
			}, wantAny: true},
			{name: "a link count that fails", stats: errors.New("search unavailable"), wantAny: true},
		} {
			name := tc.name
			if forced {
				name += " when forced"
			}
			t.Run(name, func(t *testing.T) {
				svc, dashboards, cmd, ctx := newDashboardDeleteService(t, 3)
				cmd.ForceDeleteRules = forced
				store := &subtreeStore{dashboardDeleteStore: svc.unifiedStore.(*dashboardDeleteStore), descendants: subtree}
				svc.unifiedStore = store
				registry := &deletedFolders{}
				svc.registry[entity.StandardKindAlertRule] = registry
				claims, dyn := newTestClaimClient(tc.claims...)
				if tc.claimFn != nil {
					tc.claimFn(dyn)
				}
				svc.externalResourceClaims = claims
				svc.externalResourceSearcher = &linkCounts{byFolder: tc.links, err: tc.stats}

				err := svc.Delete(ctx, cmd)
				if tc.wantAny {
					require.Error(t, err)
				} else {
					require.ErrorIs(t, err, tc.wantErr)
				}
				require.Empty(t, dashboards.calls, "dashboards are kept")
				require.Zero(t, registry.calls, "alert rules and library panels are kept")
				require.Empty(t, svc.publicDashboardService.(*dashboardDeletePublicService).uids, "public dashboards are kept")
				require.False(t, store.deleted, "no folder is deleted")
			})
		}
	}

	t.Run("a delete with nothing external goes through", func(t *testing.T) {
		svc, _, cmd, ctx := newDashboardDeleteService(t, 3)
		cmd.ForceDeleteRules = true
		store := &subtreeStore{dashboardDeleteStore: svc.unifiedStore.(*dashboardDeleteStore), descendants: subtree}
		svc.unifiedStore = store
		registry := &deletedFolders{}
		svc.registry[entity.StandardKindAlertRule] = registry
		claims, _ := newTestClaimClient(newTestClaim("elsewhere", "other"))
		svc.externalResourceClaims = claims
		counts := &linkCounts{byFolder: map[string]int64{"other": 5}}
		svc.externalResourceSearcher = counts

		require.NoError(t, svc.Delete(ctx, cmd))
		require.Equal(t, 1, registry.calls, "the contents are deleted")
		require.True(t, store.deleted)
		require.Equal(t, [][]string{{"externalresource.ext.grafana.app/externalresources"}}, counts.kinds)
	})

	t.Run("a delete goes through when the plugin isn't installed", func(t *testing.T) {
		svc, _, cmd, ctx := newDashboardDeleteService(t, 1)
		store := &subtreeStore{dashboardDeleteStore: svc.unifiedStore.(*dashboardDeleteStore), descendants: subtree}
		svc.unifiedStore = store
		claims, dyn := newTestClaimClient()
		dyn.PrependReactor("list", testClaimGVR.Resource, func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewNotFound(testClaimGVR.GroupResource(), "")
		})
		svc.externalResourceClaims = claims
		svc.externalResourceSearcher = &linkCounts{}

		require.NoError(t, svc.Delete(ctx, cmd))
		require.True(t, store.deleted)
	})
}

// folderAPIDelete stands in for the folder API: it records the forced deletes it receives and answers
// with err, as the API's own delete checks would.
type folderAPIDelete struct {
	client.K8sHandler
	deleted []string
	err     error
}

func (f *folderAPIDelete) Delete(_ context.Context, name string, _ int64, _ metav1.DeleteOptions) error {
	f.deleted = append(f.deleted, name)
	return f.err
}

func TestDeleteExternalResourcesWithTheForcedCascade(t *testing.T) {
	subtree := []*folder.Folder{{UID: "child", OrgID: 1}}
	setup := func(t *testing.T, cascade, async, forced bool) (*Service, *subtreeStore, *deletedFolders, *folderAPIDelete, *folder.DeleteFolderCommand, context.Context) {
		featuremgmt.WithFlagValues(t, map[string]any{
			featuremgmt.FlagKubernetesFolderCascadeDelete:             cascade,
			featuremgmt.FlagFolderAsyncCascadeDeleteThroughController: async,
		})
		svc, _, cmd, ctx := newDashboardDeleteService(t, 2)
		cmd.ForceDeleteRules = forced
		store := &subtreeStore{dashboardDeleteStore: svc.unifiedStore.(*dashboardDeleteStore), descendants: subtree}
		svc.unifiedStore = store
		registry := &deletedFolders{}
		svc.registry[entity.StandardKindAlertRule] = registry
		api := &folderAPIDelete{}
		svc.k8sclient = api
		// A link in the subtree and a claim for it.
		claims, _ := newTestClaimClient(newTestClaim("claim", "child"))
		svc.externalResourceClaims = claims
		svc.externalResourceSearcher = &linkCounts{byFolder: map[string]int64{"child": 1}}
		return svc, store, registry, api, cmd, ctx
	}

	t.Run("a forced delete through the cascade is not refused for links, which the cascade removes", func(t *testing.T) {
		svc, store, registry, api, cmd, ctx := setup(t, true, false, true)
		// No claim: only links remain in the subtree.
		svc.externalResourceClaims, _ = newTestClaimClient()

		require.NoError(t, svc.Delete(ctx, cmd))
		require.Equal(t, []string{"folder"}, api.deleted)
		require.Zero(t, registry.calls)
		require.False(t, store.deleted)
	})

	t.Run("a pending claim still refuses the forced delete through the cascade and nothing is deleted", func(t *testing.T) {
		svc, store, registry, api, cmd, ctx := setup(t, true, false, true)
		api.err = folder.ErrFolderHasPendingExternalResources.Errorf("folder has pending external resources")

		require.ErrorIs(t, svc.Delete(ctx, cmd), folder.ErrFolderHasPendingExternalResources)
		require.Zero(t, registry.calls)
		require.False(t, store.deleted)
	})

	for _, tc := range []struct {
		name                  string
		cascade, async, force bool
	}{
		{"a forced delete with the cascade off", false, false, true},
		{"a delete that isn't forced, with the cascade on", true, false, false},
		{"a forced delete under the async cascade", true, true, true},
	} {
		t.Run(tc.name+" is refused up front for links and claims", func(t *testing.T) {
			for _, withClaim := range []bool{false, true} {
				svc, store, registry, api, cmd, ctx := setup(t, tc.cascade, tc.async, tc.force)
				want := folder.ErrFolderNotEmpty
				if withClaim {
					want = folder.ErrFolderHasPendingExternalResources
				} else {
					svc.externalResourceClaims, _ = newTestClaimClient()
				}

				require.ErrorIs(t, svc.Delete(ctx, cmd), want)
				require.Empty(t, api.deleted)
				require.Zero(t, registry.calls)
				require.False(t, store.deleted)
			}
		})
	}
}
