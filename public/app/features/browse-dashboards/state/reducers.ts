import { type PayloadAction } from '@reduxjs/toolkit';

import { isPluginManagedFolderReadOnly } from 'app/features/provisioning/utils/managedResource';
import { type DashboardViewItem, type DashboardViewItemKind } from 'app/features/search/types';

import { GENERAL_FOLDER_UID } from '../../search/constants';
import { type BrowseDashboardsState } from '../types';
import { isNonSelectableVirtualFolder } from '../utils/dashboards';

import { type applyRefreshPlan, type fetchNextChildrenPage, type refetchChildren, type refreshTree } from './actions';
import { ancestorsOf, collectionGeneration, collectionKeyOf, isOwnedByRepository } from './utils';

type FetchNextChildrenPageFulfilledAction = ReturnType<typeof fetchNextChildrenPage.fulfilled>;
type RefetchChildrenPendingAction = ReturnType<typeof refetchChildren.pending>;
type RefetchChildrenFulfilledAction = ReturnType<typeof refetchChildren.fulfilled>;
type ApplyRefreshPlanAction = ReturnType<typeof applyRefreshPlan>;
type RefreshTreeFulfilledAction = ReturnType<typeof refreshTree.fulfilled>;

/** A refetch supersedes whatever is in flight for its collection, so the last one started wins. */
export function refetchChildrenPending(state: BrowseDashboardsState, action: RefetchChildrenPendingAction) {
  bumpCollectionGeneration(state, collectionKeyOf(action.meta.arg.parentUID));
}

export function refetchChildrenFulfilled(state: BrowseDashboardsState, action: RefetchChildrenFulfilledAction) {
  const { children, page, kind, lastPageOfKind, generation } = action.payload;
  const { parentUID } = action.meta.arg;
  const key = collectionKeyOf(parentUID);

  // Started against an older listing than the one now in place; a newer load superseded it.
  if (generation !== collectionGeneration(state, key)) {
    return;
  }

  const newCollection = {
    items: children,
    lastFetchedKind: kind,
    lastFetchedPage: page,
    lastKindHasMoreItems: !lastPageOfKind,
    isFullyLoaded: kind === 'dashboard' && lastPageOfKind,
  };

  if (key) {
    state.childrenByParentUID[key] = newCollection;
  } else {
    state.rootItems = newCollection;
  }
  bumpCollectionGeneration(state, key);
}

export function fetchNextChildrenPageFulfilled(
  state: BrowseDashboardsState,
  action: FetchNextChildrenPageFulfilledAction
) {
  const payload = action.payload;
  if (!payload) {
    // If not additional pages to load, the action returns undefined
    return;
  }

  const { children, page, kind, lastPageOfKind, generation } = payload;
  const { parentUID, excludeKinds = [] } = action.meta.arg;

  // A page of a listing that was dropped or replaced meanwhile; appending it would resurrect it.
  if (generation !== collectionGeneration(state, collectionKeyOf(parentUID))) {
    return;
  }

  const collection = parentUID ? state.childrenByParentUID[parentUID] : state.rootItems;
  const prevItems = collection?.items ?? [];

  const newCollection = {
    items: prevItems.concat(children),
    lastFetchedKind: kind,
    lastFetchedPage: page,
    lastKindHasMoreItems: !lastPageOfKind,
    isFullyLoaded: !excludeKinds.includes('dashboard') ? kind === 'dashboard' && lastPageOfKind : lastPageOfKind,
  };

  if (!parentUID) {
    state.rootItems = newCollection;
    return;
  }

  state.childrenByParentUID[parentUID] = newCollection;

  // If the parent of the items we've loaded are selected, we must select all these items also
  const parentIsSelected = state.selectedItems.folder[parentUID];
  if (parentIsSelected) {
    for (const child of children) {
      state.selectedItems[child.kind][child.uid] = true;
    }
  }
}

export function setFolderOpenState(
  state: BrowseDashboardsState,
  action: PayloadAction<{ folderUID: string; isOpen: boolean }>
) {
  const { folderUID, isOpen } = action.payload;
  state.openFolders[folderUID] = isOpen;
}

