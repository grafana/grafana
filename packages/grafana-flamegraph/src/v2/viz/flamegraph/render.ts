import { type RefObject, useCallback, useEffect, useMemo, useState } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { useTheme2 } from '@grafana/ui';

import { type CollapseConfig, type CollapsedMap, type FlameGraphDataContainer, type LevelItem } from '../../../FlameGraph/dataTransform';
import {
  BAR_BORDER_WIDTH,
  BAR_TEXT_PADDING_LEFT,
  MUTE_THRESHOLD,
  HIDE_THRESHOLD,
  LABEL_THRESHOLD,
  PIXELS_PER_LEVEL,
  GROUP_STRIP_WIDTH,
  GROUP_STRIP_PADDING,
  GROUP_STRIP_MARGIN_LEFT,
  GROUP_TEXT_OFFSET,
} from '../../../constants';
import { type ClickedItemData, ColorScheme, ColorSchemeDiff, type SymbolLabel, type TextAlign } from '../../../types';
import { Color } from '../../internal/color';

import {
  BAR_GROUP_STRIP_COLOR,
  BAR_TEXT_COLOR,
  getBarColorByDiff,
  getBarColorByPackage,
  getBarColorByValue,
} from './colors';

type RenderOptions = {
  canvasRef: RefObject<HTMLCanvasElement | null>;
  data: FlameGraphDataContainer;
  root: LevelItem;
  direction: 'children' | 'parents';

  // Depth in number of levels
  depth: number;
  wrapperWidth: number;

  // If we are rendering only zoomed in part of the graph.
  rangeMin: number;
  rangeMax: number;

  matchedLabels: Set<string> | undefined;
  textAlign: TextAlign;
  symbolLabel: SymbolLabel;

  // Total ticks that will be used for sizing
  totalViewTicks: number;
  // Total ticks that will be used for computing colors as some color scheme (like in diff view) should not be affected
  // by sandwich or focus view.
  totalColorTicks: number;
  // Total ticks used to compute the diff colors
  totalTicksRight: number | undefined;
  colorScheme: ColorScheme | ColorSchemeDiff;
  focusedItemData?: ClickedItemData;
  collapsedMap: CollapsedMap;
};

export function useFlameRender(options: RenderOptions) {
  const {
    canvasRef,
    data,
    root,
    depth,
    direction,
    wrapperWidth,
    rangeMin,
    rangeMax,
    matchedLabels,
    textAlign,
    symbolLabel,
    totalViewTicks,
    totalColorTicks,
    totalTicksRight,
    colorScheme,
    focusedItemData,
    collapsedMap,
  } = options;
  const theme = useTheme2();
  const focused = focusedItemData !== undefined;
  const { ctx, devicePixelRatio } = useSetupCanvas(canvasRef, wrapperWidth, depth, theme, focused ? FOCUS_GAP : 0);

  // There is a bit of dependency injections here that does not add readability, mainly to prevent recomputing some
  // common stuff for all the nodes in the graph when only once is enough. perf/readability tradeoff.

  const mutedColor = useMemo(() => {
    const barMutedColor = Color.parse(theme.colors.background.secondary);
    return theme.isLight ? barMutedColor.darken(10).toHexString() : barMutedColor.lighten(10).toHexString();
  }, [theme]);

  const getBarColor = useColorFunction(
    totalColorTicks,
    totalTicksRight,
    colorScheme,
    theme,
    mutedColor,
    rangeMin,
    rangeMax,
    matchedLabels,
    focusedItemData ? focusedItemData.item.level : 0
  );

  const renderFunc = useRenderFunc(ctx, data, getBarColor, textAlign, symbolLabel, collapsedMap, devicePixelRatio);

  useEffect(() => {
    if (!ctx) {
      return;
    }

    ctx.clearRect(0, 0, ctx.canvas.width, ctx.canvas.height);

    const mutedPath2D = new Path2D();
    const focusGap = (focusedItemData ? FOCUS_GAP : 0) * devicePixelRatio;

    //
    // Walk the tree and compute the dimensions for each item in the flamegraph.
    //
    walkTree(
      root,
      direction,
      data,
      totalViewTicks,
      rangeMin,
      rangeMax,
      wrapperWidth,
      collapsedMap,
      focusedItemData?.item,
      focusGap,
      (item, x, y, width, height, label, muted) => {
        if (muted) {
          // We do a bit of optimization for muted regions, and we render them all in single fill later on as they don't
          // have labels and are the same color.
          mutedPath2D.rect(x, y, width, height);
        } else {
          renderFunc(item, x, y, width, height, label);
        }
      },
      devicePixelRatio
    );

    // Only fill the muted rects. ctx comes from a hook but the canvas API is mutated by design.
    // eslint-disable-next-line react-hooks/immutability
    ctx.fillStyle = mutedColor;
    ctx.fill(mutedPath2D);
  }, [
    ctx,
    data,
    root,
    wrapperWidth,
    rangeMin,
    rangeMax,
    totalViewTicks,
    direction,
    renderFunc,
    collapsedMap,
    mutedColor,
    devicePixelRatio,
    focusedItemData,
  ]);
}

