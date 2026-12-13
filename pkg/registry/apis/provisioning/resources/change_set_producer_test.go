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
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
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
	stored    *storedFolders
	playlists *storedFolders
}

// newProducerTest stores dashboards in tt.stored and playlists in
// tt.playlists, by name, so that a dashboard and a playlist can share a name.
// Playlists are not folder-scoped.
func newProducerTest(t *testing.T, target provisioning.SyncTargetType, dirs ...string) *producerTest {
	t.Helper()
	tt := &producerTest{
		resolverTest: newResolverTest(t, target, dirs...),
		stored:       &storedFolders{folders: map[string]*unstructured.Unstructured{}, errs: map[string]error{}, gets: map[string]int{}},
		playlists:    &storedFolders{folders: map[string]*unstructured.Unstructured{}, errs: map[string]error{}, gets: map[string]int{}},
	}
	tt.clients.EXPECT().ForKind(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, gvk schema.GroupVersionKind) (dynamic.ResourceInterface, schema.GroupVersionResource, error) {
			switch gvk.GroupKind() {
			case DashboardKind.GroupKind():
				return tt.stored, DashboardResource, nil
			case playlistGroupKind:
				return tt.playlists, playlistResource, nil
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
	tt.storeManagedBy(t, name, folder, &utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: tt.cfg.Name})
}

// storeManagedBy stores the dashboard name in folder, with manager, or with no
// manager when it is nil.
func (tt *producerTest) storeManagedBy(t *testing.T, name, folder string, manager *utils.ManagerProperties) {
	t.Helper()
	obj := &unstructured.Unstructured{}
	obj.SetName(name)
	obj.SetGroupVersionKind(DashboardKind)
	meta, err := utils.MetaAccessor(obj)
	require.NoError(t, err)
	meta.SetFolder(folder)
	if manager != nil {
		meta.SetManagerProperties(*manager)
	}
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

	t.Run("a folder create for every directory the write adds to the configured branch", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance)

		cs, err := tt.producer().WriteFile(t.Context(), "team/new/dash.json", dashboardFile("d1"))
		requireChanges(t, []authz.Change{
			{ID: "folder:team/", Action: authz.ActionCreate, Resource: folderGR, Name: teamUID, Path: "team/", To: at(observedAt(""))},
			{ID: "folder:team/new/", Action: authz.ActionCreate, Resource: folderGR, Name: newUID, Path: "team/new/", To: at(inAncestor(""))},
			{ID: "write:team/new/dash.json", Action: authz.ActionCreate, Resource: dashboardGR, Name: "d1", Path: "team/new/dash.json", To: at(inAncestor(""))},
		}, cs, err)
	})

	t.Run("no folder create for a directory that the configured branch has and storage does not yet", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "a/")

		cs, err := tt.producer().WriteFile(t.Context(), "a/d.json", dashboardFile("d1"))
		requireChanges(t, []authz.Change{
			{ID: "write:a/d.json", Action: authz.ActionCreate, Resource: dashboardGR, Name: "d1", Path: "a/d.json", To: at(inAncestor(""))},
		}, cs, err)
	})

	t.Run("a folder create only for the directory the write adds below one that storage does not have yet", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "a/")
		addedUID := ParseFolder("a/new/", locationRepo).ID

		cs, err := tt.producer().WriteFile(t.Context(), "a/new/d.json", dashboardFile("d1"))
		requireChanges(t, []authz.Change{
			{ID: "folder:a/new/", Action: authz.ActionCreate, Resource: folderGR, Name: addedUID, Path: "a/new/", To: at(inAncestor(""))},
			{ID: "write:a/new/d.json", Action: authz.ActionCreate, Resource: dashboardGR, Name: "d1", Path: "a/new/d.json", To: at(inAncestor(""))},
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

	t.Run("a write that changes the kind at the path and keeps the name deletes the old resource", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.synced(t, teamUID, "team/")
		tt.repo.files["team/x.json"] = dashboardFile("x")
		tt.storeIn(t, "x", teamUID)

		cs, err := tt.producer().WriteFile(t.Context(), "team/x.json", playlistFile("x"))
		requireChanges(t, []authz.Change{
			{ID: "write:team/x.json", Action: authz.ActionCreate, Resource: playlistResource.GroupResource(), Name: "x", Path: "team/x.json", To: at(authz.Location{Provenance: authz.ProvenanceObserved})},
			{ID: "displaced:team/x.json", Action: authz.ActionDelete, Resource: dashboardGR, Name: "x", Path: "team/x.json", From: at(observedAt(teamUID))},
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

	t.Run("a kind that is not folder-scoped, at the root, is not resolved", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeFolder)

		cs, err := tt.producer().WriteFile(t.Context(), "playlist.json", playlistFile("p1"))
		requireChanges(t, []authz.Change{
			{ID: "write:playlist.json", Action: authz.ActionCreate, Resource: playlistResource.GroupResource(), Name: "p1", Path: "playlist.json", To: at(observedAt(""))},
		}, cs, err)
		require.Empty(t, tt.folders.gets)
	})

	t.Run("a kind that is not folder-scoped has no folder", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.synced(t, teamUID, "team/")

		cs, err := tt.producer().WriteFile(t.Context(), "team/playlist.json", playlistFile("p1"))
		requireChanges(t, []authz.Change{
			{ID: "write:team/playlist.json", Action: authz.ActionCreate, Resource: playlistResource.GroupResource(), Name: "p1", Path: "team/playlist.json", To: at(observedAt(""))},
		}, cs, err)
		require.Equal(t, map[string]int{teamUID: 1}, tt.folders.gets, "the facts of the directory are read once")
	})

	t.Run("a kind that is not folder-scoped does not create a directory on the branch with no folder", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/")

		cs, err := tt.producer().WriteFile(t.Context(), "team/playlist.json", playlistFile("p1"))
		requireChanges(t, []authz.Change{
			{ID: "write:team/playlist.json", Action: authz.ActionCreate, Resource: playlistResource.GroupResource(), Name: "p1", Path: "team/playlist.json", To: at(observedAt(""))},
		}, cs, err)
	})

	t.Run("a kind that is not folder-scoped is not checked against the folder of a directory on the branch", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeFolder, "c/")
		tt.repo.files["c/_folder.json"] = folderMetadata("stable-a")
		tt.folders.folders["stable-a"] = newManagedAncestorFolder(t, tt.cfg, "stable-a", "a/")

		cs, err := tt.producer().WriteFile(t.Context(), "c/playlist.json", playlistFile("p1"))
		requireChanges(t, []authz.Change{
			{ID: "write:c/playlist.json", Action: authz.ActionCreate, Resource: playlistResource.GroupResource(), Name: "p1", Path: "c/playlist.json", To: at(observedAt(""))},
		}, cs, err)
	})

	t.Run("a kind that is not folder-scoped creates only the directories the write adds to the branch", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/")

		cs, err := tt.producer().WriteFile(t.Context(), "team/new/playlist.json", playlistFile("p1"))
		requireChanges(t, []authz.Change{
			{ID: "folder:team/new/", Action: authz.ActionCreate, Resource: folderGR, Name: newUID, Path: "team/new/", To: at(inAncestor(""))},
			{ID: "write:team/new/playlist.json", Action: authz.ActionCreate, Resource: playlistResource.GroupResource(), Name: "p1", Path: "team/new/playlist.json", To: at(observedAt(""))},
		}, cs, err)
	})

	t.Run("a kind that is not folder-scoped in a new directory needs the repository root folder", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeFolder)

		_, err := tt.producer().WriteFile(t.Context(), "team/playlist.json", playlistFile("p1"))
		require.ErrorIs(t, err, ErrUnknownFolder)
	})

	t.Run("a kind that is not folder-scoped creates the directories with no folder", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance)

		cs, err := tt.producer().WriteFile(t.Context(), "team/new/playlist.json", playlistFile("p1"))
		requireChanges(t, []authz.Change{
			{ID: "folder:team/", Action: authz.ActionCreate, Resource: folderGR, Name: teamUID, Path: "team/", To: at(observedAt(""))},
			{ID: "folder:team/new/", Action: authz.ActionCreate, Resource: folderGR, Name: newUID, Path: "team/new/", To: at(inAncestor(""))},
			{ID: "write:team/new/playlist.json", Action: authz.ActionCreate, Resource: playlistResource.GroupResource(), Name: "p1", Path: "team/new/playlist.json", To: at(observedAt(""))},
		}, cs, err)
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
		require.ErrorIs(t, err, ErrUnknownFolder)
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

	t.Run("a move that renames a resource that is not in storage deletes it in the folder of its directory", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/", "other/")
		tt.synced(t, teamUID, "team/")
		tt.synced(t, otherUID, "other/")
		tt.repo.files["team/dash.json"] = dashboardFile("d1")

		cs, err := tt.producer().MoveFile(t.Context(), "team/dash.json", "other/dash.json", dashboardFile("d2"))
		requireChanges(t, []authz.Change{
			{ID: "source:team/dash.json", Action: authz.ActionDelete, Resource: dashboardGR, Name: "d1", Path: "team/dash.json", From: at(observedAt(teamUID))},
			{ID: "write:other/dash.json", Action: authz.ActionCreate, Resource: dashboardGR, Name: "d2", Path: "other/dash.json", To: at(observedAt(otherUID))},
		}, cs, err)
	})

	t.Run("a move that renames a resource that is not in storage, from a directory with no folder, is ErrNoStoredLocation", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/", "other/")
		tt.synced(t, otherUID, "other/")
		tt.repo.files["team/dash.json"] = dashboardFile("d1")

		_, err := tt.producer().MoveFile(t.Context(), "team/dash.json", "other/dash.json", dashboardFile("d2"))
		require.ErrorIs(t, err, ErrNoStoredLocation)
	})

	t.Run("a move that changes the kind and keeps the name deletes the old resource and creates the new one", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/", "other/")
		tt.synced(t, otherUID, "other/")
		tt.repo.files["team/x.json"] = dashboardFile("x")
		tt.storeIn(t, "x", teamUID)

		cs, err := tt.producer().MoveFile(t.Context(), "team/x.json", "other/x.json", playlistFile("x"))
		requireChanges(t, []authz.Change{
			{ID: "source:team/x.json", Action: authz.ActionDelete, Resource: dashboardGR, Name: "x", Path: "team/x.json", From: at(observedAt(teamUID))},
			{ID: "write:other/x.json", Action: authz.ActionCreate, Resource: playlistResource.GroupResource(), Name: "x", Path: "other/x.json", To: at(authz.Location{Provenance: authz.ProvenanceObserved})},
		}, cs, err)
	})

	t.Run("a move of a kind that is not folder-scoped creates the directories with no folder", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance)
		tt.repo.files["playlist.json"] = playlistFile("p1")

		cs, err := tt.producer().MoveFile(t.Context(), "playlist.json", "team/playlist.json", nil)
		requireChanges(t, []authz.Change{
			{ID: "folder:team/", Action: authz.ActionCreate, Resource: folderGR, Name: teamUID, Path: "team/", To: at(observedAt(""))},
			{ID: "write:team/playlist.json", Action: authz.ActionCreate, Resource: playlistResource.GroupResource(), Name: "p1", Path: "team/playlist.json", To: at(observedAt(""))},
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

	t.Run("an update of a folder that the configured branch holds at another path is an update in its stored parent", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "other/", "other/team/")
		tt.repo.files["other/team/_folder.json"] = folderMetadata("stable-team")
		storeFolder(t, tt, "stable-team", "team/", "")

		cs, err := tt.producer().UpdateFolder(t.Context(), "other/team/")
		requireChanges(t, []authz.Change{
			{ID: "folder:other/team/", Action: authz.ActionUpdate, Resource: folderGR, Name: "stable-team", Path: "other/team/", From: at(observedAt("")), To: at(observedAt(""))},
		}, cs, err)
	})

	t.Run("an update of a directory whose UID another directory also has is an update of that folder in its stored parent", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/", "copy/")
		tt.repo.files["team/_folder.json"] = folderMetadata("stable-team")
		tt.repo.files["copy/_folder.json"] = folderMetadata("stable-team")
		storeFolder(t, tt, "stable-team", "team/", "")

		cs, err := tt.producer().UpdateFolder(t.Context(), "copy/")
		requireChanges(t, []authz.Change{
			{ID: "folder:copy/", Action: authz.ActionUpdate, Resource: folderGR, Name: "stable-team", Path: "copy/", From: at(observedAt("")), To: at(observedAt(""))},
		}, cs, err)
	})

	t.Run("an update on another branch of a folder that the configured branch holds at another path is an update in its stored parent", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "other/", "other/team/")
		tt.repo.files["other/team/_folder.json"] = folderMetadata("stable-team")
		storeFolder(t, tt, "stable-team", "team/", "")

		cs, err := tt.producerOn("feat", nil).UpdateFolder(t.Context(), "other/team/")
		requireChanges(t, []authz.Change{
			{ID: "folder:other/team/", Action: authz.ActionUpdate, Resource: folderGR, Name: "stable-team", Path: "other/team/", From: at(observedAt("")), To: at(observedAt(""))},
		}, cs, err)
	})

	t.Run("an update of a folder that the configured branch holds in another parent is an update in its stored parent", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "other/", "other/team/")
		tt.synced(t, otherUID, "other/")
		tt.repo.files["other/team/_folder.json"] = folderMetadata("stable-team")
		storeFolder(t, tt, "stable-team", "other/team/", "")

		cs, err := tt.producer().UpdateFolder(t.Context(), "other/team/")
		requireChanges(t, []authz.Change{
			{ID: "folder:other/team/", Action: authz.ActionUpdate, Resource: folderGR, Name: "stable-team", Path: "other/team/", From: at(observedAt("")), To: at(observedAt(""))},
		}, cs, err)
	})

	t.Run("an update on another branch of a folder that the configured branch holds in another parent is an update in its stored parent", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "other/", "other/team/")
		tt.synced(t, otherUID, "other/")
		tt.repo.files["other/team/_folder.json"] = folderMetadata("stable-team")
		storeFolder(t, tt, "stable-team", "other/team/", "")

		cs, err := tt.producerOn("feat", nil).UpdateFolder(t.Context(), "other/team/")
		requireChanges(t, []authz.Change{
			{ID: "folder:other/team/", Action: authz.ActionUpdate, Resource: folderGR, Name: "stable-team", Path: "other/team/", From: at(observedAt("")), To: at(observedAt(""))},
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

	t.Run("a move of a folder whose _folder.json keeps the hash of its path moves it", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/", "other/")
		tt.synced(t, otherUID, "other/")
		tt.repo.files["team/_folder.json"] = folderMetadata(teamUID)
		storeFolder(t, tt, teamUID, "team/", "")

		cs, err := tt.producer().MoveFolder(t.Context(), "team/", "other/team/")
		requireChanges(t, []authz.Change{
			{ID: "folder:team/", Action: authz.ActionUpdate, Resource: folderGR, Name: teamUID, Path: "other/team/", From: at(observedAt("")), To: at(observedAt(otherUID))},
		}, cs, err)
	})

	t.Run("a move of a folder with _folder.json moves it from its stored parent to the folder of the new parent directory", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/", "other/")
		tt.synced(t, otherUID, "other/")
		tt.repo.files["team/_folder.json"] = folderMetadata("stable-team")
		storeFolder(t, tt, "stable-team", "team/", "")

		cs, err := tt.producer().MoveFolder(t.Context(), "team/", "other/team/")
		requireChanges(t, []authz.Change{
			{ID: "folder:team/", Action: authz.ActionUpdate, Resource: folderGR, Name: "stable-team", Path: "other/team/", From: at(observedAt("")), To: at(observedAt(otherUID))},
		}, cs, err)
	})

	t.Run("a move of a folder without _folder.json deletes it and creates the folder of the new path", func(t *testing.T) {
		movedUID := ParseFolder("other/team/", locationRepo).ID
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/", "other/")
		tt.synced(t, otherUID, "other/")
		storeFolder(t, tt, teamUID, "team/", "")

		cs, err := tt.producer().MoveFolder(t.Context(), "team/", "other/team/")
		requireChanges(t, []authz.Change{
			{ID: "folder:team/", Action: authz.ActionDelete, Resource: folderGR, Name: teamUID, Path: "team/", From: at(observedAt(""))},
			{ID: "folder:other/team/", Action: authz.ActionCreate, Resource: folderGR, Name: movedUID, Path: "other/team/", To: at(observedAt(otherUID))},
		}, cs, err)
	})

	t.Run("a rename of a folder without _folder.json in the same parent deletes it and creates the folder of the new path", func(t *testing.T) {
		renamedUID := ParseFolder("renamed/", locationRepo).ID
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/")
		storeFolder(t, tt, teamUID, "team/", "")

		cs, err := tt.producer().MoveFolder(t.Context(), "team/", "renamed/")
		requireChanges(t, []authz.Change{
			{ID: "folder:team/", Action: authz.ActionDelete, Resource: folderGR, Name: teamUID, Path: "team/", From: at(observedAt(""))},
			{ID: "folder:renamed/", Action: authz.ActionCreate, Resource: folderGR, Name: renamedUID, Path: "renamed/", To: at(observedAt(""))},
		}, cs, err)
	})

	t.Run("a move of a folder without _folder.json that is not stored creates the folder of the new path", func(t *testing.T) {
		movedUID := ParseFolder("other/team/", locationRepo).ID
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/", "other/")
		tt.synced(t, otherUID, "other/")

		cs, err := tt.producer().MoveFolder(t.Context(), "team/", "other/team/")
		requireChanges(t, []authz.Change{
			{ID: "folder:other/team/", Action: authz.ActionCreate, Resource: folderGR, Name: movedUID, Path: "other/team/", To: at(observedAt(otherUID))},
		}, cs, err)
	})

	// On another branch, whether the source directory has a _folder.json is
	// read from the configured branch, not from the branch of the write.
	t.Run("a move on another branch that adds _folder.json to a folder without one deletes it and creates the folder of the new path", func(t *testing.T) {
		movedUID := ParseFolder("other/team/", locationRepo).ID
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/", "other/")
		tt.synced(t, otherUID, "other/")
		storeFolder(t, tt, teamUID, "team/", "")
		files := map[string][]byte{"team/_folder.json": folderMetadata(teamUID)}

		cs, err := tt.producerOn("work", files).MoveFolder(t.Context(), "team/", "other/team/")
		requireChanges(t, []authz.Change{
			{ID: "folder:team/", Action: authz.ActionDelete, Resource: folderGR, Name: teamUID, Path: "team/", From: at(observedAt(""))},
			{ID: "folder:other/team/", Action: authz.ActionCreate, Resource: folderGR, Name: movedUID, Path: "other/team/", To: at(observedAt(otherUID))},
		}, cs, err)
	})

	t.Run("a move on another branch that removes _folder.json from a folder with one moves it", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/", "other/")
		tt.synced(t, otherUID, "other/")
		tt.repo.files["team/_folder.json"] = folderMetadata("stable-team")
		storeFolder(t, tt, "stable-team", "team/", "")

		cs, err := tt.producerOn("work", map[string][]byte{}).MoveFolder(t.Context(), "team/", "other/team/")
		requireChanges(t, []authz.Change{
			{ID: "folder:team/", Action: authz.ActionUpdate, Resource: folderGR, Name: "stable-team", Path: "other/team/", From: at(observedAt("")), To: at(observedAt(otherUID))},
		}, cs, err)
	})
}

