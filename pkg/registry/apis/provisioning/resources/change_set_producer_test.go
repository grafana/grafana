package resources

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/dynamic"

	authlib "github.com/grafana/authlib/types"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/converge/authz"
)

var (
	playlistGroupKind = schema.GroupKind{Group: "playlist.grafana.app", Kind: "Playlist"}
	playlistResource  = schema.GroupVersionResource{Group: "playlist.grafana.app", Version: "v0alpha1", Resource: "playlists"}
	otherUID          = ParseFolder("other/", locationRepo).ID
	dashboardGR       = DashboardResource.GroupResource()
	folderGR          = FolderResource.GroupResource()
)

type producerTest struct {
	*resolverTest
	stored *storedFolders
}

// newProducerTest stores dashboards and playlists in tt.stored, by name.
// Playlists are not folder-scoped.
func newProducerTest(t *testing.T, target provisioning.SyncTargetType, dirs ...string) *producerTest {
	t.Helper()
	tt := &producerTest{
		resolverTest: newResolverTest(t, target, dirs...),
		stored:       &storedFolders{folders: map[string]*unstructured.Unstructured{}, errs: map[string]error{}, gets: map[string]int{}},
	}
	tt.clients.EXPECT().ForKind(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, gvk schema.GroupVersionKind) (dynamic.ResourceInterface, schema.GroupVersionResource, error) {
			switch gvk.GroupKind() {
			case DashboardKind.GroupKind():
				return tt.stored, DashboardResource, nil
			case playlistGroupKind:
				return tt.stored, playlistResource, nil
			}
			return nil, schema.GroupVersionResource{}, fmt.Errorf("unexpected kind %v", gvk)
		}).Maybe()
	supported := append([]SupportedResource{{GroupKind: playlistGroupKind, Capabilities: sets.New[string]()}}, SupportedProvisioningResources...)
	tt.clients.EXPECT().SupportedResources().Return(supported).Maybe()
	return tt
}

func (tt *producerTest) producer() *ChangeSetProducer {
	return NewChangeSetProducer(tt.repo, tt.clients)
}

// storeIn stores the dashboard name in folder.
func (tt *producerTest) storeIn(t *testing.T, name, folder string) {
	t.Helper()
	obj := &unstructured.Unstructured{}
	obj.SetName(name)
	obj.SetGroupVersionKind(DashboardKind)
	meta, err := utils.MetaAccessor(obj)
	require.NoError(t, err)
	meta.SetFolder(folder)
	tt.stored.folders[name] = obj
}

func dashboardFile(name string) []byte {
	return []byte(`{"apiVersion":"dashboard.grafana.app/v1beta1","kind":"Dashboard","metadata":{"name":"` + name + `"},"spec":{"title":"Dashboard"}}`)
}

func playlistFile(name string) []byte {
	return []byte(`{"apiVersion":"playlist.grafana.app/v0alpha1","kind":"Playlist","metadata":{"name":"` + name + `"},"spec":{"title":"Playlist"}}`)
}

func at(loc authz.Location) *authz.Location {
	return &loc
}

func inAncestor(folder string) authz.Location {
	return authz.Location{Folder: folder, Provenance: authz.ProvenanceResolved, Ancestor: true}
}

// requireChanges checks the change set, and that the default rules accept every
// change of it.
func requireChanges(t *testing.T, want []authz.Change, cs authz.ChangeSet, err error) {
	t.Helper()
	require.NoError(t, err)
	require.Equal(t, "default", cs.Namespace)
	require.Equal(t, want, cs.Changes)
	requester := &identity.StaticRequester{Type: authlib.TypeUser, UserID: 42, Namespace: "default"}
	for _, c := range cs.Changes {
		_, err := authz.DefaultRules().Evaluate(t.Context(), requester, c)
		require.NoError(t, err, c.ID)
	}
}

