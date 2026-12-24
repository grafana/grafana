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

  it('stops growing the label and badge when they would not fit the width beside each other', () => {
    // A 201.6px label, the 8px gap and a 56.2px badge fit 300px about 1.13 times.
    const scale = scaleFor({ label: 'A very long label for a stat', badgeText: '+100' });

    expect(scale.support).toBeCloseTo(300 / (201.6 + 8 + 56.2));
    expect(scale.stat).toBeCloseTo(300 / 100.8);
  });

  it('gives the stat the height a width-limited label and badge do not take', () => {
    // The label and badge stop at about 1.13 times, so the 18px header takes less of the 100px than the stat.
    const support = 300 / (201.6 + 8 + 56.2);
    const scale = scaleFor({ height: 100, label: 'A very long label for a stat', badgeText: '+100' });

    expect(scale.support).toBeCloseTo(support);
    expect(scale.stat).toBeCloseTo((100 - 18 * support) / 61.6);
    expect(scale.stat).toBeGreaterThan(scaleFor({ height: 100 }).stat);
  });

  it('counts the basis text beside the badge', () => {
    const withoutBasis = scaleFor({ width: 200, label: 'Requests', badgeText: '+100' });
    const withBasis = scaleFor({ width: 200, label: 'Requests', badgeText: '+100', basisText: 'vs. last 6 hours' });

    expect(withBasis.support).toBeLessThan(withoutBasis.support);
  });

  it('never shrinks the label and badge below the type spec', () => {
    expect(scaleFor({ label: 'A label much longer than the panel is wide, by far', badgeText: '+100' }).support).toBe(
      1
    );
  });

  it('measures the label and badge on separate rows on large', () => {
    const large = {
      size: 'large' as const,
      spec: getTypeSpec('large'),
      label: 'Requests per second',
      badgeText: '+100',
    };

    expect(scaleFor({ ...large, width: 240 }).support).toBe(MAX_SUPPORT_SCALE);
    expect(scaleFor({ ...large, size: 'medium', spec: getTypeSpec('medium'), width: 240 }).support).toBeLessThan(
      MAX_SUPPORT_SCALE
    );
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
