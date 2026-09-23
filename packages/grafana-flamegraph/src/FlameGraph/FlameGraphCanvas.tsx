import { css } from '@emotion/css';
import { type MouseEvent as ReactMouseEvent, useCallback, useEffect, useRef, useState } from 'react';
import * as React from 'react';
import { useMeasure } from 'react-use';

import { ProgressiveDataContainer } from '../Progressive/ProgressiveDataContainer';
import { MUTE_THRESHOLD, PIXELS_PER_LEVEL, UNRESOLVED_REPORT_DELAY } from '../constants';
import {
  type ClickedItemData,
  type ColorScheme,
  type ColorSchemeDiff,
  type PaneView,
  type ViewMode,
  type SymbolLabel,
  type TextAlign,
} from '../types';

import FlameGraphContextMenu, { type GetExtraContextMenuButtonsFunction } from './FlameGraphContextMenu';
import FlameGraphTooltip from './FlameGraphTooltip';
import { type CollapsedMap, type FlameGraphDataContainer, type LevelItem } from './dataTransform';
import { getBarX, type RenderedItem, useFlameRender } from './rendering';

type Props = {
  data: FlameGraphDataContainer;
  rangeMin: number;
  rangeMax: number;
  matchedLabels: Set<string> | undefined;
  setRangeMin: (range: number) => void;
  setRangeMax: (range: number) => void;
  style?: React.CSSProperties;
  onItemFocused: (data: ClickedItemData) => void;
  focusedItemData?: ClickedItemData;
  textAlign: TextAlign;
  symbolLabel: SymbolLabel;
  onSandwich: (label: string) => void;
  colorScheme: ColorScheme | ColorSchemeDiff;

  root: LevelItem;
  direction: 'children' | 'parents';
  // Depth in number of levels
  depth: number;

  totalProfileTicks: number;
  totalProfileTicksRight?: number;
  totalViewTicks: number;
  showFlameGraphOnly?: boolean;

  collapsedMap: CollapsedMap;
  setCollapsedMap: (collapsedMap: CollapsedMap) => void;
  collapsing?: boolean;
  getExtraContextMenuButtons?: GetExtraContextMenuButtonsFunction;

  viewMode: ViewMode;
  paneView: PaneView;
  search: string;
  sandwichItem?: string;
  loadsUnresolved?: boolean;
};

