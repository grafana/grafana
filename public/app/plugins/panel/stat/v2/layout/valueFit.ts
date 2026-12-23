import { max, range, uniq } from 'lodash';

import { type FieldDisplay, type GrafanaTheme2 } from '@grafana/data';

import { clamp } from '../VizRepeater/clamp';
import { type StatSize } from '../types';

import { BADGE_MARGIN, getPadding, getTypeSpec, type StatTypeSpec } from './typeSpec';
import { type MeasureText } from './useMeasureText';

export type CompactType = Pick<StatTypeSpec, 'statFontSize' | 'unitFontSize'>;

type WidestValue = ReturnType<typeof getWidestValue>;

export const COMPACT_PADDING = { x: 8, y: 4 };

const MIN_STAT_FONT_SIZE = 14;
const MIN_UNIT_FONT_SIZE = 12;
const MIN_BADGE_WIDTH = 64;
const UNIT_GAP = 4;
const STAT_LINE_HEIGHT = 1.1;

function getWidestValue(values: FieldDisplay[], measureText: MeasureText) {
  const displays = values.map(({ display }) => display);
  const getWidest = (texts: string[]) => max(uniq(texts.map((text) => text.replace(/\d/g, '0'))).map(measureText)) ?? 0;

  return {
    text: getWidest(displays.map(({ prefix = '', text }) => prefix + text)),
    unit: getWidest(displays.map(({ suffix = '' }) => suffix.trim())),
    hasBadge: displays.some(({ percentChange }) => percentChange != null),
  };
}

function getUnitFontSize(size: StatSize, statFontSize: number): number {
  const spec = getTypeSpec(size);
  return Math.max(MIN_UNIT_FONT_SIZE, (statFontSize * spec.unitFontSize) / spec.statFontSize);
}

function getCell(widest: WidestValue, size: StatSize, statFontSize: number, padding = COMPACT_PADDING) {
  const unitWidth = widest.unit ? UNIT_GAP + widest.unit * getUnitFontSize(size, statFontSize) : 0;
  const badgeHeight = getTypeSpec(size).badgeHeight + (size === 'large' ? BADGE_MARGIN : 0);
  const width = Math.max(widest.text * statFontSize + unitWidth, widest.hasBadge ? MIN_BADGE_WIDTH : 0);
  const height = STAT_LINE_HEIGHT * statFontSize + (widest.hasBadge ? badgeHeight : 0);
  return { width: Math.ceil(width + 2 * padding.x), height: Math.ceil(height + 2 * padding.y) };
}

function fits(widest: WidestValue, size: StatSize, statFontSize: number, width: number, height: number): boolean {
  const cell = getCell(widest, size, statFontSize);
  return cell.width <= width && cell.height <= height;
}

export function fitValueType(
  theme: GrafanaTheme2,
  values: FieldDisplay[],
  size: StatSize,
  width: number,
  height: number,
  measureText: MeasureText
): CompactType | undefined {
  let { statFontSize } = getTypeSpec(size);
  const widest = getWidestValue(values, measureText);
  const padding = getPadding(theme, size);
  const fullSize = getCell(widest, size, statFontSize, { x: padding, y: widest.hasBadge ? padding / 2 : 0 });
  if (fullSize.width <= width && fullSize.height <= height) {
    return undefined;
  }

  while (statFontSize > MIN_STAT_FONT_SIZE && !fits(widest, size, statFontSize, width, height)) {
    statFontSize--;
  }
  return { statFontSize, unitFontSize: getUnitFontSize(size, statFontSize) };
}

export function fitValueGrid(
  values: FieldDisplay[],
  size: StatSize,
  width: number,
  height: number,
  minColumnWidth: number,
  measureText: MeasureText
): { minWidth: number; minHeight: number } {
  const count = values.length;
  const { statFontSize: fullFontSize } = getTypeSpec(size);
  const widest = getWidestValue(values, measureText);
  const smallestCell = getCell(widest, size, MIN_STAT_FONT_SIZE);
  const designColumns = clamp(Math.floor(width / minColumnWidth), 1, count);

  let minWidth = smallestCell.width;
  let statFontSize = MIN_STAT_FONT_SIZE - 1;
  for (const columns of [designColumns, ...range(1, count + 1)]) {
    const cellWidth = Math.floor(width / columns);
    const cellHeight = height / Math.ceil(count / columns);
    while (statFontSize < fullFontSize && fits(widest, size, statFontSize + 1, cellWidth, cellHeight)) {
      minWidth = cellWidth;
      statFontSize++;
    }
  }

  return { minWidth, minHeight: smallestCell.height };
}
