package resources

import (
	"context"
	"errors"
	"fmt"
	"slices"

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

// ErrConflictingChange is returned when a write would give two different
// changes the same change ID.
var ErrConflictingChange = errors.New("conflicting changes with the same ID")

// ChangeSetProducer derives the change set of a files API write for the change
// set authorizer. Use one producer per request, so that its destinations come
// from one SetResolver.
type ChangeSetProducer struct {
	repo      *provisioning.Repository
	reader    repository.Reader
	clients   ResourceClients
	locations *PathResolverFactory
	resolver  PathResolver
	// ref is the branch the write goes to; empty for the configured branch.
	ref string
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
		resolver:  locations.ForRef(""),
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

// OnRef returns the producer for a write to ref: with the same resolver on
// the configured branch, and with a resolver from ForRef on another
// branch.
func (p *ChangeSetProducer) OnRef(ref string) *ChangeSetProducer {
	onRef := *p
	onRef.ref = ref
	if !onRef.onConfiguredBranch() {
		onRef.resolver = p.locations.ForRef(ref)
	}
	return &onRef
}

// onConfiguredBranch reports whether the write goes to the repository's
// configured branch.
func (p *ChangeSetProducer) onConfiguredBranch() bool {
	return p.ref == "" || p.ref == p.repo.Branch()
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
	info, err := p.reader.Read(ctx, from, "")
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
	res, err := p.resolver.ResolvePath(ctx, safepath.Join(dir, folderMetadataFileName))
	if err != nil {
		return authz.ChangeSet{}, fmt.Errorf("resolve %q: %w", dir, err)
	}
	if err := p.folderConflict(res.PathFolders); err != nil {
		return authz.ChangeSet{}, err
	}
	uid, stored, err := p.directoryFolder(ctx, dir)
	if err != nil {
		return authz.ChangeSet{}, err
	}
	// No folder to update: the write creates one.
	if stored == nil {
		if err := b.createFolder(ctx, dir, uid); err != nil {
			return authz.ChangeSet{}, err
		}
		return b.set, nil
	}
	// The folder is updated where it is stored.
	from, err := storedParent(stored)
	if err != nil {
		return authz.ChangeSet{}, err
	}
	to := *from
	if err := b.add(authz.Change{ID: "folder:" + dir, Action: authz.ActionUpdate, Resource: FolderResource.GroupResource(), Name: uid, Path: dir, From: from, To: &to}); err != nil {
		return authz.ChangeSet{}, err
	}
	return b.set, nil
}

// DeleteFolder is a delete of the directory dir. A directory with no folder of
// this repository is deleted as a resource that is not stored is: a delete
// named by the hash of its path, in the folder of its parent directory.
func (p *ChangeSetProducer) DeleteFolder(ctx context.Context, dir string) (authz.ChangeSet, error) {
	b := p.newSet()
	// The folder that the configured branch gives dir, when storage has it.
	_, stored, err := p.directoryFolder(ctx, dir)
	if err != nil {
		return authz.ChangeSet{}, err
	}
	var uid string
	var from *authz.Location
	if stored != nil {
		// A folder was found: it is deleted from its stored parent.
		uid = stored.GetName()
		from, err = storedParent(stored)
	} else {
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
	return b.set, nil
}

// MoveFolder is a move of the directory 'from' to 'to'. A folder whose
// directory has a _folder.json on the configured branch is moved. A folder
// without one is deleted, and the folder of 'to' is created with the hash of
// 'to'.
func (p *ChangeSetProducer) MoveFolder(ctx context.Context, from, to string) (authz.ChangeSet, error) {
	b := p.newSet()
	uid, stored, err := p.directoryFolder(ctx, from)
	if err != nil {
		return authz.ChangeSet{}, err
	}
	// A folder whose directory has a _folder.json on the configured branch keeps
	// its UID at 'to'.
	hasMetadata, err := p.hasFolderMetadata(ctx, from)
	if err != nil {
		return authz.ChangeSet{}, err
	}
	// Without one, the folder of 'to' has the hash of its path.
	movedUID := uid
	if !hasMetadata {
		movedUID = ParseFolder(to, p.repo.Name).ID
	}
	// The UID changes: the stored folder is deleted.
	if stored != nil && movedUID != uid {
		current, err := storedParent(stored)
		if err != nil {
			return authz.ChangeSet{}, err
		}
		if err := b.add(authz.Change{ID: "folder:" + from, Action: authz.ActionDelete, Resource: FolderResource.GroupResource(), Name: uid, Path: from, From: current}); err != nil {
			return authz.ChangeSet{}, err
		}
	}
	// No stored folder, or a new UID: the folder of 'to' is created.
	if stored == nil || movedUID != uid {
		if err := b.createFolder(ctx, to, movedUID); err != nil {
			return authz.ChangeSet{}, err
		}
		return b.set, nil
	}
	// The stored folder keeps its UID and moves from its stored parent to the
	// folder of the parent directory of 'to'.
	current, err := storedParent(stored)
	if err != nil {
		return authz.ChangeSet{}, err
	}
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
	c := authz.Change{ID: id, Action: authz.ActionCreate, Resource: res.resource, Name: res.name, Path: path, To: to}
	// A resource in storage is updated from its stored folder.
	if res.stored != nil {
		if err := b.p.ownershipConflict(ctx, res.stored); err != nil {
			return err
		}
		from, err := res.storedLocation()
		if err != nil {
			return err
		}
		c.Action = authz.ActionUpdate
		c.From = from
	}
	return b.add(c)
}

// displaced adds a delete of the resource the configured branch holds at path,
// when it is another resource than res and it is in storage.
func (b *changeSetBuilder) displaced(ctx context.Context, path string, res *fileResource) error {
	info, err := b.p.reader.Read(ctx, path, "")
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
	return b.add(authz.Change{ID: id, Action: authz.ActionDelete, Resource: res.resource, Name: res.name, Path: path, From: from})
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
	res, err := b.p.resolver.ResolvePath(ctx, path)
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
	onBranch, err := b.p.directoryOnBranch(ctx, dir)
	if err != nil || onBranch {
		return err
	}
	res, err := b.p.resolver.ResolvePath(ctx, path)
	if err != nil {
		return fmt.Errorf("resolve %q: %w", path, err)
	}
	return b.addAddedFolders(ctx, res.Missing)
}

// addAddedFolders adds a folder create for each directory in missing that the
// configured branch does not have. missing is top first, so from the first
// such directory every directory below is added as well.
func (b *changeSetBuilder) addAddedFolders(ctx context.Context, missing []MissingFolder) error {
	added := false
	for _, m := range missing {
		if !added {
			onBranch, err := b.p.directoryOnBranch(ctx, m.Dir)
			if err != nil {
				return err
			}
			added = !onBranch
		}
		if added {
			if err := b.addFolderCreate(m); err != nil {
				return err
			}
		}
	}
	return nil
}

// addFolderCreate adds the create of the folder of m.Dir, named m.UID, at m.To.
func (b *changeSetBuilder) addFolderCreate(m MissingFolder) error {
	to := m.To
	return b.add(authz.Change{ID: "folder:" + m.Dir, Action: authz.ActionCreate, Resource: FolderResource.GroupResource(), Name: m.UID, Path: m.Dir, To: &to})
}

// observedLocation is the folder of the directory that holds path, when that
// directory has one.
func (b *changeSetBuilder) observedLocation(ctx context.Context, path string) (*authz.Location, error) {
	res, err := b.p.resolver.ResolvePath(ctx, path)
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
	info, err := p.reader.Read(ctx, path, "")
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", path, err)
	}
	return p.parseResource(ctx, path, info.Data)
}

// parseResource returns the resource data declares, and its stored object.
func (p *ChangeSetProducer) parseResource(ctx context.Context, path string, data []byte) (*fileResource, error) {
	obj, gvk, _, err := ParseFileResource(ctx, &repository.FileInfo{Path: path, Data: data})
	if err != nil {
		return nil, fmt.Errorf("parse %q: %w", path, err)
	}
	// Folders change through their directories, not through resource files.
	if gvk.GroupKind() == FolderKind.GroupKind() {
		return nil, fmt.Errorf("%q declares a folder", path)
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

// directoryFolder returns the UID of dir's folder on the configured branch, and
// the stored folder with that UID, nil when there is none. On another branch,
// a stored folder that this repository does not manage is nil as well.
func (p *ChangeSetProducer) directoryFolder(ctx context.Context, dir string) (string, *unstructured.Unstructured, error) {
	// On another branch, a directory that the configured branch does not have
	// is missing, as SetResolver resolves it: a folder still stored under its
	// path's UID belongs to a directory that the configured branch removed, and
	// the next sync removes it too.
	if !p.onConfiguredBranch() {
		onBranch, err := p.directoryOnBranch(ctx, dir)
		if err != nil {
			return "", nil, err
		}
		if !onBranch {
			return ParseFolder(dir, p.repo.Name).ID, nil, nil
		}
	}
	uid, err := GetFolderID(ctx, p.reader, dir, "")
	if err != nil {
		return "", nil, fmt.Errorf("get folder of %q: %w", dir, err)
	}
	client, _, err := p.clients.Folder(ctx)
	if err != nil {
		return "", nil, fmt.Errorf("get folder client: %w", err)
	}
	stored, err := p.stored(ctx, client, uid)
	if err != nil {
		return "", nil, err
	}
	if stored == nil || p.onConfiguredBranch() {
		return uid, stored, nil
	}
	managed, err := p.managedByRepository(stored)
	if err != nil {
		return "", nil, err
	}
	if !managed {
		return uid, nil, nil
	}
	return uid, stored, nil
}

// managedByRepository reports whether this repository manages obj.
func (p *ChangeSetProducer) managedByRepository(obj *unstructured.Unstructured) (bool, error) {
	meta, err := utils.MetaAccessor(obj)
	if err != nil {
		return false, fmt.Errorf("get stored metadata: %w", err)
	}
	manager, _ := meta.GetManagerProperties()
	return isManagedByRepository(manager, p.repo.Name), nil
}

// hasFolderMetadata reports whether dir has a _folder.json on the configured
// branch.
func (p *ChangeSetProducer) hasFolderMetadata(ctx context.Context, dir string) (bool, error) {
	_, _, err := ReadFolderMetadata(ctx, p.reader, dir, "")
	if isMissing(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read folder metadata of %q: %w", dir, err)
	}
	return true, nil
}

// directoryOnBranch reports whether dir is on the configured branch. A
// missing branch is an error.
func (p *ChangeSetProducer) directoryOnBranch(ctx context.Context, dir string) (bool, error) {
	_, err := p.reader.Read(ctx, dir, "")
	switch {
	case err == nil:
		return true, nil
	case isMissing(err):
		return false, nil
	}
	return false, fmt.Errorf("read %q: %w", dir, err)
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
