import flatten from 'app/core/utils/flatten';

describe('flatten', () => {
  it('should return flatten object', () => {
    const flattened = flatten({
      level1: 'level1-value',
      deeper: {
        level2: 'level2-value',
        deeper: {
          level3: 'level3-value',
        },
      },
    });

    expect(flattened['level1']).toBe('level1-value');
    expect(flattened['deeper.level2']).toBe('level2-value');
    expect(flattened['deeper.deeper.level3']).toBe('level3-value');
  });

  it('should apply maxDepth to every sibling branch', () => {
    const flattened = flatten(
      {
        a: { b: { c: 1 } },
        d: { e: { f: 1 } },
        g: 'value',
      },
      { maxDepth: 2 }
    );

    expect(flattened).toEqual({
      'a.b': { c: 1 },
      'd.e': { f: 1 },
      g: 'value',
    });
  });

  it('should not flatten nested objects when maxDepth is 1', () => {
    const flattened = flatten({ a: { b: 1 }, c: { d: 2 } }, { maxDepth: 1 });

    expect(flattened).toEqual({ a: { b: 1 }, c: { d: 2 } });
  });
});
