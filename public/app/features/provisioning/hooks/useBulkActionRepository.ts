import { useState } from 'react';

import { rootItemsSelector, useChildrenByParentUIDState } from 'app/features/browse-dashboards/state/hooks';
import { findItem } from 'app/features/browse-dashboards/state/utils';
import { type BrowseDashboardsState, type DashboardTreeSelection } from 'app/features/browse-dashboards/types';
import { getSelectedItemRefs, getSelectedSearchRows } from 'app/features/browse-dashboards/utils/dashboards';
import { isRootFolderUID } from 'app/features/search/constants';
import { type QueryResponse } from 'app/features/search/service/types';
import { extractManagerId, extractManagerKind } from 'app/features/search/service/utils';
import { useSearchStateManager } from 'app/features/search/state/SearchStateManager';
import { type DashboardViewItem } from 'app/features/search/types';
import { useSelector } from 'app/types/store';

import { isItemManagedByRepository } from '../utils/managedResource';
import { getItemRepositoryUid } from '../utils/repository';

import { useGetResourceRepositoryView } from './useGetResourceRepositoryView';

type SelectedItems = Omit<DashboardTreeSelection, 'panel' | '$all'>;

/**
 * How to find the one repository that manages every selected item: by its name or, when an item
 * carries no manager id, by the root provisioned folder that stands in for it. Neither when an
 * item's repository is unknown, or when the items belong to different repositories.
 */
function getSelectionRepository(
  selectedItems: SelectedItems,
  rootItems: DashboardViewItem[],
  childrenByParentUID: BrowseDashboardsState['childrenByParentUID'],
  searchRows: QueryResponse['view'] | undefined
): { name?: string; folderName?: string } {
  const rowRepositories = {
    folder: new Map<string, string | undefined>(),
    dashboard: new Map<string, string | undefined>(),
  };
  if (searchRows) {
    for (const { kind, uid, managedBy } of getSelectedSearchRows(searchRows, selectedItems)) {
      if (isItemManagedByRepository({ managedBy: extractManagerKind(managedBy) })) {
        rowRepositories[kind].set(uid, extractManagerId(managedBy));
      }
    }
  }

  let repository: string | undefined;
  let isRootFolder = false;

  for (const { kind, uid } of getSelectedItemRefs(selectedItems)) {
    const item = findItem(rootItems, childrenByParentUID, kind, uid);
    const name = rowRepositories[kind].get(uid) ?? (isItemManagedByRepository(item) ? item?.managerId : undefined);
    const rootFolder = !name && item ? getItemRepositoryUid(item, rootItems, childrenByParentUID) : undefined;
    const itemRepository = name ?? (rootFolder === 'non_provisioned' ? undefined : rootFolder);

    if (!itemRepository || (repository && itemRepository !== repository)) {
      return {};
    }
    repository = itemRepository;
    isRootFolder ||= !name;
  }

  return isRootFolder ? { folderName: repository } : { name: repository };
}

/** The repository that a bulk action on the selected items is sent to. */
export function useBulkActionRepository(folderUid: string | undefined, selectedItems: SelectedItems) {
  // Check if we're on the root browser dashboards page
  const isRootPage = isRootFolderUID(folderUid);
  const rootItems = useSelector(rootItemsSelector)?.items;
  const childrenByParentUID = useChildrenByParentUIDState();
  const [{ result: searchResult }, searchStateManager] = useSearchStateManager();

  // Resolved once, as the drawer opens: its job changes the browse tree and re-runs the search
  const [selectionRepository] = useState(() =>
    isRootPage
      ? getSelectionRepository(
          selectedItems,
          rootItems ?? [],
          childrenByParentUID,
          searchStateManager.hasSearchFilters() ? searchResult?.view : undefined
        )
      : {}
  );

  // On a folder page, the folder in view names the repository
  return useGetResourceRepositoryView(isRootPage ? selectionRepository : { folderName: folderUid });
}
