package authz

import (
	"context"
	"errors"
)

// ErrUnknownFolder is returned when the root of the source has no folder to
// resolve a path against.
var ErrUnknownFolder = errors.New("destination folder does not exist")

// MissingFolder is a directory on a path that has no folder yet.
type MissingFolder struct {
	// Dir is the directory, with a trailing slash.
	Dir string
	// UID is the UID the resolver computes for Dir. The write may give the new
	// folder another one.
	UID string
	// To is the location of the parent directory, where the folder is created.
	To Location
}

// PathFolder is the stored folder of a directory on a resolved path.
type PathFolder struct {
	// Dir is the directory, with a trailing slash.
	Dir string
	// ManagerIdentity is the identity of the folder's manager; empty for a
	// folder with no manager.
	ManagerIdentity string
}

// LocationResolver returns the destination of a change.
//
// Only folder-scoped kinds use it. Callers give the destination of any other
// kind as Location{Provenance: ProvenanceObserved}.
type LocationResolver interface {
	// ResolvePath returns the location of the directory that holds filePath, a
	// file or a directory with a trailing slash, in the source the resolver
	// reads. It also returns the directories on that path that have no folder
	// yet, top first.
	//
	// A directory with a folder is ProvenanceObserved, at the folder's stored
	// location, and the directories above it are not returned as missing. A
	// directory without one is given as the nearest folder above it,
	// ProvenanceResolved with Ancestor set. The location's PathFolders lists
	// the directories on the path that have a folder, with the folder's
	// manager, as the resolver read them.
	ResolvePath(ctx context.Context, filePath string) (Location, []MissingFolder, error)
}
