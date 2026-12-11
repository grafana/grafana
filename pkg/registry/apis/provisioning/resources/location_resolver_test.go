package resources

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"

	authlib "github.com/grafana/authlib/types"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/converge/authz"
)

const locationRepo = "location-repo"

// branchRepo is a repository whose configured branch holds dirs and files. It
// counts reads per path and fails any read of another ref.
type branchRepo struct {
	repository.ReaderWriter
	cfg   *provisioning.Repository
	dirs  map[string]bool
	files map[string][]byte
	errs  map[string]error
	reads map[string]int
}

func (b *branchRepo) Config() *provisioning.Repository { return b.cfg }

func (b *branchRepo) Read(_ context.Context, path, ref string) (*repository.FileInfo, error) {
	if ref != "" {
		return nil, fmt.Errorf("read of ref %q", ref)
	}
	b.reads[path]++
	if err := b.errs[path]; err != nil {
		return nil, err
	}
	if data, ok := b.files[path]; ok {
		return &repository.FileInfo{Path: path, Data: data}, nil
	}
	if b.dirs[path] {
		return &repository.FileInfo{Path: path}, nil
	}
	return nil, repository.ErrFileNotFound
}

// storedFolders is a folder client over folders. It counts Gets per UID and
// fails a Get that does not run as the provisioning identity.
type storedFolders struct {
	dynamic.ResourceInterface
	folders map[string]*unstructured.Unstructured
	errs    map[string]error
	gets    map[string]int
}

func (s *storedFolders) Get(ctx context.Context, name string, _ metav1.GetOptions, _ ...string) (*unstructured.Unstructured, error) {
	id, err := identity.GetRequester(ctx)
	if err != nil || id.GetIdentityType() != authlib.TypeAccessPolicy {
		return nil, fmt.Errorf("get of %q not as the provisioning identity", name)
	}
	s.gets[name]++
	if err := s.errs[name]; err != nil {
		return nil, err
	}
	if f, ok := s.folders[name]; ok {
		return f, nil
	}
	return nil, apierrors.NewNotFound(FolderResource.GroupResource(), name)
}

type resolverTest struct {
	cfg     *provisioning.Repository
	repo    *branchRepo
	folders *storedFolders
	clients *MockResourceClients
}

func newResolverTest(t *testing.T, target provisioning.SyncTargetType, dirs ...string) *resolverTest {
	t.Helper()
	cfg := &provisioning.Repository{ObjectMeta: metav1.ObjectMeta{Name: locationRepo, Namespace: "default"}}
	cfg.Spec.Sync.Target = target
	tt := &resolverTest{
		cfg:     cfg,
		repo:    &branchRepo{cfg: cfg, dirs: map[string]bool{}, files: map[string][]byte{}, errs: map[string]error{}, reads: map[string]int{}},
		folders: &storedFolders{folders: map[string]*unstructured.Unstructured{}, errs: map[string]error{}, gets: map[string]int{}},
		clients: NewMockResourceClients(t),
	}
	for _, dir := range dirs {
		tt.repo.dirs[dir] = true
	}
	tt.clients.EXPECT().Folder(mock.Anything).Return(tt.folders, FolderKind, nil).Maybe()
	return tt
}

// synced stores this repository's folder for dir under uid.
func (tt *resolverTest) synced(t *testing.T, uid, dir string) {
	tt.folders.folders[uid] = newManagedAncestorFolder(t, tt.cfg, uid, dir)
}

func (tt *resolverTest) resolve(t *testing.T, filePath string) (authz.Location, []authz.MissingFolder, error) {
	return NewLocationResolver(tt.repo, tt.clients).ForSet().ResolvePath(callerContext(t), filePath)
}

func (tt *resolverTest) resolveOnWorkingBranch(t *testing.T, filePath string) (authz.Location, []authz.MissingFolder, error) {
	return NewLocationResolver(tt.repo, tt.clients).ForWorkingBranch().ResolvePath(callerContext(t), filePath)
}

