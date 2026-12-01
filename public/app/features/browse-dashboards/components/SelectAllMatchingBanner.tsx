import { useEffect, useRef, useState } from 'react';

import { t } from '@grafana/i18n';
import { Button, Text } from '@grafana/ui';
import { useAppNotification } from 'app/core/copy/appNotification';
import { type SearchState } from 'app/features/search/types';
import { useDispatch } from 'app/types/store';

import { MAX_SELECT_ALL_ITEMS, SELECT_ALL_PAGE_SIZE } from '../constants';
import { useCheckboxSelectionState } from '../state/hooks';
import { setItemsSelectionState } from '../state/slice';
import { type BrowseDashboardsPermissions } from '../types';
import { getSelectedItemRefs } from '../utils/dashboards';
import { areAllSelected, getSelectableItems, isAnySelected } from '../utils/selectAll';

interface Props {
  searchState: SearchState;
  permissions: BrowseDashboardsPermissions;
}

/**
 * Once every loaded search result is selected, offers to select the results that haven't been
 * loaded yet, up to MAX_SELECT_ALL_ITEMS.
 */
export function SelectAllMatchingBanner({ searchState, permissions }: Props) {
  const dispatch = useDispatch();
  const notifyApp = useAppNotification();
  const selectedItems = useCheckboxSelectionState();
  const [isLoading, setIsLoading] = useState(false);

  // searchState is a new object on every state change (query edit, new result, loading flag), so
  // this invalidates a load that started before it. Cleanup also runs on unmount.
  const generation = useRef(0);
  useEffect(() => {
    const counter = generation;
    return () => {
      counter.current++;
    };
  }, [searchState]);

  const result = searchState.result;
  if (!result) {
    return null;
  }

  const { view, totalRows } = result;
  const target = Math.min(totalRows, MAX_SELECT_ALL_ITEMS);
  const isCapped = totalRows > MAX_SELECT_ALL_ITEMS;

  const onSelectAll = async () => {
    const startedAt = generation.current;
    setIsLoading(true);
    try {
      await result.loadMoreItems(target - 1, SELECT_ALL_PAGE_SIZE);

      // The query or filters changed (or we unmounted) while loading, so these rows are stale
      if (generation.current === startedAt) {
        dispatch(setItemsSelectionState({ items: getSelectableItems(view, permissions, target), isSelected: true }));
      }
    } catch {
      // A failure for results that are no longer shown is not worth reporting
      if (generation.current === startedAt) {
        notifyApp.error(t('browse-dashboards.select-all-matching.load-error', 'Failed to load all matching items'));
      }
    } finally {
      setIsLoading(false);
    }
  };

  const selectedCount = getSelectedItemRefs(selectedItems).length;
  // Derived from the selection rather than local state, so it survives deselecting and reselecting
  const allSelected = areAllSelected(getSelectableItems(view, permissions, target), selectedItems);
  const hasUnloaded = view.length < target;
  const canOfferSelectAll = allSelected && hasUnloaded;
  // Scrolling after selecting can add rows past the limit, in which case the note would be wrong
  const showCappedNote =
    isCapped &&
    allSelected &&
    !hasUnloaded &&
    !isAnySelected(getSelectableItems(view, permissions, view.length, target), selectedItems);

  return (
    <>
      <Text weight="medium">
        {t('browse-dashboards.select-all-matching.selected-count', '', {
          count: selectedCount,
          defaultValue_one: '{{count}} item selected',
          defaultValue_other: '{{count}} items selected',
        })}
      </Text>
      {canOfferSelectAll && (
        <Button
          variant="secondary"
          disabled={isLoading || searchState.loading}
          icon={isLoading ? 'spinner' : undefined}
          onClick={onSelectAll}
        >
          {isCapped
            ? t('browse-dashboards.select-all-matching.select-first', 'Select the first {{max}} of {{total}} items', {
                max: MAX_SELECT_ALL_ITEMS,
                total: totalRows,
              })
            : t('browse-dashboards.select-all-matching.select-all', '', {
                count: totalRows,
                defaultValue_one: 'Select the {{count}} item matching this search',
                defaultValue_other: 'Select all {{count}} items matching this search',
              })}
        </Button>
      )}
      {showCappedNote && (
        <Text color="secondary">
          {t(
            'browse-dashboards.select-all-matching.capped',
            'Only the first {{max}} of {{total}} items are selected.',
            { max: MAX_SELECT_ALL_ITEMS, total: totalRows }
          )}
        </Text>
      )}
    </>
  );
}