// Vertical gap (CSS px) opened above the focused node so its subtree detaches from the lightened ancestors above it.
export const FOCUS_GAP = 8;

type RenderFunc = (item: LevelItem, x: number, y: number, width: number, height: number, label: string) => void;

type RenderFuncWrap = (
  item: LevelItem,
  x: number,
  y: number,
  width: number,
  height: number,
  label: string,
  muted: boolean
) => void;

/**
 * Create a render function with some memoization to prevent excesive repainting of the canvas.
 * @param ctx
 * @param data
 * @param getBarColor
 * @param textAlign
 * @param symbolLabel
 * @param collapsedMap
 */
function useRenderFunc(
  ctx: CanvasRenderingContext2D | undefined,
  data: FlameGraphDataContainer,
  getBarColor: (item: LevelItem, label: string, muted: boolean) => string,
  textAlign: TextAlign,
  symbolLabel: SymbolLabel,
  collapsedMap: CollapsedMap,
  devicePixelRatio: number
) {
  return useMemo(() => {
    if (!ctx) {
      return () => {};
    }

    const dpr = devicePixelRatio;
    const renderFunc: RenderFunc = (item, x, y, width, height, label) => {
      ctx.beginPath();
      ctx.rect(x + BAR_BORDER_WIDTH * dpr, y, width, height);
      // eslint-disable-next-line react-hooks/immutability
      ctx.fillStyle = getBarColor(item, label, false);
      ctx.stroke();
      ctx.fill();

      const collapsedItemConfig = collapsedMap.get(item);
      let finalLabel = label;
      if (collapsedItemConfig && collapsedItemConfig.collapsed) {
        const numberOfCollapsedItems = collapsedItemConfig.items.length;
        finalLabel = `(${numberOfCollapsedItems}) ` + label;
      }

      if (width >= LABEL_THRESHOLD * dpr) {
        if (collapsedItemConfig) {
          renderLabel(
            ctx,
            data,
            finalLabel,
            item,
            width,
            textAlign === 'right' ? x : x + (GROUP_STRIP_MARGIN_LEFT + GROUP_TEXT_OFFSET) * dpr,
            y,
            textAlign,
            symbolLabel,
            dpr
          );

          renderGroupingStrip(ctx, x, y, height, item, collapsedItemConfig, dpr);
        } else {
          renderLabel(ctx, data, finalLabel, item, width, x, y, textAlign, symbolLabel, dpr);
        }
      }
    };

    return renderFunc;
  }, [ctx, getBarColor, textAlign, symbolLabel, data, collapsedMap, devicePixelRatio]);
}

