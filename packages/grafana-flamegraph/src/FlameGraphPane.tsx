import { css } from '@emotion/css';
import { useCallback, useEffect, useRef, useState } from 'react';
import { usePrevious } from 'react-use';

import { escapeStringForRegex } from '@grafana/data';

import FlameGraphCallTreeContainer from './CallTree/FlameGraphCallTreeContainer';
import FlameGraph from './FlameGraph/FlameGraph';
import { type GetExtraContextMenuButtonsFunction } from './FlameGraph/FlameGraphContextMenu';
import { type FlameGraphDataContainer } from './FlameGraph/dataTransform';
import { findClosestItem, ProgressiveDataContainer } from './Progressive/ProgressiveDataContainer';
import FlameGraphTopTableContainer from './TopTable/FlameGraphTopTableContainer';
import { FLAMEGRAPH_CONTAINER_HEIGHT } from './constants';
import { useColorScheme } from './hooks';
import { type ClickedItemData, PaneView, type SymbolLabel, type TextAlign, type ViewMode } from './types';

type FlameGraphPaneProps = {
  paneView: PaneView;
  dataContainer: FlameGraphDataContainer;
  search: string;
  matchedLabels: Set<string> | undefined;
  onTableSymbolClick?: (symbol: string) => void;
  onTextAlignSelected?: (align: string) => void;
  onTableSort?: (sort: string) => void;
  showFlameGraphOnly?: boolean;
  disableCollapsing?: boolean;
  getExtraContextMenuButtons?: GetExtraContextMenuButtonsFunction;
  viewMode: ViewMode;
  paneViewForContextMenu: PaneView;
  setSearch: (search: string) => void;
  resetKey?: number;
  keepFocusOnDataChange?: boolean;
  focusedItemIndexes?: number[];
  setFocusedItemIndexes?: (itemIndexes: number[] | undefined) => void;
  sharedSandwichItem?: string;
  setSharedSandwichItem?: (item: string | undefined) => void;
  useTableNG?: boolean;
  // Feature-toggle values for the top table's TableNG, passed in by the host. See FlameGraphContainer's props.
  tableRefreshEnabled?: boolean;
  contentAwareWidthsEnabled?: boolean;
  // Set when the host bounds our height, so the table sizes to the pane instead of a fixed height.
  fillHeight?: boolean;
};

