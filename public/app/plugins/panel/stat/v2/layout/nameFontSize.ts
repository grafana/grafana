import { maxBy } from 'lodash';

import { type DisplayValueAlignmentFactors, type FieldDisplay, getDisplayValueAlignmentFactors } from '@grafana/data';
import { measureText } from '@grafana/ui';

import { getTypeSpec, LEGACY_SIZE } from './typeSpec';

const NAME_MARGIN = 8;
const MAX_NAME_WIDTH_PERCENT = 98;

const { labelFontSize, labelLineHeight, unitFontSize, statFontSize } = getTypeSpec(LEGACY_SIZE);

function getWidthInEm(name: string): number {
  return measureText(name, labelFontSize).width / labelFontSize;
}

export function getNameAlignmentFactors(values: FieldDisplay[]): DisplayValueAlignmentFactors {
  const widest = maxBy(values, ({ display }) => getWidthInEm(display.title ?? ''));
  return { ...getDisplayValueAlignmentFactors(values), title: widest?.display.title ?? '' };
}

export function getNameFontSize(widestName: string, height: number, hasChart: boolean): string {
  const heightLimit = ((height - 2 * NAME_MARGIN) * labelFontSize) / labelLineHeight;
  const maxFontSize = Math.min(hasChart ? unitFontSize : statFontSize, heightLimit);

  return `clamp(${labelFontSize}px, ${MAX_NAME_WIDTH_PERCENT / getWidthInEm(widestName)}cqi, ${maxFontSize}px)`;
}
