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
	SearchSnapshotManifestSection = "search/snapshot-manifest"
	SearchSnapshotDataSection     = "search/snapshot-data"
	NATSPeersSection              = "nats/peers"
	VersionPolicySection          = "apiserver/versionpolicy"
	BlobDataSection               = "unified/blob-data"
)

// DataLatestPrefix reserves the keys of DataSection that start with it for one
// row per object, recording the object's newest revision. Group names start
// with an alphanumeric character, so these keys sort after every history key.
const DataLatestPrefix = "~latest/"

// dataHistoryEnd is the exclusive upper bound of DataSection history keys and
// the lower bound of its reserved keys.
const dataHistoryEnd = "~"

// IsDataLatestKey reports whether key, relative to DataSection, is one of the
// keys reserved by DataLatestPrefix.
func IsDataLatestKey(key string) bool {
	return strings.HasPrefix(key, DataLatestPrefix)
}

// Keep AllSections sorted by value for binary search validation.
var AllSections = []string{
	VersionPolicySection,
	NATSPeersSection,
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
