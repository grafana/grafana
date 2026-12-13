package resources

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/apps/provisioning/pkg/safepath"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/converge/authz"
	foldermodel "github.com/grafana/grafana/pkg/services/folder"
)

// ErrNoStoredLocation is returned for a delete of a resource that is not in
// storage, when the directory that holds it has no folder either.
var ErrNoStoredLocation = errors.New("no stored location")

// ErrFolderConflict is returned, for a write to the configured branch of a
// repository that syncs, when a directory on the path names a folder that
// another manager manages or that has no manager: the write cannot use it.
var ErrFolderConflict = errors.New("folder belongs to another manager")

// ErrResourceConflict is returned when a write would change or delete a stored
// resource that this repository may not modify, as the writer's ownership check
// (CheckResourceOwnership) decides it.
var ErrResourceConflict = errors.New("resource belongs to another manager")

// errNotAResource is wrapped by parseResource when data declares no resource
// that a resource file can hold.
var errNotAResource = errors.New("not a resource file")

// maxFolderDepth bounds the walk up a stored folder's parents.
const maxFolderDepth = 128

// ErrConflictingChange is returned when a write would give two different
// changes the same change ID.
var ErrConflictingChange = errors.New("conflicting changes with the same ID")

// ChangeSetOperation is the files API write a change set is derived from.
type ChangeSetOperation string

const (
	ChangeSetWriteFile    ChangeSetOperation = "write_file"
	ChangeSetDeleteFile   ChangeSetOperation = "delete_file"
	ChangeSetMoveFile     ChangeSetOperation = "move_file"
	ChangeSetCreateFolder ChangeSetOperation = "create_folder"
	ChangeSetUpdateFolder ChangeSetOperation = "update_folder"
	ChangeSetDeleteFolder ChangeSetOperation = "delete_folder"
	ChangeSetMoveFolder   ChangeSetOperation = "move_folder"
)

// changeSetRequest is a files API write as the producer needs it: the
// operation, the branch it writes to, its paths, and the new file content.
type changeSetRequest struct {
	operation    ChangeSetOperation
	ref          string
	path         string
	originalPath string
	data         []byte
}

// ChangeSetProducer derives the change set of a files API write for the change
// set authorizer. Use one producer per request, so that its destinations, its
// directory facts and its reads come from one SetResolver.
type ChangeSetProducer struct {
	repo      *provisioning.Repository
	reader    repository.Reader
	clients   ResourceClients
	locations *PathResolverFactory
	// view is the SetResolver of the request, for the branch the write goes to.
	view *SetResolver
}

// NewChangeSetProducer returns a producer for writes to the configured branch.
// OnRef returns one for another branch.
func NewChangeSetProducer(reader repository.Reader, clients ResourceClients) *ChangeSetProducer {
	locations := NewPathResolverFactory(reader, clients)
	return &ChangeSetProducer{
		repo:      reader.Config(),
		reader:    reader,
		clients:   clients,
		locations: locations,
		view:      locations.ForRef(""),
	}
}

// fileResource is the resource a file declares.
type fileResource struct {
	resource     schema.GroupResource
	name         string
	folderScoped bool
	// stored is the object with that name in storage, nil when there is none.
	stored *unstructured.Unstructured
}

// sameResource reports whether other declares the same kind and name.
func (r *fileResource) sameResource(other *fileResource) bool {
	return r.resource == other.resource && r.name == other.name
}

// storedLocation is the folder the stored object is in.
func (r *fileResource) storedLocation() (*authz.Location, error) {
	if !r.folderScoped {
		return &authz.Location{Provenance: authz.ProvenanceObserved}, nil
	}
	return storedParent(r.stored)
}

// storedParent is the folder obj is stored in.
func storedParent(obj *unstructured.Unstructured) (*authz.Location, error) {
	meta, err := utils.MetaAccessor(obj)
	if err != nil {
		return nil, fmt.Errorf("get stored metadata: %w", err)
	}
	return &authz.Location{Folder: foldermodel.ToLegacyFolderUID(meta.GetFolder()), Provenance: authz.ProvenanceObserved}, nil
}

// changeSetBuilder collects the changes of one write, each change ID once.
type changeSetBuilder struct {
	p   *ChangeSetProducer
	set authz.ChangeSet
	// added is the index in set.Changes of each change ID.
	added map[string]int
}

