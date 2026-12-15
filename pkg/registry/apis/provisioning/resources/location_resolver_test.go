package resources

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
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
// counts reads per path and fails any read of a ref other than ref.
type branchRepo struct {
	repository.ReaderWriter
	cfg   *provisioning.Repository
	dirs  map[string]bool
	files map[string][]byte
	errs  map[string]error
	reads map[string]int
	ref   string
}

func (b *branchRepo) Config() *provisioning.Repository { return b.cfg }

func (b *branchRepo) Read(_ context.Context, path, ref string) (*repository.FileInfo, error) {
	if ref != b.ref {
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

// ReadTree lists dirs and files, in path order, without trailing slashes. It
// fails a read of a ref other than ref.
func (b *branchRepo) ReadTree(_ context.Context, ref string) ([]repository.FileTreeEntry, error) {
	if ref != b.ref {
		return nil, fmt.Errorf("read tree of ref %q", ref)
	}
	var entries []repository.FileTreeEntry
	for dir := range b.dirs {
		entries = append(entries, repository.FileTreeEntry{Path: strings.TrimSuffix(dir, "/")})
	}
	for file := range b.files {
		entries = append(entries, repository.FileTreeEntry{Path: file, Blob: true})
	}
	slices.SortFunc(entries, func(a, b repository.FileTreeEntry) int { return strings.Compare(a.Path, b.Path) })
	return entries, nil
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

func (tt *resolverTest) resolve(t *testing.T, filePath string) (Resolution, error) {
	return NewPathResolverFactory(tt.repo, tt.clients).ForRef("").ResolvePath(callerContext(t), filePath)
}

func (tt *resolverTest) resolveOnWorkingBranch(t *testing.T, filePath string) (Resolution, error) {
	return NewPathResolverFactory(tt.repo, tt.clients).ForRef("feature").ResolvePath(callerContext(t), filePath)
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

// resolution is the resolution of a path to dest, with the stored folders on the path.
func resolution(dest authz.Location, folders ...PathFolder) Resolution {
	return Resolution{Destination: dest, PathFolders: folders}
}

// withMissing returns r with the directories that have no folder.
func (r Resolution) withMissing(missing ...MissingFolder) Resolution {
	r.Missing = missing
	return r
}

// ours is the stored folder of dir when this repository manages it.
func ours(dir string) PathFolder {
	return PathFolder{Dir: dir, ManagerKind: utils.ManagerKindRepo, ManagerIdentity: locationRepo}
}

// storedOn is the stored folder of dir, with the manager of the folder that tt
// stores under uid.
func (tt *resolverTest) storedOn(t *testing.T, dir, uid string) PathFolder {
	t.Helper()
	meta, err := utils.MetaAccessor(tt.folders.folders[uid])
	require.NoError(t, err)
	manager, _ := meta.GetManagerProperties()
	return PathFolder{Dir: dir, ManagerKind: manager.Kind, ManagerIdentity: manager.Identity}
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

		res, err := tt.resolve(t, "team/dash.json")
		require.NoError(t, err)
		require.Equal(t, resolution(observedAt(teamUID), ours("team/")), res)
	})

	t.Run("folder from the UID in its metadata on the configured branch", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.repo.files["team/_folder.json"] = folderMetadata("stable-team")
		tt.synced(t, "stable-team", "team/")

		res, err := tt.resolve(t, "team/dash.json")
		require.NoError(t, err)
		require.Equal(t, resolution(observedAt("stable-team"), ours("team/")), res)
	})

	t.Run("a directory resolves to its parent", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/child/")
		tt.synced(t, teamUID, "team/")

		res, err := tt.resolve(t, "team/child/")
		require.NoError(t, err)
		require.Equal(t, resolution(observedAt(teamUID), ours("team/")), res)
	})

	t.Run("nested folder in its parent directory's folder", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/")
		tt.synced(t, teamUID, "team/")
		tt.folders.folders[newUID] = inFolder(t, newManagedAncestorFolder(t, tt.cfg, newUID, "team/new/"), teamUID)

		res, err := tt.resolve(t, "team/new/dash.json")
		require.NoError(t, err)
		require.Equal(t, resolution(observedAt(newUID), ours("team/"), ours("team/new/")), res)
	})

	t.Run("top-level folder with the general parent", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.folders.folders[teamUID] = inFolder(t, newManagedAncestorFolder(t, tt.cfg, teamUID, "team/"), "general")

		res, err := tt.resolve(t, "team/dash.json")
		require.NoError(t, err)
		require.Equal(t, resolution(observedAt(teamUID), ours("team/")), res)
	})

	t.Run("top-level folder of a folder repository", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeFolder, "team/")
		tt.synced(t, locationRepo, "")
		tt.folders.folders[teamUID] = inFolder(t, newManagedAncestorFolder(t, tt.cfg, teamUID, "team/"), locationRepo)

		res, err := tt.resolve(t, "team/dash.json")
		require.NoError(t, err)
		require.Equal(t, resolution(observedAt(teamUID), ours("team/")), res)
	})

	t.Run("root of a folder repository", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeFolder)
		tt.synced(t, locationRepo, "")

		res, err := tt.resolve(t, "dash.json")
		require.NoError(t, err)
		require.Equal(t, resolution(observedAt(locationRepo)), res)
	})

	for _, target := range []provisioning.SyncTargetType{provisioning.SyncTargetTypeInstance, provisioning.SyncTargetTypeFolderless} {
		t.Run("root of an "+string(target)+" repository", func(t *testing.T) {
			tt := newResolverTest(t, target)

			res, err := tt.resolve(t, "dash.json")
			require.NoError(t, err)
			require.Equal(t, resolution(observedAt("")), res)
			require.Empty(t, tt.repo.reads)
			require.Empty(t, tt.folders.gets)
		})
	}
}

