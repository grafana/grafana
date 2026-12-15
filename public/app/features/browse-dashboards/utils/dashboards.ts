import { config } from '@grafana/runtime';
import { CORE_KINDS } from 'app/core/kinds/coreKinds';
import { contextSrv } from 'app/core/services/context_srv';
import { type ResourceRef, toResourceRef } from 'app/features/provisioning/types/job';
import { STARRED_FOLDERS_UID, TEAM_FOLDERS_UID } from 'app/features/search/constants';
import { type DashboardQueryResult, type QueryResponse } from 'app/features/search/service/types';

import { type DashboardTreeSelection, type DashboardViewItemWithUIItems } from '../types';

export function makeRowID(baseId: string, item: DashboardViewItemWithUIItems) {
  return `${baseId}${item.kind}-${item.uid}`;
}

export function isSharedWithMe(uid: string) {
  return uid === config.sharedWithMeFolderUID;
}

export function isVirtualTeamFolder(uid: string) {
  return uid === TEAM_FOLDERS_UID;
}

export function isVirtualStarredFolder(uid: string) {
  return uid === STARRED_FOLDERS_UID;
}

const TEAM_FOLDER_PREFIX = TEAM_FOLDERS_UID + '/';

export function isUnderTeamFolders(uid: string) {
  return uid.startsWith(TEAM_FOLDER_PREFIX);
}

export function addTeamFolderPrefix(uid: string) {
  return TEAM_FOLDER_PREFIX + uid;
}

const STARRED_FOLDER_PREFIX = STARRED_FOLDERS_UID + '/';

export function addStarredFolderPrefix(uid: string) {
  return STARRED_FOLDER_PREFIX + uid;
}

// The virtual roots ("Team folders", "Starred folders") prefix their real children's UIDs so the
// browse tree keeps independent expand/collapse state from the same folder elsewhere in the tree.
const VIRTUAL_FOLDER_PREFIXES = [TEAM_FOLDER_PREFIX, STARRED_FOLDER_PREFIX];

function virtualFolderPrefixOf(uid: string): string | undefined {
  return VIRTUAL_FOLDER_PREFIXES.find((prefix) => uid.startsWith(prefix));
}

export function stripVirtualFolderPrefix(uid: string): string {
  const prefix = virtualFolderPrefixOf(uid);
  return prefix ? uid.slice(prefix.length) : uid;
}

// Re-applies whatever virtual prefix the parent carries to a freshly-fetched (unprefixed) child UID.
export function reapplyVirtualFolderPrefix(parentUID: string, childUID: string): string {
  const prefix = virtualFolderPrefixOf(parentUID);
  return prefix ? prefix + stripVirtualFolderPrefix(childUID) : childUID;
}

// Virtual roots that must never be selected, plus starred-folder children (the starred view is
// read-only; the same folders stay selectable under the real "Dashboards" tree).
export function isNonSelectableVirtualFolder(uid: string): boolean {
  return (
    isSharedWithMe(uid) ||
    isVirtualTeamFolder(uid) ||
    isVirtualStarredFolder(uid) ||
    uid.startsWith(STARRED_FOLDER_PREFIX)
  );
}

// Construct folder URL and append orgId to it
export function getFolderURL(uid: string) {
  const { orgId } = contextSrv.user;
  const subUrlPrefix = config.appSubUrl ?? '';
  const url = `${subUrlPrefix}/dashboards/f/${uid}/`;

  if (orgId) {
    return `${url}?orgId=${orgId}`;
  }
  return url;
}

/**
 * Builds an owner-reference string for a team, e.g. `iam.grafana.app/Team/{uid}`.
 */
export function teamOwnerRef(team: { uid: string }): string {
  return `iam.grafana.app/Team/${team.uid}`;
}

/**
 * Parses an owner-reference string like `iam.grafana.app/Team/{uid}`.
 * Returns `undefined` if the string doesn't match the expected format.
 */
export function parseOwnerRef(ref: string): { kind: string; uid: string } | undefined {
  const parts = ref.split('/');
  if (parts.length !== 3 || parts[0] !== 'iam.grafana.app') {
    return undefined;
  }
  return { kind: parts[1], uid: parts[2] };
}

export type SelectedItemRef = { kind: 'folder' | 'dashboard'; uid: string };

/** UIDs of the selected items of one kind. */
export function getSelectedUIDs(
  selectedItems: Pick<DashboardTreeSelection, 'folder' | 'dashboard'>,
  kind: SelectedItemRef['kind']
): string[] {
  const selection = selectedItems[kind];
  return Object.keys(selection).filter((uid) => selection[uid]);
}

/** Selected folders and dashboards as (kind, uid) pairs, folders first. */
export function getSelectedItemRefs(
  selectedItems: Pick<DashboardTreeSelection, 'folder' | 'dashboard'>
): SelectedItemRef[] {
  return (['folder', 'dashboard'] as const).flatMap((kind) =>
    getSelectedUIDs(selectedItems, kind).map((uid) => ({ kind, uid }))
  );
}

type SelectedSearchRow = SelectedItemRef & Pick<DashboardQueryResult, 'managedBy'>;

/** The loaded search rows of the selected folders and dashboards. */
export function getSelectedSearchRows(
  view: QueryResponse['view'],
  selectedItems: Pick<DashboardTreeSelection, 'folder' | 'dashboard'>
): SelectedSearchRow[] {
  const rows: SelectedSearchRow[] = [];
  for (let i = 0; i < view.length; i++) {
    // The view reuses one row object, so read it straight away
    const { kind, uid, managedBy } = view.get(i);
    if ((kind === 'folder' || kind === 'dashboard') && selectedItems[kind][uid]) {
      rows.push({ kind, uid, managedBy });
    }
  }
  return rows;
}

/** Selected folders and dashboards as k8s resource refs for bulk provisioning jobs. */
export function collectSelectedItems(selectedItems: Omit<DashboardTreeSelection, 'panel' | '$all'>): ResourceRef[] {
  return getSelectedItemRefs(selectedItems).map(({ kind, uid }) => toResourceRef(CORE_KINDS[kind], uid));
}
