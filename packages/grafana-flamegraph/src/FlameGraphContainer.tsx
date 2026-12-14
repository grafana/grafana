import { css } from '@emotion/css';
import uFuzzy from '@leeoniya/ufuzzy';
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import * as React from 'react';
import { useMeasure, usePrevious } from 'react-use';

import { type DataFrame, type GrafanaTheme2 } from '@grafana/data';
import { ThemeContext } from '@grafana/ui';

import { type GetExtraContextMenuButtonsFunction } from './FlameGraph/FlameGraphContextMenu';
import { FlameGraphDataContainer, type LevelItem } from './FlameGraph/dataTransform';
import FlameGraphHeader from './FlameGraphHeader';
import FlameGraphPane from './FlameGraphPane';
import { findClosestItem, ProgressiveDataContainer } from './Progressive/ProgressiveDataContainer';
import { ProgressiveModel } from './Progressive/ProgressiveModel';
import { type ProfileProjectionSource } from './Progressive/types';
import { MIN_WIDTH_FOR_SPLIT_VIEW, FLAMEGRAPH_CONTAINER_HEIGHT } from './constants';
import { PaneView, ViewMode } from './types';
import { getAssistantContextFromDataFrame } from './utils';

const ufuzzy = new uFuzzy();

export type Props = {
  /**
   * DataFrame with the profile data. The dataFrame needs to have the following fields:
   * label: string - the label of the node
   * level: number - the nesting level of the node
   * value: number - the total value of the node
   * self: number - the self value of the node
   * Optionally if it represents diff of 2 different profiles it can also have fields:
   * valueRight: number - the total value of the node in the right profile
   * selfRight: number - the self value of the node in the right profile
   */
  data?: DataFrame;

  /**
   * Whether the header should be sticky and be always visible on the top when scrolling.
   */
  stickyHeader?: boolean;

  /**
   * Provides a theme for the visualization on which colors and some sizes are based.
   */
  getTheme: () => GrafanaTheme2;

  /**
   * Various interaction hooks that can be used to report on the interaction.
   */
  onTableSymbolClick?: (symbol: string) => void;
  onViewSelected?: (view: string) => void;
  onTextAlignSelected?: (align: string) => void;
  onTableSort?: (sort: string) => void;

  /**
   * Elements that will be shown in the header on the right side of the header buttons. Useful for additional
   * functionality.
   */
  extraHeaderElements?: React.ReactNode;

  /**
   * Extra buttons that will be shown in the context menu when user clicks on a Node.
   */
  getExtraContextMenuButtons?: GetExtraContextMenuButtonsFunction;

  /**
   * If true the flamegraph will be rendered on top of the table.
   */
  vertical?: boolean;

  /**
   * If true only the flamegraph will be rendered.
   */
  showFlameGraphOnly?: boolean;

  /**
   * Disable behaviour where similar items in the same stack will be collapsed into single item.
   */
  disableCollapsing?: boolean;
  /**
   * Whether or not to keep any focused item when the profile data changes.
   */
  keepFocusOnDataChange?: boolean;

  /**
   * If true, the assistant button will be shown in the header if available.
   * This is needed mainly for Profiles Drilldown where in some cases we need to hide the button to show alternative
   * option to use AI.
   * @default true
   */
  showAnalyzeWithAssistant?: boolean;

  /**
   * No longer has any effect. The pane-based UI with call tree support is always used now. Kept so that existing
   * consumers passing this prop don't get a compile error.
   * @deprecated
   */
  enableNewUI?: boolean;

  /**
   * Set this when the host bounds our height (e.g. a dashboard panel), so the top table sizes itself to the
   * space actually available instead of a fixed height that can run past the host's bottom edge. Leave it off
   * for hosts that don't bound us (e.g. Explore, where the page scrolls and the flame graph grows organically):
   * there is no height to fill, so the table falls back to FLAMEGRAPH_CONTAINER_HEIGHT.
   */
  fillHeight?: boolean;

  /**
   * Render the top table with TableNG instead of the legacy Table.
   *
   * @deprecated The legacy Table is being removed. This prop will be removed in Grafana 14.0, after which the top
   * table always renders with TableNG.
   */
  useTableNG?: boolean;

  /**
   * Forwarded to the top table's TableNG. This package can't read feature toggles itself, so the
   * `table.refresh` state has to come in from the host, otherwise
   * the top table renders without them while every other TableNG in Grafana has them.
   */
  tableRefreshEnabled?: boolean;
  contentAwareWidthsEnabled?: boolean;

  projectionSource?: ProfileProjectionSource;
};

