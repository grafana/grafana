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

// ErrUnknownFolder is returned when the repository root has no folder to
// resolve a path against.
var ErrUnknownFolder = errors.New("destination folder does not exist")

// MissingFolder is a directory on a path that has no folder yet.
type MissingFolder struct {
	// Dir is the directory, with a trailing slash.
	Dir string
	// UID is the UID the directory names. The write may give the new folder
	// another one.
	UID string
	// To is the location of the parent directory, where the folder is created.
	To authz.Location
}

// PathFolder is a folder that storage holds under the UID of a directory on a
// resolved path, whoever manages it.
type PathFolder struct {
	// Dir is the directory, with a trailing slash.
	Dir string
	// ManagerKind and ManagerIdentity are the folder's manager; both are empty
	// for a folder with no manager.
	ManagerKind     utils.ManagerKind
	ManagerIdentity string
}

// Resolution is what a path resolves to.
type Resolution struct {
	// Destination is the location of the directory that holds the path.
	Destination authz.Location
	// Missing are the directories on the path that have no folder, top first.
	Missing []MissingFolder
	// PathFolders are the folders that storage holds under the UIDs of the
	// directories on the path, top first, without the root.
	PathFolders []PathFolder
}

// PathResolver resolves the destination of a path. Only folder-scoped kinds
// use it; the destination of any other kind is
// authz.Location{Provenance: authz.ProvenanceObserved}.
type PathResolver interface {
	// ResolvePath resolves filePath, a file or a directory with a trailing
	// slash.
	ResolvePath(ctx context.Context, filePath string) (Resolution, error)
}

// PathResolverFactory resolves the destinations of a repository's changes from
// the repository's configured branch and from Grafana storage. Use one
// SetResolver per change set, from ForRef.
type PathResolverFactory struct {
	reader  repository.Reader
	clients ResourceClients
}

func NewPathResolverFactory(reader repository.Reader, clients ResourceClients) *PathResolverFactory {
	return &PathResolverFactory{reader: reader, clients: clients}
}

// ForRef returns the resolver for one change set of a write to ref. An empty
// ref, or the name of the configured branch, is the configured branch, as the
// writer treats it. The resolver reads the configured branch either way.
func (f *PathResolverFactory) ForRef(ref string) *SetResolver {
	return &SetResolver{
		reader:           f.reader,
		clients:          f.clients,
		known:            map[string]DirFacts{},
		configuredBranch: ref == "" || ref == f.reader.Config().Branch(),
	}
}

// SetResolver is the view of one change set. It reads one revision of the
// configured branch, and each directory at most once.
//
// A directory has a folder when the configured branch has it and its UID names
// a folder in storage that this repository manages, wherever storage keeps it.
// The repository root has RootFolder, which must stand for the root's path.
type SetResolver struct {
	reader           repository.Reader
	clients          ResourceClients
	known            map[string]DirFacts
	configuredBranch bool
	// revision is the commit of the configured branch that the set reads, once
	// resolved; "" reads the configured branch itself.
	revision *string
}

var _ PathResolver = (*SetResolver)(nil)

// ConfiguredBranch reports whether the set is for a write to the configured
// branch.
func (s *SetResolver) ConfiguredBranch() bool {
	return s.configuredBranch
}

// DirFacts is what the configured branch and storage hold for one directory.
type DirFacts struct {
	// Dir is the directory, with a trailing slash; "" for the repository root.
	Dir string
	// OnBranch reports whether the configured branch has the directory. The
	// root always is.
	OnBranch bool
	// UID is the folder UID the directory names: RootFolder for the root,
	// otherwise the UID in its _folder.json or the hash of its path.
	UID string
	// UIDFromMetadata reports whether UID comes from the directory's
	// _folder.json.
	UIDFromMetadata bool
	// Stored reports whether storage holds a folder with UID. Storage is read
	// only for a directory that the configured branch has.
	Stored bool
	// Manager, SourcePath and Parent are those of the stored folder.
	Manager    utils.ManagerProperties
	SourcePath string
	Parent     string
}

// ResolvePath returns ErrUnknownFolder when the repository root has no folder.
//
// A directory with a folder is ProvenanceObserved, at the folder's stored
// location. A directory without one is located at the nearest folder above it,
// ProvenanceResolved with Ancestor set, and is returned in Missing.
func (s *SetResolver) ResolvePath(ctx context.Context, filePath string) (Resolution, error) {
	root, err := s.LookupDir(ctx, "")
	if err != nil {
		return Resolution{}, err
	}
	if !s.HasFolder(root) {
		return Resolution{}, fmt.Errorf("%w: repository root", ErrUnknownFolder)
	}

	res := Resolution{Destination: authz.Location{Folder: root.UID, Provenance: authz.ProvenanceObserved}}
	for _, dir := range directoriesOf(safepath.Dir(filePath)) {
		f, err := s.LookupDir(ctx, dir)
		if err != nil {
			return Resolution{}, err
		}
		if f.Stored {
			res.PathFolders = append(res.PathFolders, PathFolder{Dir: dir, ManagerKind: f.Manager.Kind, ManagerIdentity: f.Manager.Identity})
		}
		if s.HasFolder(f) {
			res.Destination = authz.Location{Folder: f.UID, Provenance: authz.ProvenanceObserved}
			continue
		}
		res.Missing = append(res.Missing, MissingFolder{Dir: dir, UID: f.UID, To: res.Destination})
		// The directories below resolve against the same folder, the nearest one
		// above that is a directory's folder.
		res.Destination = inMissingFolder(res.Destination.Folder)
	}
	return res, nil
}

