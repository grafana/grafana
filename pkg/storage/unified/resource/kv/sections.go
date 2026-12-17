package kv

import (
	"slices"
	"strings"
)

const (
	DataSection                   = "unified/data"
	EventsSection                 = "unified/events"
	LastImportTimeSection         = "unified/lastimport"
	PendingDeleteSection          = "unified/pendingdelete"
	LeasesSection                 = "unified/leases"
	ExternalSearchIndexSection    = "search/external-index"
	SearchSnapshotManifestSection = "search/snapshot-manifest"
	SearchSnapshotDataSection     = "search/snapshot-data"
	NATSPeersSection              = "nats/peers"
	VersionPolicySection          = "apiserver/versionpolicy"
	BlobDataSection               = "unified/blob-data"
)

// DataLatestPrefix reserves the keys of DataSection that start with it for one
// row per object, recording the object's newest revision. Group names start
// with an alphanumeric character, so these keys sort after every history key.
//
// The reserved keys are a keyspace of their own within the section: only Batch
// may mix them with history keys, so that a revision and its object's latest
// key are written together. Implementations may fail any other operation whose
// keys or range cover both with ErrMixedDataKeys.
const DataLatestPrefix = "~latest/"

// DataHistoryEnd is the exclusive upper bound of DataSection history keys and
// the lower bound of its reserved keys.
const DataHistoryEnd = "~"

// IsDataLatestKey reports whether key, relative to DataSection, is one of the
// keys reserved by DataLatestPrefix.
func IsDataLatestKey(key string) bool {
	return strings.HasPrefix(key, DataLatestPrefix)
}

// Keep AllSections sorted by value for binary search validation.
var AllSections = []string{
	VersionPolicySection,
	NATSPeersSection,
	ExternalSearchIndexSection,
	SearchSnapshotDataSection,
	SearchSnapshotManifestSection,
	BlobDataSection,
	DataSection,
	EventsSection,
	LastImportTimeSection,
	LeasesSection,
	PendingDeleteSection,
}

func IsSupportedSection(section string) bool {
	_, found := slices.BinarySearch(AllSections, section)
	return found
}