const FlameGraphContainer = ({
  data,
  onTableSymbolClick,
  onViewSelected,
  onTextAlignSelected,
  onTableSort,
  getTheme,
  stickyHeader,
  extraHeaderElements,
  vertical,
  showFlameGraphOnly,
  disableCollapsing,
  keepFocusOnDataChange,
  getExtraContextMenuButtons,
  showAnalyzeWithAssistant = true,
  fillHeight,
  useTableNG,
  tableRefreshEnabled,
  contentAwareWidthsEnabled,
  projectionSource,
}: Props) => {
  const theme = useMemo(() => getTheme(), [getTheme]);

  const [search, setSearch] = useState('');
  const [viewMode, setViewMode] = useState<ViewMode>(ViewMode.Split);
  const [leftPaneView, setLeftPaneView] = useState<PaneView>(PaneView.TopTable);
  const [rightPaneView, setRightPaneView] = useState<PaneView>(PaneView.FlameGraph);
  const [singleView, setSingleView] = useState<PaneView>(PaneView.FlameGraph);
  const [panesSwapped, setPanesSwapped] = useState(false);
  const [sizeRef, { width: containerWidth }] = useMeasure<HTMLDivElement>();
  const [resetKey, setResetKey] = useState(0);
  const [focusedItems, setFocusedItems] = useState<FocusedItems>();
  const [sharedSandwichItem, setSharedSandwichItem] = useState<string | undefined>(undefined);

  const canShowSplitView = containerWidth > 0 && (containerWidth >= MIN_WIDTH_FOR_SPLIT_VIEW || Boolean(vertical));

  const onTableSymbolClickRef = useRef(onTableSymbolClick);
  const onTextAlignSelectedRef = useRef(onTextAlignSelected);
  const onTableSortRef = useRef(onTableSort);

  useEffect(() => {
    onTableSymbolClickRef.current = onTableSymbolClick;
    onTextAlignSelectedRef.current = onTextAlignSelected;
    onTableSortRef.current = onTableSort;
  });

  const stableOnTableSymbolClick = useCallback((symbol: string) => {
    onTableSymbolClickRef.current?.(symbol);
  }, []);

  const stableOnTextAlignSelected = useCallback((align: string) => {
    onTextAlignSelectedRef.current?.(align);
  }, []);

  const stableOnTableSort = useCallback((sort: string) => {
    onTableSortRef.current?.(sort);
  }, []);

  const model = useMemo(
    () => (data && projectionSource ? ProgressiveModel.create(data, projectionSource) : undefined),
    [data, projectionSource]
  );
  const getProgressiveContainer = useCallback(
    () => model?.getContainer({ collapsing: !disableCollapsing }, theme),
    [model, disableCollapsing, theme]
  );
  const progressiveContainer = useSyncExternalStore(model?.subscribe ?? subscribeToNothing, getProgressiveContainer);

  const dataContainer = useMemo((): FlameGraphDataContainer | undefined => {
    if (!data) {
      return;
    }

    return progressiveContainer ?? new FlameGraphDataContainer(data, { collapsing: !disableCollapsing }, theme);
  }, [data, theme, disableCollapsing, progressiveContainer]);

  const dataContainerRef = useRef(dataContainer);
  useLayoutEffect(() => {
    dataContainerRef.current = dataContainer;
  }, [dataContainer]);

  const setFocusedItemIndexes = useCallback((itemIndexes: number[] | undefined) => {
    setFocusedItems(itemIndexes ? { itemIndexes, container: dataContainerRef.current } : undefined);
  }, []);

  const focusedItemIndexes = useMemo(
    () => getFocusedItemIndexes(focusedItems, dataContainer, Boolean(keepFocusOnDataChange)),
    [focusedItems, dataContainer, keepFocusOnDataChange]
  );

  const styles = getStyles(theme, Boolean(fillHeight));
  const matchedLabels = useLabelSearch(search, dataContainer);

  const effectiveViewMode = canShowSplitView ? viewMode : ViewMode.Single;

  const prevViewMode = usePrevious(viewMode);
  useEffect(() => {
    if (prevViewMode === undefined) {
      return;
    }
    if (prevViewMode === ViewMode.Split && viewMode === ViewMode.Single) {
      setSingleView(rightPaneView);
    } else if (prevViewMode === ViewMode.Single && viewMode === ViewMode.Split) {
      setRightPaneView(singleView);
    }
  }, [viewMode, prevViewMode, rightPaneView, singleView]);

  if (!dataContainer) {
    return null;
  }

  const commonPaneProps = {
    dataContainer,
    search,
    matchedLabels,
    onTableSymbolClick: stableOnTableSymbolClick,
    onTextAlignSelected: stableOnTextAlignSelected,
    onTableSort: stableOnTableSort,
    showFlameGraphOnly,
    disableCollapsing,
    getExtraContextMenuButtons,
    setSearch,
    resetKey,
    keepFocusOnDataChange,
    focusedItemIndexes,
    setFocusedItemIndexes,
    useTableNG,
    tableRefreshEnabled,
    contentAwareWidthsEnabled,
    fillHeight,
  };

  let body;
  if (showFlameGraphOnly) {
    body = (
      <FlameGraphPane
        {...commonPaneProps}
        paneView={PaneView.FlameGraph}
        viewMode={effectiveViewMode}
        paneViewForContextMenu={PaneView.FlameGraph}
        sharedSandwichItem={sharedSandwichItem}
        setSharedSandwichItem={setSharedSandwichItem}
      />
    );
  } else if (effectiveViewMode === ViewMode.Single) {
    body = (
      <FlameGraphPane
        {...commonPaneProps}
        paneView={singleView}
        viewMode={ViewMode.Single}
        paneViewForContextMenu={singleView}
        sharedSandwichItem={sharedSandwichItem}
        setSharedSandwichItem={setSharedSandwichItem}
      />
    );
  } else {
    const shouldSyncSandwich = leftPaneView !== rightPaneView;

    const leftPane = (
      <FlameGraphPane
        key="left-pane"
        {...commonPaneProps}
        paneView={leftPaneView}
        viewMode={ViewMode.Split}
        paneViewForContextMenu={leftPaneView}
        sharedSandwichItem={shouldSyncSandwich ? sharedSandwichItem : undefined}
        setSharedSandwichItem={shouldSyncSandwich ? setSharedSandwichItem : undefined}
      />
    );

    const rightPane = (
      <FlameGraphPane
        key="right-pane"
        {...commonPaneProps}
        paneView={rightPaneView}
        viewMode={ViewMode.Split}
        paneViewForContextMenu={rightPaneView}
        sharedSandwichItem={shouldSyncSandwich ? sharedSandwichItem : undefined}
        setSharedSandwichItem={shouldSyncSandwich ? setSharedSandwichItem : undefined}
      />
    );

    if (vertical) {
      body = (
        <div className={styles.verticalContainer}>
          <div className={styles.verticalPaneContainer} style={{ order: panesSwapped ? 2 : 1 }}>
            {leftPane}
          </div>
          <div className={styles.verticalPaneContainer} style={{ order: panesSwapped ? 1 : 2 }}>
            {rightPane}
          </div>
        </div>
      );
    } else {
      body = (
        <div className={styles.horizontalContainer}>
          <div className={styles.horizontalPaneContainer} style={{ order: panesSwapped ? 2 : 1 }}>
            {leftPane}
          </div>
          <div className={styles.horizontalPaneContainer} style={{ order: panesSwapped ? 1 : 2 }}>
            {rightPane}
          </div>
        </div>
      );
    }
  }

  return (
    // We add the theme context to bridge the gap if this is rendered in non grafana environment where the context
    // isn't already provided.
    <ThemeContext.Provider value={theme}>
      <div ref={sizeRef} className={styles.container}>
        {!showFlameGraphOnly && (
          <FlameGraphHeader
            search={search}
            setSearch={setSearch}
            viewMode={viewMode}
            setViewMode={(mode) => {
              setViewMode(mode);
              onViewSelected?.(mode === ViewMode.Split ? 'split' : singleView);
            }}
            canShowSplitView={canShowSplitView}
            containerWidth={containerWidth}
            leftPaneView={panesSwapped ? rightPaneView : leftPaneView}
            setLeftPaneView={panesSwapped ? setRightPaneView : setLeftPaneView}
            rightPaneView={panesSwapped ? leftPaneView : rightPaneView}
            setRightPaneView={panesSwapped ? setLeftPaneView : setRightPaneView}
            singleView={singleView}
            setSingleView={(view) => {
              setSingleView(view);
              if (viewMode === ViewMode.Single) {
                onViewSelected?.(view);
              }
            }}
            onSwapPanes={() => setPanesSwapped((s) => !s)}
            onReset={() => {
              setSearch('');
              setFocusedItems(undefined);
              setSharedSandwichItem(undefined);
              setResetKey((k) => k + 1);
            }}
            showResetButton={Boolean(search)}
            stickyHeader={Boolean(stickyHeader)}
            extraHeaderElements={extraHeaderElements}
            assistantContext={data && showAnalyzeWithAssistant ? getAssistantContextFromDataFrame(data) : undefined}
          />
        )}

        <div className={styles.body}>{body}</div>
      </div>
    </ThemeContext.Provider>
  );
};

