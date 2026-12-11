package resources

import (
	"context"
	"errors"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/apps/provisioning/pkg/safepath"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/converge/authz"
)

// LocationResolver resolves the destinations of a repository's changes from
// the repository's configured branch and from Grafana storage. Use one
// SetResolver per change set, from ForSet.
type LocationResolver struct {
	reader  repository.Reader
	clients ResourceClients
}

func NewLocationResolver(reader repository.Reader, clients ResourceClients) *LocationResolver {
	return &LocationResolver{reader: reader, clients: clients}
}

// ForSet returns a resolver for one change set of a write to the configured
// branch. It reads each directory at most once.
func (r *LocationResolver) ForSet() *SetResolver {
	return &SetResolver{reader: r.reader, clients: r.clients, known: map[string]dirFolder{}}
}

// ForWorkingBranch returns a resolver for one change set of a write to
// another branch. It reads each directory at most once, and gives a directory
// a folder only when this repository manages it.
func (r *LocationResolver) ForWorkingBranch() *SetResolver {
	set := r.ForSet()
	set.workingBranch = true
	return set
}

// SetResolver maps each directory to its folder: the repository root to
// RootFolder, any other directory to the UID in its _folder.json, or to the
// hash of its path.
//
// A directory has a folder only when the directory is on the configured
// branch and its UID names a folder in storage, at its stored location. For a
// write to the configured branch, that is any folder with the UID; for a write
// to another branch, only one that this repository manages.
type SetResolver struct {
	reader        repository.Reader
	clients       ResourceClients
	known         map[string]dirFolder
	workingBranch bool
}

var _ authz.LocationResolver = (*SetResolver)(nil)

type dirFolder struct {
	uid       string
	onBranch  bool
	hasFolder bool
	// atPath marks a folder that stands for this directory's path: this
	// repository manages it, and storage keeps it with this directory as its
	// source path (isRepositoryFolderAt). A folder can be the directory's folder
	// without standing for its path, for example after a push moved it. The
	// root of an instance or folderless repository always stands for its path.
	atPath bool
	// manager is the manager identity of the folder, when it has one.
	manager string
}

// ResolvePath returns ErrUnknownFolder when the repository root has no folder.
func (s *SetResolver) ResolvePath(ctx context.Context, filePath string) (authz.Location, []authz.MissingFolder, error) {
	root, err := s.folder(ctx, "")
	if err != nil {
		return authz.Location{}, nil, err
	}
	if !root.hasFolder {
		return authz.Location{}, nil, fmt.Errorf("%w: repository root", authz.ErrUnknownFolder)
	}

	loc := authz.Location{Folder: root.uid, Provenance: authz.ProvenanceObserved}
	// ancestor is the nearest folder so far that stands for its own path. A
	// directory without a folder is located at it, as FindExistingAncestor
	// resolves it: a folder that storage keeps at another path, or that another
	// manager owns, does not stand for the path that names it, so it says
	// nothing about where the directories below that path belong. The root
	// always stands for its path here.
	ancestor := root.uid
	var missing []authz.MissingFolder
	var folders []authz.PathFolder
	for _, dir := range directoriesOf(safepath.Dir(filePath)) {
		f, err := s.folder(ctx, dir)
		if err != nil {
			return authz.Location{}, nil, err
		}
		if f.hasFolder {
			folders = append(folders, authz.PathFolder{Dir: dir, ManagerIdentity: f.manager})
			// A directory's own folder is the one its UID names, wherever storage
			// keeps it, as today's checks use it, so it needs no atPath.
			loc = authz.Location{Folder: f.uid, Provenance: authz.ProvenanceObserved}
			if f.atPath {
				ancestor = f.uid
			}
			missing = nil
			continue
		}
		missing = append(missing, authz.MissingFolder{Dir: dir, UID: f.uid, To: loc})
		loc = inMissingFolder(ancestor)
	}
	// Only the returned location carries the path's folders; the locations of
	// the missing folders do not.
	loc.PathFolders = folders
	return loc, missing, nil
}

