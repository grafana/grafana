import { range } from 'lodash';

import { type Dimensions2D, type GrafanaTheme2 } from '@grafana/data';

import { clamp } from '../VizRepeater/clamp';
import { type StatSize } from '../types';

import { getPadding, getTopTrim, getTypeSpec, STAT_LINE_HEIGHT } from './typeSpec';

export interface CardContent {
  theme: GrafanaTheme2;
  size: StatSize;
  text: number;
  unit: number;
  badge?: Dimensions2D;
}

export type CompactType = NonNullable<ReturnType<typeof fitValueType>>;

export const COMPACT_PADDING = { x: 8, y: 4 };

const MIN_STAT_FONT_SIZE = 14;
const MIN_UNIT_FONT_SIZE = 12;

function getUnitFontSize(size: StatSize, statFontSize: number): number {
  const spec = getTypeSpec(size);
  return Math.max(MIN_UNIT_FONT_SIZE, (statFontSize * spec.unitFontSize) / spec.statFontSize);
}

function getCard(content: CardContent, statFontSize: number, paddingX: number, paddingY: number): Dimensions2D {
  const { theme, size, text, unit, badge } = content;
  const unitWidth = unit && theme.spacing.gridSize / 2 + unit * getUnitFontSize(size, statFontSize);
  return {
    width: Math.max(text * statFontSize + unitWidth, badge?.width ?? 0) + 2 * paddingX,
    height: STAT_LINE_HEIGHT * statFontSize + (badge?.height ?? 0) + paddingY,
  };
}

function getCompactCard(content: CardContent, statFontSize: number): Dimensions2D {
  return getCard(content, statFontSize, COMPACT_PADDING.x, 2 * COMPACT_PADDING.y);
}

const fits = (card: Dimensions2D, room: Dimensions2D) => card.width <= room.width && card.height <= room.height;

function dropBadgeWithoutRoom(content: CardContent, room: Dimensions2D): CardContent {
  const badgeCard = getCompactCard({ ...content, text: 0, unit: 0 }, MIN_STAT_FONT_SIZE);
  return fits(badgeCard, room) ? content : { ...content, badge: undefined };
}

export function fitValueType(content: CardContent, room: Dimensions2D) {
  const { theme, size, badge } = content;
  const spec = getTypeSpec(size);
  const padding = getPadding(theme, size);
  const paddingTop = badge && size !== 'large' ? padding : padding - getTopTrim(spec);
  if (fits(getCard(content, spec.statFontSize, padding, paddingTop), room)) {
    return undefined;
  }

  const compact = dropBadgeWithoutRoom(content, room);
  let { statFontSize } = spec;
  while (statFontSize > MIN_STAT_FONT_SIZE && !fits(getCompactCard(compact, statFontSize), room)) {
    statFontSize--;
  }
  return { statFontSize, unitFontSize: getUnitFontSize(size, statFontSize), showBadge: Boolean(compact.badge) };
}

export function fitValueGrid(content: CardContent, panel: Dimensions2D, count: number, minColumnWidth: number) {
  const compact = dropBadgeWithoutRoom(content, panel);
  const smallest = getCompactCard(compact, MIN_STAT_FONT_SIZE);
  const { statFontSize: fullFontSize } = getTypeSpec(content.size);
  const designColumns = clamp(Math.floor(panel.width / minColumnWidth), 1, count);

  let minVizWidth = Math.ceil(smallest.width);
  let statFontSize = MIN_STAT_FONT_SIZE - 1;
  for (const columns of [designColumns, ...range(1, count + 1)]) {
    const cell = { width: Math.floor(panel.width / columns), height: panel.height / Math.ceil(count / columns) };
    while (statFontSize < fullFontSize && fits(getCompactCard(compact, statFontSize + 1), cell)) {
      minVizWidth = cell.width;
      statFontSize++;
    }
  }

  return { minVizWidth, minVizHeight: Math.ceil(smallest.height) };
}