const FlameGraphCanvas = ({
  data,
  rangeMin,
  rangeMax,
  matchedLabels,
  setRangeMin,
  setRangeMax,
  onItemFocused,
  focusedItemData,
  textAlign,
  symbolLabel,
  onSandwich,
  colorScheme,
  totalProfileTicks,
  totalProfileTicksRight,
  totalViewTicks,
  root,
  direction,
  depth,
  showFlameGraphOnly,
  collapsedMap,
  setCollapsedMap,
  collapsing,
  getExtraContextMenuButtons,
  viewMode,
  paneView,
  search,
  sandwichItem,
  loadsUnresolved = true,
}: Props) => {
  const styles = getStyles();

  const [sizeRef, { width: wrapperWidth }] = useMeasure<HTMLDivElement>();
  const graphRef = useRef<HTMLCanvasElement>(null);
  const [tooltipItem, setTooltipItem] = useState<LevelItem>();

  const [clickedItemData, setClickedItemData] = useState<ClickedItemData>();

  const onRendered = useUnresolvedDemand(data, graphRef, loadsUnresolved);

  useFlameRender({
    canvasRef: graphRef,
    colorScheme,
    data,
    focusedItemData,
    root,
    direction,
    depth,
    rangeMax,
    rangeMin,
    matchedLabels,
    textAlign,
    symbolLabel,
    totalViewTicks,
    // We need this so that if we have a diff profile and are in sandwich view we still show the same diff colors.
    totalColorTicks: data.isDiffFlamegraph() ? totalProfileTicks : totalViewTicks,
    totalTicksRight: totalProfileTicksRight,
    wrapperWidth,
    collapsedMap,
    onRendered,
  });

  const onGraphClick = useCallback(
    (e: ReactMouseEvent<HTMLCanvasElement>) => {
      setTooltipItem(undefined);
      const pixelsPerTick = graphRef.current!.clientWidth / totalViewTicks / (rangeMax - rangeMin);
      const item = convertPixelCoordinatesToBarCoordinates(
        { x: e.nativeEvent.offsetX, y: e.nativeEvent.offsetY },
        root,
        direction,
        depth,
        pixelsPerTick,
        totalViewTicks,
        rangeMin,
        collapsedMap
      );

      // if clicking on a block in the canvas
      if (item) {
        setClickedItemData({
          posY: e.clientY,
          posX: e.clientX,
          item,
          label: data.getLabel(item.itemIndexes[0]),
        });
      } else {
        // if clicking on the canvas but there is no block beneath the cursor
        setClickedItemData(undefined);
      }
    },
    [data, rangeMin, rangeMax, totalViewTicks, root, direction, depth, collapsedMap]
  );

  const [mousePosition, setMousePosition] = useState<{ x: number; y: number }>();
  const onGraphMouseMove = useCallback(
    (e: ReactMouseEvent<HTMLCanvasElement>) => {
      if (clickedItemData === undefined) {
        setTooltipItem(undefined);
        setMousePosition(undefined);
        const pixelsPerTick = graphRef.current!.clientWidth / totalViewTicks / (rangeMax - rangeMin);
        const item = convertPixelCoordinatesToBarCoordinates(
          { x: e.nativeEvent.offsetX, y: e.nativeEvent.offsetY },
          root,
          direction,
          depth,
          pixelsPerTick,
          totalViewTicks,
          rangeMin,
          collapsedMap
        );

        if (item) {
          setMousePosition({ x: e.clientX, y: e.clientY });
          setTooltipItem(item);
        }
      }
    },
    [rangeMin, rangeMax, totalViewTicks, clickedItemData, setMousePosition, root, direction, depth, collapsedMap]
  );

  const onGraphMouseLeave = useCallback(() => {
    setTooltipItem(undefined);
  }, []);

  // hide context menu if outside the flame graph canvas is clicked
  useEffect(() => {
    const handleOnClick = (e: MouseEvent) => {
      if (
        e.target instanceof HTMLElement &&
        e.target.parentElement?.id !== 'flameGraphCanvasContainer_clickOutsideCheck'
      ) {
        setClickedItemData(undefined);
      }
    };
    window.addEventListener('click', handleOnClick);
    return () => window.removeEventListener('click', handleOnClick);
  }, [setClickedItemData]);

  return (
    <div className={styles.graph}>
      <div className={styles.canvasWrapper} id="flameGraphCanvasContainer_clickOutsideCheck" ref={sizeRef}>
        <canvas
          ref={graphRef}
          data-testid="flameGraph"
          onClick={onGraphClick}
          onMouseMove={onGraphMouseMove}
          onMouseLeave={onGraphMouseLeave}
        />
      </div>
      <FlameGraphTooltip
        position={mousePosition}
        item={tooltipItem}
        data={data}
        totalTicks={totalViewTicks}
        collapseConfig={tooltipItem ? collapsedMap.get(tooltipItem) : undefined}
      />
      {!showFlameGraphOnly && clickedItemData && (
        <FlameGraphContextMenu
          data={data}
          itemData={clickedItemData}
          collapsing={collapsing}
          collapseConfig={collapsedMap.get(clickedItemData.item)}
          onMenuItemClick={() => {
            setClickedItemData(undefined);
          }}
          onItemFocus={() => {
            if (data instanceof ProgressiveDataContainer) {
              data.retry(clickedItemData.item.itemIndexes[0]);
            }
            setRangeMin(clickedItemData.item.start / totalViewTicks);
            setRangeMax((clickedItemData.item.start + clickedItemData.item.value) / totalViewTicks);
            onItemFocused(clickedItemData);
          }}
          onSandwich={() => {
            onSandwich(data.getLabel(clickedItemData.item.itemIndexes[0]));
          }}
          onExpandGroup={() => {
            setCollapsedMap(collapsedMap.setCollapsedStatus(clickedItemData.item, false));
          }}
          onCollapseGroup={() => {
            setCollapsedMap(collapsedMap.setCollapsedStatus(clickedItemData.item, true));
          }}
          onExpandAllGroups={() => {
            setCollapsedMap(collapsedMap.setAllCollapsedStatus(false));
          }}
          onCollapseAllGroups={() => {
            setCollapsedMap(collapsedMap.setAllCollapsedStatus(true));
          }}
          allGroupsCollapsed={Array.from(collapsedMap.values()).every((i) => i.collapsed)}
          allGroupsExpanded={Array.from(collapsedMap.values()).every((i) => !i.collapsed)}
          getExtraContextMenuButtons={getExtraContextMenuButtons}
          viewMode={viewMode}
          paneView={paneView}
          search={search}
          sandwichItem={sandwichItem}
        />
      )}
    </div>
  );
};

let nextDemandKey = 0;

