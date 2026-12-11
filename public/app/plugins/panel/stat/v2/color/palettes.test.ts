import { createTheme } from '@grafana/data';

import { DARK_TEXT, getColorFamily, resolveMappedColor } from './palettes';

const dark = createTheme({ colors: { mode: 'dark' } });
const light = createTheme({ colors: { mode: 'light' } });

describe('resolveMappedColor', () => {
  it('keeps the theme color for the standard palette', () => {
    expect(resolveMappedColor('green', dark, 'standard')).toBe('#73BF69');
    expect(resolveMappedColor('green', light, 'standard')).toBe('#56A64B');
  });

  it.each([
    ['red', '#FF645A'],
    ['green', '#58DB89'],
    ['orange', '#EE9941'],
  ])('maps %s to the picked Categorical Next color in both themes', (name, hex) => {
    expect(resolveMappedColor(name, dark, 'categoricalNext')).toBe(hex);
    expect(resolveMappedColor(name, light, 'categoricalNext')).toBe(hex);
  });

  it('maps shades and hex values of those hues too', () => {
    expect(resolveMappedColor('semi-dark-red', dark, 'categoricalNext')).toBe('#FF645A');
    expect(resolveMappedColor('#73BF69', dark, 'categoricalNext')).toBe('#58DB89');
  });

  it('uses the darker shades for text on a light background', () => {
    const options = { forTextOnBackground: true };

    expect(resolveMappedColor('red', light, 'categoricalNext', options)).toBe('#BF4B44');
    expect(resolveMappedColor('green', light, 'categoricalNext', options)).toBe('#358352');
    expect(resolveMappedColor('orange', light, 'categoricalNext', options)).toBe('#9B632A');
    // The darker shades are only for light backgrounds.
    expect(resolveMappedColor('red', dark, 'categoricalNext', options)).toBe('#FF645A');
  });

  it('leaves other hues alone', () => {
    expect(resolveMappedColor('blue', dark, 'categoricalNext')).toBe(dark.visualization.getColorByName('blue'));
  });

  it('knows the family of a color', () => {
    expect(getColorFamily('light-orange', dark)).toBe('orange');
    expect(getColorFamily('#FF9830', dark)).toBe('orange');
    expect(getColorFamily('#123456', dark)).toBeUndefined();
  });

  it('uses the darkest palette color after black for dark text', () => {
    expect(DARK_TEXT).toBe('#040608');
  });
});
