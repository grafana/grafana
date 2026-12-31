package resources

import (
	"context"
	"maps"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

func isManagedByRepository(manager utils.ManagerProperties, repositoryName string) bool {
	return manager.Kind == utils.ManagerKindRepo && manager.Identity == repositoryName
}

// ResourceIdentifier uniquely identifies a resource for takeover allowlisting
// during migration. It is keyed by name, group, and kind.
type ResourceIdentifier struct {
	Name  string
	Group string
	Kind  string
}

// TakeoverAllowlist is an immutable, concurrency-safe set of resource
// identifiers that the sync phase is permitted to claim even when they
// are currently unmanaged. Build it once via NewTakeoverAllowlist and
// then share freely across goroutines -- only read access is exposed.
type TakeoverAllowlist struct {
	ids map[ResourceIdentifier]struct{}
}

// NewTakeoverAllowlist creates an immutable allowlist from the given set.
// The map is defensively copied so the caller is free to mutate ids afterwards.
func NewTakeoverAllowlist(ids map[ResourceIdentifier]struct{}) *TakeoverAllowlist {
	cp := make(map[ResourceIdentifier]struct{}, len(ids))
	maps.Copy(cp, ids)
	return &TakeoverAllowlist{ids: cp}
}

// Contains reports whether id is in the allowlist.
func (a *TakeoverAllowlist) Contains(id ResourceIdentifier) bool {
	_, ok := a.ids[id]
	return ok
}

type takeoverAllowlistKey struct{}

// WithTakeoverAllowlist returns a context that carries the given allowlist.
// During sync, CheckResourceOwnership will permit claiming unmanaged
// resources whose identifier is in this set.
func WithTakeoverAllowlist(ctx context.Context, allowlist *TakeoverAllowlist) context.Context {
	return context.WithValue(ctx, takeoverAllowlistKey{}, allowlist)
}

// TakeoverAllowlistFromContext returns the takeover allowlist stored in ctx, or nil.
func TakeoverAllowlistFromContext(ctx context.Context) *TakeoverAllowlist {
	v, _ := ctx.Value(takeoverAllowlistKey{}).(*TakeoverAllowlist)
	return v
}

// RepoRef identifies the repository that asks to write a resource.
type RepoRef struct {
	Name string
	UID  string
}

func (r RepoRef) manager() utils.ManagerProperties {
	return utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: r.Name}
}

// TakeoverMark returns the takeoverBy annotation value that lets the repository take over a resource.
// The mark holds the repository UID, so a new repository with a reused name cannot use an old mark.
func TakeoverMark(repo RepoRef) string {
	return string(utils.ManagerKindRepo) + ":" + repo.Name + "@" + repo.UID
}

// takeoverAllowed reports whether the repository may claim an unmanaged resource.
// A migration allowlist entry or a takeoverBy mark for the repository allows it.
func takeoverAllowed(ctx context.Context, existing *unstructured.Unstructured, id ResourceIdentifier, repo RepoRef) bool {
	if allowlist := TakeoverAllowlistFromContext(ctx); allowlist != nil && allowlist.Contains(id) {
		return true
	}
	if repo.UID == "" {
		return false
	}
	mark := existing.GetAnnotations()[utils.AnnoKeyTakeoverBy]
	return mark != "" && mark == TakeoverMark(repo)
}

// CheckResourceOwnership validates that the requesting manager can modify the existing resource.
// Returns an error if the existing resource is owned by a different manager that doesn't allow edits.
// If existingResource is nil, no ownership conflict exists (new resource).
// Unmanaged resources (no manager annotations) are rejected unless their identifier
// appears in the takeover allowlist stored in ctx (set during migration),
// or they carry a takeoverBy mark for the requesting repository (name and UID).
func CheckResourceOwnership(ctx context.Context, existingResource *unstructured.Unstructured, resourceName string, repo RepoRef) error {
	if existingResource == nil {
		return nil
	}
	requestingManager := repo.manager()

	existingMeta, err := utils.MetaAccessor(existingResource)
	if err != nil {
		return nil
	}

	currentManager, hasManager := existingMeta.GetManagerProperties()
	if !hasManager {
		gvk := existingResource.GroupVersionKind()
		id := ResourceIdentifier{Name: resourceName, Group: gvk.Group, Kind: gvk.Kind}
		if takeoverAllowed(ctx, existingResource, id, repo) {
			return nil
		}
		return NewResourceUnmanagedConflictError(resourceName, requestingManager)
	}

	if currentManager.Kind == requestingManager.Kind && currentManager.Identity == requestingManager.Identity {
		return nil
	}

	if currentManager.AllowsEdits {
		return nil
	}

	return NewResourceOwnershipConflictError(resourceName, currentManager, requestingManager)
}