func TestResolvePathMissingFolders(t *testing.T) {
	t.Run("nested directories that are not on the branch", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.synced(t, teamUID, "team/")

		res, err := tt.resolve(t, "team/new/sub/dash.json")
		require.NoError(t, err)
		require.Equal(t, resolution(inMissingFolder(teamUID), ours("team/")).withMissing(
			MissingFolder{Dir: "team/new/", UID: newUID, To: observedAt(teamUID)},
			MissingFolder{Dir: "team/new/sub/", UID: subUID, To: inMissingFolder(teamUID)},
		), res)
		require.Equal(t, map[string]int{"team/": 1, "team/_folder.json": 1, "team/new/": 1}, tt.repo.reads,
			"team/new/sub/ is below a directory that is not on the branch")
		require.Equal(t, map[string]int{teamUID: 1}, tt.folders.gets)
	})

	t.Run("directory on the branch that is not synced yet", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/")
		tt.repo.files["team/new/_folder.json"] = folderMetadata("stable-new")
		tt.synced(t, teamUID, "team/")

		res, err := tt.resolve(t, "team/new/dash.json")
		require.NoError(t, err)
		require.Equal(t, resolution(inMissingFolder(teamUID), ours("team/")).withMissing(
			MissingFolder{Dir: "team/new/", UID: "stable-new", To: observedAt(teamUID)},
		), res)
	})

	t.Run("directory on the branch without _folder.json that is not synced yet", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/")
		tt.synced(t, teamUID, "team/")

		res, err := tt.resolve(t, "team/new/dash.json")
		require.NoError(t, err)
		require.Equal(t, resolution(inMissingFolder(teamUID), ours("team/")).withMissing(
			MissingFolder{Dir: "team/new/", UID: newUID, To: observedAt(teamUID)},
		), res)
		require.Equal(t, 1, tt.repo.reads["team/new/_folder.json"])
		require.Equal(t, 1, tt.folders.gets[newUID])
	})

	t.Run("directory without a folder above a folder of this repository", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/")
		tt.folders.folders[newUID] = newManagedAncestorFolder(t, tt.cfg, newUID, "team/new/")

		res, err := tt.resolve(t, "team/new/dash.json")
		require.NoError(t, err)
		require.Equal(t, resolution(observedAt(newUID), ours("team/new/")).withMissing(
			MissingFolder{Dir: "team/", UID: teamUID, To: observedAt("")},
		), res, "every directory without a folder is returned, also above a folder")
	})

	t.Run("top-level directory of a folder repository", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeFolder)
		tt.synced(t, locationRepo, "")

		res, err := tt.resolve(t, "team/dash.json")
		require.NoError(t, err)
		require.Equal(t, resolution(inMissingFolder(locationRepo)).withMissing(
			MissingFolder{Dir: "team/", UID: teamUID, To: observedAt(locationRepo)},
		), res)
	})

	for _, target := range []provisioning.SyncTargetType{provisioning.SyncTargetTypeInstance, provisioning.SyncTargetTypeFolderless} {
		t.Run("top-level directory of an "+string(target)+" repository", func(t *testing.T) {
			tt := newResolverTest(t, target)

			res, err := tt.resolve(t, "team/dash.json")
			require.NoError(t, err)
			require.Equal(t, resolution(inMissingFolder("")).withMissing(
				MissingFolder{Dir: "team/", UID: teamUID, To: observedAt("")},
			), res)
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
	modes := map[string]func(t *testing.T, tt *resolverTest, filePath string) (Resolution, error){
		"on the configured branch": func(t *testing.T, tt *resolverTest, filePath string) (Resolution, error) {
			return tt.resolve(t, filePath)
		},
		"on the configured branch of a repository that syncs": func(t *testing.T, tt *resolverTest, filePath string) (Resolution, error) {
			tt.cfg.Spec.Sync.Enabled = true
			return tt.resolve(t, filePath)
		},
		"on another branch": func(t *testing.T, tt *resolverTest, filePath string) (Resolution, error) {
			return tt.resolveOnWorkingBranch(t, filePath)
		},
	}

	for name, folder := range others {
		for mode, resolve := range modes {
			t.Run(name+" is no folder, and is returned with the path's folders, "+mode, func(t *testing.T) {
				tt := setup(t, folder)
				res, err := resolve(t, tt, "team/new/dash.json")
				require.NoError(t, err)
				require.Equal(t, resolution(inMissingFolder(teamUID), ours("team/"), tt.storedOn(t, "team/new/", newUID)).withMissing(
					MissingFolder{Dir: "team/new/", UID: newUID, To: observedAt(teamUID)},
				), res)
			})
		}
	}

	for name, folder := range relocated {
		for mode, resolve := range modes {
			t.Run(name+" is the directory's folder "+mode, func(t *testing.T) {
				res, err := resolve(t, setup(t, folder), "team/new/dash.json")
				require.NoError(t, err)
				require.Equal(t, resolution(observedAt(newUID), ours("team/"), ours("team/new/")), res)
			})
		}
	}

	belowUnsynced := func(t *testing.T) *resolverTest {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/")
		tt.folders.folders[newUID] = inFolder(t, newManagedAncestorFolder(t, tt.cfg, newUID, "team/old/"), "")
		return tt
	}
	for mode, resolve := range modes {
		t.Run("folder of this repository below a directory that is not synced is the directory's folder "+mode, func(t *testing.T) {
			res, err := resolve(t, belowUnsynced(t), "team/new/dash.json")
			require.NoError(t, err)
			require.Equal(t, resolution(observedAt(newUID), ours("team/new/")).withMissing(
				MissingFolder{Dir: "team/", UID: teamUID, To: observedAt("")},
			), res)
		})

		t.Run("directory without a folder below a folder of this repository at another path is in that folder "+mode, func(t *testing.T) {
			res, err := resolve(t, belowUnsynced(t), "team/new/sub/dash.json")
			require.NoError(t, err)
			require.Equal(t, resolution(inMissingFolder(newUID), ours("team/new/")).withMissing(
				MissingFolder{Dir: "team/", UID: teamUID, To: observedAt("")},
				MissingFolder{Dir: "team/new/sub/", UID: subUID, To: observedAt(newUID)},
			), res)
		})
	}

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
	for mode, resolve := range modes {
		t.Run("UID that the folder's stored directory also has is that folder "+mode, func(t *testing.T) {
			res, err := resolve(t, copied(t, "stable-new"), "team/copy/dash.json")
			require.NoError(t, err)
			require.Equal(t, resolution(observedAt("stable-new"), ours("team/"), ours("team/copy/")), res)
		})

		t.Run("folder of this repository whose stored directory has another UID is the directory's folder "+mode, func(t *testing.T) {
			res, err := resolve(t, copied(t, ""), "team/copy/dash.json")
			require.NoError(t, err)
			require.Equal(t, resolution(observedAt("stable-new"), ours("team/"), ours("team/copy/")), res)
		})
	}

	t.Run("folder of this repository for a directory that is not on the branch", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.synced(t, teamUID, "team/")
		tt.synced(t, newUID, "team/new/")

		res, err := tt.resolve(t, "team/new/dash.json")
		require.NoError(t, err)
		require.Equal(t, resolution(inMissingFolder(teamUID), ours("team/")).withMissing(
			MissingFolder{Dir: "team/new/", UID: newUID, To: observedAt(teamUID)},
		), res)
		require.Zero(t, tt.folders.gets[newUID])
	})

	t.Run("folder of this repository above a directory that is not on the branch", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance)
		tt.synced(t, teamUID, "team/")

		res, err := tt.resolve(t, "team/dash.json")
		require.NoError(t, err)
		require.Equal(t, resolution(inMissingFolder("")).withMissing(
			MissingFolder{Dir: "team/", UID: teamUID, To: observedAt("")},
		), res)
	})
}

