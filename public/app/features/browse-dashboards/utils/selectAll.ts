import { isPluginManagedFolderReadOnly, isRepositoryRootFolder } from 'app/features/provisioning/utils/managedResource';
import { getManagedReadOnlyTooltip, getRepositoryRootFolderTooltip } from 'app/features/provisioning/utils/tooltip';
import { type DashboardQueryResult, type QueryResponse } from 'app/features/search/service/types';
import { extractManagerFields } from 'app/features/search/service/utils';

import { canEditItemType } from '../permissions';
import { type BrowseDashboardsPermissions, type DashboardTreeSelection } from '../types';

import { type SelectedItemRef } from './dashboards';

/**
 * Why a search row is locked for everyone, as the tooltip of its disabled checkbox. Undefined
 * when a user who can edit its kind can select it.
 */
export function getLockedHitReason(hit: Pick<DashboardQueryResult, 'kind' | 'uid' | 'managedBy'>): string | undefined {
  const item = { kind: hit.kind, uid: hit.uid, ...extractManagerFields(hit.managedBy) };
  if (isPluginManagedFolderReadOnly(item)) {
    return getManagedReadOnlyTooltip();
  }
  if (isRepositoryRootFolder(item)) {
    return getRepositoryRootFolderTooltip();
  }
  return undefined;
}

/** The editable folders and dashboards among the loaded rows from `start` up to (not including) `end`. */
export function getSelectableItems(
  view: QueryResponse['view'],
  permissions: BrowseDashboardsPermissions,
  end = view.length,
  start = 0
): SelectedItemRef[] {
  const items: SelectedItemRef[] = [];

  for (let i = start; i < Math.min(end, view.length); i++) {
    // The view reuses one row object, so read it straight away
    const row = view.get(i);
    const { kind, uid } = row;
    if (
      (kind === 'folder' || kind === 'dashboard') &&
      uid &&
      canEditItemType(kind, permissions) &&
      !getLockedHitReason(row)
    ) {
      items.push({ kind, uid });
    }
  }

  return items;
}

export function areAllSelected(items: SelectedItemRef[], selectedItems: DashboardTreeSelection) {
  return items.length > 0 && items.every((item) => selectedItems[item.kind][item.uid]);
}

export function isAnySelected(items: SelectedItemRef[], selectedItems: DashboardTreeSelection) {
  return items.some((item) => selectedItems[item.kind][item.uid]);
}
