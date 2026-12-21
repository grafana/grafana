import { getStatScale, MAX_STAT_SCALE, MAX_SUPPORT_SCALE, scaleTypeSpec, type FitInput } from './fit';
import { getTypeSpec } from './typeSpec';

// A fixed-width font keeps the expected sizes easy to check by hand.
const measure = (text: string, fontSize: number) => text.length * fontSize * 0.6;

function scaleFor(overrides: Partial<FitInput>) {
  return getStatScale({
    size: 'medium',
    spec: getTypeSpec('medium'),
    text: '100',
    hasLabel: true,
    hasBadge: true,
    width: 300,
    height: 300,
    measure,
    ...overrides,
  });
}

describe('getStatScale', () => {
  it('keeps the type spec when the panel has no room to spare', () => {
    expect(scaleFor({ width: 80, height: 60 })).toEqual({ stat: 1, support: 1 });
  });

  it('grows the stat until it fills the panel width', () => {
    // '100' is 100.8px wide at 56px, so 300px fits it about 2.98 times.
    const scale = scaleFor({});

    expect(scale.stat).toBeCloseTo(300 / 100.8);
    expect(scale.support).toBe(MAX_SUPPORT_SCALE);
  });

  it('grows the stat until it fills the panel height', () => {
    // A 18px header and a 61.6px stat line fit 100px about 1.26 times.
    const scale = scaleFor({ height: 100 });

    expect(scale.stat).toBeCloseTo(100 / (18 + 61.6));
    expect(scale.support).toBeCloseTo(scale.stat);
  });

  it('caps the stat and the label and badge separately', () => {
    expect(scaleFor({ width: 2000, height: 2000 })).toEqual({ stat: MAX_STAT_SCALE, support: MAX_SUPPORT_SCALE });
  });

  it('counts the unit in the stat width', () => {
    expect(scaleFor({ unit: '%' }).stat).toBeLessThan(scaleFor({}).stat);
  });

  it('leaves half the height to a chart below the stat', () => {
    // 150px, with the header capped at 1.5 times: (150 - 27) / 61.6.
    expect(scaleFor({ chart: 'height' }).stat).toBeCloseTo(123 / 61.6);
  });

  it('leaves half the width to a chart beside the stat', () => {
    expect(scaleFor({ chart: 'width' }).stat).toBeCloseTo(150 / 100.8);
  });

  it('counts the large badge row below the stat', () => {
    const withBadge = scaleFor({ size: 'large', spec: getTypeSpec('large'), height: 120 });
    const withoutBadge = scaleFor({ size: 'large', spec: getTypeSpec('large'), height: 120, hasBadge: false });

    expect(withBadge.stat).toBeLessThan(withoutBadge.stat);
  });
});

describe('scaleTypeSpec', () => {
  it('returns the spec unchanged without a scale', () => {
    const spec = getTypeSpec('small');

    expect(scaleTypeSpec(spec, { stat: 1, support: 1 })).toBe(spec);
  });

  it('scales the stat and unit by the stat scale, and the label and badge by the support scale', () => {
    expect(scaleTypeSpec(getTypeSpec('medium'), { stat: 2, support: 1.5 })).toMatchObject({
      statFontSize: 112,
      unitFontSize: 48,
      labelFontSize: 18,
      labelLineHeight: 24,
      badgeHeight: 27,
    });
  });
});
