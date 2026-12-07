package authz

import (
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Action is what a change does to a resource.
type Action string

const (
	ActionCreate Action = "create"
	ActionUpdate Action = "update"
	ActionDelete Action = "delete"
)

// Provenance is where a location was read from. The zero value is not
// trusted.
type Provenance string

const (
	// ProvenanceObserved is a location read from Grafana storage.
	ProvenanceObserved Provenance = "observed"
	// ProvenanceResolved is a destination resolved from another trusted source. A
	// destination in a folder that does not exist yet is given as the nearest
	// existing folder above it, with Location.Ancestor set.
	ProvenanceResolved Provenance = "resolved"
)

func (p Provenance) trusted() bool {
	return p == ProvenanceObserved || p == ProvenanceResolved
}

// Location is the folder a resource is in, or will be in.
type Location struct {
	// Folder is the folder UID. Empty means the root folder, or a kind that is
	// not folder-scoped.
	Folder     string
	Provenance Provenance
	// Ancestor marks a destination in a folder that does not exist yet, whether
	// or not the same change set creates it: Folder is then the nearest existing
	// folder above it, and an update with this destination is a move even when
	// Folder is its current folder.
	// It needs ProvenanceResolved.
	Ancestor bool
	// PathFolders are the stored folders on the path a LocationResolver
	// resolved, top first, without the root. The write rule does not read them.
	PathFolders []PathFolder
}

// Change is one change to one resource. A move is an update whose From and To
// folders differ, or whose To is an Ancestor.
type Change struct {
	// ID identifies the change within its ChangeSet; decisions are keyed by it.
	ID string
	// Refs are the caller's references this change stands for, such as several
	// operations collapsed into one change. A decision on the change applies to
	// all of them.
	Refs     []string
	Action   Action
	Resource schema.GroupResource
	Name     string
	// Path is optional and not used by the default rules.
	Path string
	// From is the current location, read from storage (ProvenanceObserved). Nil
	// for a create.
	From *Location
	// To is the location after the change. Nil for a delete.
	To *Location
}

// isMove must only be called on a valid change.
func (c Change) isMove() bool {
	return c.Action == ActionUpdate && (c.To.Ancestor || c.From.Folder != c.To.Folder)
}

// clone copies the locations, with their path folders, and the references, so
// that the copy does not share them with c.
func (c Change) clone() Change {
	if c.Refs != nil {
		c.Refs = append([]string(nil), c.Refs...)
	}
	if c.From != nil {
		from := c.From.clone()
		c.From = &from
	}
	if c.To != nil {
		to := c.To.clone()
		c.To = &to
	}
	return c
}

// clone copies l with its own PathFolders.
func (l Location) clone() Location {
	if l.PathFolders != nil {
		l.PathFolders = append([]PathFolder(nil), l.PathFolders...)
	}
	return l
}
