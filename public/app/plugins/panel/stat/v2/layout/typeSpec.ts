import { type GrafanaTheme2 } from '@grafana/data';

import { INTER_TIGHT_FONT_FAMILY } from '../fonts';
import { type StatLayoutFormat, type StatSize } from '../types';

// New panels start medium. Panels saved before the size option existed are small, which keeps their footprint.
export const DEFAULT_SIZE: StatSize = 'medium';
export const LEGACY_SIZE: StatSize = 'small';
export const DEFAULT_LAYOUT: StatLayoutFormat = 'wide';

export const STAT_LINE_HEIGHT = 1.1;

export interface StatTypeSpec {
  statFontFamily: string;
  statFontSize: number;
  statFontWeight: 200 | 400;
  unitFontSize: number;
  labelFontSize: number;
  labelLineHeight: number;
  badgeHeight: number;
}

const TYPE_SPECS: Record<StatSize, StatTypeSpec> = {
  small: {
    statFontFamily: INTER_TIGHT_FONT_FAMILY,
    statFontSize: 44,
    statFontWeight: 400,
    unitFontSize: 20,
    labelFontSize: 12,
    labelLineHeight: 16,
    badgeHeight: 16,
  },
  medium: {
    statFontFamily: INTER_TIGHT_FONT_FAMILY,
    statFontSize: 56,
    statFontWeight: 200,
    unitFontSize: 24,
    labelFontSize: 12,
    labelLineHeight: 16,
    badgeHeight: 18,
  },
  large: {
    statFontFamily: INTER_TIGHT_FONT_FAMILY,
    statFontSize: 56,
    statFontWeight: 200,
    unitFontSize: 24,
    labelFontSize: 14,
    labelLineHeight: 22,
    badgeHeight: 20,
  },
};

export function getTypeSpec(size: StatSize): StatTypeSpec {
  return TYPE_SPECS[size];
}

export function getPadding(theme: GrafanaTheme2, size: StatSize): number {
  return theme.spacing.gridSize * (size === 'small' ? 1.5 : 2);
}

export function getTopTrim(spec: StatTypeSpec): number {
  return Math.round(spec.statFontSize * 0.27);
}

export function resolveSize(size: StatSize | undefined): StatSize {
  return size && size in TYPE_SPECS ? size : LEGACY_SIZE;
}

// Tall exists only for medium and large; small always renders wide.
export function resolveLayout(size: StatSize, layout: StatLayoutFormat | undefined): StatLayoutFormat {
  if (size === 'small') {
    return 'wide';
  }
  return layout === 'tall' ? 'tall' : DEFAULT_LAYOUT;
}