// workingBranchRepo adds the branch "work", which holds files, to a
// branchRepo. Any other branch does not exist.
type workingBranchRepo struct {
	*branchRepo
	files map[string][]byte
}

func (w *workingBranchRepo) Read(ctx context.Context, path, ref string) (*repository.FileInfo, error) {
	switch ref {
	case "":
		return w.branchRepo.Read(ctx, path, ref)
	case "work":
		if data, ok := w.files[path]; ok {
			return &repository.FileInfo{Path: path, Data: data}, nil
		}
		return nil, repository.ErrFileNotFound
	}
	return nil, repository.ErrRefNotFound
}

// producerOn returns the producer of a write to ref, in a repository whose
// branch "work" holds files.
func (tt *producerTest) producerOn(ref string, files map[string][]byte) *ChangeSetProducer {
	return NewChangeSetProducer(&workingBranchRepo{branchRepo: tt.repo, files: files}, tt.clients).OnRef(ref)
}

// The configured branch holds x/ with the folder stable-x, which storage keeps
// at the root. The working branch has moved x/ to b/x/.
func TestChangeSetProducer_WorkingBranch(t *testing.T) {
	movedUID := ParseFolder("b/x/", locationRepo).ID
	bUID := ParseFolder("b/", locationRepo).ID
	setup := func(t *testing.T) *producerTest {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "x/")
		tt.repo.files["x/_folder.json"] = folderMetadata("stable-x")
		tt.folders.folders["stable-x"] = newManagedAncestorFolder(t, tt.cfg, "stable-x", "x/")
		return tt
	}
	moved := func(folderJSON []byte) map[string][]byte {
		files := map[string][]byte{"b/x/dash.json": dashboardFile("xdash")}
		if folderJSON != nil {
			files["b/x/_folder.json"] = folderJSON
		}
		return files
	}

	// The branch's _folder.json never names the folder: only the configured
	// branch does.
	branchFolderJSON := map[string]func(t *testing.T, tt *producerTest) []byte{
		"with the UID of this repository's folder": func(*testing.T, *producerTest) []byte {
			return folderMetadata("stable-x")
		},
		"without _folder.json": func(*testing.T, *producerTest) []byte { return nil },
		"with a UID that Grafana does not have": func(*testing.T, *producerTest) []byte {
			return folderMetadata("unknown")
		},
		"with the UID of another manager's folder": func(t *testing.T, tt *producerTest) []byte {
			tt.folders.folders["foreign"] = folderManagedBy(t, "foreign", "b/x/", &utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "other-repo"})
			return folderMetadata("foreign")
		},
	}
	for name, folderJSON := range branchFolderJSON {
		t.Run("a moved directory "+name+" is a new folder", func(t *testing.T) {
			tt := setup(t)
			p := tt.producerOn("work", moved(folderJSON(t, tt)))

			cs, err := p.UpdateFolder(t.Context(), "b/x/")
			requireChanges(t, []authz.Change{
				{ID: "folder:b/", Action: authz.ActionCreate, Resource: folderGR, Name: bUID, Path: "b/", To: at(observedAt(""))},
				{ID: "folder:b/x/", Action: authz.ActionCreate, Resource: folderGR, Name: movedUID, Path: "b/x/", To: at(inAncestor(""))},
			}, cs, err)

			cs, err = p.WriteFile(t.Context(), "b/x/new.json", dashboardFile("new"))
			requireChanges(t, []authz.Change{
				{ID: "folder:b/", Action: authz.ActionCreate, Resource: folderGR, Name: bUID, Path: "b/", To: at(observedAt(""))},
				{ID: "folder:b/x/", Action: authz.ActionCreate, Resource: folderGR, Name: movedUID, Path: "b/x/", To: at(inAncestor(""))},
				{ID: "write:b/x/new.json", Action: authz.ActionCreate, Resource: dashboardGR, Name: "new", Path: "b/x/new.json", To: at(inAncestor(""))},
			}, cs, err)

			cs, err = p.MoveFolder(t.Context(), "b/x/", "c/x/")
			requireChanges(t, []authz.Change{
				{ID: "folder:c/", Action: authz.ActionCreate, Resource: folderGR, Name: ParseFolder("c/", locationRepo).ID, Path: "c/", To: at(observedAt(""))},
				{ID: "folder:c/x/", Action: authz.ActionCreate, Resource: folderGR, Name: ParseFolder("c/x/", locationRepo).ID, Path: "c/x/", To: at(inAncestor(""))},
			}, cs, err)

			_, err = p.DeleteFolder(t.Context(), "b/x/")
			require.ErrorIs(t, err, ErrNoStoredLocation)
		})
	}

	t.Run("a directory that the configured branch has keeps its folder", func(t *testing.T) {
		subUID := ParseFolder("x/sub/", locationRepo).ID
		tt := setup(t)
		tt.repo.dirs["x/sub/"] = true
		tt.folders.folders[subUID] = inFolder(t, newManagedAncestorFolder(t, tt.cfg, subUID, "x/sub/"), "stable-x")
		files := map[string][]byte{"x/_folder.json": folderMetadata("stable-x")}

		cs, err := tt.producerOn("work", files).WriteFile(t.Context(), "x/sub/new.json", dashboardFile("new"))
		requireChanges(t, []authz.Change{
			{ID: "write:x/sub/new.json", Action: authz.ActionCreate, Resource: dashboardGR, Name: "new", Path: "x/sub/new.json", To: at(observedAt(subUID))},
		}, cs, err)
	})

	t.Run("the branch's _folder.json does not replace the folder the configured branch has", func(t *testing.T) {
		tt := setup(t)
		tt.folders.folders["stable-other"] = newManagedAncestorFolder(t, tt.cfg, "stable-other", "other/")
		files := map[string][]byte{"x/_folder.json": folderMetadata("stable-other")}

		cs, err := tt.producerOn("work", files).WriteFile(t.Context(), "x/new.json", dashboardFile("new"))
		requireChanges(t, []authz.Change{
			{ID: "write:x/new.json", Action: authz.ActionCreate, Resource: dashboardGR, Name: "new", Path: "x/new.json", To: at(observedAt("stable-x"))},
		}, cs, err)
	})

	t.Run("the configured branch does not read another branch", func(t *testing.T) {
		tt := setup(t)

		cs, err := tt.producerOn("", moved(folderMetadata("stable-x"))).WriteFile(t.Context(), "b/x/new.json", dashboardFile("new"))
		requireChanges(t, []authz.Change{
			{ID: "folder:b/", Action: authz.ActionCreate, Resource: folderGR, Name: bUID, Path: "b/", To: at(observedAt(""))},
			{ID: "folder:b/x/", Action: authz.ActionCreate, Resource: folderGR, Name: movedUID, Path: "b/x/", To: at(inAncestor(""))},
			{ID: "write:b/x/new.json", Action: authz.ActionCreate, Resource: dashboardGR, Name: "new", Path: "b/x/new.json", To: at(inAncestor(""))},
		}, cs, err)
	})
}