// inFolder sets the parent folder of folder.
func inFolder(t *testing.T, folder *unstructured.Unstructured, parent string) *unstructured.Unstructured {
	t.Helper()
	meta, err := utils.MetaAccessor(folder)
	require.NoError(t, err)
	meta.SetFolder(parent)
	return folder
}

func folderManagedBy(t *testing.T, uid, dir string, manager *utils.ManagerProperties) *unstructured.Unstructured {
	t.Helper()
	folder := &unstructured.Unstructured{}
	folder.SetName(uid)
	folder.SetGroupVersionKind(FolderKind)
	meta, err := utils.MetaAccessor(folder)
	require.NoError(t, err)
	if manager != nil {
		meta.SetManagerProperties(*manager)
	}
	meta.SetSourceProperties(utils.SourceProperties{Path: dir})
	return folder
}

func callerContext(t *testing.T) context.Context {
	return identity.WithRequester(t.Context(), &identity.StaticRequester{Type: authlib.TypeUser, UserID: 42, Namespace: "default"})
}

func observedAt(folder string) authz.Location {
	return authz.Location{Folder: folder, Provenance: authz.ProvenanceObserved}
}

// onPath returns loc with the stored folders on its path.
func onPath(loc authz.Location, folders ...authz.PathFolder) authz.Location {
	loc.PathFolders = folders
	return loc
}

// ours is the stored folder of dir when this repository manages it.
func ours(dir string) authz.PathFolder {
	return authz.PathFolder{Dir: dir, ManagerIdentity: locationRepo}
}

// storedOn is the stored folder of dir, with the manager of the folder that tt
// stores under uid.
func (tt *resolverTest) storedOn(t *testing.T, dir, uid string) authz.PathFolder {
	t.Helper()
	meta, err := utils.MetaAccessor(tt.folders.folders[uid])
	require.NoError(t, err)
	manager, _ := meta.GetManagerProperties()
	return authz.PathFolder{Dir: dir, ManagerIdentity: manager.Identity}
}

func folderMetadata(uid string) []byte {
	return []byte(`{"apiVersion":"folder.grafana.app/v1beta1","kind":"Folder","metadata":{"name":"` + uid + `"},"spec":{"title":"Folder"}}`)
}

var (
	teamUID = ParseFolder("team/", locationRepo).ID
	newUID  = ParseFolder("team/new/", locationRepo).ID
	subUID  = ParseFolder("team/new/sub/", locationRepo).ID
)

