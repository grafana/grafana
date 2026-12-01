import { getComparisonContent, getDirection, resolveComparison } from './comparison';

const labels = { up: 'Up', down: 'Down', flat: 'No change', basis: (d: string) => `vs previous ${d}` };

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
  const input = { percentChange: 6.4, absoluteText: '291 K', previousText: '4.53 M', durationText: '7d' };

  it('shows an unsigned percent by default', () => {
    const content = getComparisonContent(input, 'percent', labels);

    expect(content.badgeText).toBe('6.4%');
    expect(content.direction).toBe('up');
    expect(content.basisText).toBe('vs previous 7d');
  });

  it('shows the signed absolute change', () => {
    expect(getComparisonContent(input, 'absolute', labels).badgeText).toBe('+291 K');
    expect(getComparisonContent({ ...input, percentChange: -6.4 }, 'absolute', labels).badgeText).toBe('-291 K');
  });

  it('shows both values together', () => {
    expect(getComparisonContent(input, 'both', labels).badgeText).toBe('+291 K (6.4%)');
  });

  it('falls back to percent when there is no absolute change', () => {
    const content = getComparisonContent({ percentChange: 6.4 }, 'absolute', labels);

    expect(content.badgeText).toBe('6.4%');
  });

  it('builds the tooltip from the change and the previous period', () => {
    expect(getComparisonContent(input, 'percent', labels).tooltipLines).toEqual([
      'Up 291 K (6.4%)',
      'vs previous 7d (4.53 M)',
    ]);
  });

  it('omits the basis when the period is unknown', () => {
    const content = getComparisonContent({ percentChange: -2 }, 'percent', labels);

    expect(content.basisText).toBeUndefined();
    expect(content.tooltipLines).toEqual(['Down 2%']);
  });
});