function useUnresolvedDemand(
  data: FlameGraphDataContainer,
  canvasRef: React.RefObject<HTMLCanvasElement | null>,
  enabled: boolean
) {
  const progressive = data instanceof ProgressiveDataContainer ? data : undefined;
  const model = progressive?.model;
  const [key] = useState(() => `flame-graph-canvas-${nextDemandKey++}`);
  const renderedRef = useRef<{ container: ProgressiveDataContainer; items: RenderedItem[] } | undefined>(undefined);

  const report = useCallback(() => {
    const rendered = renderedRef.current;
    const canvas = canvasRef.current;
    if (!rendered || !canvas) {
      return;
    }
    if (!enabled) {
      rendered.container.reportUnresolved(key, []);
      return;
    }
    measureVisibleArea(canvas).then((area) => {
      if (renderedRef.current !== rendered) {
        return;
      }
      const visible = [];
      if (area) {
        for (const item of rendered.items) {
          const visibleWidth = Math.min(item.x + item.width, area.right) - Math.max(item.x, area.left);
          if (visibleWidth > MUTE_THRESHOLD && item.y < area.bottom && item.y + PIXELS_PER_LEVEL > area.top) {
            visible.push({ index: item.index, weight: visibleWidth });
          }
        }
      }
      rendered.container.reportUnresolved(key, visible);
    });
  }, [canvasRef, key, enabled]);

  const timeoutRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const scheduleReport = useCallback(
    (delay: number) => {
      clearTimeout(timeoutRef.current);
      timeoutRef.current = setTimeout(report, delay);
    },
    [report]
  );
  const onViewportChange = useCallback(() => scheduleReport(UNRESOLVED_REPORT_DELAY), [scheduleReport]);

  useEffect(() => {
    if (!model) {
      return;
    }
    window.addEventListener('scroll', onViewportChange, { capture: true, passive: true });
    window.addEventListener('resize', onViewportChange);
    return () => {
      clearTimeout(timeoutRef.current);
      window.removeEventListener('scroll', onViewportChange, { capture: true });
      window.removeEventListener('resize', onViewportChange);
      renderedRef.current = undefined;
      model.setDemand(key, []);
    };
  }, [model, key, onViewportChange]);

  return useCallback(
    (items: RenderedItem[]) => {
      if (progressive) {
        renderedRef.current = { container: progressive, items };
        scheduleReport(0);
      }
    },
    [progressive, scheduleReport]
  );
}

type VisibleArea = { left: number; right: number; top: number; bottom: number };

function measureVisibleArea(element: HTMLElement): Promise<VisibleArea | undefined> {
  if (typeof IntersectionObserver === 'undefined') {
    return Promise.resolve(undefined);
  }
  return new Promise((resolve) => {
    const observer = new IntersectionObserver((entries) => {
      observer.disconnect();
      const entry = entries[entries.length - 1];
      if (!entry?.isIntersecting) {
        resolve(undefined);
        return;
      }
      const { intersectionRect: visible, boundingClientRect: rect } = entry;
      resolve({
        left: visible.left - rect.left,
        right: visible.right - rect.left,
        top: visible.top - rect.top,
        bottom: visible.bottom - rect.top,
      });
    });
    observer.observe(element);
  });
}

const getStyles = () => ({
  graph: css({
    label: 'graph',
    overflow: 'auto',
    flexGrow: 1,
    flexBasis: '50%',
  }),
  canvasContainer: css({
    label: 'canvasContainer',
    display: 'flex',
  }),
  canvasWrapper: css({
    label: 'canvasWrapper',
    cursor: 'pointer',
    flex: 1,
    overflow: 'hidden',
  }),
  sandwichMarker: css({
    label: 'sandwichMarker',
    writingMode: 'vertical-lr',
    transform: 'rotate(180deg)',
    overflow: 'hidden',
    whiteSpace: 'nowrap',
  }),
  sandwichMarkerIcon: css({
    label: 'sandwichMarkerIcon',
    verticalAlign: 'baseline',
  }),
});

export const convertPixelCoordinatesToBarCoordinates = (
  // position relative to the start of the graph
  pos: { x: number; y: number },
  root: LevelItem,
  direction: 'children' | 'parents',
  depth: number,
  pixelsPerTick: number,
  totalTicks: number,
  rangeMin: number,
  collapsedMap: CollapsedMap
): LevelItem | undefined => {
  let next: LevelItem | undefined = root;
  let currentLevel = direction === 'children' ? 0 : depth - 1;
  const levelIndex = Math.floor(pos.y / PIXELS_PER_LEVEL);
  let found = undefined;

  while (next) {
    const node: LevelItem = next;
    next = undefined;
    if (currentLevel === levelIndex) {
      found = node;
      break;
    }

    const nextList = direction === 'children' ? node.children : node.parents || [];

    for (const child of nextList) {
      const xStart = getBarX(child.start, totalTicks, rangeMin, pixelsPerTick);
      const xEnd = getBarX(child.start + child.value, totalTicks, rangeMin, pixelsPerTick);
      if (xStart <= pos.x && pos.x < xEnd) {
        next = child;
        // Check if item is a collapsed item. if so also check if the item is the first collapsed item in the chain,
        // which we render, or a child which we don't render. If it's a child in the chain then don't increase the
        // level end effectively skip it.
        const collapsedConfig = collapsedMap.get(child);
        if (!collapsedConfig || !collapsedConfig.collapsed || collapsedConfig.items[0] === child) {
          currentLevel = currentLevel + (direction === 'children' ? 1 : -1);
        }
        break;
      }
    }
  }

  return found;
};

export default FlameGraphCanvas;