const FlameGraphPane = ({
  paneView,
  dataContainer,
  search,
  matchedLabels,
  onTableSymbolClick,
  onTextAlignSelected,
  onTableSort,
  showFlameGraphOnly,
  disableCollapsing,
  getExtraContextMenuButtons,
  viewMode,
  paneViewForContextMenu,
  setSearch,
  resetKey,
  keepFocusOnDataChange,
  focusedItemIndexes,
  setFocusedItemIndexes,
  sharedSandwichItem,
  setSharedSandwichItem,
  useTableNG,
  tableRefreshEnabled,
  contentAwareWidthsEnabled,
  fillHeight,
}: FlameGraphPaneProps) => {
  const [focusedItemData, setFocusedItemData] = useState<ClickedItemData>();
  const [rangeMin, setRangeMin] = useState(0);
  const [rangeMax, setRangeMax] = useState(1);
  const [textAlign, setTextAlign] = useState<TextAlign>('left');
  const [symbolLabel, setSymbolLabel] = useState<SymbolLabel>('full');
  const [localSandwichItem, setLocalSandwichItem] = useState<string>();

  const isUsingSharedSandwich = setSharedSandwichItem !== undefined;
  const sandwichItem = isUsingSharedSandwich ? sharedSandwichItem : localSandwichItem;
  const setSandwichItem = useCallback(
    (item: string | undefined) => {
      if (isUsingSharedSandwich && setSharedSandwichItem) {
        setSharedSandwichItem(item);
      } else {
        setLocalSandwichItem(item);
      }
    },
    [isUsingSharedSandwich, setSharedSandwichItem]
  );
  const [collapsedMap, setCollapsedMap] = useState(() => dataContainer.getCollapsedMap());
  const [colorScheme, setColorScheme] = useColorScheme(dataContainer);

  const styles = getStyles(Boolean(fillHeight));

  const previousDataContainer = usePrevious(dataContainer);
  const previousRevision =
    dataContainer instanceof ProgressiveDataContainer && dataContainer.isRevisionOf(previousDataContainer)
      ? previousDataContainer
      : undefined;

  const [prevDataContainer, setPrevDataContainer] = useState(dataContainer);
  if (prevDataContainer !== dataContainer) {
    setPrevDataContainer(dataContainer);
    setCollapsedMap((previousMap) =>
      dataContainer instanceof ProgressiveDataContainer && dataContainer.isRevisionOf(prevDataContainer)
        ? dataContainer.carryCollapsedState(prevDataContainer, previousMap)
        : dataContainer.getCollapsedMap()
    );
  }

  const [prevResetKey, setPrevResetKey] = useState(resetKey);
  if (prevResetKey !== resetKey) {
    setPrevResetKey(resetKey);
    if (resetKey !== undefined && resetKey > 0) {
      setFocusedItemData(undefined);
      setRangeMin(0);
      setRangeMax(1);
      setLocalSandwichItem(undefined);
    }
  }

  useEffect(() => {
    if (dataContainer instanceof ProgressiveDataContainer && previousRevision) {
      if (focusedItemData && previousRevision !== dataContainer) {
        const item = dataContainer.findItem(previousRevision, focusedItemData.item);
        const total = item ? dataContainer.getTreeTotal(item) : 0;
        if (item && total > 0) {
          setFocusedItemData({ ...focusedItemData, item });
          setRangeMin(item.start / total);
          setRangeMax((item.start + item.value) / total);
        }
      }
      return;
    }

    if (!keepFocusOnDataChange) {
      setFocusedItemData(undefined);
      setRangeMin(0);
      setRangeMax(1);
      setSandwichItem(undefined);
      return;
    }

    if (dataContainer && focusedItemData) {
      const item =
        previousDataContainer &&
        (dataContainer instanceof ProgressiveDataContainer || previousDataContainer instanceof ProgressiveDataContainer)
          ? findClosestItem(previousDataContainer, focusedItemData.item, dataContainer)
          : dataContainer.getNodesWithLabel(focusedItemData.label)?.[0];

      if (item) {
        setFocusedItemData({ ...focusedItemData, label: dataContainer.getLabel(item.itemIndexes[0]), item });

        const levels = dataContainer.getLevels();
        const totalViewTicks = levels.length ? levels[0][0].value : 0;
        setRangeMin(item.start / totalViewTicks);
        setRangeMax((item.start + item.value) / totalViewTicks);
      } else {
        setFocusedItemData({
          ...focusedItemData,
          item: {
            start: 0,
            value: 0,
            itemIndexes: [],
            children: [],
            level: 0,
          },
        });

        setRangeMin(0);
        setRangeMax(1);
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [dataContainer, keepFocusOnDataChange]);

  const weSetFocusRef = useRef(false);

  useEffect(() => {
    if (!focusedItemIndexes || focusedItemIndexes.length === 0) {
      return;
    }

    if (weSetFocusRef.current) {
      weSetFocusRef.current = false;
      return;
    }

    const currentIndexes = focusedItemData?.item.itemIndexes;
    if (currentIndexes && currentIndexes.length === focusedItemIndexes.length) {
      const matches = currentIndexes.every((val, idx) => val === focusedItemIndexes[idx]);
      if (matches) {
        return;
      }
    }

    const levels = dataContainer.getLevels();
    for (const level of levels) {
      for (const item of level) {
        if (
          item.itemIndexes.length === focusedItemIndexes.length &&
          item.itemIndexes.every((val, idx) => val === focusedItemIndexes[idx])
        ) {
          const label = dataContainer.getLabel(item.itemIndexes[0]);
          const totalViewTicks = levels[0][0].value;

          setFocusedItemData({ label, item, posX: 0, posY: 0 });
          setRangeMin(item.start / totalViewTicks);
          setRangeMax((item.start + item.value) / totalViewTicks);
          return;
        }
      }
    }
  }, [focusedItemIndexes, dataContainer, focusedItemData]);

  const resetFocus = useCallback(() => {
    setFocusedItemData(undefined);
    setRangeMin(0);
    setRangeMax(1);
    setFocusedItemIndexes?.(undefined);
  }, [setFocusedItemIndexes]);

  const resetSandwich = useCallback(() => {
    setSandwichItem(undefined);
  }, [setSandwichItem]);

  const onSymbolClick = useCallback(
    (symbol: string) => {
      const anchored = `^${escapeStringForRegex(symbol)}$`;
      if (search === anchored) {
        setSearch('');
      } else {
        onTableSymbolClick?.(symbol);
        setSearch(anchored);
        resetFocus();
      }
    },
    [search, setSearch, resetFocus, onTableSymbolClick]
  );

  const onCallTreeSymbolClick = useCallback(
    (symbol: string) => {
      onTableSymbolClick?.(symbol);
    },
    [onTableSymbolClick]
  );

  const onCallTreeSearch = useCallback(
    (symbol: string) => {
      const anchored = `^${escapeStringForRegex(symbol)}$`;
      if (search === anchored) {
        setSearch('');
      } else {
        onTableSymbolClick?.(symbol);
        setSearch(anchored);
        resetFocus();
      }
    },
    [search, setSearch, resetFocus, onTableSymbolClick]
  );

  const onTopTableSearch = useCallback(
    (str: string) => {
      if (!str) {
        setSearch('');
        return;
      }
      setSearch(`^${escapeStringForRegex(str)}$`);
    },
    [setSearch]
  );

  let content;
  switch (paneView) {
    case PaneView.TopTable:
      content = (
        <div className={styles.tableContainer}>
          <FlameGraphTopTableContainer
            data={dataContainer}
            onSymbolClick={onSymbolClick}
            search={search}
            matchedLabels={matchedLabels}
            sandwichItem={sandwichItem}
            onSandwich={setSandwichItem}
            onSearch={onTopTableSearch}
            onTableSort={onTableSort}
            colorScheme={colorScheme}
            useTableNG={useTableNG}
            tableRefreshEnabled={tableRefreshEnabled}
            contentAwareWidthsEnabled={contentAwareWidthsEnabled}
          />
        </div>
      );
      break;
    case PaneView.FlameGraph:
    default:
      content = (
        <FlameGraph
          data={dataContainer}
          rangeMin={rangeMin}
          rangeMax={rangeMax}
          matchedLabels={matchedLabels}
          setRangeMin={setRangeMin}
          setRangeMax={setRangeMax}
          onItemFocused={(data) => {
            setFocusedItemData(data);
            weSetFocusRef.current = true;
            setFocusedItemIndexes?.(data.item.itemIndexes);
          }}
          focusedItemData={focusedItemData}
          textAlign={textAlign}
          symbolLabel={symbolLabel}
          onTextAlignChange={(align) => {
            setTextAlign(align);
            onTextAlignSelected?.(align);
          }}
          onSymbolLabelChange={setSymbolLabel}
          sandwichItem={sandwichItem}
          onSandwich={(label: string) => {
            resetFocus();
            setSandwichItem(label);
          }}
          onFocusPillClick={resetFocus}
          onSandwichPillClick={resetSandwich}
          colorScheme={colorScheme}
          onColorSchemeChange={setColorScheme}
          isDiffMode={dataContainer.isDiffFlamegraph()}
          showFlameGraphOnly={showFlameGraphOnly}
          collapsing={!disableCollapsing}
          getExtraContextMenuButtons={getExtraContextMenuButtons}
          viewMode={viewMode}
          paneView={paneViewForContextMenu}
          search={search}
          collapsedMap={collapsedMap}
          setCollapsedMap={setCollapsedMap}
        />
      );
      break;
    case PaneView.CallTree:
      content = (
        <div className={styles.tableContainer}>
          <FlameGraphCallTreeContainer
            data={dataContainer}
            onSymbolClick={onCallTreeSymbolClick}
            sandwichItem={sandwichItem}
            onSandwich={setSandwichItem}
            onTableSort={onTableSort}
            search={search}
            onSearch={onCallTreeSearch}
            focusedItemIndexes={focusedItemIndexes}
            setFocusedItemIndexes={setFocusedItemIndexes}
            getExtraContextMenuButtons={getExtraContextMenuButtons}
            viewMode={viewMode}
            paneView={paneViewForContextMenu}
          />
        </div>
      );
      break;
  }

  return <div className={styles.paneWrapper}>{content}</div>;
};

function getStyles(fillHeight: boolean) {
  return {
    paneWrapper: css({
      width: '100%',
      height: '100%',
    }),
    // The table does its own internal scrolling, so it just needs a definite height to measure against: the
    // pane's real share of a bounded host, or the fixed fallback when the host doesn't bound us at all.
    // See the `fillHeight` prop on FlameGraphContainer.
    tableContainer: css({
      minWidth: 0,
      overflow: 'hidden',
      ...(fillHeight ? { height: '100%', minHeight: 0 } : { height: FLAMEGRAPH_CONTAINER_HEIGHT }),
    }),
  };
}

export default FlameGraphPane;