type FocusedItems = { itemIndexes: number[]; container: FlameGraphDataContainer | undefined };

const subscribeToNothing = () => () => {};

function getFocusedItemIndexes(
  focusedItems: FocusedItems | undefined,
  dataContainer: FlameGraphDataContainer | undefined,
  keepFocusOnDataChange: boolean
): number[] | undefined {
  if (!focusedItems) {
    return undefined;
  }
  const { itemIndexes, container } = focusedItems;
  if (container === dataContainer || !container || !dataContainer) {
    return itemIndexes;
  }
  if (!(dataContainer instanceof ProgressiveDataContainer) || !dataContainer.isRevisionOf(container)) {
    if (!(dataContainer instanceof ProgressiveDataContainer) && !(container instanceof ProgressiveDataContainer)) {
      return itemIndexes;
    }
    const item = keepFocusOnDataChange ? findItemByIndexes(container, itemIndexes) : undefined;
    return item && findClosestItem(container, item, dataContainer)?.itemIndexes;
  }

  const remapped: number[] = [];
  for (const index of itemIndexes) {
    const key = container.getKey(index);
    const current = key === undefined ? undefined : dataContainer.getIndex(key);
    if (current === undefined) {
      return undefined;
    }
    remapped.push(current);
  }
  return remapped;
}

