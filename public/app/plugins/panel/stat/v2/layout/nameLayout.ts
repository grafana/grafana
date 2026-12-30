import { maxBy } from 'lodash';

import { type DisplayValueAlignmentFactors, type FieldDisplay, getDisplayValueAlignmentFactors } from '@grafana/data';
import { measureText } from '@grafana/ui';

import { type StatSize } from '../types';

import { BADGE_MARGIN } from './seriesLayout';
import { getTypeSpec } from './typeSpec';

const NAME_ROW_HEIGHT: Record<StatSize, number> = { small: 24, medium: 32, large: 32 };
const NAME_MARGIN = 8;
const MAX_NAME_WIDTH = 0.98;
const MEASURED_FONT_SIZE = 12;

export const NAME_LINE_HEIGHT = 4 / 3;

interface NameCell {
  size: StatSize;
  height: number;
  hasChart: boolean;
  hasComparison: boolean;
}

function getWidthInEm(name: string): number {
  return measureText(name, MEASURED_FONT_SIZE).width / MEASURED_FONT_SIZE;
}

export function isBadgeInHeader(size: StatSize, nameOnly: boolean): boolean {
  return nameOnly ? size === 'small' : size !== 'large';
}

function getBadgeLineHeight(size: StatSize, hasComparison: boolean): number {
  return hasComparison && !isBadgeInHeader(size, true) ? BADGE_MARGIN + getTypeSpec(size).badgeHeight : 0;
}

export function getNameAlignmentFactors(values: FieldDisplay[]): DisplayValueAlignmentFactors {
  const widest = maxBy(values, ({ display }) => getWidthInEm(display.title ?? ''));
  return { ...getDisplayValueAlignmentFactors(values), title: widest?.display.title ?? '' };
}

export function getNameRowHeight(size: StatSize, hasComparison: boolean): number {
  return NAME_ROW_HEIGHT[size] + getBadgeLineHeight(size, hasComparison);
}

export function getNameFit(widestName: string, { size, height, hasChart, hasComparison }: NameCell) {
  const { labelFontSize, unitFontSize, statFontSize } = getTypeSpec(size);
  const lineHeight = height - 2 * NAME_MARGIN - getBadgeLineHeight(size, hasComparison);
  const maxFontSize = Math.min(hasChart ? unitFontSize : statFontSize, lineHeight / NAME_LINE_HEIGHT);
  const widthInEm = getWidthInEm(widestName) / MAX_NAME_WIDTH;
  const minWidth = Math.ceil(labelFontSize * widthInEm);
  const maxWidth = Math.ceil(unitFontSize * widthInEm);

  return {
    fontSize: `clamp(${labelFontSize}px, ${100 / widthInEm}cqi, ${maxFontSize}px)`,
    minWidth: `min(100%, clamp(${minWidth}px, 50%, ${maxWidth}px))`,
  };
}