func TestResolvePathExistingFolders(t *testing.T) {
	t.Run("folder from the hash of its path", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.synced(t, teamUID, "team/")

		loc, missing, err := tt.resolve(t, "team/dash.json")
		require.NoError(t, err)
		require.Equal(t, onPath(observedAt(teamUID), ours("team/")), loc)
		require.Empty(t, missing)
	})

	t.Run("folder from the UID in its metadata on the configured branch", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.repo.files["team/_folder.json"] = folderMetadata("stable-team")
		tt.synced(t, "stable-team", "team/")

		loc, missing, err := tt.resolve(t, "team/dash.json")
		require.NoError(t, err)
		require.Equal(t, onPath(observedAt("stable-team"), ours("team/")), loc)
		require.Empty(t, missing)
	})

	t.Run("a directory resolves to its parent", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/child/")
		tt.synced(t, teamUID, "team/")

		loc, missing, err := tt.resolve(t, "team/child/")
		require.NoError(t, err)
		require.Equal(t, onPath(observedAt(teamUID), ours("team/")), loc)
		require.Empty(t, missing)
	})

	t.Run("nested folder in its parent directory's folder", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/")
		tt.synced(t, teamUID, "team/")
		tt.folders.folders[newUID] = inFolder(t, newManagedAncestorFolder(t, tt.cfg, newUID, "team/new/"), teamUID)

		loc, missing, err := tt.resolve(t, "team/new/dash.json")
		require.NoError(t, err)
		require.Equal(t, onPath(observedAt(newUID), ours("team/"), ours("team/new/")), loc)
		require.Empty(t, missing)
	})

	t.Run("top-level folder with the general parent", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.folders.folders[teamUID] = inFolder(t, newManagedAncestorFolder(t, tt.cfg, teamUID, "team/"), "general")

		loc, _, err := tt.resolve(t, "team/dash.json")
		require.NoError(t, err)
		require.Equal(t, onPath(observedAt(teamUID), ours("team/")), loc)
	})

	t.Run("top-level folder of a folder repository", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeFolder, "team/")
		tt.synced(t, locationRepo, "")
		tt.folders.folders[teamUID] = inFolder(t, newManagedAncestorFolder(t, tt.cfg, teamUID, "team/"), locationRepo)

		loc, missing, err := tt.resolve(t, "team/dash.json")
		require.NoError(t, err)
		require.Equal(t, onPath(observedAt(teamUID), ours("team/")), loc)
		require.Empty(t, missing)
	})

	t.Run("root of a folder repository", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeFolder)
		tt.synced(t, locationRepo, "")

		loc, missing, err := tt.resolve(t, "dash.json")
		require.NoError(t, err)
		require.Equal(t, observedAt(locationRepo), loc)
		require.Empty(t, missing)
	})

	for _, target := range []provisioning.SyncTargetType{provisioning.SyncTargetTypeInstance, provisioning.SyncTargetTypeFolderless} {
		t.Run("root of an "+string(target)+" repository", func(t *testing.T) {
			tt := newResolverTest(t, target)

			loc, missing, err := tt.resolve(t, "dash.json")
			require.NoError(t, err)
			require.Equal(t, observedAt(""), loc)
			require.Empty(t, missing)
			require.Empty(t, tt.repo.reads)
			require.Empty(t, tt.folders.gets)
		})
	}
}

func TestResolvePathMissingFolders(t *testing.T) {
	t.Run("nested directories that are not on the branch", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.synced(t, teamUID, "team/")

		loc, missing, err := tt.resolve(t, "team/new/sub/dash.json")
		require.NoError(t, err)
		require.Equal(t, onPath(inMissingFolder(teamUID), ours("team/")), loc)
		require.Equal(t, []authz.MissingFolder{
			{Dir: "team/new/", UID: newUID, To: observedAt(teamUID)},
			{Dir: "team/new/sub/", UID: subUID, To: inMissingFolder(teamUID)},
		}, missing)
		require.Equal(t, map[string]int{"team/": 1, "team/_folder.json": 1, "team/new/": 1}, tt.repo.reads,
			"team/new/sub/ is below a directory that is not on the branch")
		require.Equal(t, map[string]int{teamUID: 1}, tt.folders.gets)
	})

	t.Run("directory on the branch that is not synced yet", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/")
		tt.repo.files["team/new/_folder.json"] = folderMetadata("stable-new")
		tt.synced(t, teamUID, "team/")

		loc, missing, err := tt.resolve(t, "team/new/dash.json")
		require.NoError(t, err)
		require.Equal(t, onPath(inMissingFolder(teamUID), ours("team/")), loc)
		require.Equal(t, []authz.MissingFolder{{Dir: "team/new/", UID: "stable-new", To: observedAt(teamUID)}}, missing)
	})

	t.Run("directory on the branch without _folder.json that is not synced yet", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/")
		tt.synced(t, teamUID, "team/")

		loc, missing, err := tt.resolve(t, "team/new/dash.json")
		require.NoError(t, err)
		require.Equal(t, onPath(inMissingFolder(teamUID), ours("team/")), loc)
		require.Equal(t, []authz.MissingFolder{{Dir: "team/new/", UID: newUID, To: observedAt(teamUID)}}, missing)
		require.Equal(t, 1, tt.repo.reads["team/new/_folder.json"])
		require.Equal(t, 1, tt.folders.gets[newUID])
	})

	t.Run("top-level directory of a folder repository", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeFolder)
		tt.synced(t, locationRepo, "")

		loc, missing, err := tt.resolve(t, "team/dash.json")
		require.NoError(t, err)
		require.Equal(t, inMissingFolder(locationRepo), loc)
		require.Equal(t, []authz.MissingFolder{{Dir: "team/", UID: teamUID, To: observedAt(locationRepo)}}, missing)
	})

	for _, target := range []provisioning.SyncTargetType{provisioning.SyncTargetTypeInstance, provisioning.SyncTargetTypeFolderless} {
		t.Run("top-level directory of an "+string(target)+" repository", func(t *testing.T) {
			tt := newResolverTest(t, target)

			loc, missing, err := tt.resolve(t, "team/dash.json")
			require.NoError(t, err)
			require.Equal(t, inMissingFolder(""), loc)
			require.Equal(t, []authz.MissingFolder{{Dir: "team/", UID: teamUID, To: observedAt("")}}, missing)
		})
	}

	t.Run("location in a missing folder", func(t *testing.T) {
		require.Equal(t, authz.Location{Folder: "team", Provenance: authz.ProvenanceResolved, Ancestor: true}, inMissingFolder("team"))
	})
}

