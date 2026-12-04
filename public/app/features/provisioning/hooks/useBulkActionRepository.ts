import { useState } from 'react';

import { rootItemsSelector, useChildrenByParentUIDState } from 'app/features/browse-dashboards/state/hooks';
import { findItem } from 'app/features/browse-dashboards/state/utils';
import { type BrowseDashboardsState, type DashboardTreeSelection } from 'app/features/browse-dashboards/types';
import { getSelectedItemRefs } from 'app/features/browse-dashboards/utils/dashboards';
import { isRootFolderUID } from 'app/features/search/constants';
import { type DashboardViewItem } from 'app/features/search/types';
import { useSelector } from 'app/types/store';

import { isItemManagedByRepository } from '../utils/managedResource';
import { getItemRootProvisionedFolder } from '../utils/repository';

import { type RepositoryViewData, useGetResourceRepositoryView } from './useGetResourceRepositoryView';
import { type GetRowRepository } from './useSelectionProvisioningStatus';

type SelectedItems = Omit<DashboardTreeSelection, 'panel' | '$all'>;

/** What the selected items say about the repositories that manage them. */
interface SelectionRepositories {
  /**
   * The repositories that items name: through their search row or their own manager id, else
   * through their root provisioned folder
   */
  names: string[];
  /** The root provisioned folders that stand in for a repository, for the items that name none */
  rootFolders: string[];
  /** Whether an item names no repository and the browse tree holds no root provisioned folder for it */
  hasUnknown: boolean;
}

function getSelectionRepositories(
  selectedItems: SelectedItems,
  rootItems: DashboardViewItem[],
  childrenByParentUID: BrowseDashboardsState['childrenByParentUID'],
  getRowRepository: GetRowRepository | undefined
): SelectionRepositories {
  const names = new Set<string>();
  const rootFolders = new Set<string>();
  let hasUnknown = false;

  for (const { kind, uid } of getSelectedItemRefs(selectedItems)) {
    let name = getRowRepository?.(kind, uid);
    let rootFolder: DashboardViewItem | undefined;

    // Only for an item that no search row names: a lookup scans every loaded item of the tree
    if (!name) {
      const item = findItem(rootItems, childrenByParentUID, kind, uid);
      name = isItemManagedByRepository(item) ? item?.managerId : undefined;
      // An item that carries no manager id belongs to the repository of its root provisioned folder
      if (!name && item) {
        rootFolder = getItemRootProvisionedFolder(item, rootItems, childrenByParentUID);
        name = rootFolder?.managerId;
      }
    }

    if (name) {
      names.add(name);
    } else if (rootFolder) {
      rootFolders.add(rootFolder.uid);
    } else {
      hasUnknown = true;
    }
  }

  return { names: [...names], rootFolders: [...rootFolders], hasUnknown };
}

/**
 * How to find the one repository that manages every selected item: by its name or, when no item
 * names one, by the root provisioned folder that stands in for it. Neither when an item's
 * repository is unknown, or when the items belong to different repositories.
 */
function getSharedRepository({ names, rootFolders, hasUnknown }: SelectionRepositories): {
  name?: string;
  folderName?: string;
} {
  // A root provisioned folder that carries no manager id is known by its UID alone, which is the
  // name of a folder repository
  const [repository, ...others] = new Set([...names, ...rootFolders]);
  if (hasUnknown || others.length > 0) {
    return {};
  }
  return names.length > 0 ? { name: repository } : { folderName: repository };
}

/**
 * The repository that a bulk action on the selected items is sent to. `getRowRepository` names the
 * repository of a selected search result, which the browse tree does not hold.
 */
export function useBulkActionRepository(
  folderUid: string | undefined,
  selectedItems: SelectedItems,
  getRowRepository: GetRowRepository | undefined
): RepositoryViewData {
  // Check if we're on the root browser dashboards page
  const isRootPage = isRootFolderUID(folderUid);
  const rootItems = useSelector(rootItemsSelector)?.items;
  const childrenByParentUID = useChildrenByParentUIDState();

  // Read once, as the drawer opens: its job changes the browse tree
  const [selectionRepositories] = useState(() =>
    getSelectionRepositories(selectedItems, rootItems ?? [], childrenByParentUID, getRowRepository)
  );

  // On a folder page, the folder in view names the repository
  const view = useGetResourceRepositoryView(
    isRootPage ? getSharedRepository(selectionRepositories) : { folderName: folderUid }
  );

  // The job never checks which repository manages an item, so it must not get one that names another repository
  const repositoryName = view.repository?.name;
  if (repositoryName && selectionRepositories.names.some((name) => name !== repositoryName)) {
    return { ...view, repository: undefined, repoType: undefined, isReadOnlyRepo: false, isMissingRepo: true };
  }
  return view;
}
