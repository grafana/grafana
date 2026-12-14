import { getComparisonContent, getDirection, resolveComparison } from './comparison';

const labels = {
  up: 'Up',
  down: 'Down',
  flat: 'No change',
  basis: (d: string) => `over ${d}`,
  start: (v: string) => `Starting value: ${v}`,
};

describe('resolveComparison', () => {
  it('is off for panels saved without any comparison option', () => {
    expect(resolveComparison({} as never, 'medium')).toEqual({ form: 'off', value: 'percent' });
  });

  it('maps the v1 showPercentChange option to the full form', () => {
    expect(resolveComparison({ showPercentChange: true } as never, 'large').form).toBe('full');
  });

  it('lets an explicit comparison win over the v1 option', () => {
    expect(resolveComparison({ showPercentChange: true, comparison: 'off' } as never, 'large').form).toBe('off');
  });

  it('uses the short form on small even when full is saved', () => {
    expect(resolveComparison({ comparison: 'full' } as never, 'small').form).toBe('short');
  });

  it('keeps the saved comparison value', () => {
    expect(resolveComparison({ comparison: 'short', comparisonValue: 'both' } as never, 'small').value).toBe('both');
  });
});

describe('getDirection', () => {
  it.each([
    [6.4, 'up'],
    [-6.4, 'down'],
    [0, 'flat'],
  ] as const)('%s is %s', (change, direction) => {
    expect(getDirection(change)).toBe(direction);
  });
});

describe('getComparisonContent', () => {
  const input = {
    percentChange: 6.4,
    absoluteChange: 291,
    absoluteText: '291 K',
    startText: '4.53 M',
    durationText: '7d',
  };

  it('shows an unsigned percent by default', () => {
    const content = getComparisonContent(input, 'percent', labels);

    expect(content.badgeText).toBe('6.4%');
    expect(content.direction).toBe('up');
    expect(content.basisText).toBe('over 7d');
  });

  it('shows the signed absolute change', () => {
    expect(getComparisonContent(input, 'absolute', labels).badgeText).toBe('+291 K');
    expect(
      getComparisonContent({ ...input, percentChange: -6.4, absoluteChange: -291 }, 'absolute', labels).badgeText
    ).toBe('-291 K');
  });

  it('shows no sign when nothing changes', () => {
    const flat = { percentChange: 0, absoluteChange: 0, absoluteText: '0' };

    expect(getComparisonContent(flat, 'absolute', labels).badgeText).toBe('0');
    expect(getComparisonContent(flat, 'both', labels).badgeText).toBe('0 (0%)');
  });

  it('says there is no change when the percent is unavailable and the absolute change is zero', () => {
    const zeroToZero = { absoluteChange: 0, absoluteText: '0' };

    const absolute = getComparisonContent(zeroToZero, 'absolute', labels);
    expect(absolute.direction).toBe('flat');
    expect(absolute.badgeText).toBe('0');
    expect(absolute.tooltipLines[0]).toBe('No change 0');
    expect(getComparisonContent(zeroToZero, 'percent', labels).badgeText).toBe('0');
    expect(getComparisonContent(zeroToZero, 'both', labels).badgeText).toBe('0');
  });

  it('shows both values together', () => {
    expect(getComparisonContent(input, 'both', labels).badgeText).toBe('+291 K (6.4%)');
  });

  it('falls back to percent when there is no absolute change', () => {
    const content = getComparisonContent({ percentChange: 6.4 }, 'absolute', labels);

    expect(content.badgeText).toBe('6.4%');
  });

  it('describes the change over the range and the value it starts from in the tooltip', () => {
    expect(getComparisonContent(input, 'percent', labels).tooltipLines).toEqual([
      'Up 291 K (6.4%)',
      'over 7d',
      'Starting value: 4.53 M',
    ]);
  });

  // The percent change of a negative start has the opposite sign of the difference.
  it.each([
    ['-10 to -20', -10, 100, 'down', '-10', '-10 (100%)'],
    ['-20 to -10', 10, -50, 'up', '+10', '+10 (50%)'],
  ] as const)(
    'signs the absolute change by the difference for %s',
    (_name, change, percent, direction, absolute, both) => {
      const negative = { percentChange: percent, absoluteChange: change, absoluteText: '10' };

      expect(getComparisonContent(negative, 'absolute', labels)).toMatchObject({ direction, badgeText: absolute });
      expect(getComparisonContent(negative, 'both', labels).badgeText).toBe(both);
      expect(getComparisonContent(negative, 'percent', labels).direction).toBe(direction);
    }
  );

  it('shows the absolute change when the percent is undefined, as for a start from zero', () => {
    const fromZero = { absoluteChange: 10, absoluteText: '10', startText: '0' };

    expect(getComparisonContent(fromZero, 'percent', labels)).toMatchObject({ direction: 'up', badgeText: '+10' });
    expect(getComparisonContent(fromZero, 'both', labels).badgeText).toBe('+10');
    expect(getComparisonContent(fromZero, 'percent', labels).tooltipLines[0]).toBe('Up 10');
  });

  it('omits the basis when the period is unknown', () => {
    const content = getComparisonContent({ percentChange: -2 }, 'percent', labels);

    expect(content.basisText).toBeUndefined();
    expect(content.tooltipLines).toEqual(['Down 2%']);
  });
});
