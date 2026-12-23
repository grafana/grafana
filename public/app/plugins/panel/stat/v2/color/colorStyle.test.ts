import { mapLegacyColorMode, resolveColorStyle } from './colorStyle';

describe('resolveColorStyle', () => {
  it('uses the saved style', () => {
    expect(resolveColorStyle({ colorStyle: 'solid', colorMode: 'value' as never })).toBe('solid');
  });

  it('maps a v1 color mode when no style is saved', () => {
    expect(resolveColorStyle({ colorMode: 'background_solid' as never })).toBe('solid');
  });

  it('defaults to the default background', () => {
    expect(resolveColorStyle({})).toBe('default');
    expect(mapLegacyColorMode('something-else')).toBe('default');
  });
});
