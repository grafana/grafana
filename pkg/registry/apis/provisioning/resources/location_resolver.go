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
	foldermodel "github.com/grafana/grafana/pkg/services/folder"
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
// another branch. It reads each directory at most once, and never returns
// ErrFolderConflict.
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
// branch and its UID names one of this repository's folders. For a write to
// the configured branch, the folder must also be in storage at the
// directory's path, in the parent directory's folder.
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
	var missing []authz.MissingFolder
	for _, dir := range directoriesOf(safepath.Dir(filePath)) {
		f, err := s.folder(ctx, dir)
		if err != nil {
			return authz.Location{}, nil, err
		}
		if f.hasFolder {
			loc = authz.Location{Folder: f.uid, Provenance: authz.ProvenanceObserved}
			missing = nil
			continue
		}
		missing = append(missing, authz.MissingFolder{Dir: dir, UID: f.uid, To: loc})
		loc = inMissingFolder(loc.Folder)
	}
	return loc, missing, nil
}

// inMissingFolder is the location of a directory without a folder: the
// nearest folder above it, which is the root folder when there is none.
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
	case f.onBranch:
		hasFolder, err := s.repositoryFolderExists(ctx, f.uid, dir, parent)
		if err != nil {
			return dirFolder{}, err
		}
		f.hasFolder = hasFolder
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

// repositoryFolderExists reports whether the folder exists and this repository
// manages it; the root's folder must also be for the root's path. Below the
// root, for a write to the configured branch, a folder that this repository
// does not manage, or that storage keeps at another path or under another
// parent, is ErrFolderConflict; for a write to another branch, a folder that
// this repository does not manage is no folder. parent is nil for the
// repository root.
func (s *SetResolver) repositoryFolderExists(ctx context.Context, folderID, dir string, parent *dirFolder) (bool, error) {
	cfg := s.reader.Config()
	client, _, err := s.clients.Folder(ctx)
	if err != nil {
		return false, fmt.Errorf("get folder client: %w", err)
	}

	ctx, _, err = identity.WithProvisioningIdentity(ctx, cfg.Namespace)
	if err != nil {
		return false, err
	}

	obj, err := client.Get(ctx, folderID, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get folder %q: %w", folderID, err)
	}
	meta, err := utils.MetaAccessor(obj)
	if err != nil {
		return false, fmt.Errorf("get folder metadata: %w", err)
	}
	manager, _ := meta.GetManagerProperties()
	source, _ := meta.GetSourceProperties()
	managed := isManagedByRepository(manager, cfg.Name)
	if parent == nil {
		return managed && safepath.EnsureTrailingSlash(source.Path) == dir, nil
	}
	if s.workingBranch {
		return managed, nil
	}
	if !managed || safepath.EnsureTrailingSlash(source.Path) != dir || !parent.hasFolder || foldermodel.ToLegacyFolderUID(meta.GetFolder()) != parent.uid {
		return false, fmt.Errorf("%w: %q", authz.ErrFolderConflict, dir)
	}
	return true, nil
}
