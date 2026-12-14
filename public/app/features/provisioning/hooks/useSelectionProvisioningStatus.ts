import { useMemo, useState } from 'react';

import { config } from '@grafana/runtime';
import {
  type SelectedItemRef,
  getSelectedItemRefs,
  getSelectedSearchRows,
} from 'app/features/browse-dashboards/utils/dashboards';
import { useIsProvisionedInstance } from 'app/features/provisioning/hooks/useIsProvisionedInstance';
import { type ManagedResourceItem, isItemManagedByRepository } from 'app/features/provisioning/utils/managedResource';
import { type QueryResponse } from 'app/features/search/service/types';
import { extractManagerFields } from 'app/features/search/service/utils';
import { useSearchStateManager } from 'app/features/search/state/SearchStateManager';
import { useSelector } from 'app/types/store';

import { findItem } from '../../browse-dashboards/state/utils';
import { type BrowseDashboardsState, type DashboardTreeSelection } from '../../browse-dashboards/types';

type SelectedItems = Omit<DashboardTreeSelection, 'panel' | '$all'>;
type SearchRows = QueryResponse['view'];
/** Who manages each item, by kind and UID. */
type Answers = Record<SelectedItemRef['kind'], Map<string, ManagedResourceItem>>;

/** What the search rows say about the selected items, with the selection and rows it was read from. */
interface RowAnswers {
  selectedItems: SelectedItems;
  searchRows: SearchRows | undefined;
  /** From the rows of the search on screen. */
  current: Answers;
  /** From rows that are gone, for items that are still selected. */
  earlier: Answers;
}

/**
 * Reads what the search rows say about the selected items. A selection can outlive the search it
 * was made in, so an answer from rows that are gone is kept while its item stays selected. It is
 * kept no longer: a row seen while its item was not selected must not answer for it later.
 */
function readRowAnswers(
  previous: RowAnswers | undefined,
  selectedItems: SelectedItems,
  searchRows: SearchRows | undefined
): RowAnswers {
  const current: Answers = { folder: new Map(), dashboard: new Map() };
  const earlier: Answers = { folder: new Map(), dashboard: new Map() };

  if (searchRows) {
    for (const { kind, uid, managedBy } of getSelectedSearchRows(searchRows, selectedItems)) {
      current[kind].set(uid, extractManagerFields(managedBy));
    }
  }

  if (previous) {
    for (const { kind, uid } of getSelectedItemRefs(selectedItems)) {
      const answer = previous.current[kind].get(uid) ?? previous.earlier[kind].get(uid);
      if (answer !== undefined && !current[kind].has(uid)) {
        earlier[kind].set(uid, answer);
      }
    }
  }

  return { selectedItems, searchRows, current, earlier };
}

/** Who manages the item according to the browse tree. Undefined when the tree does not hold it. */
function getTreeManager(
  { rootItems, childrenByParentUID }: BrowseDashboardsState,
  kind: SelectedItemRef['kind'],
  uid: string
): ManagedResourceItem | undefined {
  const items = rootItems?.items ?? [];
  const item = findItem(items, childrenByParentUID, kind, uid);
  if (!item) {
    return undefined;
  }

  // An item that names its repository answers for itself: its folder must not send it to another one
  if (isItemManagedByRepository(item) && item.managerId) {
    return item;
  }

  // A dashboard that names none is provisioned with its folder
  const parent =
    kind === 'dashboard' && item.parentUID ? findItem(items, childrenByParentUID, 'folder', item.parentUID) : undefined;
  return isItemManagedByRepository(parent) ? parent : item;
}

// One lookup for the status and the repository, so that the two cannot disagree about an item
function getManager(
  rowAnswers: RowAnswers,
  browseState: BrowseDashboardsState,
  { kind, uid }: SelectedItemRef
): ManagedResourceItem | undefined {
  return (
    rowAnswers.current[kind].get(uid) ?? getTreeManager(browseState, kind, uid) ?? rowAnswers.earlier[kind].get(uid)
  );
}

/** The one repository that manages every selected item. Undefined when one names none, or when two differ. */
function getSharedRepositoryName(rowAnswers: RowAnswers, browseState: BrowseDashboardsState): string | undefined {
  let shared: string | undefined;

  for (const item of getSelectedItemRefs(rowAnswers.selectedItems)) {
    const manager = getManager(rowAnswers, browseState, item);
    const name = isItemManagedByRepository(manager) ? manager?.managerId : undefined;
    if (!name || (shared && name !== shared)) {
      return undefined;
    }
    shared = name;
  }

  return shared;
}

// Each selected item is read from data that is already loaded, and nothing is requested: the
// search row on screen, else the browse tree, else what a search row said earlier.
export function useSelectionProvisioningStatus(selectedItems: SelectedItems, isParentProvisioned: boolean) {
  const browseState = useSelector((state) => state.browseDashboards);
  const isProvisionedInstance = useIsProvisionedInstance();
  const [searchState, stateManager] = useSearchStateManager();
  const searchRows = stateManager.hasSearchFilters() ? searchState.result?.view : undefined;
  const provisioningEnabled = config.provisioningEnabled;

  // Kept in state because it builds on its last value, and adjusted while rendering so that the
  // status is never one render behind the selection
  const [lastRowAnswers, setRowAnswers] = useState(() => readRowAnswers(undefined, selectedItems, searchRows));
  const isStale = lastRowAnswers.selectedItems !== selectedItems || lastRowAnswers.searchRows !== searchRows;
  const rowAnswers = isStale ? readRowAnswers(lastRowAnswers, selectedItems, searchRows) : lastRowAnswers;
  if (isStale) {
    setRowAnswers(rowAnswers);
  }

  const status = useMemo(() => {
    // Early returns for simple cases
    if (isProvisionedInstance || isParentProvisioned) {
      return { hasProvisioned: true, hasNonProvisioned: false };
    }

    if (!provisioningEnabled) {
      return { hasProvisioned: false, hasNonProvisioned: true };
    }

    let hasProvisioned = false;
    let hasNonProvisioned = false;

    for (const item of getSelectedItemRefs(rowAnswers.selectedItems)) {
      // An item that nothing knows counts as not provisioned
      const isProvisioned = isItemManagedByRepository(getManager(rowAnswers, browseState, item));

      if (isProvisioned) {
        hasProvisioned = true;
      } else {
        hasNonProvisioned = true;
      }

      if (hasProvisioned && hasNonProvisioned) {
        // If we have both, we can stop checking
        break;
      }
    }

    return { hasProvisioned, hasNonProvisioned };
  }, [isProvisionedInstance, isParentProvisioned, provisioningEnabled, rowAnswers, browseState]);

  // Read as a bulk action starts, not on every render: it looks every selected item up
  const getRepositoryName = () => getSharedRepositoryName(rowAnswers, browseState);

  return { ...status, getRepositoryName };
}
