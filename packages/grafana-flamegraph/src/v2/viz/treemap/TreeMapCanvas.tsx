import { css } from '@emotion/css';
import { type MouseEvent as ReactMouseEvent, useCallback, useEffect, useRef, useState } from 'react';

import { useStyles2, useTheme2 } from '@grafana/ui';

import FlameGraphTooltip from '../../../FlameGraph/FlameGraphTooltip';
import { type FlameGraphDataContainer, type LevelItem } from '../../../FlameGraph/dataTransform';
import { ColorScheme, ColorSchemeDiff } from '../../../types';
import { Color } from '../../internal/color';
import { useMeasure } from '../../internal/hooks';
import { BAR_TEXT_COLOR, getBarColorByDiff, getBarColorByPackage, getBarColorByValue } from '../flamegraph/colors';
import { functionName } from '../flamegraph/render';

import { type TreeMapCell, layoutTreemap } from './layout';

// All in CSS px; scaled by devicePixelRatio when drawing.
const MIN_SUBDIVIDE_SIZE = 56; // a cell smaller than this is painted as a tile rather than split further (drill for more)
const TILE_GAP = 1; // hairline separator between tiles
const LABEL_MIN_WIDTH = 30;
const LABEL_MIN_HEIGHT = 16;

interface TreeMapCanvasProps {
  data: FlameGraphDataContainer;
  root: LevelItem;
  colorScheme: ColorScheme | ColorSchemeDiff;
  matchedLabels: Set<string> | undefined;
  onItemClick: (item: LevelItem) => void;
}

