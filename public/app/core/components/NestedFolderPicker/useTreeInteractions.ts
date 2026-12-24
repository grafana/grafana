import { useCallback, useMemo, useState } from 'react';
import type * as React from 'react';

import { type DashboardsTreeItem } from 'app/features/browse-dashboards/types';
import { type DashboardViewItem } from 'app/features/search/types';

import { getRowKey } from './utils';

interface TreeInteractionProps {
  tree: DashboardsTreeItem[];
  handleCloseOverlay: () => void;
  handleFolderSelect: (item: DashboardViewItem) => void;
  handleFolderExpand: (row: DashboardsTreeItem, newOpenState: boolean) => void;
  search: string;
  visible: boolean;
}

/** Stands for a folder that is still loading, so the focus waits in front of it */
function isPlaceholder({ item }: DashboardsTreeItem) {
  return item.kind === 'ui' && item.uiKind === 'pagination-placeholder';
}

/** What has the focus: a row the user moved to, the first row, or no row */
type Focus = { rowKey: string } | 'first-row' | 'no-row';

function getFocusedIndex(tree: DashboardsTreeItem[], focus: Focus) {
  if (focus === 'no-row' || tree.length === 0) {
    return -1;
  }
  if (focus === 'first-row') {
    return 0;
  }
  return tree.findIndex((row) => getRowKey(row) === focus.rowKey);
}

export function useTreeInteractions({
  tree,
  handleCloseOverlay,
  handleFolderSelect,
  handleFolderExpand,
  search,
  visible,
}: TreeInteractionProps) {
  // The focus follows a row by its key rather than its position, so it stays on that row when rows above it come
  // and go. A row that goes away leaves no row with the focus.
  const [focus, setFocus] = useState<Focus>('no-row');
  const [prevVisible, setPrevVisible] = useState(visible);
  const [prevSearch, setPrevSearch] = useState(search);
  if (prevVisible !== visible) {
    setPrevVisible(visible);
    if (visible) {
      setFocus('no-row');
    }
  }
  if (prevSearch !== search) {
    setPrevSearch(search);
    // The first row keeps the focus as results come and go, so Enter picks the best match
    setFocus('first-row');
  }
  const focusedItemIndex = useMemo(() => getFocusedIndex(tree, focus), [tree, focus]);

  const handleKeyDown = useCallback(
    (ev: React.KeyboardEvent<HTMLInputElement>) => {
      const foldersAreOpenable = !search;
      switch (ev.key) {
        // Expand/collapse folder on right/left arrow keys
        case 'ArrowRight':
        case 'ArrowLeft':
          if (foldersAreOpenable) {
            ev.preventDefault();
            const focusedRow = tree[focusedItemIndex];
            if (focusedRow?.item.kind === 'folder') {
              handleFolderExpand(focusedRow, ev.key === 'ArrowRight');
            }
          }
          break;
        case 'ArrowUp':
        case 'ArrowDown': {
          const nextRow = tree[focusedItemIndex + (ev.key === 'ArrowDown' ? 1 : -1)];
          if (nextRow && !isPlaceholder(nextRow)) {
            ev.preventDefault();
            setFocus({ rowKey: getRowKey(nextRow) });
          }
          break;
        }
        case 'Enter': {
          ev.preventDefault();
          // No row has the focus until the user moves into the list
          const focusedRow = tree[focusedItemIndex];
          if (focusedRow?.item.kind === 'folder' && !focusedRow.disabled) {
            handleFolderSelect(focusedRow.item);
          }
          break;
        }
        case 'Tab':
          ev.stopPropagation();
          handleCloseOverlay();
          break;
        case 'Escape':
          ev.stopPropagation();
          ev.preventDefault();
          handleCloseOverlay();
          break;
      }
    },
    [focusedItemIndex, handleCloseOverlay, handleFolderExpand, handleFolderSelect, search, tree]
  );

  return {
    focusedItemIndex,
    handleKeyDown,
  };
}