func TestResolvePathAncestor(t *testing.T) {
	t.Run("a directory without a folder below a moved folder of this repository is in that folder", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/")
		tt.folders.folders[teamUID] = newManagedAncestorFolder(t, tt.cfg, teamUID, "old/")

		res, err := tt.resolve(t, "team/dash.json")
		require.NoError(t, err)
		require.Equal(t, resolution(observedAt(teamUID), ours("team/")), res, "the directory's own folder is where storage keeps it")

		res, err = tt.resolve(t, "team/new/dash.json")
		require.NoError(t, err)
		require.Equal(t, resolution(inMissingFolder(teamUID), ours("team/")).withMissing(
			MissingFolder{Dir: "team/new/", UID: newUID, To: observedAt(teamUID)},
		), res)
	})

	t.Run("a directory without a folder below a copied UID is in the folder that the UID names", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/", "copy/", "copy/new/")
		tt.synced(t, teamUID, "team/")
		tt.repo.files["copy/_folder.json"] = folderMetadata(teamUID)
		copyNewUID := ParseFolder("copy/new/", locationRepo).ID

		res, err := tt.resolve(t, "copy/new/dash.json")
		require.NoError(t, err)
		require.Equal(t, resolution(inMissingFolder(teamUID), ours("copy/")).withMissing(
			MissingFolder{Dir: "copy/new/", UID: copyNewUID, To: observedAt(teamUID)},
		), res)

		res, err = tt.resolve(t, "team/new/dash.json")
		require.NoError(t, err)
		require.Equal(t, resolution(inMissingFolder(teamUID), ours("team/")).withMissing(
			MissingFolder{Dir: "team/new/", UID: newUID, To: observedAt(teamUID)},
		), res)
	})

	t.Run("a directory without a folder below a folder of another manager is at the nearest folder of this repository", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/")
		tt.folders.folders[teamUID] = folderManagedBy(t, teamUID, "team/", &utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "other-repo"})

		res, err := tt.resolve(t, "team/new/dash.json")
		require.NoError(t, err)
		require.Equal(t, resolution(inMissingFolder(""), tt.storedOn(t, "team/", teamUID)).withMissing(
			MissingFolder{Dir: "team/", UID: teamUID, To: observedAt("")},
			MissingFolder{Dir: "team/new/", UID: newUID, To: inMissingFolder("")},
		), res)
	})
}

