package resources

import (
	"context"
	"errors"
	"fmt"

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

// ChangeSetProducer derives the change set of a files API write for the change
// set authorizer. Use one producer per request, so that its destinations come
// from one SetResolver.
type ChangeSetProducer struct {
	repo      *provisioning.Repository
	reader    repository.Reader
	clients   ResourceClients
	locations *LocationResolver
	resolver  authz.LocationResolver
	// ref is the branch the write goes to; empty for the configured branch.
	ref string
}

func NewChangeSetProducer(reader repository.Reader, clients ResourceClients) *ChangeSetProducer {
	locations := NewLocationResolver(reader, clients)
	return &ChangeSetProducer{
		repo:      reader.Config(),
		reader:    reader,
		clients:   clients,
		locations: locations,
		resolver:  locations.ForSet(),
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

func storedParent(obj *unstructured.Unstructured) (*authz.Location, error) {
	meta, err := utils.MetaAccessor(obj)
	if err != nil {
		return nil, fmt.Errorf("get stored metadata: %w", err)
	}
	return &authz.Location{Folder: foldermodel.ToLegacyFolderUID(meta.GetFolder()), Provenance: authz.ProvenanceObserved}, nil
}

type changeSetBuilder struct {
	p     *ChangeSetProducer
	set   authz.ChangeSet
	added map[string]bool
}

// OnRef returns the producer for a write to ref: with the same resolver on
// the configured branch, and with a resolver from ForWorkingBranch on another
// branch.
func (p *ChangeSetProducer) OnRef(ref string) *ChangeSetProducer {
	onRef := *p
	onRef.ref = ref
	if !onRef.onConfiguredBranch() {
		onRef.resolver = p.locations.ForWorkingBranch()
	}
	return &onRef
}

func (p *ChangeSetProducer) onConfiguredBranch() bool {
	return p.ref == "" || p.ref == p.repo.Branch()
}

func (p *ChangeSetProducer) newSet() *changeSetBuilder {
	return &changeSetBuilder{p: p, set: authz.ChangeSet{Namespace: p.repo.Namespace}, added: map[string]bool{}}
}

func (b *changeSetBuilder) add(c authz.Change) {
	if b.added[c.ID] {
		return
	}
	b.added[c.ID] = true
	b.set.Changes = append(b.set.Changes, c)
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

// MoveFile is a move of the file at from to to, with data as its new content
// when it is not empty. A move that keeps the resource's name moves the
// resource; one that renames it deletes the old resource and writes the new
// one.
func (p *ChangeSetProducer) MoveFile(ctx context.Context, from, to string, data []byte) (authz.ChangeSet, error) {
	b := p.newSet()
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

	if !src.sameResource(dst) && src.stored != nil {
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

// UpdateFolder is an update of the folder metadata of dir, in the folder's
// stored parent. On the configured branch, a stored folder that is not the
// folder of dir, at its path and in its parent directory's folder, is
// ErrFolderConflict. On another branch, a stored folder that this repository
// does not manage is no folder.
func (p *ChangeSetProducer) UpdateFolder(ctx context.Context, dir string) (authz.ChangeSet, error) {
	b := p.newSet()
	uid, stored, err := p.directoryFolder(ctx, dir)
	if err != nil {
		return authz.ChangeSet{}, err
	}
	if stored != nil && p.onConfiguredBranch() {
		if err := b.directoryHasFolder(ctx, dir, uid); err != nil {
			return authz.ChangeSet{}, err
		}
	}
	if stored == nil {
		if stored, err = p.branchFolder(ctx, dir); err != nil {
			return authz.ChangeSet{}, err
		}
		if stored != nil {
			uid = stored.GetName()
		}
	}
	if stored == nil {
		if err := b.createFolder(ctx, dir, uid); err != nil {
			return authz.ChangeSet{}, err
		}
		return b.set, nil
	}
	from, err := storedParent(stored)
	if err != nil {
		return authz.ChangeSet{}, err
	}
	to := *from
	b.add(authz.Change{ID: "folder:" + dir, Action: authz.ActionUpdate, Resource: FolderResource.GroupResource(), Name: uid, Path: dir, From: from, To: &to})
	return b.set, nil
}

// DeleteFolder is a delete of the directory dir. On another branch, a
// directory without a stored folder takes the folder that branchFolder
// returns. A directory with no folder of this repository is deleted as a
// resource that is not stored is: a delete named by the hash of its path, in
// the folder of its parent directory.
func (p *ChangeSetProducer) DeleteFolder(ctx context.Context, dir string) (authz.ChangeSet, error) {
	b := p.newSet()
	// The folder that the configured branch gives dir, when storage has it.
	_, stored, err := p.directoryFolder(ctx, dir)
	if err != nil {
		return authz.ChangeSet{}, err
	}
	if stored == nil {
		// On another branch, the folder that the branch's _folder.json names,
		// when Grafana has it as this repository's.
		if stored, err = p.branchFolder(ctx, dir); err != nil {
			return authz.ChangeSet{}, err
		}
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
	b.add(authz.Change{ID: "folder:" + dir, Action: authz.ActionDelete, Resource: FolderResource.GroupResource(), Name: uid, Path: dir, From: from})
	return b.set, nil
}

// MoveFolder is a move of the directory 'from' to 'to'. A folder whose
// directory has a _folder.json is moved. A folder without one is deleted, and
// the folder of 'to' is created with the hash of 'to'. On another branch, a
// directory without a stored folder takes the folder that branchFolder
// returns, and that folder is moved.
func (p *ChangeSetProducer) MoveFolder(ctx context.Context, from, to string) (authz.ChangeSet, error) {
	b := p.newSet()
	uid, stored, err := p.directoryFolder(ctx, from)
	if err != nil {
		return authz.ChangeSet{}, err
	}
	hasMetadata := false
	if stored == nil {
		if stored, err = p.branchFolder(ctx, from); err != nil {
			return authz.ChangeSet{}, err
		}
		if stored != nil {
			uid = stored.GetName()
			hasMetadata = true
		}
	}
	if !hasMetadata {
		if hasMetadata, err = p.hasFolderMetadata(ctx, from); err != nil {
			return authz.ChangeSet{}, err
		}
	}
	movedUID := uid
	if !hasMetadata {
		movedUID = ParseFolder(to, p.repo.Name).ID
	}
	if stored != nil && movedUID != uid {
		current, err := storedParent(stored)
		if err != nil {
			return authz.ChangeSet{}, err
		}
		b.add(authz.Change{ID: "folder:" + from, Action: authz.ActionDelete, Resource: FolderResource.GroupResource(), Name: uid, Path: from, From: current})
	}
	if stored == nil || movedUID != uid {
		if err := b.createFolder(ctx, to, movedUID); err != nil {
			return authz.ChangeSet{}, err
		}
		return b.set, nil
	}
	current, err := storedParent(stored)
	if err != nil {
		return authz.ChangeSet{}, err
	}
	dest, err := b.destination(ctx, to, true)
	if err != nil {
		return authz.ChangeSet{}, err
	}
	b.add(authz.Change{ID: "folder:" + from, Action: authz.ActionUpdate, Resource: FolderResource.GroupResource(), Name: uid, Path: to, From: current, To: dest})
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
	if res.stored != nil {
		from, err := res.storedLocation()
		if err != nil {
			return err
		}
		c.Action = authz.ActionUpdate
		c.From = from
	}
	b.add(c)
	return nil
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
	if current.sameResource(res) || current.stored == nil {
		return nil
	}
	from, err := current.storedLocation()
	if err != nil {
		return err
	}
	b.add(authz.Change{ID: "displaced:" + path, Action: authz.ActionDelete, Resource: current.resource, Name: current.name, Path: path, From: from})
	return nil
}

// deleteResource adds the delete of res.
func (b *changeSetBuilder) deleteResource(ctx context.Context, id, path string, res *fileResource) error {
	var from *authz.Location
	var err error
	switch {
	case res.stored != nil:
		from, err = res.storedLocation()
	case res.folderScoped:
		from, err = b.observedLocation(ctx, path)
	default:
		from = &authz.Location{Provenance: authz.ProvenanceObserved}
	}
	if err != nil {
		return err
	}
	b.add(authz.Change{ID: id, Action: authz.ActionDelete, Resource: res.resource, Name: res.name, Path: path, From: from})
	return nil
}

// createFolder adds the create of the folder uid for dir, in the folder of its
// parent directory, and a folder create for every directory above it with no
// folder.
func (b *changeSetBuilder) createFolder(ctx context.Context, dir, uid string) error {
	to, err := b.destination(ctx, dir, true)
	if err != nil {
		return err
	}
	b.add(authz.Change{ID: "folder:" + dir, Action: authz.ActionCreate, Resource: FolderResource.GroupResource(), Name: uid, Path: dir, To: to})
	return nil
}

// destination is where a write of path lands: for a folder-scoped kind, the
// folder of the directory that holds path, after the folder creates for the
// directories on path with no folder; for any other kind, no folder, after the
// folder creates for the directories the write adds to the configured branch.
func (b *changeSetBuilder) destination(ctx context.Context, path string, folderScoped bool) (*authz.Location, error) {
	if !folderScoped {
		if err := b.addedDirectories(ctx, path); err != nil {
			return nil, err
		}
		return &authz.Location{Provenance: authz.ProvenanceObserved}, nil
	}
	loc, missing, err := b.p.resolver.ResolvePath(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("resolve %q: %w", path, err)
	}
	if loc, missing, err = b.namedOnBranch(ctx, loc, missing); err != nil {
		return nil, err
	}
	for _, m := range missing {
		b.addFolderCreate(m)
	}
	return &loc, nil
}

// namedOnBranch returns loc and missing with the deepest missing directory for
// which branchFolder returns a folder as the destination: that folder, at its
// stored location, with only the directories below it still missing. It
// returns loc and missing unchanged when there is none.
func (b *changeSetBuilder) namedOnBranch(ctx context.Context, loc authz.Location, missing []authz.MissingFolder) (authz.Location, []authz.MissingFolder, error) {
	for i := len(missing) - 1; i >= 0; i-- {
		folder, err := b.p.branchFolder(ctx, missing[i].Dir)
		if err != nil {
			return authz.Location{}, nil, err
		}
		if folder == nil {
			continue
		}
		named := authz.Location{Folder: folder.GetName(), Provenance: authz.ProvenanceObserved}
		to := named
		var below []authz.MissingFolder
		for _, m := range missing[i+1:] {
			below = append(below, authz.MissingFolder{Dir: m.Dir, UID: m.UID, To: to})
			to = inMissingFolder(named.Folder)
		}
		return to, below, nil
	}
	return loc, missing, nil
}

// addedDirectories adds a folder create for each directory on path that is
// not on the configured branch.
func (b *changeSetBuilder) addedDirectories(ctx context.Context, path string) error {
	dir := safepath.Dir(path)
	if dir == "" {
		return nil
	}
	onBranch, err := b.p.directoryOnBranch(ctx, dir)
	if err != nil || onBranch {
		return err
	}
	_, missing, err := b.p.resolver.ResolvePath(ctx, path)
	if err != nil {
		return fmt.Errorf("resolve %q: %w", path, err)
	}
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
			b.addFolderCreate(m)
		}
	}
	return nil
}

func (b *changeSetBuilder) addFolderCreate(m authz.MissingFolder) {
	to := m.To
	b.add(authz.Change{ID: "folder:" + m.Dir, Action: authz.ActionCreate, Resource: FolderResource.GroupResource(), Name: m.UID, Path: m.Dir, To: &to})
}

// observedLocation is the folder of the directory that holds path, when that
// directory has one.
func (b *changeSetBuilder) observedLocation(ctx context.Context, path string) (*authz.Location, error) {
	loc, _, err := b.p.resolver.ResolvePath(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("resolve %q: %w", path, err)
	}
	if loc.Provenance != authz.ProvenanceObserved {
		return nil, fmt.Errorf("%w: %q", ErrNoStoredLocation, path)
	}
	return &loc, nil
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

// branchFolder returns the folder that the _folder.json of dir names on the
// producer's branch, when that is not the configured branch and Grafana has
// the folder as this repository's; nil otherwise.
func (p *ChangeSetProducer) branchFolder(ctx context.Context, dir string) (*unstructured.Unstructured, error) {
	if p.onConfiguredBranch() {
		return nil, nil
	}
	meta, _, err := ReadFolderMetadata(ctx, p.reader, dir, p.ref)
	if _, invalid := errors.AsType[*InvalidFolderMetadata](err); invalid || isMissing(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read folder metadata of %q on %q: %w", dir, p.ref, err)
	}
	client, _, err := p.clients.Folder(ctx)
	if err != nil {
		return nil, fmt.Errorf("get folder client: %w", err)
	}
	folder, err := p.stored(ctx, client, meta.Name)
	if err != nil || folder == nil {
		return nil, err
	}
	if managed, err := p.managedByRepository(folder); err != nil || !managed {
		return nil, err
	}
	return folder, nil
}

// directoryHasFolder returns ErrFolderConflict unless uid is the folder that
// the producer's resolver gives dir.
func (b *changeSetBuilder) directoryHasFolder(ctx context.Context, dir, uid string) error {
	loc, _, err := b.p.resolver.ResolvePath(ctx, safepath.Join(dir, folderMetadataFileName))
	if err != nil {
		return fmt.Errorf("resolve %q: %w", dir, err)
	}
	if loc.Provenance != authz.ProvenanceObserved || loc.Folder != uid {
		return fmt.Errorf("%w: %q", authz.ErrFolderConflict, dir)
	}
	return nil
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
	case errors.Is(err, repository.ErrRefNotFound):
		return false, fmt.Errorf("read %q: %w", dir, err)
	case isMissing(err):
		return false, nil
	}
	return false, fmt.Errorf("read %q: %w", dir, err)
}

// isMissing reports a file, ref or object that does not exist.
func isMissing(err error) bool {
	return errors.Is(err, repository.ErrFileNotFound) || errors.Is(err, repository.ErrRefNotFound) || apierrors.IsNotFound(err)
}