// OnRef returns the producer for a write to ref: with the same SetResolver on
// the configured branch, and with one from ForRef on another branch.
func (p *ChangeSetProducer) OnRef(ref string) *ChangeSetProducer {
	onRef := *p
	if view := p.locations.ForRef(ref); !view.ConfiguredBranch() {
		onRef.view = view
	}
	return &onRef
}

// onConfiguredBranch reports whether the write goes to the repository's
// configured branch, as the SetResolver of the request records it.
func (p *ChangeSetProducer) onConfiguredBranch() bool {
	return p.view.ConfiguredBranch()
}

// read reads path at the revision of the configured branch that the request's
// SetResolver reads.
func (p *ChangeSetProducer) read(ctx context.Context, path string) (*repository.FileInfo, error) {
	revision, err := p.view.Revision(ctx)
	if err != nil {
		return nil, err
	}
	return p.reader.Read(ctx, path, revision)
}

// newSet starts an empty change set in the repository's namespace.
func (p *ChangeSetProducer) newSet() *changeSetBuilder {
	return &changeSetBuilder{p: p, set: authz.ChangeSet{Namespace: p.repo.Namespace}, added: map[string]int{}}
}

// add appends c. When the set already has a change with c's ID, the two must
// have the same effect, and c's Refs are added to that change; a different
// effect is ErrConflictingChange.
func (b *changeSetBuilder) add(c authz.Change) error {
	i, ok := b.added[c.ID]
	if !ok {
		b.added[c.ID] = len(b.set.Changes)
		b.set.Changes = append(b.set.Changes, c)
		return nil
	}
	current := &b.set.Changes[i]
	if !sameEffect(*current, c) {
		return fmt.Errorf("%w: %q", ErrConflictingChange, c.ID)
	}
	for _, ref := range c.Refs {
		if !slices.Contains(current.Refs, ref) {
			current.Refs = append(current.Refs, ref)
		}
	}
	return nil
}

// sameEffect reports whether a and b change the same resource in the same way,
// whatever their Refs.
func sameEffect(a, b authz.Change) bool {
	return a.Action == b.Action && a.Resource == b.Resource && a.Name == b.Name && a.Path == b.Path &&
		sameLocation(a.From, b.From) && sameLocation(a.To, b.To)
}

// sameLocation reports whether a and b are both nil or the same location.
func sameLocation(a, b *authz.Location) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// WriteFile is a create or update of the file at path with data.
func (p *ChangeSetProducer) WriteFile(ctx context.Context, path string, data []byte) (authz.ChangeSet, error) {
	b := p.newSet()
	res, err := p.parseResource(ctx, path, data)
	if err != nil {
		return authz.ChangeSet{}, err
	}
	if err := b.write(ctx, "write:"+path, path, res); err != nil {
		return authz.ChangeSet{}, err
	}
	if err := b.displaced(ctx, path, res); err != nil {
		return authz.ChangeSet{}, err
	}
	return b.set, nil
}

// DeleteFile is a delete of the file at path.
func (p *ChangeSetProducer) DeleteFile(ctx context.Context, path string) (authz.ChangeSet, error) {
	b := p.newSet()
	res, err := p.readResource(ctx, path)
	if err != nil {
		return authz.ChangeSet{}, err
	}
	if err := b.deleteResource(ctx, "delete:"+path, path, res); err != nil {
		return authz.ChangeSet{}, err
	}
	return b.set, nil
}

// MoveFile is a move of the file at 'from' to 'to', with data as its new
// content when it is not empty. A move that keeps the resource's name moves the
// resource; one that renames it deletes the old resource and writes the new
// one.
func (p *ChangeSetProducer) MoveFile(ctx context.Context, from, to string, data []byte) (authz.ChangeSet, error) {
	b := p.newSet()
	// The original file is read from the configured branch.
	info, err := p.read(ctx, from)
	if err != nil {
		return authz.ChangeSet{}, fmt.Errorf("read %q: %w", from, err)
	}
	src, err := p.parseResource(ctx, from, info.Data)
	if err != nil {
		return authz.ChangeSet{}, err
	}
	if len(data) == 0 {
		data = info.Data
	}
	dst, err := p.parseResource(ctx, to, data)
	if err != nil {
		return authz.ChangeSet{}, err
	}

	// A rename deletes the resource that the original file declares, as the
	// write does: from its stored folder, or, when it is not in storage, as
	// DeleteFile checks it.
	if !src.sameResource(dst) {
		if err := b.deleteResource(ctx, "source:"+from, from, src); err != nil {
			return authz.ChangeSet{}, err
		}
	}
	if err := b.write(ctx, "write:"+to, to, dst); err != nil {
		return authz.ChangeSet{}, err
	}
	if err := b.displaced(ctx, to, dst); err != nil {
		return authz.ChangeSet{}, err
	}
	return b.set, nil
}