func TestResolvePathRoot(t *testing.T) {
	t.Run("missing root of a folder repository", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeFolder)

		_, err := tt.resolve(t, "team/dash.json")
		require.ErrorIs(t, err, ErrUnknownFolder)
	})

	t.Run("unmanaged root of a folder repository", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeFolder)
		tt.folders.folders[locationRepo] = folderManagedBy(t, locationRepo, "", nil)

		_, err := tt.resolve(t, "dash.json")
		require.ErrorIs(t, err, ErrUnknownFolder)
	})
}

func TestLookupDir(t *testing.T) {
	tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/")
	tt.repo.files["team/_folder.json"] = folderMetadata("stable-team")
	tt.folders.folders["stable-team"] = inFolder(t, folderManagedBy(t, "stable-team", "old/", &utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "other-repo"}), "parent")
	set := NewPathResolverFactory(tt.repo, tt.clients).ForRef("")

	for dir, want := range map[string]DirFacts{
		"":          {Dir: "", OnBranch: true},
		"team/":     {Dir: "team/", OnBranch: true, UID: "stable-team", UIDFromMetadata: true, Stored: true, Manager: utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "other-repo"}, SourcePath: "old/", Parent: "parent"},
		"team/new/": {Dir: "team/new/", OnBranch: true, UID: newUID},
		"other/":    {Dir: "other/", UID: ParseFolder("other/", locationRepo).ID},
		"other/a/":  {Dir: "other/a/", UID: ParseFolder("other/a/", locationRepo).ID},
	} {
		t.Run(dir, func(t *testing.T) {
			got, err := set.LookupDir(callerContext(t), dir)
			require.NoError(t, err)
			require.Equal(t, want, got)
		})
	}
	require.Zero(t, tt.repo.reads["other/a/"], "a directory below one that is not on the branch is not read")
}

