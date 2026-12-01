import tinycolor from 'tinycolor2';

import { colorManipulator, type GrafanaTheme2 } from '@grafana/data';

import { type StatColorStyle } from '../types';

// Text on a colored fill. It is the darkest color in the theme palette after pure black (ink950), which
// passes 4.5:1 on every standard fill. The palette is not exported from @grafana/data, so the value is
// repeated here.
export const DARK_TEXT = '#040608';

export interface StatColors {
  /** CSS background of the panel, or undefined to keep the panel's own. */
  background: string | undefined;
  /** The stat and its unit. */
  text: string;
  /** The label above the stat. */
  label: string;
  chart: {
    line: string;
    area: string;
    /** Opacity (0 to 1) of the area at the line, fading to nothing at the bottom. */
    areaOpacity: number;
  };
  badge: {
    /** Opaque, so chart graphics behind it never show through. */
    background: string;
    icon: string;
    text: string;
  };
  /** True when the panel has a colored fill that text must contrast with. */
  filled: boolean;
}

export interface StatColorInput {
  style: StatColorStyle;
  /** The threshold or value mapping color of the value. */
  mappedColor: string;
  /** The color of the comparison badge, which can differ from the value's color. */
  comparisonColor: string;
  /** The color picked in the options, used by the fixed style. */
  fixedColor: string;
}

const FILL_CHART_AREA = '#FFFFFF';
const FILL_AREA_OPACITY = 0.4;
const AREA_OPACITY = 0.35;

// The gradient lightens the mapped color (a negative factor), so dark text keeps its contrast on both stops.
const DARK_TEXT_GRADIENT_FACTOR = -0.7;

/** The two stops of the diagonal gradient, hue-shifted either way and lightness-shifted by `factor`. */
export function getGradientStops(color: string, factor: number): [string, string] {
  const { h, s, l } = tinycolor(color).toHsl();
  const lightness = l * 100;
  const stop = (hue: number, delta: number) =>
    `hsl(${Math.round((hue + 360) % 360)}, ${Math.round(s * 100)}%, ${Math.round(Math.min(100, Math.max(0, lightness - delta * factor)))}%)`;
  return [stop(h + 8, 15), stop(h - 8, 5)];
}

function mix(foreground: string, background: string, weight: number): string {
  const a = tinycolor(foreground).toRgb();
  const b = tinycolor(background).toRgb();
  const channel = (x: number, y: number) => Math.round(x * weight + y * (1 - weight));
  return `rgb(${channel(a.r, b.r)}, ${channel(a.g, b.g)}, ${channel(a.b, b.b)})`;
}

const MIN_CONTRAST = 4.5;

/**
 * Dark text on a fill. It is the theme's darkest palette color, except where that misses 4.5:1 (it does by a
 * hair on the light theme's standard red), where it falls back to pure black.
 */
function getDarkTextOn(fill: string): string {
  return colorManipulator.getContrastRatio(DARK_TEXT, fill) >= MIN_CONTRAST ? DARK_TEXT : '#000000';
}

/** The text color with the best contrast on a fill: the dark text, or white for dark fixed colors. */
function getTextOnFill(fill: string): string {
  const dark = colorManipulator.getContrastRatio(DARK_TEXT, fill);
  const light = colorManipulator.getContrastRatio('#FFFFFF', fill);
  return dark >= light ? DARK_TEXT : '#FFFFFF';
}

export function getStatColors(theme: GrafanaTheme2, input: StatColorInput): StatColors {
  const { style } = input;
  const panelBackground = theme.components.panel.background;
  const mapped = theme.visualization.getColorByName(input.mappedColor);
  const comparison = theme.visualization.getColorByName(input.comparisonColor);

  const onSurface = {
    text: theme.colors.text.primary,
    label: theme.colors.text.secondary,
    chart: { line: theme.colors.text.primary, area: theme.colors.text.primary, areaOpacity: 0.15 },
    badge: {
      background: mix(comparison, panelBackground, theme.isDark ? 0.24 : 0.16),
      icon: comparison,
      text: theme.colors.text.primary,
    },
    filled: false,
  };

  switch (style) {
    case 'wash': {
      const text = mapped;
      return {
        ...onSurface,
        // A very faint diagonal wash of the color over the panel background.
        background: `linear-gradient(135deg, ${colorManipulator.alpha(mapped, 0.14)}, ${colorManipulator.alpha(mapped, 0.02)}), ${panelBackground}`,
        text,
        chart: { line: text, area: text, areaOpacity: AREA_OPACITY },
        badge: { ...onSurface.badge, background: mix(comparison, panelBackground, theme.isDark ? 0.24 : 0.16) },
      };
    }

    case 'solid':
    case 'gradient':
    case 'fixed': {
      const fill = style === 'fixed' ? tinycolor(input.fixedColor).toHexString() : mapped;
      const [from, to] = getGradientStops(fill, DARK_TEXT_GRADIENT_FACTOR);
      // Only a fixed color is arbitrary enough to need a contrast check; the other fills always take dark text.
      const text = style === 'fixed' ? getTextOnFill(fill) : getDarkTextOn(fill);
      return {
        background: style === 'gradient' ? `linear-gradient(120deg, ${from}, ${to})` : fill,
        text,
        label: text,
        chart: {
          line: tinycolor(fill).brighten(40).toRgbString(),
          area: FILL_CHART_AREA,
          areaOpacity: FILL_AREA_OPACITY,
        },
        // The pill is lightened (or darkened for light text) so the text on it keeps its contrast.
        badge: { background: mix(text === '#FFFFFF' ? '#000000' : '#FFFFFF', fill, 0.22), icon: text, text },
        filled: true,
      };
    }

    case 'default':
    default:
      return { ...onSurface, background: panelBackground };
  }
}