/**
 * Render small strip on the left side of the bar to indicate that this item is part of a group that can be collapsed.
 * @param ctx
 * @param x
 * @param y
 * @param height
 * @param item
 * @param collapsedItemConfig
 */
function renderGroupingStrip(
  ctx: CanvasRenderingContext2D,
  x: number,
  y: number,
  height: number,
  item: LevelItem,
  collapsedItemConfig: CollapseConfig,
  dpr: number
) {
  const groupStripX = x + GROUP_STRIP_MARGIN_LEFT * dpr;

  // This is to mask the label in case we align it right to left.
  ctx.beginPath();
  ctx.rect(x, y, groupStripX - x + (GROUP_STRIP_WIDTH + GROUP_STRIP_PADDING) * dpr, height);
  ctx.fill();

  // For item in a group that can be collapsed, we draw a small strip to mark them. On the items that are at the
  // start or and end of a group we draw just half the strip so 2 groups next to each other are separated
  // visually.
  ctx.beginPath();
  if (collapsedItemConfig.collapsed) {
    ctx.rect(groupStripX, y + height / 4, GROUP_STRIP_WIDTH * dpr, height / 2);
  } else {
    if (collapsedItemConfig.items[0] === item) {
      // Top item
      ctx.rect(groupStripX, y + height / 2, GROUP_STRIP_WIDTH * dpr, height / 2);
    } else if (collapsedItemConfig.items[collapsedItemConfig.items.length - 1] === item) {
      // Bottom item
      ctx.rect(groupStripX, y, GROUP_STRIP_WIDTH * dpr, height / 2);
    } else {
      ctx.rect(groupStripX, y, GROUP_STRIP_WIDTH * dpr, height);
    }
  }

  ctx.fillStyle = BAR_GROUP_STRIP_COLOR;
  ctx.fill();
}

/**
 * Exported for testing don't use directly
 * Walks the tree and computes coordinates, dimensions and other data needed for rendering. For each item in the tree
 * it defers the rendering to the renderFunc.
 */
export function walkTree(
  root: LevelItem,
  // In sandwich view we use parents direction to show all callers.
  direction: 'children' | 'parents',
  data: FlameGraphDataContainer,
  totalViewTicks: number,
  rangeMin: number,
  rangeMax: number,
  wrapperWidth: number,
  collapsedMap: CollapsedMap,
  // The focused node and its subtree are shifted down by focusGap (device px) to open a gap below the ancestors.
  focusedItem: LevelItem | undefined,
  focusGap: number,
  renderFunc: RenderFuncWrap,
  devicePixelRatio = window.devicePixelRatio
) {
  // The levelOffset here is to keep track if items that we don't render because they are collapsed into single row.
  // That means we have to render next items with an offset of some rows up in the stack.
  const stack: Array<{ item: LevelItem; levelOffset: number; yOffset: number }> = [];
  stack.push({ item: root, levelOffset: 0, yOffset: 0 });

  const dpr = devicePixelRatio;
  const pixelsPerTick = (wrapperWidth * dpr) / totalViewTicks / (rangeMax - rangeMin);
  let collapsedItemRendered: LevelItem | undefined = undefined;

  while (stack.length > 0) {
    const { item, levelOffset, yOffset } = stack.shift()!;
    let curBarTicks = item.value;
    const muted = curBarTicks * pixelsPerTick <= MUTE_THRESHOLD * dpr;
    const width = curBarTicks * pixelsPerTick - (muted ? 0 : BAR_BORDER_WIDTH * dpr * 2);
    const height = PIXELS_PER_LEVEL * dpr;

    if (width < HIDE_THRESHOLD * dpr) {
      // We don't render nor it's children
      continue;
    }

    let offsetModifier = 0;
    let skipRender = false;
    const collapsedItemConfig = collapsedMap.get(item);
    const isCollapsedItem = collapsedItemConfig && collapsedItemConfig.collapsed;

    if (isCollapsedItem) {
      if (collapsedItemRendered === collapsedItemConfig.items[0]) {
        offsetModifier = direction === 'children' ? -1 : +1;
        skipRender = true;
      } else {
        // This is a case where we have another collapsed group right after different collapsed group, so we need to
        // reset.
        collapsedItemRendered = undefined;
      }
    } else {
      collapsedItemRendered = undefined;
    }

    // The focused node and everything below it get pushed down by the gap; ancestors stay put.
    const nodeYOffset = yOffset + (item === focusedItem ? focusGap : 0);

    if (!skipRender) {
      const barX = getBarX(item.start, totalViewTicks, rangeMin, pixelsPerTick);
      const barY = (item.level + levelOffset) * PIXELS_PER_LEVEL * dpr + nodeYOffset;

      let label = data.getLabel(item.itemIndexes[0]);
      if (isCollapsedItem) {
        collapsedItemRendered = item;
      }

      renderFunc(item, barX, barY, width, height, label, muted);
    }

    const nextList = direction === 'children' ? item.children : item.parents;
    if (nextList) {
      stack.unshift(
        ...nextList.map((c) => ({ item: c, levelOffset: levelOffset + offsetModifier, yOffset: nodeYOffset }))
      );
    }
  }
}