func TestPathResolverFactoryForRef(t *testing.T) {
	tt := newResolverTest(t, provisioning.SyncTargetTypeInstance)
	tt.cfg.Spec.Type = provisioning.GitRepositoryType
	tt.cfg.Spec.Git = &provisioning.GitRepositoryConfig{Branch: "main"}
	factory := NewPathResolverFactory(tt.repo, tt.clients)

	for ref, configured := range map[string]bool{"": true, "main": true, "feature": false} {
		require.Equal(t, configured, factory.ForRef(ref).ConfiguredBranch(), "ref %q", ref)
	}
}

// versionedRepo is a branchRepo with versions, whose configured branch is at
// latest. It counts LatestRef calls.
type versionedRepo struct {
	*branchRepo
	latest    string
	latestErr error
	latestN   int
}

func (v *versionedRepo) LatestRef(context.Context) (string, error) {
	v.latestN++
	return v.latest, v.latestErr
}

func (v *versionedRepo) History(context.Context, string, string) ([]provisioning.HistoryItem, error) {
	return nil, errors.New("not expected")
}

func (v *versionedRepo) ListRefs(context.Context) ([]provisioning.RefItem, error) {
	return nil, errors.New("not expected")
}

func (v *versionedRepo) CompareFiles(context.Context, string, string) ([]repository.VersionedFileChange, error) {
	return nil, errors.New("not expected")
}

// stagedVersionedRepo is a versionedRepo that is also a staged repository.
type stagedVersionedRepo struct {
	*versionedRepo
}

func (stagedVersionedRepo) Push(context.Context) error   { return errors.New("not expected") }
func (stagedVersionedRepo) Remove(context.Context) error { return errors.New("not expected") }

func TestResolvePathReadsOneRevision(t *testing.T) {
	newVersioned := func(t *testing.T) (*resolverTest, *versionedRepo) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/")
		tt.synced(t, teamUID, "team/")
		tt.repo.ref = "c0ffee"
		return tt, &versionedRepo{branchRepo: tt.repo, latest: "c0ffee"}
	}

	t.Run("a set reads the configured branch at the commit it resolves once", func(t *testing.T) {
		tt, repo := newVersioned(t)
		set := NewPathResolverFactory(repo, tt.clients).ForRef("feature")
		for _, path := range []string{"team/dash.json", "team/new/dash.json", "team/new/sub/a.json"} {
			_, err := set.ResolvePath(callerContext(t), path)
			require.NoError(t, err)
		}
		require.Equal(t, 1, repo.latestN)
		require.Equal(t, map[string]int{"team/": 1, "team/_folder.json": 1, "team/new/": 1, "team/new/_folder.json": 1, "team/new/sub/": 1}, tt.repo.reads)

		_, err := NewPathResolverFactory(repo, tt.clients).ForRef("").ResolvePath(callerContext(t), "team/dash.json")
		require.NoError(t, err)
		require.Equal(t, 2, repo.latestN, "a new set resolves the commit again")
	})

	t.Run("a failure to resolve the commit fails the resolution", func(t *testing.T) {
		tt, repo := newVersioned(t)
		repo.latestErr = errors.New("unavailable")
		_, err := NewPathResolverFactory(repo, tt.clients).ForRef("").ResolvePath(callerContext(t), "team/dash.json")
		require.ErrorIs(t, err, repo.latestErr)
		require.Empty(t, tt.repo.reads)
	})

	t.Run("a staged repository is read at its configured branch", func(t *testing.T) {
		tt, repo := newVersioned(t)
		tt.repo.ref = ""
		_, err := NewPathResolverFactory(stagedVersionedRepo{repo}, tt.clients).ForRef("").ResolvePath(callerContext(t), "team/dash.json")
		require.NoError(t, err)
		require.Zero(t, repo.latestN)
	})
}