// changeSet derives the change set of req.
func (p *ChangeSetProducer) changeSet(ctx context.Context, req changeSetRequest) (authz.ChangeSet, error) {
	// The request's ref selects the resolver.
	p = p.OnRef(req.ref)
	switch req.operation {
	case ChangeSetWriteFile:
		return p.WriteFile(ctx, req.path, req.data)
	case ChangeSetDeleteFile:
		return p.DeleteFile(ctx, req.path)
	case ChangeSetMoveFile:
		return p.MoveFile(ctx, req.originalPath, req.path, req.data)
	case ChangeSetCreateFolder:
		return p.CreateFolder(ctx, req.path)
	case ChangeSetUpdateFolder:
		return p.UpdateFolder(ctx, req.path)
	case ChangeSetDeleteFolder:
		return p.DeleteFolder(ctx, req.path)
	case ChangeSetMoveFolder:
		return p.MoveFolder(ctx, req.originalPath, req.path)
	}
	return authz.ChangeSet{}, fmt.Errorf("unknown operation %q", req.operation)
}

// CreateFolder is a create of the directory dir.
func (p *ChangeSetProducer) CreateFolder(ctx context.Context, dir string) (authz.ChangeSet, error) {
	b := p.newSet()
	if err := b.createFolder(ctx, dir, ParseFolder(dir, p.repo.Name).ID); err != nil {
		return authz.ChangeSet{}, err
	}
	return b.set, nil
}

// UpdateFolder is an update of the folder metadata of dir: an update of the
// folder that dir's UID names, in its stored parent, wherever storage keeps
// it. On another branch, a stored folder that this repository does not manage
// is no folder. On the configured branch, a folder on dir's path that the
// write cannot write into is ErrFolderConflict. Like every write, it needs the
// repository's root folder (ErrUnknownFolder).
func (p *ChangeSetProducer) UpdateFolder(ctx context.Context, dir string) (authz.ChangeSet, error) {
	b := p.newSet()
	// The write updates the folders of dir and of every directory above it.
	res, err := p.view.ResolvePath(ctx, safepath.Join(dir, folderMetadataFileName))
	if err != nil {
		return authz.ChangeSet{}, fmt.Errorf("resolve %q: %w", dir, err)
	}
	if err := p.folderConflict(res.PathFolders); err != nil {
		return authz.ChangeSet{}, err
	}
	f, from, err := p.directoryFolder(ctx, dir)
	if err != nil {
		return authz.ChangeSet{}, err
	}
	// No folder to update: the write creates one.
	if from == nil {
		if err := b.createFolder(ctx, dir, f.UID); err != nil {
			return authz.ChangeSet{}, err
		}
		return b.set, nil
	}
	// The folder is updated where it is stored.
	to := *from
	if err := b.add(authz.Change{ID: "folder:" + dir, Action: authz.ActionUpdate, Resource: FolderResource.GroupResource(), Name: f.UID, Path: dir, From: from, To: &to}); err != nil {
		return authz.ChangeSet{}, err
	}
	return b.set, nil
}

// DeleteFolder is a delete of the directory dir. A directory with no folder of
// this repository is deleted as a resource that is not stored is: a delete
// named by the hash of its path, in the folder of its parent directory.
func (p *ChangeSetProducer) DeleteFolder(ctx context.Context, dir string) (authz.ChangeSet, error) {
	b := p.newSet()
	// The folder that the configured branch gives dir, when it is dir's folder.
	f, from, err := p.directoryFolder(ctx, dir)
	if err != nil {
		return authz.ChangeSet{}, err
	}
	// A folder was found: it is deleted from its stored parent.
	uid := f.UID
	deleted := uid
	if from == nil {
		deleted = ""
		// No folder of this repository: as DeleteFile does for a resource that
		// is not stored, the delete is named by the hash of the directory's
		// path, in the folder of its parent directory. When that directory has
		// no folder either, observedLocation returns ErrNoStoredLocation.
		uid = ParseFolder(dir, p.repo.Name).ID
		from, err = b.observedLocation(ctx, dir)
	}
	if err != nil {
		return authz.ChangeSet{}, err
	}
	if err := b.add(authz.Change{ID: "folder:" + dir, Action: authz.ActionDelete, Resource: FolderResource.GroupResource(), Name: uid, Path: dir, From: from}); err != nil {
		return authz.ChangeSet{}, err
	}
	// The folder delete covers what storage keeps inside that folder only.
	if err := b.resourcesOutside(ctx, dir, deleted); err != nil {
		return authz.ChangeSet{}, err
	}
	return b.set, nil
}