export function TreeMapCanvas({ data, root, colorScheme, matchedLabels, onItemClick }: TreeMapCanvasProps) {
  const styles = useStyles2(getStyles);
  const theme = useTheme2();
  const [sizeRef, { width, height }] = useMeasure<HTMLDivElement>();
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const cellsRef = useRef<TreeMapCell[]>([]);
  const [tooltip, setTooltip] = useState<{ item: LevelItem; position: { x: number; y: number } } | undefined>();

  const levels = data.getLevels();
  const profileTotal = levels.length ? levels[0][0].value : 0;

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas || width < 1 || height < 1) {
      return;
    }

    const dpr = window.devicePixelRatio || 1;
    canvas.width = Math.round(width * dpr);
    canvas.height = Math.round(height * dpr);
    canvas.style.width = `${width}px`;
    canvas.style.height = `${height}px`;

    const ctx = canvas.getContext('2d');
    if (!ctx) {
      return;
    }
    ctx.setTransform(1, 0, 0, 1, 0, 0);
    ctx.font = `${Math.round(12 * dpr)}px monospace`;
    ctx.textBaseline = 'middle';

    const isDiff = data.isDiffFlamegraph();
    const profileTotalRight = levels.length ? levels[0][0].valueRight ?? 0 : 0;
    const totalValue = root.value;
    const mutedBase = Color.parse(theme.colors.background.secondary);
    const mutedColor = theme.isLight ? mutedBase.darken(10).toHexString() : mutedBase.lighten(10).toHexString();

    const colorFor = (item: LevelItem): string => {
      const label = data.getLabel(item.itemIndexes[0]);
      if (matchedLabels && !matchedLabels.has(label)) {
        return mutedColor;
      }
      // Serialize with toHslString() exactly as the flame graph does, so a node renders the same colour in both
      // views (toRgbString() would diverge for the RGB-defined palette entries via a lossy hsl round-trip).
      if (
        isDiff &&
        item.valueRight !== undefined &&
        (colorScheme === ColorSchemeDiff.Default || colorScheme === ColorSchemeDiff.DiffColorBlind)
      ) {
        return getBarColorByDiff(item.value, item.valueRight, profileTotal, profileTotalRight, colorScheme).toHslString();
      }
      if (colorScheme === ColorScheme.ValueBased) {
        return getBarColorByValue(item.value, totalValue, 0, 1).toHslString();
      }
      return getBarColorByPackage(label, theme).toHslString();
    };

    const cells = layoutTreemap(
      root,
      { x: 0, y: 0, width: width * dpr, height: height * dpr },
      { minSubdivideSize: MIN_SUBDIVIDE_SIZE * dpr }
    );
    cellsRef.current = cells;

    // Paint the separator colour everywhere, then paint each leaf tile inset by the gap, leaving hairline gaps.
    ctx.fillStyle = theme.colors.background.primary;
    ctx.fillRect(0, 0, canvas.width, canvas.height);

    const gap = TILE_GAP * dpr;
    for (const cell of cells) {
      if (cell.subdivided) {
        continue;
      }
      const x = Math.round(cell.rect.x);
      const y = Math.round(cell.rect.y);
      const w = Math.max(0, Math.round(cell.rect.x + cell.rect.width) - x - gap);
      const h = Math.max(0, Math.round(cell.rect.y + cell.rect.height) - y - gap);
      if (w <= 0 || h <= 0) {
        continue;
      }
      ctx.fillStyle = colorFor(cell.item);
      ctx.fillRect(x, y, w, h);

      if (w >= LABEL_MIN_WIDTH * dpr && h >= LABEL_MIN_HEIGHT * dpr) {
        const text = fitText(ctx, functionName(data.getLabel(cell.item.itemIndexes[0])), w - 6 * dpr);
        if (text) {
          ctx.fillStyle = BAR_TEXT_COLOR;
          ctx.textAlign = 'center';
          ctx.fillText(text, x + w / 2, y + h / 2);
        }
      }
    }
  }, [data, root, colorScheme, matchedLabels, theme, width, height, levels, profileTotal]);

  const findLeaf = useCallback((cssX: number, cssY: number): TreeMapCell | undefined => {
    const dpr = window.devicePixelRatio || 1;
    const x = cssX * dpr;
    const y = cssY * dpr;
    let found: TreeMapCell | undefined;
    for (const cell of cellsRef.current) {
      if (cell.subdivided) {
        continue;
      }
      const r = cell.rect;
      if (x >= r.x && x < r.x + r.width && y >= r.y && y < r.y + r.height) {
        found = cell;
      }
    }
    return found;
  }, []);

  const onClick = useCallback(
    (e: ReactMouseEvent<HTMLCanvasElement>) => {
      const cell = findLeaf(e.nativeEvent.offsetX, e.nativeEvent.offsetY);
      if (cell?.hasChildren) {
        onItemClick(cell.item);
      }
    },
    [findLeaf, onItemClick]
  );

  const onMouseMove = useCallback(
    (e: ReactMouseEvent<HTMLCanvasElement>) => {
      const cell = findLeaf(e.nativeEvent.offsetX, e.nativeEvent.offsetY);
      setTooltip(cell ? { item: cell.item, position: { x: e.clientX, y: e.clientY } } : undefined);
    },
    [findLeaf]
  );

  const onMouseLeave = useCallback(() => setTooltip(undefined), []);

  return (
    <div className={styles.wrapper} ref={sizeRef}>
      <canvas
        ref={canvasRef}
        className={styles.canvas}
        onClick={onClick}
        onMouseMove={onMouseMove}
        onMouseLeave={onMouseLeave}
      />
      <FlameGraphTooltip data={data} item={tooltip?.item} totalTicks={profileTotal} position={tooltip?.position} />
    </div>
  );
}

function fitText(ctx: CanvasRenderingContext2D, text: string, maxWidth: number): string {
  if (maxWidth <= 0) {
    return '';
  }
  if (ctx.measureText(text).width <= maxWidth) {
    return text;
  }
  for (let n = text.length - 1; n > 0; n--) {
    const candidate = text.slice(0, n) + '…';
    if (ctx.measureText(candidate).width <= maxWidth) {
      return candidate;
    }
  }
  return '';
}

function getStyles() {
  return {
    wrapper: css({
      position: 'relative',
      width: '100%',
      height: '100%',
      minHeight: 0,
      overflow: 'hidden',
    }),
    canvas: css({
      display: 'block',
      cursor: 'pointer',
    }),
  };
}
