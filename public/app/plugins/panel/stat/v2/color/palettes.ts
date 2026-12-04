import { type GrafanaTheme2 } from '@grafana/data';

import { type StatColorPalette } from '../types';

// Text on a colored fill. It is the darkest color in the theme palette after pure black (ink950), which
// passes 4.5:1 on every standard and Categorical Next fill. The palette is not exported from
// @grafana/data, so the value is repeated here.
export const DARK_TEXT = '#040608';

type ColorFamily = 'red' | 'green' | 'orange';

// The Categorical Next colors picked for threshold states. They are the same in both themes.
const CATEGORICAL_NEXT: Record<ColorFamily, string> = {
  red: '#FF645A',
  green: '#58DB89',
  orange: '#EE9941',
};

// Darker shades of the same colors, for text on a light background where the fills are too light.
const CATEGORICAL_NEXT_TEXT_ON_LIGHT: Record<ColorFamily, string> = {
  red: '#BF4B44',
  green: '#358352',
  orange: '#9B632A',
};

function isFamily(name: string): name is ColorFamily {
  return name === 'red' || name === 'green' || name === 'orange';
}

/** The hue a color belongs to, from its name or, for a hex value, by matching the theme's shades. */
export function getColorFamily(color: string, theme: GrafanaTheme2): string | undefined {
  const named = /(?:^|-)(red|orange|yellow|green|blue|purple)$/.exec(color);
  if (named) {
    return named[1];
  }
  const hex = theme.visualization.getColorByName(color).toLowerCase();
  return theme.visualization.hues.find((hue) => hue.shades.some((shade) => shade.color.toLowerCase() === hex))?.name;
}

/**
 * Resolves a value's threshold or value mapping color for a palette. Standard keeps the theme color.
 * Categorical Next swaps red, green and orange for its picked colors and leaves other hues alone.
 */
export function resolveMappedColor(
  color: string,
  theme: GrafanaTheme2,
  palette: StatColorPalette,
  options: { forTextOnBackground?: boolean } = {}
): string {
  const resolved = theme.visualization.getColorByName(color);
  if (palette !== 'categoricalNext') {
    return resolved;
  }

  const family = getColorFamily(color, theme);
  if (!family || !isFamily(family)) {
    return resolved;
  }
  return !theme.isDark && options.forTextOnBackground
    ? CATEGORICAL_NEXT_TEXT_ON_LIGHT[family]
    : CATEGORICAL_NEXT[family];
}