func TestResolvePathReadsOncePerSet(t *testing.T) {
	tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/")
	tt.synced(t, teamUID, "team/")
	set := NewPathResolverFactory(tt.repo, tt.clients).ForRef("")

	for _, path := range []string{"team/new/a.json", "team/new/sub/b.json", "team/c.json", "team/new/"} {
		_, err := set.ResolvePath(callerContext(t), path)
		require.NoError(t, err)
	}
	require.Equal(t, map[string]int{"team/": 1, "team/_folder.json": 1, "team/new/": 1}, tt.repo.reads)
	require.Equal(t, map[string]int{teamUID: 1}, tt.folders.gets)

	_, err := NewPathResolverFactory(tt.repo, tt.clients).ForRef("").ResolvePath(callerContext(t), "team/c.json")
	require.NoError(t, err)
	require.Equal(t, 2, tt.repo.reads["team/"], "a new set reads again")
}

func TestResolvePathErrors(t *testing.T) {
	failure := errors.New("unavailable")

	t.Run("directory read", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance)
		tt.repo.errs["team/"] = failure

		_, err := tt.resolve(t, "team/dash.json")
		require.ErrorIs(t, err, failure)
	})

	for name, err := range map[string]error{
		"configured branch missing":          repository.ErrRefNotFound,
		"configured branch missing, wrapped": fmt.Errorf("ref not found: main: %w", repository.ErrRefNotFound),
	} {
		t.Run(name, func(t *testing.T) {
			tt := newResolverTest(t, provisioning.SyncTargetTypeInstance)
			tt.repo.errs["team/"] = err

			res, resolveErr := tt.resolve(t, "team/dash.json")
			require.ErrorIs(t, resolveErr, repository.ErrRefNotFound)
			require.NotErrorIs(t, resolveErr, ErrUnknownFolder)
			require.Equal(t, Resolution{}, res)
		})
	}

	t.Run("metadata read", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.repo.errs["team/_folder.json"] = failure

		_, err := tt.resolve(t, "team/dash.json")
		require.ErrorIs(t, err, failure)
	})

	t.Run("invalid metadata", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.repo.files["team/_folder.json"] = []byte(`{"kind":"Folder","metadata":{}}`)

		_, err := tt.resolve(t, "team/dash.json")
		require.Error(t, err)
		require.NotErrorIs(t, err, ErrUnknownFolder)
	})

	t.Run("folder client", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.clients = NewMockResourceClients(t)
		tt.clients.EXPECT().Folder(mock.Anything).Return(nil, FolderKind, failure).Once()

		_, err := tt.resolve(t, "team/dash.json")
		require.ErrorIs(t, err, failure)
	})

	t.Run("folder get", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/")
		tt.folders.errs[teamUID] = failure

		_, err := tt.resolve(t, "team/dash.json")
		require.ErrorIs(t, err, failure)
		require.NotErrorIs(t, err, ErrUnknownFolder)
	})

	t.Run("root get", func(t *testing.T) {
		tt := newResolverTest(t, provisioning.SyncTargetTypeFolder)
		tt.folders.errs[locationRepo] = failure

		_, err := tt.resolve(t, "dash.json")
		require.ErrorIs(t, err, failure)
	})
}

func TestResolvePathMissingBranchInMetadata(t *testing.T) {
	tt := newResolverTest(t, provisioning.SyncTargetTypeInstance, "team/")
	tt.repo.errs["team/_folder.json"] = fmt.Errorf("ref not found: main: %w", repository.ErrRefNotFound)

	_, err := tt.resolve(t, "team/dash.json")
	require.ErrorIs(t, err, repository.ErrRefNotFound)
}