// inMissingFolder is the location of a directory without a folder: the
// nearest folder above it that stands for its own path, which is the root
// folder when there is none.
func inMissingFolder(ancestor string) authz.Location {
	return authz.Location{Folder: ancestor, Provenance: authz.ProvenanceResolved, Ancestor: true}
}

// directoriesOf returns dir and the directories above it, top first, without
// the root.
func directoriesOf(dir string) []string {
	var dirs []string
	for d := safepath.EnsureTrailingSlash(dir); d != ""; d = safepath.Dir(d) {
		dirs = append([]string{d}, dirs...)
	}
	return dirs
}

// folder returns what the set knows of dir, reading it on first use. A
// directory below one that is not on the branch is not on it either, so it is
// not read, and has no _folder.json: its UID is the hash of its path.
func (s *SetResolver) folder(ctx context.Context, dir string) (dirFolder, error) {
	if f, ok := s.known[dir]; ok {
		return f, nil
	}
	cfg := s.reader.Config()
	f := dirFolder{uid: RootFolder(cfg), onBranch: true}
	var parent *dirFolder
	if dir != "" {
		p, err := s.folder(ctx, safepath.Dir(dir))
		if err != nil {
			return dirFolder{}, err
		}
		parent = &p
		f.onBranch = parent.onBranch
		if f.onBranch {
			if f.onBranch, err = s.directoryExists(ctx, dir); err != nil {
				return dirFolder{}, err
			}
		}
		f.uid = ParseFolder(dir, cfg.Name).ID
		if f.onBranch {
			if f.uid, err = GetFolderID(ctx, s.reader, dir, ""); err != nil {
				return dirFolder{}, fmt.Errorf("resolve folder for %q: %w", dir, err)
			}
		}
	}

	switch {
	case f.uid == "":
		// Instance and folderless repositories have their root in the root folder.
		f.hasFolder = true
		f.atPath = true
	case f.onBranch:
		if err := s.readStoredFolder(ctx, &f, dir, parent == nil); err != nil {
			return dirFolder{}, err
		}
	}
	s.known[dir] = f
	return f, nil
}

func (s *SetResolver) directoryExists(ctx context.Context, dir string) (bool, error) {
	_, err := s.reader.Read(ctx, dir, "")
	switch {
	case err == nil:
		return true, nil
	// ErrRefNotFound is a NotFound status as well, but the branch is gone, not
	// the directory.
	case errors.Is(err, repository.ErrRefNotFound):
		return false, fmt.Errorf("check directory %q: %w", dir, err)
	case errors.Is(err, repository.ErrFileNotFound) || apierrors.IsNotFound(err):
		return false, nil
	default:
		return false, fmt.Errorf("check directory %q: %w", dir, err)
	}
}

// readStoredFolder reads the folder with f's UID and sets whether it is the
// directory's folder, whether it stands for the directory's path (atPath), and
// its manager identity. The root's folder must stand for the root's path.
// Below the root, for a write to the configured branch, any folder with the
// UID is the directory's folder, where storage keeps it; for a write to
// another branch, only a folder that this repository manages is.
func (s *SetResolver) readStoredFolder(ctx context.Context, f *dirFolder, dir string, root bool) error {
	cfg := s.reader.Config()
	client, _, err := s.clients.Folder(ctx)
	if err != nil {
		return fmt.Errorf("get folder client: %w", err)
	}

	ctx, _, err = identity.WithProvisioningIdentity(ctx, cfg.Namespace)
	if err != nil {
		return err
	}

	obj, err := client.Get(ctx, f.uid, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get folder %q: %w", f.uid, err)
	}
	meta, err := utils.MetaAccessor(obj)
	if err != nil {
		return fmt.Errorf("get folder metadata: %w", err)
	}
	manager, _ := meta.GetManagerProperties()
	source, _ := meta.GetSourceProperties()
	f.manager = manager.Identity
	f.atPath = isRepositoryFolderAt(manager, source, cfg.Name, dir)
	switch {
	case root:
		f.hasFolder = f.atPath
	case s.workingBranch:
		// On another branch, a folder of another manager, or with no manager,
		// is no folder.
		f.hasFolder = isManagedByRepository(manager, cfg.Name)
	default:
		f.hasFolder = true
	}
	return nil
}