func TestChangeSetProducer_WriteFile(t *testing.T) {
	t.Run("create in the folder of the directory", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.synced(t, teamUID, "team/")

		cs, err := tt.producer().WriteFile(t.Context(), "team/dash.json", dashboardFile("d1"))
		requireChanges(t, []authz.Change{
			{ID: "write:team/dash.json", Action: authz.ActionCreate, Resource: dashboardGR, Name: "d1", Path: "team/dash.json", To: at(observedAt(teamUID))},
		}, cs, err)
	})

	t.Run("update from the stored folder", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.synced(t, teamUID, "team/")
		tt.storeIn(t, "d1", "other")

		cs, err := tt.producer().WriteFile(t.Context(), "team/dash.json", dashboardFile("d1"))
		requireChanges(t, []authz.Change{
			{ID: "write:team/dash.json", Action: authz.ActionUpdate, Resource: dashboardGR, Name: "d1", Path: "team/dash.json", From: at(observedAt("other")), To: at(observedAt(teamUID))},
		}, cs, err)
	})

	t.Run("the general folder is the root", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance)
		tt.storeIn(t, "d1", "general")

		cs, err := tt.producer().WriteFile(t.Context(), "dash.json", dashboardFile("d1"))
		requireChanges(t, []authz.Change{
			{ID: "write:dash.json", Action: authz.ActionUpdate, Resource: dashboardGR, Name: "d1", Path: "dash.json", From: at(observedAt("")), To: at(observedAt(""))},
		}, cs, err)
	})

	t.Run("a folder create for every directory with no folder", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance)

		cs, err := tt.producer().WriteFile(t.Context(), "team/new/dash.json", dashboardFile("d1"))
		requireChanges(t, []authz.Change{
			{ID: "folder:team/", Action: authz.ActionCreate, Resource: folderGR, Name: teamUID, Path: "team/", To: at(observedAt(""))},
			{ID: "folder:team/new/", Action: authz.ActionCreate, Resource: folderGR, Name: newUID, Path: "team/new/", To: at(inAncestor(""))},
			{ID: "write:team/new/dash.json", Action: authz.ActionCreate, Resource: dashboardGR, Name: "d1", Path: "team/new/dash.json", To: at(inAncestor(""))},
		}, cs, err)
	})

	t.Run("a delete of the stored resource the path holds", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.synced(t, teamUID, "team/")
		tt.repo.files["team/dash.json"] = dashboardFile("old")
		tt.storeIn(t, "old", teamUID)

		cs, err := tt.producer().WriteFile(t.Context(), "team/dash.json", dashboardFile("new"))
		requireChanges(t, []authz.Change{
			{ID: "write:team/dash.json", Action: authz.ActionCreate, Resource: dashboardGR, Name: "new", Path: "team/dash.json", To: at(observedAt(teamUID))},
			{ID: "displaced:team/dash.json", Action: authz.ActionDelete, Resource: dashboardGR, Name: "old", Path: "team/dash.json", From: at(observedAt(teamUID))},
		}, cs, err)
	})

	t.Run("no delete when the path holds the same resource or one that is not stored", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.synced(t, teamUID, "team/")
		tt.repo.files["team/dash.json"] = dashboardFile("old")
		tt.repo.files["team/same.json"] = dashboardFile("same")
		tt.storeIn(t, "same", teamUID)
		p := tt.producer()

		cs, err := p.WriteFile(t.Context(), "team/dash.json", dashboardFile("new"))
		require.NoError(t, err)
		require.Len(t, cs.Changes, 1)
		cs, err = p.WriteFile(t.Context(), "team/same.json", dashboardFile("same"))
		require.NoError(t, err)
		require.Len(t, cs.Changes, 1)
	})

	t.Run("a kind that is not folder-scoped is not resolved", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeFolder)

		cs, err := tt.producer().WriteFile(t.Context(), "team/playlist.json", playlistFile("p1"))
		requireChanges(t, []authz.Change{
			{ID: "write:team/playlist.json", Action: authz.ActionCreate, Resource: playlistResource.GroupResource(), Name: "p1", Path: "team/playlist.json", To: at(observedAt(""))},
		}, cs, err)
		require.Empty(t, tt.repo.reads["team/"])
	})

	t.Run("a generated name is a create", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance)

		cs, err := tt.producer().WriteFile(t.Context(), "dash.json", []byte(`{"apiVersion":"dashboard.grafana.app/v1beta1","kind":"Dashboard","metadata":{"generateName":"gen-"},"spec":{}}`))
		requireChanges(t, []authz.Change{
			{ID: "write:dash.json", Action: authz.ActionCreate, Resource: dashboardGR, Name: "gen-", Path: "dash.json", To: at(observedAt(""))},
		}, cs, err)
		require.Empty(t, tt.stored.gets)
	})

	t.Run("a missing repository root folder fails", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeFolder)

		_, err := tt.producer().WriteFile(t.Context(), "dash.json", dashboardFile("d1"))
		require.ErrorIs(t, err, authz.ErrUnknownFolder)
	})
}

func TestChangeSetProducer_DeleteFile(t *testing.T) {
	t.Run("delete from the stored folder", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.repo.files["team/dash.json"] = dashboardFile("d1")
		tt.storeIn(t, "d1", "other")

		cs, err := tt.producer().DeleteFile(t.Context(), "team/dash.json")
		requireChanges(t, []authz.Change{
			{ID: "delete:team/dash.json", Action: authz.ActionDelete, Resource: dashboardGR, Name: "d1", Path: "team/dash.json", From: at(observedAt("other"))},
		}, cs, err)
	})

	t.Run("a resource that is not stored is deleted from the folder of its directory", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.synced(t, teamUID, "team/")
		tt.repo.files["team/dash.json"] = dashboardFile("d1")

		cs, err := tt.producer().DeleteFile(t.Context(), "team/dash.json")
		requireChanges(t, []authz.Change{
			{ID: "delete:team/dash.json", Action: authz.ActionDelete, Resource: dashboardGR, Name: "d1", Path: "team/dash.json", From: at(observedAt(teamUID))},
		}, cs, err)
	})

	t.Run("a resource that is not stored, in a directory with no folder, fails", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.repo.files["team/dash.json"] = dashboardFile("d1")

		_, err := tt.producer().DeleteFile(t.Context(), "team/dash.json")
		require.ErrorIs(t, err, ErrNoStoredLocation)
	})
}

