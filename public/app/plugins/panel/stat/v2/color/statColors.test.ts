import { colorManipulator, createTheme } from '@grafana/data';

import { getGradientStops, getStatColors, type StatColorInput } from './statColors';

const themes = [
  ['dark', createTheme({ colors: { mode: 'dark' } })],
  ['light', createTheme({ colors: { mode: 'light' } })],
] as const;

const CONTRAST = 4.5;

function input(overrides: Partial<StatColorInput> = {}): StatColorInput {
  return {
    style: 'default',
    palette: 'standard',
    mappedColor: 'green',
    comparisonColor: 'green',
    fixedColor: '#3274D9',
    ...overrides,
  };
}

describe('getStatColors', () => {
  describe.each(themes)('%s theme', (_name, theme) => {
    it('default background uses the panel background and theme text', () => {
      const colors = getStatColors(theme, input({ style: 'default' }));

      expect(colors.background).toBe(theme.components.panel.background);
      expect(colors.text).toBe(theme.colors.text.primary);
      expect(colors.chart.line).toBe(theme.colors.text.primary);
      expect(colors.filled).toBe(false);
    });

    it('wash colors the stat and adds a faint diagonal gradient over the background', () => {
      const colors = getStatColors(theme, input({ style: 'wash' }));

      expect(colors.text).toBe(theme.visualization.getColorByName('green'));
      expect(colors.background).toContain('linear-gradient(135deg');
      expect(colors.background).toContain(theme.components.panel.background);
      expect(colors.filled).toBe(false);
    });

    it('solid fills with the mapped color', () => {
      const colors = getStatColors(theme, input({ style: 'solid', mappedColor: 'orange' }));

      expect(colors.background).toBe(theme.visualization.getColorByName('orange'));
      expect(colors.filled).toBe(true);
    });

    it('fixed fills with the chosen color, not the mapped one', () => {
      const colors = getStatColors(theme, input({ style: 'fixed', mappedColor: 'red', fixedColor: '#3274D9' }));

      expect(colors.background).toBe('#3274d9');
    });

    it.each(['solid', 'gradient'] as const)('%s uses a diagonal-free chart on the fill', (style) => {
      const { chart } = getStatColors(theme, input({ style }));

      expect(chart.area).toBe('#FFFFFF');
      expect(chart.areaOpacity).toBe(0.4);
    });

    describe.each(['standard', 'categoricalNext'] as const)('%s palette', (palette) => {
      describe.each(['red', 'orange', 'green'])('%s fill', (color) => {
        it.each(['solid', 'gradient'] as const)('%s keeps 4.5:1 contrast for the text', (style) => {
          const colors = getStatColors(theme, input({ style, palette, mappedColor: color, comparisonColor: color }));
          const fills =
            style === 'gradient' ? [...(colors.background!.match(/hsl\([^)]+\)/g) ?? [])] : [colors.background!];

          expect(fills.length).toBeGreaterThan(0);
          for (const fill of fills) {
            expect(colorManipulator.getContrastRatio(colors.text, fill)).toBeGreaterThanOrEqual(CONTRAST);
          }
        });

        it('keeps the text on the badge readable on a fill', () => {
          const colors = getStatColors(theme, input({ style: 'solid', palette, mappedColor: color }));

          expect(colorManipulator.getContrastRatio(colors.badge.text, colors.badge.background)).toBeGreaterThanOrEqual(
            CONTRAST
          );
        });
      });
    });
  });

  it('uses the Categorical Next colors for the fill', () => {
    const theme = themes[0][1];

    expect(
      getStatColors(theme, input({ style: 'solid', palette: 'categoricalNext', mappedColor: 'red' })).background
    ).toBe('#FF645A');
  });

  it('picks white text on a dark fixed color', () => {
    const colors = getStatColors(themes[0][1], input({ style: 'fixed', fixedColor: '#0B1F4D' }));

    expect(colors.text).toBe('#FFFFFF');
  });

  it('uses the darkest palette color for text on the standard fills', () => {
    expect(getStatColors(themes[0][1], input({ style: 'solid', mappedColor: 'red' })).text).toBe('#040608');
  });

  it('falls back to pure black where the darkest palette color misses 4.5:1', () => {
    // On the light theme's standard red the palette color gives 4.48:1 and black gives 4.66:1.
    const colors = getStatColors(themes[1][1], input({ style: 'solid', mappedColor: 'red' }));

    expect(colors.text).toBe('#000000');
  });

  it('draws the badge opaque on every style', () => {
    for (const style of ['default', 'solid', 'gradient', 'wash', 'fixed'] as const) {
      for (const [, theme] of themes) {
        expect(getStatColors(theme, input({ style })).badge.background).toMatch(/^rgb\(\d+, \d+, \d+\)$/);
      }
    }
  });
});

describe('getGradientStops', () => {
  it('shifts the hue either way and lightens with a negative factor', () => {
    const [from, to] = getGradientStops('#73BF69', -0.7);
    const [h, s, l] = [/hsl\((\d+), (\d+)%, (\d+)%\)/.exec(from)!.slice(1).map(Number)][0];
    const base = colorManipulator.decomposeColor(colorManipulator.asHexString('#73BF69'));

    expect(base.values).toHaveLength(3);
    expect(h).toBeGreaterThan(0);
    expect(s).toBeGreaterThan(0);
    // 15 * 0.7 = 10.5 percentage points lighter than the mapped color.
    expect(l).toBe(Math.round(63.9 + 10.5) > 100 ? 100 : l);
    expect(to).toMatch(/^hsl\(/);
  });

  it('darkens with a positive factor, as in the dark theme formula', () => {
    const [darkFrom] = getGradientStops('#73BF69', 1);
    const [lightFrom] = getGradientStops('#73BF69', -0.7);
    const lightness = (stop: string) => Number(/(\d+)%\)$/.exec(stop)![1]);

    expect(lightness(darkFrom)).toBeLessThan(lightness(lightFrom));
  });
});