// The configured branch no longer has gone/, and storage still keeps the folder
// of gone/, named by the hash of its path, until the next sync.
func TestChangeSetProducer_RemovedDirectoryOnWorkingBranch(t *testing.T) {
	goneUID := ParseFolder("gone/", locationRepo).ID
	setup := func(t *testing.T) *ChangeSetProducer {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance)
		tt.synced(t, goneUID, "gone/")
		return tt.producerOn("work", map[string][]byte{"gone/dash.json": dashboardFile("gone-dash")})
	}

	t.Run("a metadata update creates the folder", func(t *testing.T) {
		cs, err := setup(t).UpdateFolder(t.Context(), "gone/")
		requireChanges(t, []authz.Change{
			{ID: "folder:gone/", Action: authz.ActionCreate, Resource: folderGR, Name: goneUID, Path: "gone/", To: at(observedAt(""))},
		}, cs, err)
	})

	t.Run("a move creates the folder of the new path", func(t *testing.T) {
		cs, err := setup(t).MoveFolder(t.Context(), "gone/", "moved/")
		requireChanges(t, []authz.Change{
			{ID: "folder:moved/", Action: authz.ActionCreate, Resource: folderGR, Name: ParseFolder("moved/", locationRepo).ID, Path: "moved/", To: at(observedAt(""))},
		}, cs, err)
	})

	t.Run("a delete is the delete of a folder that is not stored, in the folder of its parent", func(t *testing.T) {
		cs, err := setup(t).DeleteFolder(t.Context(), "gone/")
		requireChanges(t, []authz.Change{
			{ID: "folder:gone/", Action: authz.ActionDelete, Resource: folderGR, Name: goneUID, Path: "gone/", From: at(observedAt(""))},
		}, cs, err)
	})
}

