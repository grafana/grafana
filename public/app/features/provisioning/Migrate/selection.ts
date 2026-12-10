import { type ProvisioningResourceRef as ResourceRef } from 'app/api/clients/provisioning/v0alpha1';

import { type FolderRow } from './hooks/useMigrationData';

/**
 * Summary of what the user has picked in the Resources to migrate table.
 * `resources` is the resolved set of resource refs the migrate job actually receives.
 */
export interface MigrationSelection {
  /** Folders ticked. */
  folders: number;
  /** The resource refs to send to the migrate job, each tagged with its kind. */
  resources: ResourceRef[];
}

/**
 * Resolves the table selection into the migrate job payload.
 *
 * Folders aren't accepted by the migrate job directly, and selective migration
 * isn't recursive, so a selected folder cascades only to the resources directly
 * inside it (`directResources`, already filtered to unmanaged ones). Resources
 * are never picked on their own: they move with their folder. Each resource's
 * ref (group/kind) comes from its own kind, so dashboards, playlists, and any
 * future kind resolve correctly.
 */
export function resolveSelection(folders: FolderRow[], selectedFolderUids: Set<string>): MigrationSelection {
  const resources: ResourceRef[] = [];
  for (const folder of folders) {
    if (!selectedFolderUids.has(folder.uid)) {
      continue;
    }
    for (const resource of folder.directResources) {
      // A collection kind's registry group is the collection, which no API server serves; the
      // listed resource carries the group that does.
      resources.push({ name: resource.uid, group: resource.group ?? resource.kind.group, kind: resource.kind.kind });
    }
  }

  return { folders: selectedFolderUids.size, resources };
}