function useColorFunction(
  totalTicks: number,
  totalTicksRight: number | undefined,
  colorScheme: ColorScheme | ColorSchemeDiff,
  theme: GrafanaTheme2,
  mutedColor: string,
  rangeMin: number,
  rangeMax: number,
  matchedLabels: Set<string> | undefined,
  topLevel: number
) {
  return useCallback(
    function getColor(item: LevelItem, label: string, muted: boolean) {
      // If collapsed and no search we can quickly return the muted color
      if (muted && !matchedLabels) {
        // Collapsed are always grayed
        return mutedColor;
      }

      const barColor =
        item.valueRight !== undefined &&
        (colorScheme === ColorSchemeDiff.Default || colorScheme === ColorSchemeDiff.DiffColorBlind)
          ? getBarColorByDiff(item.value, item.valueRight!, totalTicks, totalTicksRight!, colorScheme)
          : colorScheme === ColorScheme.ValueBased
            ? getBarColorByValue(item.value, totalTicks, rangeMin, rangeMax)
            : getBarColorByPackage(label, theme);

      if (matchedLabels) {
        // Means we are searching, we use color for matches and gray the rest
        return matchedLabels.has(label) ? barColor.toHslString() : mutedColor;
      }

      // Mute if we are above the focused symbol
      return item.level > topLevel - 1 ? barColor.toHslString() : barColor.lighten(15).toHslString();
    },
    [totalTicks, totalTicksRight, colorScheme, theme, rangeMin, rangeMax, matchedLabels, topLevel, mutedColor]
  );
}

/**
 * Returns the current devicePixelRatio and re-renders when it changes. Handles two distinct
 * triggers:
 *   - Moving the browser window between a HiDPI and a standard display (matchMedia)
 *   - Browser zoom changes (visualViewport resize)
 */
function useDevicePixelRatio() {
  const [devicePixelRatio, setDevicePixelRatio] = useState(window.devicePixelRatio);

  useEffect(() => {
    function onChange() {
      setDevicePixelRatio(window.devicePixelRatio);
    }

    // Detects moving between displays with different native pixel densities.
    const mq = window.matchMedia(`(resolution: ${devicePixelRatio}dppx)`);
    mq.addEventListener('change', onChange);

    // Detects browser zoom changes, which also alter devicePixelRatio.
    window.visualViewport?.addEventListener('resize', onChange);

    return () => {
      mq.removeEventListener('change', onChange);
      window.visualViewport?.removeEventListener('resize', onChange);
    };
  }, [devicePixelRatio]);

  return devicePixelRatio;
}