// The configured branch has moved x/ to b/x/ and storage still keeps the
// folder stable-x at the root, for x/.
func TestChangeSetProducer_ConfiguredBranchAhead(t *testing.T) {
	setup := func(t *testing.T) *producerTest {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "b/", "b/x/")
		tt.repo.files["b/x/_folder.json"] = folderMetadata("stable-x")
		tt.repo.files["d.json"] = dashboardFile("d")
		tt.folders.folders["stable-x"] = newManagedAncestorFolder(t, tt.cfg, "stable-x", "x/")
		tt.storeIn(t, "d", "")
		return tt
	}

	t.Run("a write to the configured branch uses the folder where storage keeps it", func(t *testing.T) {
		tt := setup(t)
		cs, err := tt.producer().UpdateFolder(t.Context(), "b/x/")
		requireChanges(t, []authz.Change{
			{ID: "folder:b/x/", Action: authz.ActionUpdate, Resource: folderGR, Name: "stable-x", Path: "b/x/", From: at(observedAt("")), To: at(observedAt(""))},
		}, cs, err)
		cs, err = tt.producer().WriteFile(t.Context(), "b/x/new.json", dashboardFile("new"))
		requireChanges(t, []authz.Change{
			{ID: "write:b/x/new.json", Action: authz.ActionCreate, Resource: dashboardGR, Name: "new", Path: "b/x/new.json", To: at(observedAt("stable-x"))},
		}, cs, err)
		cs, err = tt.producer().MoveFile(t.Context(), "d.json", "b/x/d.json", nil)
		requireChanges(t, []authz.Change{
			{ID: "write:b/x/d.json", Action: authz.ActionUpdate, Resource: dashboardGR, Name: "d", Path: "b/x/d.json", From: at(observedAt("")), To: at(observedAt("stable-x"))},
		}, cs, err)
	})

	t.Run("a dashboard in the moved directory, in a repository that syncs, is created in the stored folder only", func(t *testing.T) {
		tt := setup(t)
		tt.cfg.Spec.Sync.Enabled = true
		cs, err := tt.producer().WriteFile(t.Context(), "b/x/dash.json", dashboardFile("xdash"))
		requireChanges(t, []authz.Change{
			{ID: "write:b/x/dash.json", Action: authz.ActionCreate, Resource: dashboardGR, Name: "xdash", Path: "b/x/dash.json", To: at(observedAt("stable-x"))},
		}, cs, err)
	})

	t.Run("an update on another branch is an update in its stored parent", func(t *testing.T) {
		tt := setup(t)
		cs, err := tt.producerOn("feat", nil).UpdateFolder(t.Context(), "b/x/")
		requireChanges(t, []authz.Change{
			{ID: "folder:b/x/", Action: authz.ActionUpdate, Resource: folderGR, Name: "stable-x", Path: "b/x/", From: at(observedAt("")), To: at(observedAt(""))},
		}, cs, err)
	})

	t.Run("a dashboard on another branch is created in the stored folder", func(t *testing.T) {
		tt := setup(t)
		cs, err := tt.producerOn("feat", nil).WriteFile(t.Context(), "b/x/new.json", dashboardFile("new"))
		requireChanges(t, []authz.Change{
			{ID: "write:b/x/new.json", Action: authz.ActionCreate, Resource: dashboardGR, Name: "new", Path: "b/x/new.json", To: at(observedAt("stable-x"))},
		}, cs, err)
	})

	t.Run("a move on another branch moves the dashboard to the stored folder", func(t *testing.T) {
		tt := setup(t)
		cs, err := tt.producerOn("feat", nil).MoveFile(t.Context(), "d.json", "b/x/d.json", nil)
		requireChanges(t, []authz.Change{
			{ID: "write:b/x/d.json", Action: authz.ActionUpdate, Resource: dashboardGR, Name: "d", Path: "b/x/d.json", From: at(observedAt("")), To: at(observedAt("stable-x"))},
		}, cs, err)
	})
}

