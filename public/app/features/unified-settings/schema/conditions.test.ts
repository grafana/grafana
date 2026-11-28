import { evaluateFragment, evaluateWhen, findUnsupportedKeyword } from './conditions';

const basic = { visible: { properties: { authMode: { const: 'basic' } }, required: ['authMode'] } };

describe('evaluateWhen', () => {
  it.each([
    ['no when', undefined, {}, true],
    ['when without visible', {}, {}, true],
    ['const matches', basic, { authMode: 'basic' }, true],
    ['const differs', basic, { authMode: 'none' }, false],
    ['required fails when the sibling is absent', basic, {}, false],
    ['required fails when the sibling is null', basic, { authMode: null }, false],
    [
      'properties alone are vacuous when the sibling is absent',
      { visible: { properties: { a: { const: 1 } } } },
      {},
      true,
    ],
    [
      'properties alone still fail on a different value',
      { visible: { properties: { a: { const: 1 } } } },
      { a: 2 },
      false,
    ],
    [
      'enum matches one of',
      { visible: { properties: { m: { enum: ['a', 'b'] } }, required: ['m'] } },
      { m: 'b' },
      true,
    ],
    ['enum matches none', { visible: { properties: { m: { enum: ['a', 'b'] } }, required: ['m'] } }, { m: 'c' }, false],
    [
      'const compares booleans strictly',
      { visible: { properties: { on: { const: true } }, required: ['on'] } },
      { on: 'true' },
      false,
    ],
    ['const on a boolean', { visible: { properties: { on: { const: true } }, required: ['on'] } }, { on: true }, true],
    ['not inverts', { visible: { not: { properties: { m: { const: 'x' } }, required: ['m'] } } }, { m: 'x' }, false],
    ['not inverts (absent)', { visible: { not: { properties: { m: { const: 'x' } }, required: ['m'] } } }, {}, true],
    [
      'anyOf passes when one branch does',
      { visible: { anyOf: [{ required: ['a'] }, { required: ['b'] }] } },
      { b: 1 },
      true,
    ],
    ['anyOf fails when none do', { visible: { anyOf: [{ required: ['a'] }, { required: ['b'] }] } }, { c: 1 }, false],
    [
      'allOf needs every branch',
      { visible: { allOf: [{ required: ['a'] }, { properties: { a: { const: 1 } } }] } },
      { a: 2 },
      false,
    ],
    [
      'nested properties reach into objects',
      {
        visible: {
          properties: { openAI: { properties: { on: { const: true } }, required: ['on'] } },
          required: ['openAI'],
        },
      },
      { openAI: { on: true } },
      true,
    ],
    ['type check', { visible: { properties: { n: { type: 'integer' } }, required: ['n'] } }, { n: 1.5 }, false],
  ])('%s', (_name, when, values, expected) => {
    expect(evaluateWhen(when, values)).toBe(expected);
  });
});

describe('evaluateFragment', () => {
  it('compares objects and arrays by value', () => {
    expect(evaluateFragment({ const: { a: [1] } }, { a: [1] })).toBe(true);
    expect(evaluateFragment({ const: { a: [1] } }, { a: [2] })).toBe(false);
  });
});

describe('findUnsupportedKeyword', () => {
  it('accepts the supported language', () => {
    expect(findUnsupportedKeyword(basic.visible)).toBeUndefined();
  });

  it('names the first keyword outside the language, also when nested', () => {
    expect(findUnsupportedKeyword({ properties: { a: { minLength: 3 } } })).toBe('properties.a.minLength');
    expect(findUnsupportedKeyword({ if: {} })).toBe('if');
    expect(findUnsupportedKeyword({ anyOf: [{ pattern: 'x' }] })).toBe('anyOf[0].pattern');
  });

  it('rejects malformed keywords', () => {
    expect(findUnsupportedKeyword({ required: 'a' })).toContain('required');
    expect(findUnsupportedKeyword('nope')).toContain('not an object');
  });
});
