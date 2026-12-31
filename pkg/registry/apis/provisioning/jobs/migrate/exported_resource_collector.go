package migrate

import (
	"context"
	"sort"
	"sync"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
)

// exportedResourceCollector wraps a JobProgressRecorder and captures the
// identifiers of resources that were successfully exported. The collected
// set is later used as a takeover allowlist so the subsequent sync phase
// can claim those specific unmanaged resources.
//
// It also captures the resources that the repository already held, for example when a
// job runs again on the same branch. They are not in the allowlist, but a branch
// migration still has to mark them.
type exportedResourceCollector struct {
	jobs.JobProgressRecorder
	mu       sync.Mutex
	exported map[resources.ResourceIdentifier]struct{}
	existing map[resources.ResourceIdentifier]struct{}
}

func newExportedResourceCollector(inner jobs.JobProgressRecorder) *exportedResourceCollector {
	return &exportedResourceCollector{
		JobProgressRecorder: inner,
		exported:            make(map[resources.ResourceIdentifier]struct{}),
		existing:            make(map[resources.ResourceIdentifier]struct{}),
	}
}

func (c *exportedResourceCollector) Record(ctx context.Context, result jobs.JobResourceResult) {
	c.JobProgressRecorder.Record(ctx, result)

	if result.Error() != nil {
		return
	}
	if result.Name() == "" {
		return
	}

	id := resources.ResourceIdentifier{
		Name:  result.Name(),
		Group: result.Group(),
		Kind:  result.Kind(),
	}
	switch {
	case result.Action() == repository.FileActionCreated:
		c.mu.Lock()
		c.exported[id] = struct{}{}
		c.mu.Unlock()
	case result.Action() == repository.FileActionIgnored && result.Reason() == provisioning.ReasonAlreadyInRepository:
		c.mu.Lock()
		c.existing[id] = struct{}{}
		c.mu.Unlock()
	}
}

// ExportedResources returns an immutable, concurrency-safe allowlist of
// the resource identifiers that were successfully exported.
// Safe to call after the export phase completes.
func (c *exportedResourceCollector) ExportedResources() *resources.TakeoverAllowlist {
	c.mu.Lock()
	defer c.mu.Unlock()

	return resources.NewTakeoverAllowlist(c.exported)
}

// ResourcesToMark returns the identifiers of the resources that a branch migration marks for
// takeover, in a stable order. These are the exported resources and the resources that the
// repository already held. Safe to call after the export phase completes.
func (c *exportedResourceCollector) ResourcesToMark() []resources.ResourceIdentifier {
	c.mu.Lock()
	defer c.mu.Unlock()

	ids := make([]resources.ResourceIdentifier, 0, len(c.exported)+len(c.existing))
	for id := range c.exported {
		ids = append(ids, id)
	}
	for id := range c.existing {
		if _, ok := c.exported[id]; !ok {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := ids[i], ids[j]
		if a.Group != b.Group {
			return a.Group < b.Group
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Name < b.Name
	})
	return ids
}

// FoldersToMark returns the folders of ResourcesToMark.
// Safe to call after the export phase completes.
func (c *exportedResourceCollector) FoldersToMark() []resources.ResourceIdentifier {
	folder := resources.FolderKind.GroupKind()
	var folders []resources.ResourceIdentifier
	for _, id := range c.ResourcesToMark() {
		if id.Group == folder.Group && id.Kind == folder.Kind {
			folders = append(folders, id)
		}
	}
	return folders
}

// ExportedNonFolderResources returns the references of the successfully exported
// resources, excluding folders. A selective branch migration uses this to delete
// only the resources it migrated: folders are emitted purely to resolve paths and
// may be shared with resources that were not migrated, so they are left in place.
// Safe to call after the export phase completes.
func (c *exportedResourceCollector) ExportedNonFolderResources() []provisioning.ResourceRef {
	c.mu.Lock()
	defer c.mu.Unlock()

	folder := resources.FolderKind.GroupKind()
	refs := make([]provisioning.ResourceRef, 0, len(c.exported))
	for id := range c.exported {
		if id.Group == folder.Group && id.Kind == folder.Kind {
			continue
		}
		refs = append(refs, provisioning.ResourceRef{Name: id.Name, Group: id.Group, Kind: id.Kind})
	}
	return refs
}
