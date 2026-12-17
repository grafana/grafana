import { type ProvisioningResourceRef as ResourceRef } from 'app/api/clients/provisioning/v0alpha1';
import { CORE_KINDS } from 'app/core/kinds/coreKinds';
import { GENERAL_FOLDER_UID } from 'app/features/search/constants';

import { toResourceRef } from '../types/job';

import { type FolderRow } from './hooks/useMigrationData';
import { type FolderRef } from './unsupported';

/**
 * Summary of what the user has picked in the Resources to migrate table.
 * `resources` is the resolved set of resource refs the migrate job actually receives.
 */
export interface MigrationSelection {
  /** Folders ticked. */
  folders: number;
  /** The refs to send to the migrate job: the topmost ticked folders, and resources that live outside a folder. */
  resources: ResourceRef[];
  /** The number of resources the refs cover, including everything inside the ticked folders. */
  resourceCount: number;
}

export function ancestorUids(uid: string, parentByUid: ReadonlyMap<string, string | undefined>): string[] {
  const ancestors: string[] = [];
  const seen = new Set([uid]);
  let parentUid = parentByUid.get(uid);
  while (parentUid && !seen.has(parentUid)) {
    ancestors.push(parentUid);
    seen.add(parentUid);
    parentUid = parentByUid.get(parentUid);
  }
  return ancestors;
}

export function updateSelectedFolders(
  selected: ReadonlySet<string>,
  uids: string[],
  select: boolean,
  allFolders: FolderRef[]
): Set<string> {
  const next = new Set(selected);
  if (select) {
    uids.forEach((uid) => next.add(uid));
    return next;
  }
  const parentByUid = new Map(allFolders.map((folder) => [folder.uid, folder.parentUid]));
  for (const uid of uids) {
    next.delete(uid);
    ancestorUids(uid, parentByUid).forEach((ancestor) => next.delete(ancestor));
  }
  return next;
}

function isFolderRow(row: FolderRow): boolean {
  return row.uid !== GENERAL_FOLDER_UID && row.directResources.some((resource) => resource.kind.folderScoped);
}

/**
 * Resolves the table selection into the migrate job payload.
 *
 * The migrate job takes a folder ref for a whole folder tree: the folder, its subfolders and the
 * resources in them. So a ticked folder is sent as one folder ref, and a ticked folder below another
 * ticked folder is left out, because the folder above already covers it.
 *
 * The root row and the rows for kinds that live outside folders (playlists, data sources) are not
 * folders. The job does not accept the root folder, so their resources are sent one by one.
 */
export function resolveSelection(
  folders: FolderRow[],
  selectedFolderUids: Set<string>,
  allFolders: FolderRef[]
): MigrationSelection {
  const parentByUid = new Map(allFolders.map((folder) => [folder.uid, folder.parentUid]));

  const resources: ResourceRef[] = [];
  let resourceCount = 0;
  for (const folder of folders) {
    if (!selectedFolderUids.has(folder.uid)) {
      continue;
    }
    resourceCount += folder.resourceCount;

    if (isFolderRow(folder)) {
      if (!ancestorUids(folder.uid, parentByUid).some((uid) => selectedFolderUids.has(uid))) {
        resources.push(toResourceRef(CORE_KINDS.folder, folder.uid));
      }
      continue;
    }

    for (const resource of folder.directResources) {
      // A collection kind's registry group is the collection, which no API server serves; the
      // listed resource carries the group that does.
      resources.push({ name: resource.uid, group: resource.group ?? resource.kind.group, kind: resource.kind.kind });
    }
  }

  return { folders: selectedFolderUids.size, resources, resourceCount };
}
