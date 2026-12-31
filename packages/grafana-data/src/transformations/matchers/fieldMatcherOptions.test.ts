import { fieldMatchers } from '../matchers';

import { hasValidFieldMatcherOptions } from './fieldMatcherOptions';
import { FieldMatcherID } from './ids';

describe('hasValidFieldMatcherOptions', () => {
  it.each(fieldMatchers.list().map((info) => [info.id, info.defaultOptions]))(
    'accepts the default options of "%s", which a new override starts with',
    (id, defaultOptions) => {
      expect(hasValidFieldMatcherOptions(id, defaultOptions)).toBe(true);
    }
  );

  it.each([
    [FieldMatcherID.byName, { name: 'A' }],
    [FieldMatcherID.byName, undefined],
    [FieldMatcherID.byRegexp, { pattern: '.*' }],
    [FieldMatcherID.byType, ['number']],
    [FieldMatcherID.byFrameRefID, 1],
    [FieldMatcherID.byNames, undefined],
    [FieldMatcherID.byNames, null],
    [FieldMatcherID.byNames, { names: 'A' }],
    [FieldMatcherID.byTypes, ['number']],
    [FieldMatcherID.byRegexpOrNames, { names: 'A' }],
    [FieldMatcherID.byValue, {}],
  ])('rejects "%s" options %j', (id, options) => {
    expect(hasValidFieldMatcherOptions(id, options)).toBe(false);
  });

  it.each([
    [FieldMatcherID.byName, 'A'],
    [FieldMatcherID.byNames, { names: ['A'], mode: 'exclude', prefix: 'All except:', readOnly: true }],
    [FieldMatcherID.byNames, { names: null, mode: 'exclude' }],
    [FieldMatcherID.byFrameRefID, undefined],
    [FieldMatcherID.byFrameRefID, null],
    [FieldMatcherID.byRegexpOrNames, undefined],
    [FieldMatcherID.byRegexpOrNames, { pattern: null, names: ['A'] }],
    [FieldMatcherID.byRegexpOrNames, { pattern: 'A', names: null }],
    [FieldMatcherID.byValue, { reducer: 'max', op: 'gte', value: 1 }],
    [FieldMatcherID.numeric, {}],
  ])('accepts "%s" options %j', (id, options) => {
    expect(hasValidFieldMatcherOptions(id, options)).toBe(true);
  });

  it('leaves unknown matcher ids to the unknown-id handling', () => {
    expect(hasValidFieldMatcherOptions('byNamePattern', { name: 'A' })).toBe(true);
    expect(hasValidFieldMatcherOptions('toString', undefined)).toBe(true);
  });
});