// SearchView doesn't use DashboardViewItemKind (yet), so we pick just the specific properties
// we're interested in
type SelectableViewItem = Pick<DashboardViewItem, 'kind' | 'uid' | 'parentUID' | 'managedBy' | 'managerAllowsEdits'>;

function applyItemSelection(state: BrowseDashboardsState, item: SelectableViewItem, isSelected: boolean) {
  // UI shouldn't allow it, but also prevent sharedwithme/teamfolders from being selected.
  // A read-only plugin folder can't be selected itself either, only covered by a selected parent.
  if (isNonSelectableVirtualFolder(item.uid) || isPluginManagedFolderReadOnly(item)) {
    return;
  }

  setSubtreeSelection(state, item.kind, item.uid, isSelected);

  // A folder cannot stay selected once one of its descendants is unselected
  if (!isSelected) {
    const ancestors = [...ancestorsOf(item, state.rootItems?.items ?? [], state.childrenByParentUID)];
    const ancestorUIDs = new Set(ancestors.map((ancestor) => ancestor.uid));
    for (const parent of ancestors) {
      const wasSelected = state.selectedItems.folder[parent.uid];
      state.selectedItems.folder[parent.uid] = false;
      if (!wasSelected) {
        continue;
      }

      // Only a selected parent covered its read-only plugin children.
      for (const child of state.childrenByParentUID[parent.uid]?.items ?? []) {
        if (isPluginManagedFolderReadOnly(child) && !ancestorUIDs.has(child.uid)) {
          setSubtreeSelection(state, child.kind, child.uid, false);
        }
      }
    }
  }
}

function updateSelectAllFlag(state: BrowseDashboardsState) {
  // Check to see if we should mark the header checkbox selected if all root items are selected
  const roots = state.rootItems?.items;
  state.selectedItems.$all =
    roots !== undefined &&
    !hasOnlyLockedPluginFolders(roots) &&
    roots.every((v) => isPluginManagedFolderReadOnly(v) || state.selectedItems[v.kind][v.uid]);
}

function hasOnlyLockedPluginFolders(items: DashboardViewItem[]) {
  return items.length > 0 && items.every(isPluginManagedFolderReadOnly);
}

/** Selecting or unselecting an item does the same to everything loaded below it. */
function setSubtreeSelection(
  state: BrowseDashboardsState,
  kind: DashboardViewItemKind,
  uid: string,
  isSelected: boolean,
  excludeFolderUIDs?: string[]
) {
  state.selectedItems[kind][uid] = isSelected;

  if (kind !== 'folder') {
    return;
  }

  for (const child of state.childrenByParentUID[uid]?.items ?? []) {
    // Don't traverse into the sharedwithme or teamfolders folder
    if (
      isNonSelectableVirtualFolder(child.uid) ||
      (child.kind === 'folder' && excludeFolderUIDs?.includes(child.uid))
    ) {
      continue;
    }

    setSubtreeSelection(state, child.kind, child.uid, isSelected, excludeFolderUIDs);
  }
}

export function setItemSelectionState(
  state: BrowseDashboardsState,
  action: PayloadAction<{ item: SelectableViewItem; isSelected: boolean }>
) {
  applyItemSelection(state, action.payload.item, action.payload.isSelected);
  updateSelectAllFlag(state);
}

/** Same as setItemSelectionState for many items, as a single store update. */
export function setItemsSelectionState(
  state: BrowseDashboardsState,
  action: PayloadAction<{ items: SelectableViewItem[]; isSelected: boolean }>
) {
  for (const item of action.payload.items) {
    applyItemSelection(state, item, action.payload.isSelected);
  }
  updateSelectAllFlag(state);
}