// HasFolder reports whether the directory of f has a folder, by the rule of
// SetResolver.
func (s *SetResolver) HasFolder(f DirFacts) bool {
	repo := s.reader.Config().Name
	if f.Dir == "" {
		// Instance and folderless repositories have their root in the root folder.
		return f.UID == "" || (f.Stored && isRepositoryFolderAt(f.Manager, utils.SourceProperties{Path: f.SourcePath}, repo, ""))
	}
	return f.OnBranch && f.Stored && isManagedByRepository(f.Manager, repo)
}

// inMissingFolder is the location of a directory without a folder, given the
// nearest folder above it.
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

// LookupDir returns what the set knows of dir, reading it on first use. A
// directory below one that the configured branch does not have is not on it
// either, so it is not read: its UID is the hash of its path.
func (s *SetResolver) LookupDir(ctx context.Context, dir string) (DirFacts, error) {
	if f, ok := s.known[dir]; ok {
		return f, nil
	}
	cfg := s.reader.Config()
	f := DirFacts{Dir: dir, OnBranch: true, UID: RootFolder(cfg)}
	if dir != "" {
		parent, err := s.LookupDir(ctx, safepath.Dir(dir))
		if err != nil {
			return DirFacts{}, err
		}
		f.OnBranch = parent.OnBranch
		if f.OnBranch {
			if f.OnBranch, err = s.directoryExists(ctx, dir); err != nil {
				return DirFacts{}, err
			}
		}
		f.UID = ParseFolder(dir, cfg.Name).ID
		if f.OnBranch {
			if f.UID, f.UIDFromMetadata, err = s.metadataUID(ctx, dir, f.UID); err != nil {
				return DirFacts{}, err
			}
		}
	}
	// The root folder of an instance or folderless repository is not stored.
	if f.UID != "" && f.OnBranch {
		if err := s.readStoredFolder(ctx, &f); err != nil {
			return DirFacts{}, err
		}
	}
	s.known[dir] = f
	return f, nil
}

// Revision returns the ref that the set reads the configured branch at,
// resolving it on first use: the branch's current commit when the repository
// has versions, and "" otherwise. A staged repository reads its own working
// state and takes no commit as a ref.
func (s *SetResolver) Revision(ctx context.Context) (string, error) {
	if s.revision != nil {
		return *s.revision, nil
	}
	revision := ""
	versioned, ok := s.reader.(repository.Versioned)
	if _, staged := s.reader.(repository.StagedRepository); ok && !staged {
		latest, err := versioned.LatestRef(ctx)
		if err != nil {
			return "", fmt.Errorf("resolve configured branch: %w", err)
		}
		revision = latest
	}
	s.revision = &revision
	return revision, nil
}

func (s *SetResolver) directoryExists(ctx context.Context, dir string) (bool, error) {
	revision, err := s.Revision(ctx)
	if err != nil {
		return false, err
	}
	_, err = s.reader.Read(ctx, dir, revision)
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

// metadataUID returns the UID in dir's _folder.json, or pathUID when dir has
// none, as ParseFolderWithMetadata reads it.
func (s *SetResolver) metadataUID(ctx context.Context, dir, pathUID string) (string, bool, error) {
	revision, err := s.Revision(ctx)
	if err != nil {
		return "", false, err
	}
	meta, _, err := ReadFolderMetadata(ctx, s.reader, dir, revision)
	switch {
	case err == nil:
		return meta.Name, true, nil
	// A missing branch is a NotFound status as well, but nothing on the branch
	// could be read.
	case errors.Is(err, repository.ErrRefNotFound):
		return "", false, fmt.Errorf("resolve folder for %q: %w", dir, err)
	case errors.Is(err, repository.ErrFileNotFound) || apierrors.IsNotFound(err):
		return pathUID, false, nil
	default:
		return "", false, fmt.Errorf("resolve folder for %q: %w", dir, err)
	}
}

// readStoredFolder reads the folder with f's UID, as the provisioning
// identity, and records whether storage holds it, with its manager, source
// path and parent.
func (s *SetResolver) readStoredFolder(ctx context.Context, f *DirFacts) error {
	cfg := s.reader.Config()
	client, _, err := s.clients.Folder(ctx)
	if err != nil {
		return fmt.Errorf("get folder client: %w", err)
	}

	ctx, _, err = identity.WithProvisioningIdentity(ctx, cfg.Namespace)
	if err != nil {
		return err
	}

	obj, err := client.Get(ctx, f.UID, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get folder %q: %w", f.UID, err)
	}
	meta, err := utils.MetaAccessor(obj)
	if err != nil {
		return fmt.Errorf("get folder metadata: %w", err)
	}
	manager, _ := meta.GetManagerProperties()
	source, _ := meta.GetSourceProperties()
	f.Stored = true
	f.Manager = manager
	f.SourcePath = source.Path
	f.Parent = meta.GetFolder()
	return nil
}
