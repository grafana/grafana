import { measureText } from '@grafana/ui';

import { type StatSize } from '../types';

import { type StatTypeSpec } from './typeSpec';

export const STAT_LINE_HEIGHT = 1.1;
export const MAX_STAT_SCALE = 3;
// The label and badge grow less than the stat, so they stay secondary to it.
export const MAX_SUPPORT_SCALE = 1.5;
// With a chart, the text keeps to this share of the side the chart shares with it.
const TEXT_SHARE_WITH_CHART = 0.5;
const BADGE_MARGIN = 4;
const UNIT_GAP = 4;
// Mirror the ComparisonBadge and header styles, so the supporting text is measured as it renders.
const HEADER_GAP = 8;
const BADGE_PADDING_X = 12;
const BADGE_ICON_GAP = 4;
const BADGE_FONT_RATIO = 0.7;
const BADGE_ICON_RATIO = 0.5;
const LABEL_FONT_WEIGHT = 400;

export interface FitInput {
  size: StatSize;
  spec: StatTypeSpec;
  text: string;
  unit?: string;
  hasLabel: boolean;
  hasBadge: boolean;
  /** The label text, so it does not grow wider than the panel. */
  label?: string;
  /** The badge and basis text, so they do not grow wider than the panel. */
  badgeText?: string;
  basisText?: string;
  /** Where the chart sits, if there is one. */
  chart?: 'width' | 'height';
  /** The space inside the panel padding. */
  width: number;
  height: number;
  measure?: (text: string, fontSize: number, fontWeight: number) => number;
}

export interface StatScale {
  stat: number;
  support: number;
}

const NO_SCALE: StatScale = { stat: 1, support: 1 };

const measureWidth = (text: string, fontSize: number, fontWeight: number) =>
  measureText(text, fontSize, fontWeight).width;

/**
 * How much a single stat can grow to use a panel that is larger than its type spec needs. It never shrinks
 * below the spec, so the type sizes stay the floor.
 */
export function getStatScale({
  size,
  spec,
  text,
  unit,
  hasLabel,
  hasBadge,
  label,
  badgeText,
  basisText,
  chart,
  width,
  height,
  measure = measureWidth,
}: FitInput): StatScale {
  const availWidth = chart === 'width' ? width * TEXT_SHARE_WITH_CHART : width;
  const availHeight = chart === 'height' ? height * TEXT_SHARE_WITH_CHART : height;

  const statWidth =
    measure(text, spec.statFontSize, spec.statFontWeight) +
    (unit ? UNIT_GAP + measure(unit, spec.unitFontSize, spec.statFontWeight) : 0);
  const statHeight = spec.statFontSize * STAT_LINE_HEIGHT;

  // Large keeps the badge on its own row below the stat; small and medium put it beside the label.
  const badgeBelow = size === 'large' && hasBadge;
  const headerHeight = hasLabel || (hasBadge && !badgeBelow) ? Math.max(spec.labelLineHeight, spec.badgeHeight) : 0;
  const supportHeight = headerHeight + (badgeBelow ? BADGE_MARGIN + spec.badgeHeight : 0);

  if (statWidth <= 0 || availWidth <= 0 || availHeight <= 0) {
    return NO_SCALE;
  }

  // The badge does not shrink, so the label and badge only grow while they still fit the width beside each other
  // (or each on its own row on large).
  const labelWidth = hasLabel && label ? measure(label, spec.labelFontSize, LABEL_FONT_WEIGHT) : 0;
  const badgeWidth = hasBadge ? getBadgeWidth(spec.badgeHeight, badgeText, basisText, measure) : 0;
  const headerWidth = badgeBelow
    ? Math.max(labelWidth, badgeWidth)
    : labelWidth + (labelWidth && badgeWidth ? HEADER_GAP : 0) + badgeWidth;
  const supportCap = Math.max(1, Math.min(MAX_SUPPORT_SCALE, headerWidth > 0 ? availWidth / headerWidth : Infinity));

  const byWidth = availWidth / statWidth;
  // The support rows stop growing at their cap, so the height limit is solved in two pieces. Using the width-limited
  // cap gives the stat any height the label and badge do not take.
  let byHeight = availHeight / (supportHeight + statHeight);
  if (byHeight > supportCap) {
    byHeight = (availHeight - supportHeight * supportCap) / statHeight;
  }

  const stat = Math.min(MAX_STAT_SCALE, Math.max(1, Math.min(byWidth, byHeight)));
  return { stat, support: Math.max(1, Math.min(stat, supportCap)) };
}

function getBadgeWidth(
  height: number,
  badgeText: string | undefined,
  basisText: string | undefined,
  measure: NonNullable<FitInput['measure']>
): number {
  const fontSize = Math.round(height * BADGE_FONT_RATIO);
  const pill =
    BADGE_PADDING_X +
    Math.round(height * BADGE_ICON_RATIO) +
    BADGE_ICON_GAP +
    (badgeText ? measure(badgeText, fontSize, LABEL_FONT_WEIGHT) : 0);
  return pill + (basisText ? HEADER_GAP + measure(basisText, fontSize, LABEL_FONT_WEIGHT) : 0);
}

export function scaleTypeSpec(spec: StatTypeSpec, scale: StatScale): StatTypeSpec {
  if (scale.stat === 1 && scale.support === 1) {
    return spec;
  }
  return {
    ...spec,
    statFontSize: Math.floor(spec.statFontSize * scale.stat),
    unitFontSize: Math.floor(spec.unitFontSize * scale.stat),
    labelFontSize: Math.floor(spec.labelFontSize * scale.support),
    labelLineHeight: Math.floor(spec.labelLineHeight * scale.support),
    badgeHeight: Math.floor(spec.badgeHeight * scale.support),
  };
}