// resourcesOutside adds a delete of each stored resource that a file in dir
// declares on the configured branch, when storage keeps it outside the folder
// tree of folder: a folder delete covers what is inside that tree only. folder
// is empty when the delete removes no stored folder. A file that declares no
// resource has nothing in storage to delete.
func (b *changeSetBuilder) resourcesOutside(ctx context.Context, dir, folder string) error {
	revision, err := b.p.view.Revision(ctx)
	if err != nil {
		return err
	}
	entries, err := b.p.reader.ReadTree(ctx, revision)
	if err != nil {
		return fmt.Errorf("read tree: %w", err)
	}
	for _, entry := range entries {
		if !entry.Blob || !strings.HasPrefix(entry.Path, dir) || path.Base(entry.Path) == folderMetadataFileName || IsPathSupported(entry.Path) != nil {
			continue
		}
		info, err := b.p.read(ctx, entry.Path)
		if err != nil {
			return fmt.Errorf("read %q: %w", entry.Path, err)
		}
		res, err := b.p.parseResource(ctx, entry.Path, info.Data)
		if errors.Is(err, errNotAResource) || errors.Is(err, ErrMissingName) {
			continue
		}
		if err != nil {
			return err
		}
		if res.stored == nil {
			continue
		}
		inside, err := b.p.inFolderTree(ctx, res, folder)
		if err != nil {
			return err
		}
		if inside {
			continue
		}
		if err := b.deleteResource(ctx, "delete:"+entry.Path, entry.Path, res); err != nil {
			return err
		}
	}
	return nil
}

// inFolderTree reports whether storage keeps res in folder or in a folder below
// it. A kind without a folder is in no folder tree.
func (p *ChangeSetProducer) inFolderTree(ctx context.Context, res *fileResource, folder string) (bool, error) {
	if folder == "" || !res.folderScoped {
		return false, nil
	}
	loc, err := res.storedLocation()
	if err != nil {
		return false, err
	}
	client, _, err := p.clients.Folder(ctx)
	if err != nil {
		return false, fmt.Errorf("get folder client: %w", err)
	}
	current := loc.Folder
	for range maxFolderDepth {
		switch current {
		case folder:
			return true, nil
		case "":
			return false, nil
		}
		parent, err := p.stored(ctx, client, current)
		if err != nil {
			return false, err
		}
		// A folder that storage no longer has ends the walk outside the tree.
		if parent == nil {
			return false, nil
		}
		meta, err := utils.MetaAccessor(parent)
		if err != nil {
			return false, fmt.Errorf("get stored metadata: %w", err)
		}
		current = foldermodel.ToLegacyFolderUID(meta.GetFolder())
	}
	return false, fmt.Errorf("folder %q is nested deeper than %d folders", loc.Folder, maxFolderDepth)
}

