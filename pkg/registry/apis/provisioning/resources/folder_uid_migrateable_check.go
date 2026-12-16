package resources

// AnnoKeyPendingTakeover marks an unmanaged folder that a branch migration
// exported with its original UID. The value is the name of the repository. The
// first sync of that repository that reads the folder metadata takes the folder
// over and removes the annotation.
const AnnoKeyPendingTakeover = "provisioning.grafana.app/pendingTakeover"

// FolderCheckOptions turns on the folder UID check for an export. With the
// check, a folder keeps its UID when the export moves everything in its whole
// subtree.
type FolderCheckOptions struct {
	// GenerateNewIDs decides what happens to a folder that cannot keep its UID:
	// it gets a new UID, or it is not exported.
	GenerateNewIDs bool
}

// FolderCheckResults is what the folder UID check decided for an export.
type FolderCheckResults struct {
	// Kept are the folders that the export wrote with their original UID, in
	// sorted order.
	Kept []string
	// Skipped are the folders that the export did not write, in sorted order.
	// The resources in them are not exported either.
	Skipped []string
}
