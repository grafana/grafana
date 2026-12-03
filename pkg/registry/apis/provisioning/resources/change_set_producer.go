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
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/converge/authz"
	foldermodel "github.com/grafana/grafana/pkg/services/folder"
)

// ErrNoStoredLocation is returned for a delete of a resource that is not in
// storage, when the directory that holds it has no folder either: the change
// has no current location to check.
var ErrNoStoredLocation = errors.New("no stored location")

// ChangeSetProducer derives the change set of a files API write for the change
// set authorizer. Every location comes from Grafana storage or from the
// repository's configured branch, never from the request's ref or body: the
// body only names the resource. Use one producer per request, so that its
// destinations come from one SetResolver.
type ChangeSetProducer struct {
	repo     *provisioning.Repository
	reader   repository.Reader
	clients  ResourceClients
	resolver authz.LocationResolver
}

func NewChangeSetProducer(reader repository.Reader, clients ResourceClients) *ChangeSetProducer {
	return &ChangeSetProducer{
		repo:     reader.Config(),
		reader:   reader,
		clients:  clients,
		resolver: NewLocationResolver(reader, clients).ForSet(),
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

// UpdateFolder is an update of the folder metadata of dir. It does not move
// the folder.
func (p *ChangeSetProducer) UpdateFolder(ctx context.Context, dir string) (authz.ChangeSet, error) {
	b := p.newSet()
	uid, stored, err := p.directoryFolder(ctx, dir)
	if err != nil {
		return authz.ChangeSet{}, err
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

// DeleteFolder is a delete of the directory dir.
func (p *ChangeSetProducer) DeleteFolder(ctx context.Context, dir string) (authz.ChangeSet, error) {
	b := p.newSet()
	uid, stored, err := p.directoryFolder(ctx, dir)
	if err != nil {
		return authz.ChangeSet{}, err
	}
	var from *authz.Location
	if stored != nil {
		from, err = storedParent(stored)
	} else {
		from, err = b.observedLocation(ctx, dir)
	}
	if err != nil {
		return authz.ChangeSet{}, err
	}
	b.add(authz.Change{ID: "folder:" + dir, Action: authz.ActionDelete, Resource: FolderResource.GroupResource(), Name: uid, Path: dir, From: from})
	return b.set, nil
}

// MoveFolder is a move of the directory from to to.
func (p *ChangeSetProducer) MoveFolder(ctx context.Context, from, to string) (authz.ChangeSet, error) {
	b := p.newSet()
	uid, stored, err := p.directoryFolder(ctx, from)
	if err != nil {
		return authz.ChangeSet{}, err
	}
	if stored == nil {
		if err := b.createFolder(ctx, to, uid); err != nil {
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

// deleteResource adds the delete of res. A resource that is not in storage is
// checked in the folder of the directory that holds it.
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
// directories on path with no folder.
func (b *changeSetBuilder) destination(ctx context.Context, path string, folderScoped bool) (*authz.Location, error) {
	if !folderScoped {
		return &authz.Location{Provenance: authz.ProvenanceObserved}, nil
	}
	loc, missing, err := b.p.resolver.ResolvePath(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("resolve %q: %w", path, err)
	}
	for _, m := range missing {
		to := m.To
		b.add(authz.Change{ID: "folder:" + m.Dir, Action: authz.ActionCreate, Resource: FolderResource.GroupResource(), Name: m.UID, Path: m.Dir, To: &to})
	}
	return &loc, nil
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
		// The write generates a new name, so nothing is stored under it.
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
// the stored folder with that UID, nil when there is none.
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
	return uid, stored, nil
}

// isMissing reports a file, ref or object that does not exist.
func isMissing(err error) bool {
	return errors.Is(err, repository.ErrFileNotFound) || errors.Is(err, repository.ErrRefNotFound) || apierrors.IsNotFound(err)
}