// MoveFolder is a move of the directory 'from' to 'to'. A folder whose
// directory has a _folder.json on the configured branch is moved. A folder
// without one is deleted, and the folder of 'to' is created with the hash of
// 'to'.
func (p *ChangeSetProducer) MoveFolder(ctx context.Context, from, to string) (authz.ChangeSet, error) {
	b := p.newSet()
	f, current, err := p.directoryFolder(ctx, from)
	if err != nil {
		return authz.ChangeSet{}, err
	}
	uid := f.UID
	// A folder whose directory has a _folder.json on the configured branch keeps
	// its UID at 'to'; without one, the folder of 'to' has the hash of its path.
	movedUID := uid
	if !f.UIDFromMetadata {
		movedUID = ParseFolder(to, p.repo.Name).ID
	}
	// The UID changes: the stored folder is deleted.
	if current != nil && movedUID != uid {
		if err := b.add(authz.Change{ID: "folder:" + from, Action: authz.ActionDelete, Resource: FolderResource.GroupResource(), Name: uid, Path: from, From: current}); err != nil {
			return authz.ChangeSet{}, err
		}
	}
	// No stored folder, or a new UID: the folder of 'to' is created.
	if current == nil || movedUID != uid {
		if err := b.createFolder(ctx, to, movedUID); err != nil {
			return authz.ChangeSet{}, err
		}
		return b.set, nil
	}
	// The stored folder keeps its UID and moves from its stored parent to the
	// folder of the parent directory of 'to'.
	dest, err := b.destination(ctx, to, true)
	if err != nil {
		return authz.ChangeSet{}, err
	}
	if err := b.add(authz.Change{ID: "folder:" + from, Action: authz.ActionUpdate, Resource: FolderResource.GroupResource(), Name: uid, Path: to, From: current, To: dest}); err != nil {
		return authz.ChangeSet{}, err
	}
	return b.set, nil
}

// write adds the create or update of res at path, in the folder of path's
// directory, and a folder create for every directory on path with no folder.
func (b *changeSetBuilder) write(ctx context.Context, id, path string, res *fileResource) error {
	to, err := b.destination(ctx, path, res.folderScoped)
	if err != nil {
		return err
	}
	// A resource in storage is updated, when this repository may.
	if res.stored != nil {
		if err := b.p.ownershipConflict(ctx, res.stored); err != nil {
			return err
		}
	}
	c, err := writeChange(id, path, res, to)
	if err != nil {
		return err
	}
	return b.add(c)
}

// writeChange is the change that writes res at path, to to: a create, or an
// update from its stored folder when storage has res.
func writeChange(id, path string, res *fileResource, to *authz.Location) (authz.Change, error) {
	c := authz.Change{ID: id, Action: authz.ActionCreate, Resource: res.resource, Name: res.name, Path: path, To: to}
	if res.stored == nil {
		return c, nil
	}
	from, err := res.storedLocation()
	if err != nil {
		return authz.Change{}, err
	}
	c.Action = authz.ActionUpdate
	c.From = from
	return c, nil
}

// displaced adds a delete of the resource the configured branch holds at path,
// when it is another resource than res and it is in storage.
func (b *changeSetBuilder) displaced(ctx context.Context, path string, res *fileResource) error {
	info, err := b.p.read(ctx, path)
	if isMissing(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %q: %w", path, err)
	}
	current, err := b.p.parseResource(ctx, path, info.Data)
	if err != nil {
		return fmt.Errorf("parse the file at %q: %w", path, err)
	}
	// Nothing is displaced when path holds res already, or a resource that is
	// not stored.
	if current.sameResource(res) || current.stored == nil {
		return nil
	}
	if err := b.p.ownershipConflict(ctx, current.stored); err != nil {
		return err
	}
	from, err := current.storedLocation()
	if err != nil {
		return err
	}
	return b.add(authz.Change{ID: "displaced:" + path, Action: authz.ActionDelete, Resource: current.resource, Name: current.name, Path: path, From: from})
}

// deleteResource adds the delete of res.
func (b *changeSetBuilder) deleteResource(ctx context.Context, id, path string, res *fileResource) error {
	var from *authz.Location
	var err error
	switch {
	case res.stored != nil:
		// In storage: deleted from its stored folder, when this repository may.
		if err := b.p.ownershipConflict(ctx, res.stored); err != nil {
			return err
		}
		from, err = res.storedLocation()
	case res.folderScoped:
		// Not in storage: deleted in the folder of the directory that holds it,
		// or ErrNoStoredLocation when that directory has no folder.
		from, err = b.observedLocation(ctx, path)
	default:
		// A kind without a folder.
		from = &authz.Location{Provenance: authz.ProvenanceObserved}
	}
	if err != nil {
		return err
	}
	return b.add(deleteChange(id, path, res, from))
}

// deleteChange is the delete of res at path, from from.
func deleteChange(id, path string, res *fileResource, from *authz.Location) authz.Change {
	return authz.Change{ID: id, Action: authz.ActionDelete, Resource: res.resource, Name: res.name, Path: path, From: from}
}