// The configured branch holds team/ with a UID that names another
// repository's folder.
func TestChangeSetProducer_ForeignFolder(t *testing.T) {
	setup := func(t *testing.T) *producerTest {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.repo.files["team/_folder.json"] = folderMetadata("foreign")
		tt.folders.folders["foreign"] = folderManagedBy(t, "foreign", "team/", &utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "other-repo"})
		return tt
	}

	t.Run("a write to the configured branch of a repository that does not sync is checked at the nearest folder of this repository", func(t *testing.T) {
		tt := setup(t)
		cs, err := tt.producer().WriteFile(t.Context(), "team/new.json", dashboardFile("new"))
		requireChanges(t, []authz.Change{
			{ID: "write:team/new.json", Action: authz.ActionCreate, Resource: dashboardGR, Name: "new", Path: "team/new.json", To: at(inAncestor(""))},
		}, cs, err)
		// The folder of another manager is not team/'s folder: the update is
		// checked as the create of team/'s folder.
		cs, err = tt.producer().UpdateFolder(t.Context(), "team/")
		requireChanges(t, []authz.Change{
			{ID: "folder:team/", Action: authz.ActionCreate, Resource: folderGR, Name: "foreign", Path: "team/", To: at(observedAt(""))},
		}, cs, err)
	})

	t.Run("on the configured branch of a repository that syncs, a write into that folder is a folder conflict", func(t *testing.T) {
		tt := setup(t)
		tt.cfg.Spec.Sync.Enabled = true
		tt.repo.files["d.json"] = dashboardFile("d")
		tt.storeIn(t, "d", "")

		_, err := tt.producer().WriteFile(t.Context(), "team/new.json", dashboardFile("new"))
		require.ErrorIs(t, err, ErrFolderConflict)
		_, err = tt.producer().UpdateFolder(t.Context(), "team/")
		require.ErrorIs(t, err, ErrFolderConflict)
		_, err = tt.producer().CreateFolder(t.Context(), "team/sub/")
		require.ErrorIs(t, err, ErrFolderConflict)
		_, err = tt.producer().MoveFile(t.Context(), "d.json", "team/d.json", nil)
		require.ErrorIs(t, err, ErrFolderConflict)
	})

	t.Run("on the configured branch of a repository that syncs, a folder of another manager above a folder of this repository is a folder conflict", func(t *testing.T) {
		tt := setup(t)
		tt.cfg.Spec.Sync.Enabled = true
		tt.repo.dirs["team/sub/"] = true
		subUID := ParseFolder("team/sub/", locationRepo).ID
		tt.folders.folders[subUID] = inFolder(t, newManagedAncestorFolder(t, tt.cfg, subUID, "team/sub/"), "foreign")

		_, err := tt.producer().WriteFile(t.Context(), "team/sub/new.json", dashboardFile("new"))
		require.ErrorIs(t, err, ErrFolderConflict)
	})

	t.Run("the check reads nothing more than resolving the path", func(t *testing.T) {
		reads := func(t *testing.T, syncEnabled bool) (map[string]int, map[string]int) {
			tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/")
			tt.synced(t, teamUID, "team/")
			tt.cfg.Spec.Sync.Enabled = syncEnabled
			_, err := tt.producer().WriteFile(t.Context(), "team/new/sub/dash.json", dashboardFile("new"))
			require.NoError(t, err)
			return tt.repo.reads, tt.folders.gets
		}
		offReads, offGets := reads(t, false)
		onReads, onGets := reads(t, true)
		require.Equal(t, offReads, onReads)
		require.Equal(t, map[string]int{teamUID: 1, newUID: 1}, offGets)
		require.Equal(t, offGets, onGets)
	})

	t.Run("on the configured branch of a repository that syncs, writes that do not write into that folder are no folder conflict", func(t *testing.T) {
		tt := setup(t)
		tt.cfg.Spec.Sync.Enabled = true
		tt.repo.files["team/dash.json"] = dashboardFile("xdash")
		tt.storeIn(t, "xdash", "foreign")
		tt.repo.files["team/unstored.json"] = dashboardFile("unstored")

		cs, err := tt.producer().WriteFile(t.Context(), "team/p.json", playlistFile("p"))
		requireChanges(t, []authz.Change{
			{ID: "write:team/p.json", Action: authz.ActionCreate, Resource: playlistResource.GroupResource(), Name: "p", Path: "team/p.json", To: at(authz.Location{Provenance: authz.ProvenanceObserved})},
		}, cs, err)
		cs, err = tt.producer().WriteFile(t.Context(), "team/new/p.json", playlistFile("p"))
		requireChanges(t, []authz.Change{
			{ID: "folder:team/new/", Action: authz.ActionCreate, Resource: folderGR, Name: ParseFolder("team/new/", locationRepo).ID, Path: "team/new/", To: at(inAncestor(""))},
			{ID: "write:team/new/p.json", Action: authz.ActionCreate, Resource: playlistResource.GroupResource(), Name: "p", Path: "team/new/p.json", To: at(authz.Location{Provenance: authz.ProvenanceObserved})},
		}, cs, err)
		cs, err = tt.producer().DeleteFile(t.Context(), "team/dash.json")
		requireChanges(t, []authz.Change{
			{ID: "delete:team/dash.json", Action: authz.ActionDelete, Resource: dashboardGR, Name: "xdash", Path: "team/dash.json", From: at(observedAt("foreign"))},
		}, cs, err)
		_, err = tt.producer().DeleteFile(t.Context(), "team/unstored.json")
		require.ErrorIs(t, err, ErrNoStoredLocation, "the directory has no folder of this repository")
		cs, err = tt.producer().MoveFile(t.Context(), "team/dash.json", "moved.json", nil)
		requireChanges(t, []authz.Change{
			{ID: "write:moved.json", Action: authz.ActionUpdate, Resource: dashboardGR, Name: "xdash", Path: "moved.json", From: at(observedAt("foreign")), To: at(observedAt(""))},
		}, cs, err)
	})

	t.Run("a folder of another kind of manager with the repository's identity is a folder conflict", func(t *testing.T) {
		tt := setup(t)
		tt.cfg.Spec.Sync.Enabled = true
		tt.folders.folders["foreign"] = folderManagedBy(t, "foreign", "team/", &utils.ManagerProperties{Kind: utils.ManagerKindTerraform, Identity: locationRepo})

		_, err := tt.producer().WriteFile(t.Context(), "team/new.json", dashboardFile("new"))
		require.ErrorIs(t, err, ErrFolderConflict)
	})

	t.Run("in a folder repository without its root folder, an update of a stored folder needs the root folder like a write", func(t *testing.T) {
		for _, syncEnabled := range []bool{true, false} {
			tt := newProducerTest(t, provisioning.SyncTargetTypeFolder, "team/")
			tt.cfg.Spec.Sync.Enabled = syncEnabled
			tt.repo.files["team/_folder.json"] = folderMetadata("foreign")
			tt.folders.folders["foreign"] = folderManagedBy(t, "foreign", "team/", &utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "other-repo"})

			_, err := tt.producer().UpdateFolder(t.Context(), "team/")
			require.ErrorIs(t, err, ErrUnknownFolder)
			require.NotErrorIs(t, err, ErrFolderConflict)
			_, err = tt.producer().WriteFile(t.Context(), "team/new.json", dashboardFile("new"))
			require.ErrorIs(t, err, ErrUnknownFolder)
		}
	})

	t.Run("a write to another branch is checked at the nearest folder, without a create of a directory the configured branch has", func(t *testing.T) {
		tt := setup(t)
		cs, err := tt.producerOn("feat", nil).WriteFile(t.Context(), "team/new.json", dashboardFile("new"))
		requireChanges(t, []authz.Change{
			{ID: "write:team/new.json", Action: authz.ActionCreate, Resource: dashboardGR, Name: "new", Path: "team/new.json", To: at(inAncestor(""))},
		}, cs, err)
	})

	t.Run("an update on another branch creates the directory's folder", func(t *testing.T) {
		tt := setup(t)
		cs, err := tt.producerOn("feat", nil).UpdateFolder(t.Context(), "team/")
		requireChanges(t, []authz.Change{
			{ID: "folder:team/", Action: authz.ActionCreate, Resource: folderGR, Name: "foreign", Path: "team/", To: at(observedAt(""))},
		}, cs, err)
	})

	t.Run("a move on another branch creates the folder of the new directory", func(t *testing.T) {
		tt := setup(t)
		cs, err := tt.producerOn("feat", nil).MoveFolder(t.Context(), "team/", "moved/")
		requireChanges(t, []authz.Change{
			{ID: "folder:moved/", Action: authz.ActionCreate, Resource: folderGR, Name: "foreign", Path: "moved/", To: at(observedAt(""))},
		}, cs, err)
	})

	t.Run("a delete on another branch deletes the folder of the directory's path, not the named one", func(t *testing.T) {
		tt := setup(t)
		cs, err := tt.producerOn("feat", nil).DeleteFolder(t.Context(), "team/")
		requireChanges(t, []authz.Change{
			{ID: "folder:team/", Action: authz.ActionDelete, Resource: folderGR, Name: teamUID, Path: "team/", From: at(observedAt(""))},
		}, cs, err)
	})
}