export function setAllSelection(
  state: BrowseDashboardsState,
  action: PayloadAction<{ isSelected: boolean; folderUID: string | undefined; excludeFolderUIDs?: string[] }>
) {
  const { isSelected, folderUID: folderUIDArg, excludeFolderUIDs } = action.payload;

  // If we're in the folder view for sharedwithme or teamfolders (currently not supported)
  // bail and don't select anything
  if (folderUIDArg && isNonSelectableVirtualFolder(folderUIDArg)) {
    return;
  }

  const collectionInView = folderUIDArg ? state.childrenByParentUID[folderUIDArg] : state.rootItems;
  state.selectedItems.$all = false;

  // Search works a bit differently so the state here does different things...
  // In search:
  //  - When "Selecting all", it sends individual state updates with setItemSelectionState.
  //  - When "Deselecting all", it uses this setAllSelection. Search results aren't stored in
  //    redux, so we just need to iterate over the selected items to flip them to false

  if (isSelected) {
    // Select the items in view with their subtrees. A read-only plugin folder in view can't be selected itself.
    for (const item of collectionInView?.items ?? []) {
      if (
        isNonSelectableVirtualFolder(item.uid) ||
        isPluginManagedFolderReadOnly(item) ||
        (item.kind === 'folder' && excludeFolderUIDs?.includes(item.uid))
      ) {
        continue;
      }

      state.selectedItems.$all = true;
      setSubtreeSelection(state, item.kind, item.uid, true, excludeFolderUIDs);
    }
  } else {
    // if deselecting only need to loop over what we've already selected
    for (const kind in state.selectedItems) {
      if (!(kind === 'dashboard' || kind === 'panel' || kind === 'folder')) {
        continue;
      }

      const selection = state.selectedItems[kind];

      for (const uid in selection) {
        selection[uid] = isSelected;
      }
    }
  }
}

export function clearFolders(state: BrowseDashboardsState, action: PayloadAction<Array<string | undefined>>) {
  const folderUIDs = Array.isArray(action.payload) ? action.payload : [action.payload];

  for (const folderUID of folderUIDs) {
    clearFolder(state, folderUID);
  }
}

/**
 * Drops the off-screen collections a pull may have changed; the on-screen ones are refetched by the
 * thunk. Items the repository owns leave the selection: once gone, so is the metadata that routes
 * them to the right flow.
 */
export function refreshPlanApplied(state: BrowseDashboardsState, action: ApplyRefreshPlanAction) {
  const { repository, plan } = action.payload;

  for (const uid of plan.evict) {
    unselectItemsOf(state, uid, () => true);
    clearFolder(state, uid);
  }
  for (const uid of plan.refetch) {
    unselectItemsOf(state, uid, (item) => isOwnedByRepository(item, repository));
  }
}

export function refreshTreeFulfilled(state: BrowseDashboardsState, action: RefreshTreeFulfilledAction) {
  const { repository, syncedAt } = action.meta.arg;
  (state.repositorySyncedAt ??= {})[repository.name] = syncedAt;
}

export function setRepositorySyncedAt(state: BrowseDashboardsState, action: PayloadAction<Record<string, number>>) {
  Object.assign((state.repositorySyncedAt ??= {}), action.payload);
}

function unselectItemsOf(
  state: BrowseDashboardsState,
  folderUID: string | undefined,
  shouldUnselect: (item: DashboardViewItem) => boolean
) {
  const collection = folderUID ? state.childrenByParentUID[folderUID] : state.rootItems;
  for (const item of collection?.items ?? []) {
    if (state.selectedItems[item.kind][item.uid] && shouldUnselect(item)) {
      state.selectedItems[item.kind][item.uid] = false;
      state.selectedItems.$all = false;
    }
  }
}

function clearFolder(state: BrowseDashboardsState, folderUID: string | undefined) {
  if (!folderUID) {
    state.rootItems = undefined;
  } else {
    state.childrenByParentUID[folderUID] = undefined;

    // close the folder to require it to be refetched next time its opened
    state.openFolders[folderUID] = false;
  }
  bumpCollectionGeneration(state, folderUID);
}

function bumpCollectionGeneration(state: BrowseDashboardsState, collectionKey: string | undefined) {
  const key = collectionKey ?? GENERAL_FOLDER_UID;
  const generations = (state.collectionGenerations ??= {});
  generations[key] = (generations[key] ?? 0) + 1;
}
