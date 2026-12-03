import { type QueryResponse } from 'app/features/search/service/types';

import { canEditItemType } from '../permissions';
import { type BrowseDashboardsPermissions, type DashboardTreeSelection } from '../types';

import { type SelectedItemRef } from './dashboards';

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
    const { kind, uid } = view.get(i);
    if ((kind === 'folder' || kind === 'dashboard') && uid && canEditItemType(kind, permissions)) {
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