func TestResolvePathFoldersOfOtherOwners(t *testing.T) {
	others := map[string]func(t *testing.T, tt *resolverTest) *unstructured.Unstructured{
		"folder of another repository": func(t *testing.T, _ *resolverTest) *unstructured.Unstructured {
			return folderManagedBy(t, newUID, "team/new/", &utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "other-repo"})
		},
		"folder of another kind of manager with the same identity": func(t *testing.T, _ *resolverTest) *unstructured.Unstructured {
			return folderManagedBy(t, newUID, "team/new/", &utils.ManagerProperties{Kind: utils.ManagerKindTerraform, Identity: locationRepo})
		},
		"unmanaged folder": func(t *testing.T, _ *resolverTest) *unstructured.Unstructured {
			return folderManagedBy(t, newUID, "team/new/", nil)
		},
	}
	relocated := map[string]func(t *testing.T, tt *resolverTest) *unstructured.Unstructured{
		"folder of this repository for another path": func(t *testing.T, tt *resolverTest) *unstructured.Unstructured {
			return inFolder(t, newManagedAncestorFolder(t, tt.cfg, newUID, "team/old/"), teamUID)
		},
		"folder of this repository in another parent": func(t *testing.T, tt *resolverTest) *unstructured.Unstructured {
			return inFolder(t, newManagedAncestorFolder(t, tt.cfg, newUID, "team/new/"), "other")
		},
	}
	setup := func(t *testing.T, folder func(t *testing.T, tt *resolverTest) *unstructured.Unstructured) *resolverTest {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/")
		tt.synced(t, teamUID, "team/")
		tt.folders.folders[newUID] = folder(t, tt)
		return tt
	}

	for name, folder := range others {
		t.Run(name+" is the directory's folder on the configured branch", func(t *testing.T) {
			tt := setup(t, folder)
			loc, missing, err := tt.resolve(t, "team/new/dash.json")
			require.NoError(t, err)
			require.Equal(t, onPath(observedAt(newUID), ours("team/"), tt.storedOn(t, "team/new/", newUID)), loc)
			require.Empty(t, missing)
		})
		t.Run(name+" is the directory's folder on the configured branch of a repository that syncs", func(t *testing.T) {
			tt := setup(t, folder)
			tt.cfg.Spec.Sync.Enabled = true
			loc, missing, err := tt.resolve(t, "team/new/dash.json")
			require.NoError(t, err)
			require.Equal(t, onPath(observedAt(newUID), ours("team/"), tt.storedOn(t, "team/new/", newUID)), loc)
			require.Empty(t, missing)
		})
		t.Run(name+" is no folder on another branch", func(t *testing.T) {
			loc, missing, err := setup(t, folder).resolveOnWorkingBranch(t, "team/new/dash.json")
			require.NoError(t, err)
			require.Equal(t, onPath(inMissingFolder(teamUID), ours("team/")), loc)
			require.Equal(t, []authz.MissingFolder{{Dir: "team/new/", UID: newUID, To: observedAt(teamUID)}}, missing)
		})
	}

	for name, folder := range relocated {
		t.Run(name+" is the directory's folder on the configured branch", func(t *testing.T) {
			loc, missing, err := setup(t, folder).resolve(t, "team/new/dash.json")
			require.NoError(t, err)
			require.Equal(t, onPath(observedAt(newUID), ours("team/"), ours("team/new/")), loc)
			require.Empty(t, missing)
		})
		t.Run(name+" is the directory's folder on another branch", func(t *testing.T) {
			loc, missing, err := setup(t, folder).resolveOnWorkingBranch(t, "team/new/dash.json")
			require.NoError(t, err)
			require.Equal(t, onPath(observedAt(newUID), ours("team/"), ours("team/new/")), loc)
			require.Empty(t, missing)
		})
	}

	belowUnsynced := func(t *testing.T) *resolverTest {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/")
		tt.folders.folders[newUID] = inFolder(t, newManagedAncestorFolder(t, tt.cfg, newUID, "team/old/"), "")
		return tt
	}

	t.Run("folder of this repository below a directory that is not synced is the directory's folder on the configured branch", func(t *testing.T) {
		loc, missing, err := belowUnsynced(t).resolve(t, "team/new/dash.json")
		require.NoError(t, err)
		require.Equal(t, onPath(observedAt(newUID), ours("team/new/")), loc)
		require.Empty(t, missing)
	})

	copied := func(t *testing.T, storedDirUID string) *resolverTest {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/", "team/copy/")
		tt.synced(t, teamUID, "team/")
		if storedDirUID != "" {
			tt.repo.files["team/new/_folder.json"] = folderMetadata(storedDirUID)
		}
		tt.repo.files["team/copy/_folder.json"] = folderMetadata("stable-new")
		tt.folders.folders["stable-new"] = inFolder(t, newManagedAncestorFolder(t, tt.cfg, "stable-new", "team/new/"), teamUID)
		return tt
	}

	t.Run("UID that the folder's stored directory also has is that folder on the configured branch", func(t *testing.T) {
		loc, missing, err := copied(t, "stable-new").resolve(t, "team/copy/dash.json")
		require.NoError(t, err)
		require.Equal(t, onPath(observedAt("stable-new"), ours("team/"), ours("team/copy/")), loc)
		require.Empty(t, missing)
	})

	t.Run("UID that the folder's stored directory also has is that folder on another branch", func(t *testing.T) {
		loc, missing, err := copied(t, "stable-new").resolveOnWorkingBranch(t, "team/copy/dash.json")
		require.NoError(t, err)
		require.Equal(t, onPath(observedAt("stable-new"), ours("team/"), ours("team/copy/")), loc)
		require.Empty(t, missing)
	})

	t.Run("folder of this repository whose stored directory has another UID is the directory's folder on the configured branch", func(t *testing.T) {
		loc, missing, err := copied(t, "").resolve(t, "team/copy/dash.json")
		require.NoError(t, err)
		require.Equal(t, onPath(observedAt("stable-new"), ours("team/"), ours("team/copy/")), loc)
		require.Empty(t, missing)
	})

	t.Run("folder of this repository below a directory that is not synced is the directory's folder on another branch", func(t *testing.T) {
		loc, missing, err := belowUnsynced(t).resolveOnWorkingBranch(t, "team/new/dash.json")
		require.NoError(t, err)
		require.Equal(t, onPath(observedAt(newUID), ours("team/new/")), loc)
		require.Empty(t, missing)
	})

	t.Run("directory without a folder below a folder of this repository at another path is at the nearest folder that stands for its path, on another branch", func(t *testing.T) {
		loc, missing, err := belowUnsynced(t).resolveOnWorkingBranch(t, "team/new/sub/dash.json")
		require.NoError(t, err)
		require.Equal(t, onPath(inMissingFolder(""), ours("team/new/")), loc)
		require.Equal(t, []authz.MissingFolder{{Dir: "team/new/sub/", UID: subUID, To: observedAt(newUID)}}, missing)
	})

	t.Run("folder of this repository for a directory that is not on the branch", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.synced(t, teamUID, "team/")
		tt.synced(t, newUID, "team/new/")

		loc, missing, err := tt.resolve(t, "team/new/dash.json")
		require.NoError(t, err)
		require.Equal(t, onPath(inMissingFolder(teamUID), ours("team/")), loc)
		require.Equal(t, []authz.MissingFolder{{Dir: "team/new/", UID: newUID, To: observedAt(teamUID)}}, missing)
		require.Zero(t, tt.folders.gets[newUID])
	})

	t.Run("folder of this repository above a directory that is not on the branch", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance)
		tt.synced(t, teamUID, "team/")

		loc, missing, err := tt.resolve(t, "team/dash.json")
		require.NoError(t, err)
		require.Equal(t, inMissingFolder(""), loc)
		require.Equal(t, []authz.MissingFolder{{Dir: "team/", UID: teamUID, To: observedAt("")}}, missing)
	})
}