func TestChangeSetProducer_MoveFile(t *testing.T) {
	t.Run("a move that keeps the name moves the resource", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/", "other/")
		tt.synced(t, otherUID, "other/")
		tt.repo.files["team/dash.json"] = dashboardFile("d1")
		tt.storeIn(t, "d1", teamUID)

		cs, err := tt.producer().MoveFile(t.Context(), "team/dash.json", "other/dash.json", nil)
		requireChanges(t, []authz.Change{
			{ID: "write:other/dash.json", Action: authz.ActionUpdate, Resource: dashboardGR, Name: "d1", Path: "other/dash.json", From: at(observedAt(teamUID)), To: at(observedAt(otherUID))},
		}, cs, err)
	})

	t.Run("a move that renames deletes the old resource and creates the new one", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/", "other/")
		tt.synced(t, otherUID, "other/")
		tt.repo.files["team/dash.json"] = dashboardFile("d1")
		tt.storeIn(t, "d1", teamUID)

		cs, err := tt.producer().MoveFile(t.Context(), "team/dash.json", "other/dash.json", dashboardFile("d2"))
		requireChanges(t, []authz.Change{
			{ID: "source:team/dash.json", Action: authz.ActionDelete, Resource: dashboardGR, Name: "d1", Path: "team/dash.json", From: at(observedAt(teamUID))},
			{ID: "write:other/dash.json", Action: authz.ActionCreate, Resource: dashboardGR, Name: "d2", Path: "other/dash.json", To: at(observedAt(otherUID))},
		}, cs, err)
	})
}

func TestChangeSetProducer_Folders(t *testing.T) {
	storeFolder := func(t *testing.T, tt *producerTest, uid, dir, parent string) {
		tt.folders.folders[uid] = inFolder(t, newManagedAncestorFolder(t, tt.cfg, uid, dir), parent)
	}

	t.Run("create in the folder of the parent directory", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.synced(t, teamUID, "team/")

		cs, err := tt.producer().CreateFolder(t.Context(), "team/new/")
		requireChanges(t, []authz.Change{
			{ID: "folder:team/new/", Action: authz.ActionCreate, Resource: folderGR, Name: newUID, Path: "team/new/", To: at(observedAt(teamUID))},
		}, cs, err)
	})

	t.Run("update in its stored parent", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/")
		storeFolder(t, tt, teamUID, "team/", "general")

		cs, err := tt.producer().UpdateFolder(t.Context(), "team/")
		requireChanges(t, []authz.Change{
			{ID: "folder:team/", Action: authz.ActionUpdate, Resource: folderGR, Name: teamUID, Path: "team/", From: at(observedAt("")), To: at(observedAt(""))},
		}, cs, err)
	})

	t.Run("an update of a folder that is not stored creates it", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.repo.files["team/_folder.json"] = folderMetadata("stable-team")

		cs, err := tt.producer().UpdateFolder(t.Context(), "team/")
		requireChanges(t, []authz.Change{
			{ID: "folder:team/", Action: authz.ActionCreate, Resource: folderGR, Name: "stable-team", Path: "team/", To: at(observedAt(""))},
		}, cs, err)
	})

	t.Run("delete from its stored parent", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/")
		storeFolder(t, tt, newUID, "team/new/", teamUID)

		cs, err := tt.producer().DeleteFolder(t.Context(), "team/new/")
		requireChanges(t, []authz.Change{
			{ID: "folder:team/new/", Action: authz.ActionDelete, Resource: folderGR, Name: newUID, Path: "team/new/", From: at(observedAt(teamUID))},
		}, cs, err)
	})

	t.Run("move from its stored parent to the folder of the new parent directory", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/", "other/")
		tt.synced(t, otherUID, "other/")
		storeFolder(t, tt, teamUID, "team/", "")

		cs, err := tt.producer().MoveFolder(t.Context(), "team/", "other/team/")
		requireChanges(t, []authz.Change{
			{ID: "folder:team/", Action: authz.ActionUpdate, Resource: folderGR, Name: teamUID, Path: "other/team/", From: at(observedAt("")), To: at(observedAt(otherUID))},
		}, cs, err)
	})
}
