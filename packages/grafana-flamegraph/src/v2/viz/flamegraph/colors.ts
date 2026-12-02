import { type GrafanaTheme2 } from '@grafana/data';

import murmurhash3_32_gc from '../../../FlameGraph/murmur3';
import { ColorSchemeDiff } from '../../../types';
import { Color, interpolate } from '../../internal/color';

// Colors taken from pyroscope.
const packageColors = [
  Color.hsl(24, 69, 60),
  Color.hsl(34, 65, 65),
  Color.hsl(194, 52, 61),
  Color.hsl(163, 45, 55),
  Color.hsl(211, 48, 60),
  Color.hsl(246, 40, 65),
  Color.hsl(305, 63, 79),
  Color.hsl(47, 100, 73),

  Color.rgb(183, 219, 171),
  Color.rgb(244, 213, 152),
  Color.rgb(78, 146, 249),
  Color.rgb(249, 186, 143),
  Color.rgb(242, 145, 145),
  Color.rgb(130, 181, 216),
  Color.rgb(229, 168, 226),
  Color.rgb(174, 162, 224),
  Color.rgb(154, 196, 138),
  Color.rgb(242, 201, 109),
  Color.rgb(101, 197, 219),
  Color.rgb(249, 147, 78),
  Color.rgb(234, 100, 96),
  Color.rgb(81, 149, 206),
  Color.rgb(214, 131, 206),
  Color.rgb(128, 110, 183),
];

// Painted on top of the bar palettes, which are light in both themes. These can't come from the app theme: a theme
// token follows the app surface, not the bar, so in dark mode it resolves light and disappears against the bar.
export const BAR_TEXT_COLOR = '#222222';
export const BAR_GROUP_STRIP_COLOR = '#666666';

const diffDefaultColors = [Color.rgb(0, 170, 0), Color.rgb(148, 142, 142), Color.rgb(200, 0, 0)];
const diffColorBlindColors = [Color.rgb(26, 133, 255), Color.rgb(148, 142, 142), Color.rgb(220, 50, 32)];
const diffDomain = [-100, 0, 100];

const byValueMinColor = getBarColorByValue(1, 100, 0, 1);
const byValueMaxColor = getBarColorByValue(100, 100, 0, 1);
export const byValueGradient = `linear-gradient(90deg, ${byValueMinColor} 0%, ${byValueMaxColor} 100%)`;
export const byPackageGradient = `linear-gradient(90deg, ${packageColors[0]} 0%, ${packageColors[2]} 30%, ${packageColors[6]} 50%, ${packageColors[7]} 70%, ${packageColors[8]} 100%)`;
export const diffDefaultGradient = `linear-gradient(90deg, ${diffDefaultColors[0]} 0%, ${diffDefaultColors[1]} 50%, ${diffDefaultColors[2]} 100%)`;
export const diffColorBlindGradient = `linear-gradient(90deg, ${diffColorBlindColors[0]} 0%, ${diffColorBlindColors[1]} 50%, ${diffColorBlindColors[2]} 100%)`;

export function getBarColorByValue(value: number, totalTicks: number, rangeMin: number, rangeMax: number): Color {
  const intensity = Math.min(1, value / totalTicks / (rangeMax - rangeMin));
  const h = 50 - 50 * intensity;
  const l = 65 + 7 * intensity;
  return Color.hsl(h, 100, l);
}

export function getBarColorByPackage(label: string, theme: GrafanaTheme2): Color {
  const packageName = getPackageName(label);
  const hash = murmurhash3_32_gc(packageName || '', 0);
  const colorIndex = hash % packageColors.length;
  const packageColor = packageColors[colorIndex].clone();
  return theme.isLight ? packageColor.brighten(15) : packageColor;
}

export function getBarColorByDiff(
  ticks: number,
  ticksRight: number,
  totalTicks: number,
  totalTicksRight: number,
  colorScheme: ColorSchemeDiff
): Color {
  const stops = colorScheme === ColorSchemeDiff.Default ? diffDefaultColors : diffColorBlindColors;

  const ticksLeft = ticks - ticksRight;
  const totalTicksLeft = totalTicks - totalTicksRight;

  if (totalTicksRight === 0 || totalTicksLeft === 0) {
    // Fallback to the neutral middle color as we probably have no data for one of the sides.
    return interpolate(stops, diffDomain, 0);
  }

  const percentageLeft = Math.round((10000 * ticksLeft) / totalTicksLeft) / 100;
  const percentageRight = Math.round((10000 * ticksRight) / totalTicksRight) / 100;
  const diff = ((percentageRight - percentageLeft) / percentageLeft) * 100;

  return interpolate(stops, diffDomain, diff);
}

// Different regexes to get the package name from the label, tried from most to least specific.
const matchers: Array<[string, RegExp]> = [
  ['phpspy', /^(?<packageName>([^/]*\/)*)(?<filename>.*\.php+)(?<line_info>.*)$/],
  ['pyspy', /^(?<packageName>([^/]*\/)*)(?<filename>.*\.py+)(?<line_info>.*)$/],
  ['rbspy', /^(?<packageName>([^/]*\/)*)(?<filename>.*\.rb+)(?<line_info>.*)$/],
  ['nodespy', /^(\.\/node_modules\/)?(?<packageName>[^/]*)(?<filename>.*\.?(jsx?|tsx?)?):(?<functionName>.*):(?<line_info>.*)$/],
  ['gospy', /^(?<packageName>.*?\/.*?\.|.*?\.|.+)(?<functionName>.*)$/],
  ['javaspy', /^(?<packageName>.+\/)(?<filename>.+\.)(?<functionName>.+)$/],
  ['dotnetspy', /^(?<packageName>.+)\.(.+)\.(.+)\(.*\)$/],
  ['tracing', /^(?<packageName>.+?):.*$/],
  ['pyroscope-rs', /^(?<packageName>[^::]+)/],
  ['ebpfspy', /^(?<packageName>.+)$/],
  ['unknown', /^(?<packageName>.+)$/],
];

function getPackageName(name: string): string | undefined {
  for (const [, matcher] of matchers) {
    const match = name.match(matcher);
    if (match) {
      return match.groups?.packageName || '';
    }
  }
  return undefined;
}