func TestResolvePathAncestorAtPath(t *testing.T) {
	t.Run("a directory without a folder below a moved folder of this repository is at the root", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/")
		tt.folders.folders[teamUID] = newManagedAncestorFolder(t, tt.cfg, teamUID, "old/")

		loc, missing, err := tt.resolve(t, "team/dash.json")
		require.NoError(t, err)
		require.Equal(t, onPath(observedAt(teamUID), ours("team/")), loc, "the directory's own folder is where storage keeps it")
		require.Empty(t, missing)

		loc, missing, err = tt.resolve(t, "team/new/dash.json")
		require.NoError(t, err)
		require.Equal(t, onPath(inMissingFolder(""), ours("team/")), loc)
		require.Equal(t, []authz.MissingFolder{{Dir: "team/new/", UID: newUID, To: observedAt(teamUID)}}, missing)
	})

	t.Run("a directory without a folder below a copied UID is at the root, and below the folder's own directory in it", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/", "copy/", "copy/new/")
		tt.synced(t, teamUID, "team/")
		tt.repo.files["copy/_folder.json"] = folderMetadata(teamUID)
		copyNewUID := ParseFolder("copy/new/", locationRepo).ID

		loc, missing, err := tt.resolve(t, "copy/new/dash.json")
		require.NoError(t, err)
		require.Equal(t, onPath(inMissingFolder(""), ours("copy/")), loc)
		require.Equal(t, []authz.MissingFolder{{Dir: "copy/new/", UID: copyNewUID, To: observedAt(teamUID)}}, missing)

		loc, missing, err = tt.resolve(t, "team/new/dash.json")
		require.NoError(t, err)
		require.Equal(t, onPath(inMissingFolder(teamUID), ours("team/")), loc)
		require.Equal(t, []authz.MissingFolder{{Dir: "team/new/", UID: newUID, To: observedAt(teamUID)}}, missing)
	})

	t.Run("a directory without a folder below a folder of another manager is at the root in a repository that does not sync", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/")
		tt.folders.folders[teamUID] = folderManagedBy(t, teamUID, "team/", &utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "other-repo"})
		require.False(t, tt.cfg.Spec.Sync.Enabled)

		loc, missing, err := tt.resolve(t, "team/new/dash.json")
		require.NoError(t, err)
		require.Equal(t, onPath(inMissingFolder(""), tt.storedOn(t, "team/", teamUID)), loc)
		require.Equal(t, []authz.MissingFolder{{Dir: "team/new/", UID: newUID, To: observedAt(teamUID)}}, missing)
	})
}

