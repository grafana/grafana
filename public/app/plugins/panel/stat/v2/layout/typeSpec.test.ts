import { DEFAULT_SIZE, getTypeSpec, LEGACY_SIZE, resolveLayout, resolveSize } from './typeSpec';

describe('typeSpec', () => {
  it('defaults new panels to medium and saved panels to small', () => {
    expect(DEFAULT_SIZE).toBe('medium');
    expect(LEGACY_SIZE).toBe('small');
  });

  it.each([
    ['small', 28, 400, 13, 12, 16],
    ['medium', 44, 200, 20, 12, 16],
    ['large', 56, 200, 24, 14, 22],
  ] as const)('%s matches the type table', (size, stat, weight, unit, label, lineHeight) => {
    expect(getTypeSpec(size)).toMatchObject({
      statFontSize: stat,
      statFontWeight: weight,
      unitFontSize: unit,
      labelFontSize: label,
      labelLineHeight: lineHeight,
    });
  });

  it('only ever uses Inter Tight weights 200 or 400', () => {
    for (const size of ['small', 'medium', 'large'] as const) {
      expect([200, 400]).toContain(getTypeSpec(size).statFontWeight);
    }
  });

  describe('resolveSize', () => {
    it('maps panels saved without a size to small', () => {
      expect(resolveSize(undefined)).toBe('small');
    });

    it('falls back to small for an unknown size', () => {
      expect(resolveSize('huge' as never)).toBe('small');
    });

    it('keeps a saved size', () => {
      expect(resolveSize('large')).toBe('large');
    });
  });

  describe('resolveLayout', () => {
    it('maps panels saved without a layout to wide', () => {
      expect(resolveLayout('medium', undefined)).toBe('wide');
    });

    it('allows tall on medium and large', () => {
      expect(resolveLayout('medium', 'tall')).toBe('tall');
      expect(resolveLayout('large', 'tall')).toBe('tall');
    });

    it('forces small to wide even if tall was saved', () => {
      expect(resolveLayout('small', 'tall')).toBe('wide');
    });
  });
});
