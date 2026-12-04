import { isPluginManagedFolderReadOnly } from 'app/features/provisioning/utils/managedResource';
import { type DashboardQueryResult, type QueryResponse } from 'app/features/search/service/types';
import { extractManagerFields } from 'app/features/search/service/utils';

import { canEditItemType } from '../permissions';
import { type BrowseDashboardsPermissions, type DashboardTreeSelection } from '../types';

import { type SelectedItemRef } from './dashboards';

/** Whether a search row is a plugin-managed folder whose plugin doesn't allow edits, so it can't be selected. */
export function isReadOnlyPluginFolderHit(hit: Pick<DashboardQueryResult, 'kind' | 'managedBy'>): boolean {
  return isPluginManagedFolderReadOnly({ kind: hit.kind, ...extractManagerFields(hit.managedBy) });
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
      !isReadOnlyPluginFolderHit(row)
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