// createFolder adds the create of the folder uid for dir, in the folder of its
// parent directory, and a folder create for every directory above it with no
// folder.
func (b *changeSetBuilder) createFolder(ctx context.Context, dir, uid string) error {
	to, err := b.destination(ctx, dir, true)
	if err != nil {
		return err
	}
	return b.add(authz.Change{ID: "folder:" + dir, Action: authz.ActionCreate, Resource: FolderResource.GroupResource(), Name: uid, Path: dir, To: to})
}

// destination is where a write of path lands: for a folder-scoped kind, the
// folder of the directory that holds path, or the nearest folder above it; for
// any other kind, no folder. Either way, it adds a folder create for each
// directory the write adds to the configured branch.
func (b *changeSetBuilder) destination(ctx context.Context, path string, folderScoped bool) (*authz.Location, error) {
	if !folderScoped {
		if err := b.addedDirectories(ctx, path); err != nil {
			return nil, err
		}
		return &authz.Location{Provenance: authz.ProvenanceObserved}, nil
	}
	res, err := b.p.view.ResolvePath(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("resolve %q: %w", path, err)
	}
	// The write creates or updates the folders on path: on the configured
	// branch, one that it cannot write into is ErrFolderConflict.
	if err := b.p.folderConflict(res.PathFolders); err != nil {
		return nil, err
	}
	// A directory that the configured branch already has gets its folder from
	// the next sync, not from this request.
	if err := b.addAddedFolders(ctx, res.Missing); err != nil {
		return nil, err
	}
	return &res.Destination, nil
}

// checksFolders reports whether writes check the managers of the folders on
// their path: only on the configured branch of a repository that syncs, where
// the folder manager writes those folders.
func (p *ChangeSetProducer) checksFolders() bool {
	return p.onConfiguredBranch() && p.repo.Spec.Sync.Enabled
}

// folderConflict returns ErrFolderConflict when checksFolders holds and a
// folder on a resolved path, among folders, is not managed by this repository:
// a folder of another manager, of any kind, or one with no manager. The
// resolver does not use such a folder as the path's folder either.
func (p *ChangeSetProducer) folderConflict(folders []PathFolder) error {
	if !p.checksFolders() {
		return nil
	}
	for _, f := range folders {
		if !isManagedByRepository(utils.ManagerProperties{Kind: f.ManagerKind, Identity: f.ManagerIdentity}, p.repo.Name) {
			return fmt.Errorf("%w: %q", ErrFolderConflict, f.Dir)
		}
	}
	return nil
}

// addedDirectories adds a folder create for each directory on path that is
// not on the configured branch.
func (b *changeSetBuilder) addedDirectories(ctx context.Context, path string) error {
	dir := safepath.Dir(path)
	if dir == "" {
		return nil
	}
	// The directory that holds path is on the branch: the write adds none.
	f, err := b.p.view.LookupDir(ctx, dir)
	if err != nil || f.OnBranch {
		return err
	}
	res, err := b.p.view.ResolvePath(ctx, path)
	if err != nil {
		return fmt.Errorf("resolve %q: %w", path, err)
	}
	return b.addAddedFolders(ctx, res.Missing)
}

// addAddedFolders adds a folder create for each directory in missing that the
// configured branch does not have. missing is top first, so from the first
// such directory every directory below is added as well.
func (b *changeSetBuilder) addAddedFolders(ctx context.Context, missing []MissingFolder) error {
	onBranch := make([]bool, len(missing))
	for i, m := range missing {
		f, err := b.p.view.LookupDir(ctx, m.Dir)
		if err != nil {
			return err
		}
		onBranch[i] = f.OnBranch
	}
	for _, m := range addedFolders(missing, onBranch) {
		if err := b.add(folderCreate(m)); err != nil {
			return err
		}
	}
	return nil
}

// addedFolders returns the directories of missing that a write adds to the
// configured branch, where onBranch[i] tells whether the branch has
// missing[i]. missing is top first, so from the first directory that the branch
// does not have, every directory below is added as well.
func addedFolders(missing []MissingFolder, onBranch []bool) []MissingFolder {
	for i := range missing {
		if !onBranch[i] {
			return missing[i:]
		}
	}
	return nil
}