func TestResolvePathRoot(t *testing.T) {
	t.Run("missing root of a folder repository", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeFolder)

		_, _, err := tt.resolve(t, "team/dash.json")
		require.ErrorIs(t, err, authz.ErrUnknownFolder)
	})

	t.Run("unmanaged root of a folder repository", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeFolder)
		tt.folders.folders[locationRepo] = folderManagedBy(t, locationRepo, "", nil)

		_, _, err := tt.resolve(t, "dash.json")
		require.ErrorIs(t, err, authz.ErrUnknownFolder)
	})
}

func TestResolvePathReadsOncePerSet(t *testing.T) {
	tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/")
	tt.synced(t, teamUID, "team/")
	set := NewLocationResolver(tt.repo, tt.clients).ForSet()

	for _, path := range []string{"team/new/a.json", "team/new/sub/b.json", "team/c.json", "team/new/"} {
		_, _, err := set.ResolvePath(callerContext(t), path)
		require.NoError(t, err)
	}
	require.Equal(t, map[string]int{"team/": 1, "team/_folder.json": 1, "team/new/": 1}, tt.repo.reads)
	require.Equal(t, map[string]int{teamUID: 1}, tt.folders.gets)

	_, _, err := NewLocationResolver(tt.repo, tt.clients).ForSet().ResolvePath(callerContext(t), "team/c.json")
	require.NoError(t, err)
	require.Equal(t, 2, tt.repo.reads["team/"], "a new set reads again")
}