function findItemByIndexes(container: FlameGraphDataContainer, itemIndexes: number[]): LevelItem | undefined {
  if (container instanceof ProgressiveDataContainer) {
    return container.getItem(itemIndexes[0]);
  }
  for (const level of container.getLevels()) {
    for (const item of level) {
      if (
        item.itemIndexes.length === itemIndexes.length &&
        item.itemIndexes.every((index, i) => index === itemIndexes[i])
      ) {
        return item;
      }
    }
  }
  return undefined;
}

/**
 * Based on the search string it does a fuzzy search over all the unique labels, so we can highlight them later.
 */
function useLabelSearch(
  search: string | undefined,
  data: FlameGraphDataContainer | undefined
): Set<string> | undefined {
  return useMemo(() => {
    if (!search || !data) {
      // In this case undefined means there was no search so no attempt to
      // highlighting anything should be made.
      return undefined;
    }

    return labelSearch(search, data);
  }, [search, data]);
}

export function labelSearch(search: string, data: FlameGraphDataContainer): Set<string> {
  const foundLabels = new Set<string>();
  const terms = search.split(',');

  const regexFilter = (labels: string[], pattern: string): boolean => {
    let regex: RegExp;
    try {
      // Case-insensitive so a query that only differs by case still counts as a regex hit.
      // A case-sensitive miss falls through to fuzzy search, which splits on punctuation and
      // highlights many more labels than the regex did.
      regex = new RegExp(pattern, 'i');
    } catch (e) {
      return false;
    }

    let foundMatch = false;
    for (let label of labels) {
      if (!regex.test(label)) {
        continue;
      }

      foundLabels.add(label);
      foundMatch = true;
    }
    return foundMatch;
  };

  const fuzzyFilter = (labels: string[], term: string): boolean => {
    let idxs = ufuzzy.filter(labels, term);
    if (!idxs) {
      return false;
    }

    let foundMatch = false;
    for (let idx of idxs) {
      foundLabels.add(labels[idx]);
      foundMatch = true;
    }
    return foundMatch;
  };

  for (let term of terms) {
    if (!term) {
      continue;
    }

    const found = regexFilter(data.getUniqueLabels(), term);
    if (!found) {
      fuzzyFilter(data.getUniqueLabels(), term);
    }
  }

  return foundLabels;
}

