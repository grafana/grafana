import { createSelector } from '@reduxjs/toolkit';
import { QueryStatus } from '@reduxjs/toolkit/query';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import { type SearchDashboardsAndFoldersApiArg } from '@grafana/api-clients/rtkq/dashboard/v0alpha1';
import { t } from '@grafana/i18n';
import { dashboardAPIv0alpha1 } from 'app/api/clients/dashboard/v0alpha1';
import { getMessageFromError } from 'app/core/utils/errors';
import { type DashboardViewItemWithUIItems, type DashboardsTreeItem } from 'app/features/browse-dashboards/types';
import { type ManagedResourceItem } from 'app/features/provisioning/utils/managedResource';
import { isRootFolderUID } from 'app/features/search/constants';
import { type DashboardViewItem } from 'app/features/search/types';
import { useDispatch, useSelector } from 'app/types/store';

import { type ManagerKind } from '../../../features/apiserver/types';
import { PAGE_SIZE } from '../../../features/browse-dashboards/api/constants';
import { getPaginationPlaceholders } from '../../../features/browse-dashboards/state/utils';

import { getChildSectionPath, getRootFolderItem, getRowKey } from './utils';

export interface UseFoldersQueryProps {
  isBrowsing: boolean;
  openFolders: Record<string, boolean>;
  /** With create, only list folders on the way to one the user can create dashboards in, and mark the ones they cannot as read only */
  permission?: SearchDashboardsAndFoldersApiArg['permission'];
  /** With create, also list the folders on the way to a creatable one, marked read only */
  includePathToCreatable?: boolean;
  rootFolderUID?: string;
  rootFolderItem?: DashboardsTreeItem;
}

const { searchFolderChildren } = dashboardAPIv0alpha1.endpoints;

type GetFolderChildrenQuery = ReturnType<ReturnType<typeof searchFolderChildren.select>>;
type GetFolderChildrenRequest = {
  unsubscribe: () => void;
};

const rootFolderToken = 'general';
const sharedWithMeFolderToken = 'sharedwithme';

/**
 * Returns a loaded folder hierarchy as a flat list and a function to load folders. Children are fetched per parent
 * through the dashboard search API, one page of PAGE_SIZE at a time.
 */