func TestResolvePathErrors(t *testing.T) {
	failure := errors.New("unavailable")

	t.Run("directory read", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance)
		tt.repo.errs["team/"] = failure

		_, _, err := tt.resolve(t, "team/dash.json")
		require.ErrorIs(t, err, failure)
	})

	for name, err := range map[string]error{
		"configured branch missing":          repository.ErrRefNotFound,
		"configured branch missing, wrapped": fmt.Errorf("ref not found: main: %w", repository.ErrRefNotFound),
	} {
		t.Run(name, func(t *testing.T) {
			tt := newResolverTest(t, provisioning.SyncTargetTypeInstance)
			tt.repo.errs["team/"] = err

			loc, missing, resolveErr := tt.resolve(t, "team/dash.json")
			require.ErrorIs(t, resolveErr, repository.ErrRefNotFound)
			require.NotErrorIs(t, resolveErr, authz.ErrUnknownFolder)
			require.Equal(t, authz.Location{}, loc)
			require.Empty(t, missing)
		})
	}

	t.Run("metadata read", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.repo.errs["team/_folder.json"] = failure

		_, _, err := tt.resolve(t, "team/dash.json")
		require.ErrorIs(t, err, failure)
	})

	t.Run("invalid metadata", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.repo.files["team/_folder.json"] = []byte(`{"kind":"Folder","metadata":{}}`)

		_, _, err := tt.resolve(t, "team/dash.json")
		require.Error(t, err)
		require.NotErrorIs(t, err, authz.ErrUnknownFolder)
	})

	t.Run("folder client", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.clients = NewMockResourceClients(t)
		tt.clients.EXPECT().Folder(mock.Anything).Return(nil, FolderKind, failure).Once()

		_, _, err := tt.resolve(t, "team/dash.json")
		require.ErrorIs(t, err, failure)
	})

	t.Run("folder get", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.folders.errs[teamUID] = failure

		_, _, err := tt.resolve(t, "team/dash.json")
		require.ErrorIs(t, err, failure)
		require.NotErrorIs(t, err, authz.ErrUnknownFolder)
	})

	t.Run("root get", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeFolder)
		tt.folders.errs[locationRepo] = failure

		_, _, err := tt.resolve(t, "dash.json")
		require.ErrorIs(t, err, failure)
	})
}