/**
 * `fillHeight` hosts (e.g. a dashboard panel) bound our height, so the panes take their share of it and the
 * top table's bottom edge lands on the host's. Hosts that don't bound us (e.g. Explore) have no height to
 * share out, so those same panes keep the fixed FLAMEGRAPH_CONTAINER_HEIGHT they have always used - a
 * percentage would resolve against an indefinite ancestor and collapse to the table's header.
 */
function getStyles(theme: GrafanaTheme2, fillHeight: boolean) {
  return {
    container: css({
      label: 'container',
      overflow: 'auto',
      height: '100%',
      display: 'flex',
      flex: '1 1 0',
      flexDirection: 'column',
      minHeight: 0,
      gap: theme.spacing(1),
    }),
    body: css({
      label: 'body',
      flexGrow: 1,
      // Without this, a flex item's automatic minimum size is its content's natural size, which lets this
      // (and the table under it) grow to the flame graph's organic height instead of shrinking to the space
      // .container actually has.
      minHeight: 0,
    }),

    horizontalContainer: css({
      label: 'horizontalContainer',
      display: 'flex',
      height: '100%',
      minHeight: 0,
      flexDirection: 'row',
      columnGap: theme.spacing(1),
      width: '100%',
    }),

    verticalContainer: css({
      label: 'verticalContainer',
      display: 'flex',
      flexDirection: 'column',
      height: '100%',
      minHeight: 0,
    }),

    horizontalPaneContainer: css({
      label: 'horizontalPaneContainer',
      flexBasis: '50%',
      minWidth: 0,
      overflowX: 'hidden',
      overflowY: 'auto',
      ...(fillHeight ? { height: '100%', minHeight: 0 } : { maxHeight: FLAMEGRAPH_CONTAINER_HEIGHT }),
    }),

    verticalPaneContainer: css({
      label: 'verticalPaneContainer',
      marginBottom: theme.spacing(1),
      ...(fillHeight ? { flex: '1 1 0', minHeight: 0 } : { height: FLAMEGRAPH_CONTAINER_HEIGHT }),
    }),
  };
}

export default FlameGraphContainer;
