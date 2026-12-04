import { type Options } from '../panelcfg.gen';

export type StatSize = 'small' | 'medium' | 'large';
export type StatLayoutFormat = 'wide' | 'tall';
export type StatColorStyle = 'default' | 'solid' | 'gradient' | 'wash' | 'fixed';
export type StatColorPalette = 'standard' | 'categoricalNext';
export type StatComparison = 'off' | 'short' | 'full';
export type StatComparisonValue = 'percent' | 'absolute' | 'both';

// Stat v2 options layered on top of the shared v1 options, which cannot change. Both are optional so
// panels saved before v2 resolve to small and wide without any defaults being written to the JSON.
export interface StatV2Options extends Options {
  showLabel?: boolean;
  labelText?: string;
  size?: StatSize;
  layout?: StatLayoutFormat;
  colorStyle?: StatColorStyle;
  colorPalette?: StatColorPalette;
  fixedColor?: string;
  comparison?: StatComparison;
  comparisonValue?: StatComparisonValue;
}
