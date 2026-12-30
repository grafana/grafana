import { VizOrientation } from '@grafana/data';

import { type StatLayoutFormat, type StatSize } from '../types';

import { type ChartPlacement } from './StatLayout';
import { getTypeSpec } from './typeSpec';

export interface SeriesLayout {
  orientation: VizOrientation;
  format: StatLayoutFormat;
  chartPlacement?: ChartPlacement;
  minWidth?: number;
  minHeight?: number;
  wrap?: boolean;
}

const MIN_COLUMN_WIDTH = 176;
const COLUMN_HEIGHT: Record<StatSize, number> = { small: 144, medium: 128, large: 208 };
const NAME_ONLY_HEIGHT = 24;

export const COLOR_CELL_GAP = 3;
const MIN_COLOR_CELL_SIZE = 4;

const BADGE_MARGIN = 4;
const LAYOUT_PADDING = 16;

export function getMinBandHeight(size: StatSize): number {
  const spec = getTypeSpec(size);
  const statLineHeight = spec.statFontSize * 1.1;
  const textHeight =
    size === 'large'
      ? spec.labelLineHeight + statLineHeight + BADGE_MARGIN + spec.badgeHeight
      : Math.max(spec.labelLineHeight, spec.badgeHeight) + statLineHeight;
  return Math.ceil(2 * LAYOUT_PADDING + textHeight);
}

export function getSeriesLayout(
  size: StatSize,
  format: StatLayoutFormat,
  count: number,
  nameOnly = false
): SeriesLayout {
  if (count <= 1) {
    return { orientation: VizOrientation.Vertical, format };
  }

  if (format === 'tall') {
    return {
      orientation: VizOrientation.Horizontal,
      format: 'wide',
      chartPlacement: 'beside',
      minHeight: getMinBandHeight(size),
    };
  }

  return {
    orientation: VizOrientation.Vertical,
    format: size === 'large' ? 'tall' : 'wide',
    minWidth: MIN_COLUMN_WIDTH,
    minHeight: nameOnly ? NAME_ONLY_HEIGHT : COLUMN_HEIGHT[size],
    wrap: true,
  };
}

export function getColorCellOrientation(
  saved: VizOrientation | undefined,
  count: number,
  width: number,
  height: number
): VizOrientation {
  const length = saved === VizOrientation.Horizontal ? height : width;
  const fits = (length + COLOR_CELL_GAP) / count >= MIN_COLOR_CELL_SIZE + COLOR_CELL_GAP;
  return saved && fits ? saved : VizOrientation.Auto;
}
