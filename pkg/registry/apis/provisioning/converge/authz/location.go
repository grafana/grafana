package authz

import (
	"context"
	"errors"
)

// ErrUnknownFolder is returned when the root of the source has no folder to
// resolve a path against.
var ErrUnknownFolder = errors.New("destination folder does not exist")

// ErrFolderConflict is returned when a directory's UID names a folder that is
// not that directory's folder: it has another owner, another path or another
// parent. A write to the directory would be refused on that folder or would
// move it, and the change set has no change for either.
var ErrFolderConflict = errors.New("folder does not match its directory")

// MissingFolder is a directory on a path that has no folder yet. Writing a
// file below it creates the folder.
type MissingFolder struct {
	// Dir is the directory, with a trailing slash.
	Dir string
	// UID is the UID the resolver computes for Dir. The write may give the new
	// folder another one.
	UID string
	// To is the location of the parent directory, where the folder is created.
	To Location
}

// LocationResolver returns the destination of a change, read from Grafana
// storage or from a trusted source; never from the request itself.
//
// Only folder-scoped kinds use it. Callers give the destination of any other
// kind as Location{Provenance: ProvenanceObserved}.
type LocationResolver interface {
	// ResolvePath returns the location of the directory that holds filePath, a
	// file or a directory with a trailing slash, in the source the resolver
	// reads. It also returns the directories on that path that have no folder
	// yet, top first: writing filePath creates them, so the caller adds a
	// folder create for each.
	//
	// A directory with a folder is ProvenanceObserved. A directory without one
	// is given as the nearest folder above it, ProvenanceResolved with
	// Ancestor set. A directory whose UID names another folder is
	// ErrFolderConflict.
	ResolvePath(ctx context.Context, filePath string) (Location, []MissingFolder, error)
}