// folderCreate is the create of the folder of m.Dir, named m.UID, at m.To.
func folderCreate(m MissingFolder) authz.Change {
	to := m.To
	return authz.Change{ID: "folder:" + m.Dir, Action: authz.ActionCreate, Resource: FolderResource.GroupResource(), Name: m.UID, Path: m.Dir, To: &to}
}

// observedLocation is the folder of the directory that holds path, when that
// directory has one.
func (b *changeSetBuilder) observedLocation(ctx context.Context, path string) (*authz.Location, error) {
	res, err := b.p.view.ResolvePath(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("resolve %q: %w", path, err)
	}
	if res.Destination.Provenance != authz.ProvenanceObserved {
		return nil, fmt.Errorf("%w: %q", ErrNoStoredLocation, path)
	}
	return &res.Destination, nil
}

// readResource reads and parses the file at path on the configured branch.
func (p *ChangeSetProducer) readResource(ctx context.Context, path string) (*fileResource, error) {
	info, err := p.read(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", path, err)
	}
	return p.parseResource(ctx, path, info.Data)
}

// parseResource returns the resource data declares, and its stored object.
func (p *ChangeSetProducer) parseResource(ctx context.Context, path string, data []byte) (*fileResource, error) {
	obj, gvk, _, err := ParseFileResource(ctx, &repository.FileInfo{Path: path, Data: data})
	if err != nil {
		return nil, fmt.Errorf("parse %q: %w: %w", path, errNotAResource, err)
	}
	// Folders change through their directories, not through resource files.
	if gvk.GroupKind() == FolderKind.GroupKind() {
		return nil, fmt.Errorf("%q declares a folder: %w", path, errNotAResource)
	}
	client, gvr, err := p.clients.ForKind(ctx, *gvk)
	if err != nil {
		return nil, fmt.Errorf("get client for %s: %w", gvk.Kind, err)
	}
	res := &fileResource{
		resource:     gvr.GroupResource(),
		name:         obj.GetName(),
		folderScoped: supportsFolderAnnotation(p.clients.SupportedResources(), *gvk),
	}
	// A generated name has no stored object: the write is a create.
	if res.name == "" {
		res.name = obj.GetGenerateName()
		if res.name == "" {
			return nil, fmt.Errorf("%q: %w", path, ErrMissingName)
		}
		return res, nil
	}
	if res.stored, err = p.stored(ctx, client, res.name); err != nil {
		return nil, err
	}
	return res, nil
}

// ownershipConflict returns ErrResourceConflict when the writer's ownership
// check refuses obj to this repository: another manager's resource that does
// not allow edits, or an unmanaged one outside a migration.
func (p *ChangeSetProducer) ownershipConflict(ctx context.Context, obj *unstructured.Unstructured) error {
	err := CheckResourceOwnership(ctx, obj, obj.GetName(), utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: p.repo.Name})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrResourceConflict, err)
	}
	return nil
}

// stored returns the object called name, read as the provisioning identity, or
// nil when storage has none.
func (p *ChangeSetProducer) stored(ctx context.Context, client dynamic.ResourceInterface, name string) (*unstructured.Unstructured, error) {
	ctx, _, err := identity.WithProvisioningIdentity(ctx, p.repo.Namespace)
	if err != nil {
		return nil, err
	}
	obj, err := client.Get(ctx, name, metav1.GetOptions{})
	if isMissing(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get stored %q: %w", name, err)
	}
	return obj, nil
}

// directoryFolder returns what the request's SetResolver knows of dir and,
// when dir has a folder by its rule, the stored parent of that folder: a folder
// of this repository that dir's UID names, wherever storage keeps it, on any
// branch.
func (p *ChangeSetProducer) directoryFolder(ctx context.Context, dir string) (DirFacts, *authz.Location, error) {
	f, err := p.view.LookupDir(ctx, dir)
	if err != nil {
		return DirFacts{}, nil, err
	}
	if !p.view.HasFolder(f) {
		return f, nil, nil
	}
	return f, &authz.Location{Folder: foldermodel.ToLegacyFolderUID(f.Parent), Provenance: authz.ProvenanceObserved}, nil
}

// isMissing reports a file or object that does not exist. A missing branch is
// not one: its NotFound status means that nothing on it could be read, so
// callers return it as an error.
func isMissing(err error) bool {
	if errors.Is(err, repository.ErrRefNotFound) {
		return false
	}
	return errors.Is(err, repository.ErrFileNotFound) || apierrors.IsNotFound(err)
}