func TestChangeSetProducer_DeleteFolderWithoutFolder(t *testing.T) {
	t.Run("a top-level directory without a stored folder is deleted in the root", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/")
		cs, err := tt.producerOn("feat", nil).DeleteFolder(t.Context(), "team/")
		requireChanges(t, []authz.Change{
			{ID: "folder:team/", Action: authz.ActionDelete, Resource: folderGR, Name: teamUID, Path: "team/", From: at(observedAt(""))},
		}, cs, err)
	})

	t.Run("a directory without a stored folder below a stored folder is deleted in that folder", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/")
		tt.synced(t, teamUID, "team/")
		cs, err := tt.producerOn("feat", nil).DeleteFolder(t.Context(), "team/new/")
		requireChanges(t, []authz.Change{
			{ID: "folder:team/new/", Action: authz.ActionDelete, Resource: folderGR, Name: newUID, Path: "team/new/", From: at(observedAt(teamUID))},
		}, cs, err)
	})

	t.Run("a directory without a stored folder below a directory without one is not resolved", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/")
		_, err := tt.producerOn("feat", nil).DeleteFolder(t.Context(), "team/new/")
		require.ErrorIs(t, err, ErrNoStoredLocation)
	})
}

func TestChangeSetBuilderAdd(t *testing.T) {
	newBuilder := func(t *testing.T) *changeSetBuilder {
		return newProducerTest(t, provisioning.SyncTargetTypeInstance).producer().newSet()
	}
	create := authz.Change{ID: "write:a.json", Refs: []string{"op-1"}, Action: authz.ActionCreate, Resource: dashboardGR, Name: "a", Path: "a.json", To: at(observedAt("team"))}

	t.Run("a change with the ID and effect of one in the set adds its references to it", func(t *testing.T) {
		b := newBuilder(t)
		require.NoError(t, b.add(create))
		again := create
		again.Refs = []string{"op-2", "op-1"}
		again.To = at(observedAt("team"))
		require.NoError(t, b.add(again))
		require.Len(t, b.set.Changes, 1)
		require.Equal(t, []string{"op-1", "op-2"}, b.set.Changes[0].Refs)
	})

	for name, change := range map[string]func(c authz.Change) authz.Change{
		"another action": func(c authz.Change) authz.Change {
			c.Action = authz.ActionUpdate
			c.From = at(observedAt("team"))
			return c
		},
		"another resource":    func(c authz.Change) authz.Change { c.Resource = folderGR; return c },
		"another name":        func(c authz.Change) authz.Change { c.Name = "b"; return c },
		"another path":        func(c authz.Change) authz.Change { c.Path = "b.json"; return c },
		"another destination": func(c authz.Change) authz.Change { c.To = at(inAncestor("team")); return c },
	} {
		t.Run("a change with the ID of one in the set and "+name+" is rejected", func(t *testing.T) {
			b := newBuilder(t)
			require.NoError(t, b.add(create))
			require.ErrorIs(t, b.add(change(create)), ErrConflictingChange)
			require.Equal(t, []authz.Change{create}, b.set.Changes)
		})
	}
}