export function useFoldersQuery({
  isBrowsing,
  openFolders,
  /* rootFolderUID: configure which folder to start browsing from */
  rootFolderUID,
  rootFolderItem,
  permission,
  includePathToCreatable = false,
}: UseFoldersQueryProps) {
  const dispatch = useDispatch();

  // Keep the request subscription of each parent so we can unsubscribe from them when the tree is released
  const requestsRef = useRef(new Map<string, GetFolderChildrenRequest>());

  // Keep a list of selectors for dynamic state selection
  const [selectors, setSelectors] = useState<Array<ReturnType<typeof searchFolderChildren.select>>>([]);

  // This is an aggregated dynamic selector of all the selectors for all the request issued while loading the folder
  // tree and returns the whole tree that was loaded so far.
  const listAllFoldersSelector = useMemo(() => {
    return createSelector(selectors, (...responses) => {
      // Returns loading true if any of the responses is still loading
      let isLoading = false;
      let error: unknown = undefined;

      const responseByParent: Record<string, GetFolderChildrenQuery> = {};
      // Parents whose children all loaded and came back empty, so we don't show the caret next to them anymore
      const emptyFolders = new Set<string>();

      for (const response of responses) {
        if (response.status === QueryStatus.pending) {
          isLoading = true;
        }

        if (!error && response.error) {
          error = response.error;
        }

        const parentName = response.originalArgs?.folder;
        if (parentName) {
          responseByParent[parentName] = response;
          // The root keeps its caret, also when nothing is under it
          if (parentName !== rootFolderUID && isEmptyResponse(response)) {
            emptyFolders.add(parentName);
          }
        }
      }

      return {
        isLoading,
        error,
        responseByParent,
        emptyFolders,
      };
    });
  }, [selectors, rootFolderUID]);

  const state = useSelector(listAllFoldersSelector);

  // Loads the next page of folders for the given parent UID
  const requestNextPage = useCallback(
    (parentUid: string | undefined) => {
      const finalParentUid = parentUid ?? rootFolderToken;

      // Keep a create filter, so a server that ignores `include` still only lists folders the user can pick
      const args = {
        folder: finalParentUid,
        permission,
        include: permission === 'create' && includePathToCreatable ? 'pathToCreatable' : undefined,
      } as const;

      // The first request subscribes, which loads the first page unless another picker already has it. The
      // subscription is saved in a ref so it can be released, and its selector joins the aggregated one.
      if (!requestsRef.current.has(finalParentUid)) {
        requestsRef.current.set(finalParentUid, dispatch(searchFolderChildren.initiate(args)));
        setSelectors((selectors) => selectors.concat(searchFolderChildren.select(args)));
        return;
      }

      // Only rows that show what has loaded get the page after it, since the rows that ask can be out of date. A
      // failed load stays as it is: asking again would repeat for as long as the search is down.
      const response = state.responseByParent[finalParentUid];
      if (response?.hasNextPage && response.status === QueryStatus.fulfilled) {
        dispatch(searchFolderChildren.initiate(args, { subscribe: false, direction: 'forward' }));
      }
    },
    [state, dispatch, permission, includePathToCreatable]
  );

  // Release the loaded tree when the filters change or the component is unmounted
  useEffect(() => {
    const requests = requestsRef.current;
    return () => {
      for (const req of requests.values()) {
        req.unsubscribe();
      }
      requests.clear();
      setSelectors([]);
    };
  }, [permission, includePathToCreatable]);

  // Convert the individual responses into a flat list of folders, with level indicating
  // the depth in the hierarchy.
  const { treeList, listChildren } = useMemo(() => {
    function createFlatList(
      parentUid: string | undefined,
      response: GetFolderChildrenQuery | undefined,
      level: number,
      parentManager?: ManagedResourceItem,
      sectionPath?: string
    ): Array<DashboardsTreeItem<DashboardViewItemWithUIItems>> {
      // Pages arrive in server order (sorted by title), so no client-side sort is needed
      let folders = response?.data?.pages.flatMap((page) => page.hits) ?? [];

      // Add virtual "Shared with me" folder under the top-level "Dashboards" root.
      // This is backed by the same search endpoint, using `folder=sharedwithme`.
      // Should show whatever folders are not accessible by traversing from the general/root folder.
      if (parentUid === rootFolderToken && rootFolderUID === undefined) {
        folders = [makeSharedWithMeFolder(), ...folders];
      }

      const list: DashboardsTreeItem[] = folders.flatMap((item) => {
        const name = item.name;
        // Only a folder the server marks as not creatable is read only
        const readOnly = permission === 'create' && includePathToCreatable && item.field?.canCreate === false;
        const folder: DashboardViewItem = {
          kind: 'folder' as const,
          title: item.title,
          // We use resource name as UID because well, not sure what metadata.uid would be used for now as you cannot
          // query by it.
          uid: name,
          // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
          managedBy: item.managedBy?.kind as ManagerKind | undefined,
          managerId: item.managedBy?.id,
          parentUID: isRootFolderUID(item.folder) ? undefined : item.folder,
        };
        const folderIsOpen = openFolders[getRowKey({ item: folder, sectionPath })];
        const flatItem: DashboardsTreeItem = {
          isOpen: Boolean(folderIsOpen),
          level: level,
          parentManager,
          disabled: item.name === sharedWithMeFolderToken || readOnly,
          readOnly,
          sectionPath,
          item: folder,
        };

        if (folderIsOpen) {
          const childResponse = state.responseByParent[name];
          const childFlatItems = createFlatList(name, childResponse, level + 1, folder, getChildSectionPath(flatItem));
          return [flatItem, ...childFlatItems];
        }

        return flatItem;
      });

      // The pagination placeholders are what actually triggers the call to the next page: the first one while nothing
      // has loaded, then the one after the loaded folders. A failed load leaves none, so it is not asked for again.
      const hasMore = response?.data ? response.hasNextPage : true;
      if (hasMore && !response?.isError) {
        list.push(...getPaginationPlaceholders(PAGE_SIZE, parentUid, level));
      }
      return list;
    }

    function listChildren(parentUid: string, level: number, parentManager?: ManagedResourceItem, sectionPath?: string) {
      return createFlatList(parentUid, state.responseByParent[parentUid], level, parentManager, sectionPath);
    }

    if (!isBrowsing) {
      return { treeList: [], listChildren };
    }

    const startingToken = rootFolderUID ?? rootFolderToken;
    const rootItem = rootFolderItem?.item;
    const rootParent = rootItem && rootItem.kind !== 'ui' ? rootItem : undefined;
    const rootFlatTree = createFlatList(startingToken, state.responseByParent[startingToken], 1, rootParent);
    rootFlatTree.unshift(rootFolderItem || getRootFolderItem());

    return { treeList: rootFlatTree, listChildren };
  }, [state, isBrowsing, openFolders, rootFolderUID, rootFolderItem, permission, includePathToCreatable]);

  return {
    emptyFolders: state.emptyFolders,
    items: treeList,
    /** The subtree under a folder listed in a section, with open state kept per section. */
    listChildren,
    isLoading: state.isLoading,
    error: state.error ? new Error(getMessageFromError(state.error)) : undefined,
    requestNextPage,
  };
}

function makeSharedWithMeFolder() {
  return {
    name: sharedWithMeFolderToken,
    title: t('browse-dashboards.folder-picker.shared-with-me', 'Shared with me'),
    folder: rootFolderToken,
    resource: 'folder',
  };
}

function isEmptyResponse(response: GetFolderChildrenQuery) {
  return response.data && !response.hasNextPage && response.data.pages.every((page) => page.hits.length === 0);
}
