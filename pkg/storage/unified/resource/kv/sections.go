package kv

import "slices"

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