func TestChangeSetProducer_MissingBranch(t *testing.T) {
	gone := fmt.Errorf("ref not found: main: %w", repository.ErrRefNotFound)

	t.Run("a write whose path cannot be read from the configured branch fails", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance)
		tt.repo.errs["d.json"] = gone
		_, err := tt.producer().WriteFile(t.Context(), "d.json", dashboardFile("d"))
		require.ErrorIs(t, err, repository.ErrRefNotFound)
	})

	t.Run("a directory move whose folder metadata cannot be read from the configured branch fails", func(t *testing.T) {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.synced(t, teamUID, "team/")
		tt.repo.errs["team/_folder.json"] = gone
		_, err := tt.producerOn("feat", nil).MoveFolder(t.Context(), "team/", "moved/")
		require.ErrorIs(t, err, repository.ErrRefNotFound)
	})

	t.Run("a missing file is not a missing branch", func(t *testing.T) {
		require.True(t, isMissing(repository.ErrFileNotFound))
		require.False(t, isMissing(gone))
	})
}

func TestChangeSetProducer_Ownership(t *testing.T) {
	otherRepo := &utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "other-repo"}
	editable := &utils.ManagerProperties{Kind: utils.ManagerKindTerraform, Identity: "tf", AllowsEdits: true}

	for name, tc := range map[string]struct {
		manager  *utils.ManagerProperties
		conflict bool
	}{
		"a resource of another repository":                {manager: otherRepo, conflict: true},
		"an unmanaged resource":                           {manager: nil, conflict: true},
		"a resource of another manager that allows edits": {manager: editable, conflict: false},
	} {
		check := func(t *testing.T, err error) {
			t.Helper()
			if tc.conflict {
				require.ErrorIs(t, err, ErrResourceConflict)
				return
			}
			require.NoError(t, err)
		}

		t.Run("an update of "+name, func(t *testing.T) {
			tt := newProducerTest(t, provisioning.SyncTargetTypeInstance)
			tt.storeManagedBy(t, "d", "", tc.manager)
			_, err := tt.producer().WriteFile(t.Context(), "d.json", dashboardFile("d"))
			check(t, err)
		})

		t.Run("a delete of "+name, func(t *testing.T) {
			tt := newProducerTest(t, provisioning.SyncTargetTypeInstance)
			tt.repo.files["d.json"] = dashboardFile("d")
			tt.storeManagedBy(t, "d", "", tc.manager)
			_, err := tt.producer().DeleteFile(t.Context(), "d.json")
			check(t, err)
		})

		t.Run("a rename of a file that declares "+name, func(t *testing.T) {
			tt := newProducerTest(t, provisioning.SyncTargetTypeInstance)
			tt.repo.files["d.json"] = dashboardFile("d")
			tt.storeManagedBy(t, "d", "", tc.manager)
			_, err := tt.producer().MoveFile(t.Context(), "d.json", "e.json", dashboardFile("e"))
			check(t, err)
		})

		t.Run("a write over a file that declares "+name, func(t *testing.T) {
			tt := newProducerTest(t, provisioning.SyncTargetTypeInstance)
			tt.repo.files["d.json"] = dashboardFile("old")
			tt.storeManagedBy(t, "old", "", tc.manager)
			_, err := tt.producer().WriteFile(t.Context(), "d.json", dashboardFile("new"))
			check(t, err)
		})
	}
}

func TestChangeSetProducer_OneRevision(t *testing.T) {
	tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/")
	tt.synced(t, teamUID, "team/")
	tt.repo.ref = "c0ffee"
	tt.repo.files["team/old.json"] = dashboardFile("old")
	tt.storeIn(t, "old", teamUID)
	repo := &versionedRepo{branchRepo: tt.repo, latest: "c0ffee"}

	cs, err := NewChangeSetProducer(repo, tt.clients).WriteFile(t.Context(), "team/old.json", dashboardFile("new"))
	requireChanges(t, []authz.Change{
		{ID: "write:team/old.json", Action: authz.ActionCreate, Resource: dashboardGR, Name: "new", Path: "team/old.json", To: at(observedAt(teamUID))},
		{ID: "displaced:team/old.json", Action: authz.ActionDelete, Resource: dashboardGR, Name: "old", Path: "team/old.json", From: at(observedAt(teamUID))},
	}, cs, err)
	require.Equal(t, 1, repo.latestN, "the change set resolves the commit once")
	require.Equal(t, 1, tt.repo.reads["team/old.json"], "the file is read at that commit")
}

func TestChangeSetProducer_ReadsOncePerDirectory(t *testing.T) {
	tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/sub/")
	tt.synced(t, teamUID, "team/")
	tt.repo.files["team/_folder.json"] = folderMetadata(teamUID)

	_, err := tt.producerOn("feat", nil).MoveFolder(t.Context(), "team/", "moved/")
	require.NoError(t, err)
	for path, n := range tt.repo.reads {
		require.Equal(t, 1, n, "read of %q", path)
	}
	require.Equal(t, map[string]int{teamUID: 1}, tt.folders.gets)
}

