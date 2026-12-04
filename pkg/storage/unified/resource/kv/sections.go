package kv

import "slices"

const (
	DataSection                   = "unified/data"
	EventsSection                 = "unified/events"
	LastImportTimeSection         = "unified/lastimport"
	PendingDeleteSection          = "unified/pendingdelete"
	LeasesSection                 = "unified/leases"
	LeasesV2Section               = "unified/leases-v2"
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
	SearchSnapshotDataSection,
	SearchSnapshotManifestSection,
	BlobDataSection,
	DataSection,
	EventsSection,
	LastImportTimeSection,
	LeasesSection,
	LeasesV2Section,
	PendingDeleteSection,
}

func IsSupportedSection(section string) bool {
	_, found := slices.BinarySearch(AllSections, section)
	return found
}
