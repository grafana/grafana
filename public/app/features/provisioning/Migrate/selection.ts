import { type ProvisioningResourceRef as ResourceRef } from 'app/api/clients/provisioning/v0alpha1';
import { CORE_KINDS } from 'app/core/kinds/coreKinds';
import { GENERAL_FOLDER_UID } from 'app/features/search/constants';

import { toResourceRef } from '../types/job';

import { type FolderRow } from './hooks/useMigrationData';
import { type FolderNode, buildFolderTree, subtreeSelectableUids } from './tree';

/**
 * Summary of what the user has picked in the Resources to migrate table.
 * `resources` is the resolved set of refs the migrate job actually receives.
 */
export interface MigrationSelection {
  /** Folders ticked. */
  folders: number;
  /** The refs to send to the migrate job: folder refs, and resources that are sent one by one. */
  resources: ResourceRef[];
  /** The number of resources the refs cover, including everything inside the ticked folders. */
  resourceCount: number;
}

function isFolderRow(row: FolderRow): boolean {
  return row.uid !== GENERAL_FOLDER_UID && row.directResources.some((resource) => resource.kind.folderScoped);
}

function resourceRefs(row: FolderRow): ResourceRef[] {
  // A collection kind's registry group is the collection, which no API server serves; the
  // listed resource carries the group that does.
  return row.directResources.map((resource) => ({
    name: resource.uid,
    group: resource.group ?? resource.kind.group,
    kind: resource.kind.kind,
  }));
}

/**
 * Resolves the table selection into the migrate job payload.
 *
 * The migrate job takes a folder ref for a whole folder tree: the folder, its subfolders and the
 * resources in them. So a selected folder is sent as one folder ref, and the folders below it are
 * not sent. A selected folder with no selected parent is a top-level folder in the repository.
 * The walk stops at a selected folder, so a subfolder state that disagrees with its parent has no effect.
 *
 * The root row and the rows for kinds that live outside folders (playlists, data sources) are not
 * folders. The job does not accept the root folder, so their resources are sent one by one.
 */
export function resolveSelection(
  folders: FolderRow[],
  containers: FolderRow[],
  selectedFolderUids: ReadonlySet<string>
): MigrationSelection {
  const refs: ResourceRef[] = [];
  let folderCount = 0;
  let resourceCount = 0;

  const walk = (node: FolderNode) => {
    if (!selectedFolderUids.has(node.row.uid)) {
      node.children.forEach(walk);
      return;
    }
    refs.push(toResourceRef(CORE_KINDS.folder, node.row.uid));
    folderCount += subtreeSelectableUids(node).length;
    resourceCount += node.subtreeCount;
  };
  buildFolderTree([...folders.filter(isFolderRow), ...containers]).forEach(walk);

  for (const row of folders) {
    if (selectedFolderUids.has(row.uid) && !isFolderRow(row)) {
      refs.push(...resourceRefs(row));
      folderCount += 1;
      resourceCount += row.resourceCount;
    }
  }

  return { folders: folderCount, resources: refs, resourceCount };
}
