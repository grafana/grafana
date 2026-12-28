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

export function useTreeInteractions({
  tree,
  handleCloseOverlay,
  handleFolderSelect,
  handleFolderExpand,
  search,
  visible,
}: TreeInteractionProps) {
  // The row the user moved to, by its key rather than its position, so the focus stays on that row when rows above
  // it come and go.
  const [movedToRowKey, setMovedToRowKey] = useState<string>();
  const [prevVisible, setPrevVisible] = useState(visible);
  const [prevSearch, setPrevSearch] = useState(search);
  if (prevVisible !== visible || prevSearch !== search) {
    setPrevVisible(visible);
    setPrevSearch(search);
    setMovedToRowKey(undefined);
  }

  const focusedItemIndex = useMemo(() => {
    if (movedToRowKey !== undefined) {
      return tree.findIndex((row) => getRowKey(row) === movedToRowKey);
    }
    // Until the user moves, a search has the focus on its first result, so Enter picks the best match
    return search && tree.length > 0 ? 0 : -1;
  }, [tree, movedToRowKey, search]);
  // A row that goes away takes the focus with it, so the focus does not jump back when that row returns
  if (movedToRowKey !== undefined && focusedItemIndex === -1) {
    setMovedToRowKey(undefined);
  }
  const focusedRow: DashboardsTreeItem | undefined = tree[focusedItemIndex];

  const handleKeyDown = useCallback(
    (ev: React.KeyboardEvent<HTMLInputElement>) => {
      const foldersAreOpenable = !search;
      switch (ev.key) {
        // Expand/collapse folder on right/left arrow keys
        case 'ArrowRight':
        case 'ArrowLeft':
          if (foldersAreOpenable) {
            ev.preventDefault();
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
            setMovedToRowKey(getRowKey(nextRow));
          }
          break;
        }
        case 'Enter':
          ev.preventDefault();
          if (focusedRow?.item.kind === 'folder' && !focusedRow.disabled) {
            handleFolderSelect(focusedRow.item);
          }
          break;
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
    [focusedItemIndex, focusedRow, handleCloseOverlay, handleFolderExpand, handleFolderSelect, search, tree]
  );

  return {
    focusedItemIndex,
    focusedRow,
    handleKeyDown,
  };
}
