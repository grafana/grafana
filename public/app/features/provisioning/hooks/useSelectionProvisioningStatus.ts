import { useCallback, useMemo, useState } from 'react';

import { config } from '@grafana/runtime';
import {
  type SelectedItemRef,
  getSelectedItemRefs,
  getSelectedSearchRows,
} from 'app/features/browse-dashboards/utils/dashboards';
import { useIsProvisionedInstance } from 'app/features/provisioning/hooks/useIsProvisionedInstance';
import { isItemManagedByRepository } from 'app/features/provisioning/utils/managedResource';
import { type QueryResponse } from 'app/features/search/service/types';
import { extractManagerId, extractManagerKind } from 'app/features/search/service/utils';
import { useSearchStateManager } from 'app/features/search/state/SearchStateManager';
import { useSelector } from 'app/types/store';

import { findItem } from '../../browse-dashboards/state/utils';
import { type BrowseDashboardsState, type DashboardTreeSelection } from '../../browse-dashboards/types';

type SelectedItems = Omit<DashboardTreeSelection, 'panel' | '$all'>;
type SearchRows = QueryResponse['view'];

/**
 * What a search row says about an item: the name of the repository that manages it, true when a
 * repository manages it and the row does not name it (older API shape), false when none does.
 */
type RowAnswer = string | boolean;
type Answers = Record<SelectedItemRef['kind'], Map<string, RowAnswer>>;

/**
 * The repository that a search row names for a selected item: the row on screen, or a row that is
 * gone when the browse tree does not hold the item either.
 */
export type GetRowRepository = (kind: SelectedItemRef['kind'], uid: string) => string | undefined;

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
      const isProvisioned = isItemManagedByRepository({ managedBy: extractManagerKind(managedBy) });
      current[kind].set(uid, isProvisioned && (extractManagerId(managedBy) || true));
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

/** Whether the browse tree shows the item as provisioned. Undefined when the tree does not hold it. */
function isProvisionedInTree(
  { rootItems, childrenByParentUID }: BrowseDashboardsState,
  kind: SelectedItemRef['kind'],
  uid: string
): boolean | undefined {
  const items = rootItems?.items ?? [];
  const item = findItem(items, childrenByParentUID, kind, uid);
  if (!item) {
    return undefined;
  }

  // Check parent folder first for dashboards
  const parent =
    kind === 'dashboard' && item.parentUID ? findItem(items, childrenByParentUID, 'folder', item.parentUID) : undefined;
  return isItemManagedByRepository(parent) || isItemManagedByRepository(item);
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

  // Read in the same order as the status below, so that a refreshed tree outranks a row that is gone
  const getRowRepository = useCallback<GetRowRepository>(
    (kind, uid) => {
      const current = rowAnswers.current[kind].get(uid);
      if (current !== undefined) {
        return typeof current === 'string' ? current : undefined;
      }

      const earlier = rowAnswers.earlier[kind].get(uid);
      const { rootItems, childrenByParentUID } = browseState;
      if (typeof earlier !== 'string' || findItem(rootItems?.items ?? [], childrenByParentUID, kind, uid)) {
        return undefined;
      }
      return earlier;
    },
    [rowAnswers, browseState]
  );

  return useMemo(() => {
    // Early returns for simple cases
    if (isProvisionedInstance || isParentProvisioned) {
      return { hasProvisioned: true, hasNonProvisioned: false, getRowRepository };
    }

    if (!provisioningEnabled) {
      return { hasProvisioned: false, hasNonProvisioned: true, getRowRepository };
    }

    let hasProvisioned = false;
    let hasNonProvisioned = false;

    for (const { kind, uid } of getSelectedItemRefs(rowAnswers.selectedItems)) {
      // An item that nothing knows counts as not provisioned
      const isProvisioned =
        rowAnswers.current[kind].get(uid) ??
        isProvisionedInTree(browseState, kind, uid) ??
        rowAnswers.earlier[kind].get(uid) ??
        false;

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

    return { hasProvisioned, hasNonProvisioned, getRowRepository };
  }, [isProvisionedInstance, isParentProvisioned, provisioningEnabled, rowAnswers, browseState, getRowRepository]);
}