func TestChangeSetProducer_DirectoryOfAnotherManager(t *testing.T) {
	tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/")
	tt.repo.files["team/_folder.json"] = folderMetadata("foreign")
	tt.folders.folders["foreign"] = folderManagedBy(t, "foreign", "team/", &utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "other-repo"})

	t.Run("a directory delete on the configured branch is a delete of a folder that is not stored", func(t *testing.T) {
		cs, err := tt.producer().DeleteFolder(t.Context(), "team/")
		requireChanges(t, []authz.Change{
			{ID: "folder:team/", Action: authz.ActionDelete, Resource: folderGR, Name: teamUID, Path: "team/", From: at(observedAt(""))},
		}, cs, err)
	})
}

func TestChangeSetProducer_DeleteFolderResourcesOutside(t *testing.T) {
	sub := ParseFolder("team/sub/", locationRepo).ID
	setup := func(t *testing.T) *producerTest {
		tt := newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/sub/", "other/")
		tt.synced(t, teamUID, "team/")
		tt.folders.folders[sub] = inFolder(t, newManagedAncestorFolder(t, tt.cfg, sub, "team/sub/"), teamUID)
		tt.folders.folders["elsewhere"] = newManagedAncestorFolder(t, tt.cfg, "elsewhere", "elsewhere/")
		for name, folder := range map[string]string{"in": teamUID, "nested": sub, "out": "elsewhere", "x": "elsewhere"} {
			tt.storeIn(t, name, folder)
		}
		tt.repo.files["team/in.json"] = dashboardFile("in")
		tt.repo.files["team/sub/nested.json"] = dashboardFile("nested")
		tt.repo.files["team/out.json"] = dashboardFile("out")
		tt.repo.files["team/unstored.json"] = dashboardFile("unstored")
		tt.repo.files["team/README.md"] = []byte("# team")
		tt.repo.files["team/broken.json"] = []byte("{")
		tt.repo.files["other/x.json"] = dashboardFile("x")
		tt.repo.files["team/p.json"] = playlistFile("p")
		playlist := &unstructured.Unstructured{}
		playlist.SetName("p")
		playlist.SetGroupVersionKind(schema.GroupVersionKind{Group: "playlist.grafana.app", Version: "v0alpha1", Kind: "Playlist"})
		meta, err := utils.MetaAccessor(playlist)
		require.NoError(t, err)
		meta.SetManagerProperties(utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: tt.cfg.Name})
		tt.playlists.folders["p"] = playlist
		return tt
	}

	t.Run("a directory delete also deletes the resources of its files that storage keeps outside its folder tree", func(t *testing.T) {
		cs, err := setup(t).producerOn("feat", nil).DeleteFolder(t.Context(), "team/")
		requireChanges(t, []authz.Change{
			{ID: "folder:team/", Action: authz.ActionDelete, Resource: folderGR, Name: teamUID, Path: "team/", From: at(observedAt(""))},
			{ID: "delete:team/out.json", Action: authz.ActionDelete, Resource: dashboardGR, Name: "out", Path: "team/out.json", From: at(observedAt("elsewhere"))},
			{ID: "delete:team/p.json", Action: authz.ActionDelete, Resource: playlistResource.GroupResource(), Name: "p", Path: "team/p.json", From: at(authz.Location{Provenance: authz.ProvenanceObserved})},
		}, cs, err)
	})

	t.Run("a directory delete without a stored folder deletes every stored resource of its files", func(t *testing.T) {
		tt := setup(t)
		delete(tt.folders.folders, teamUID)
		tt.folders.folders[sub] = inFolder(t, newManagedAncestorFolder(t, tt.cfg, sub, "team/sub/"), "")
		cs, err := tt.producerOn("feat", nil).DeleteFolder(t.Context(), "team/")
		require.NoError(t, err)
		ids := make([]string, 0, len(cs.Changes))
		for _, c := range cs.Changes {
			ids = append(ids, c.ID)
		}
		require.Equal(t, []string{"folder:team/", "delete:team/in.json", "delete:team/out.json", "delete:team/p.json", "delete:team/sub/nested.json"}, ids)
	})

	t.Run("a resource of another manager in such a file is an ownership conflict", func(t *testing.T) {
		tt := setup(t)
		tt.storeManagedBy(t, "out", "elsewhere", &utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "other-repo"})
		_, err := tt.producerOn("feat", nil).DeleteFolder(t.Context(), "team/")
		require.ErrorIs(t, err, ErrResourceConflict)
	})
}

func TestChangeSetDerivation(t *testing.T) {
	stored := &unstructured.Unstructured{}
	stored.SetName("d")
	meta, err := utils.MetaAccessor(stored)
	require.NoError(t, err)
	meta.SetFolder("team")
	inStorage := &fileResource{resource: dashboardGR, name: "d", folderScoped: true, stored: stored}
	notStored := &fileResource{resource: dashboardGR, name: "d", folderScoped: true}

	t.Run("a write of a resource that storage does not have is a create", func(t *testing.T) {
		c, err := writeChange("write:d.json", "d.json", notStored, at(observedAt("x")))
		require.NoError(t, err)
		require.Equal(t, authz.Change{ID: "write:d.json", Action: authz.ActionCreate, Resource: dashboardGR, Name: "d", Path: "d.json", To: at(observedAt("x"))}, c)
	})

	t.Run("a write of a stored resource is an update from its stored folder", func(t *testing.T) {
		c, err := writeChange("write:d.json", "d.json", inStorage, at(observedAt("x")))
		require.NoError(t, err)
		require.Equal(t, authz.Change{ID: "write:d.json", Action: authz.ActionUpdate, Resource: dashboardGR, Name: "d", Path: "d.json", From: at(observedAt("team")), To: at(observedAt("x"))}, c)
	})

	t.Run("a delete", func(t *testing.T) {
		require.Equal(t, authz.Change{ID: "delete:d.json", Action: authz.ActionDelete, Resource: dashboardGR, Name: "d", Path: "d.json", From: at(observedAt("team"))},
			deleteChange("delete:d.json", "d.json", inStorage, at(observedAt("team"))))
	})

	t.Run("a folder create", func(t *testing.T) {
		m := MissingFolder{Dir: "a/b/", UID: "b-uid", To: inAncestor("a")}
		require.Equal(t, authz.Change{ID: "folder:a/b/", Action: authz.ActionCreate, Resource: folderGR, Name: "b-uid", Path: "a/b/", To: at(inAncestor("a"))}, folderCreate(m))
	})

	missing := []MissingFolder{{Dir: "a/"}, {Dir: "a/b/"}, {Dir: "a/b/c/"}}
	for name, tc := range map[string]struct {
		onBranch []bool
		want     []MissingFolder
	}{
		"every directory on the branch":                  {onBranch: []bool{true, true, true}, want: nil},
		"from the first directory that is not":           {onBranch: []bool{true, false, false}, want: missing[1:]},
		"no directory on the branch":                     {onBranch: []bool{false, false, false}, want: missing},
		"a directory on the branch below one that isn't": {onBranch: []bool{false, true, false}, want: missing},
	} {
		t.Run("added folders: "+name, func(t *testing.T) {
			require.Equal(t, tc.want, addedFolders(missing, tc.onBranch))
		})
	}
}