function useSetupCanvas(
  canvasRef: RefObject<HTMLCanvasElement | null>,
  wrapperWidth: number,
  numberOfLevels: number,
  theme: GrafanaTheme2,
  extraHeight: number
) {
  const [ctx, setCtx] = useState<CanvasRenderingContext2D>();
  const devicePixelRatio = useDevicePixelRatio();

  useEffect(() => {
    if (!(numberOfLevels && canvasRef.current)) {
      return;
    }
    const ctx = canvasRef.current.getContext('2d')!;

    const height = PIXELS_PER_LEVEL * devicePixelRatio * numberOfLevels + extraHeight * devicePixelRatio;
    canvasRef.current.width = Math.round(wrapperWidth * devicePixelRatio);
    canvasRef.current.height = Math.round(height);
    canvasRef.current.style.width = `${wrapperWidth}px`;
    canvasRef.current.style.height = `${height / devicePixelRatio}px`;

    ctx.textBaseline = 'middle';
    ctx.font = 12 * devicePixelRatio + 'px monospace';
    ctx.strokeStyle = theme.colors.background.primary;
    setCtx(ctx);
  }, [canvasRef, setCtx, wrapperWidth, numberOfLevels, devicePixelRatio, theme, extraHeight]);
  return { ctx, devicePixelRatio };
}

// Renders a label inside the node. Alignment applies only when the text does not fit; right alignment then drops
// the unit so the name stays visible. The import path is removed first, so alignment still applies to a name-only label.
function renderLabel(
  ctx: CanvasRenderingContext2D,
  data: FlameGraphDataContainer,
  label: string,
  item: LevelItem,
  width: number,
  x: number,
  y: number,
  textAlign: TextAlign,
  symbolLabel: SymbolLabel,
  dpr: number
) {
  ctx.save();
  ctx.clip(); // so text does not overflow
  ctx.fillStyle = BAR_TEXT_COLOR;

  const displayValue = data.valueDisplayProcessor(item.value);
  const unit = displayValue.suffix ? displayValue.text + displayValue.suffix : displayValue.text;
  const displayLabel = symbolLabel === 'name' ? functionName(label) : label;

  // Measure the label without the unit so right alignment can drop the unit when the text does not fit.
  const measure = ctx.measureText(displayLabel);
  const spaceForTextInRect = width - BAR_TEXT_PADDING_LEFT * dpr;

  let fullLabel = `${displayLabel} (${unit})`;
  let labelX = Math.max(x, 0) + BAR_TEXT_PADDING_LEFT * dpr;

  // We use the desired alignment only if there is not enough space for the text, otherwise we keep left alignment as
  // that will already show full text.
  if (measure.width > spaceForTextInRect) {
    ctx.textAlign = textAlign;
    // If aligned to the right we don't want to take the space with the unit label as the assumption is user wants to
    // mainly see the name. This also reflects how pyro/flamegraph works.
    if (textAlign === 'right') {
      fullLabel = displayLabel;
      labelX = x + width - BAR_TEXT_PADDING_LEFT * dpr;
    }
  }

  ctx.fillText(fullLabel, labelX, y + (PIXELS_PER_LEVEL * dpr) / 2 + 2 * dpr);
  ctx.restore();
}

/**
 * Returns the X position of the bar. totalTicks * rangeMin is to adjust for any current zoom. So if we zoom to a
 * section of the graph we align and shift the X coordinates accordingly.
 * @param offset
 * @param totalTicks
 * @param rangeMin
 * @param pixelsPerTick
 */
export function getBarX(offset: number, totalTicks: number, rangeMin: number, pixelsPerTick: number) {
  return (offset - totalTicks * rangeMin) * pixelsPerTick;
}

const collapsedPrefix = /^\(\d+\) /;
const importPath = /^(?:[\w.-]+\/)+/;

// Drops the import path. A collapsed-frame count stays in front.
export function functionName(label: string): string {
  const prefix = label.match(collapsedPrefix)?.[0] ?? '';
  return prefix + label.slice(prefix.length).replace(importPath, '');
}
