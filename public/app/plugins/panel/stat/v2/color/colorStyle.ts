import { type StatColorPalette, type StatColorStyle, type StatV2Options } from '../types';

export const DEFAULT_COLOR_STYLE: StatColorStyle = 'default';
export const DEFAULT_COLOR_PALETTE: StatColorPalette = 'standard';
export const DEFAULT_FIXED_COLOR = 'blue';

// How each v1 color mode maps to a v2 style. Text colored by the value becomes the text and wash style, and
// both v1 backgrounds keep their solid or gradient fill. No color becomes the default background.
const LEGACY_COLOR_MODES: Record<string, StatColorStyle> = {
  value: 'wash',
  background: 'gradient',
  background_solid: 'solid',
  none: 'default',
};

export function mapLegacyColorMode(colorMode: string | undefined): StatColorStyle {
  return (colorMode && LEGACY_COLOR_MODES[colorMode]) || DEFAULT_COLOR_STYLE;
}

export function resolveColorStyle(options: Partial<Pick<StatV2Options, 'colorStyle' | 'colorMode'>>): StatColorStyle {
  return options.colorStyle ?? mapLegacyColorMode(options.colorMode);
}

/** Categorical Next is experimental, so it only applies while its feature toggle is on. */
export function resolveColorPalette(
  options: Pick<StatV2Options, 'colorPalette'>,
  experimentalEnabled: boolean
): StatColorPalette {
  return options.colorPalette === 'categoricalNext' && experimentalEnabled ? 'categoricalNext' : DEFAULT_COLOR_PALETTE;
}
