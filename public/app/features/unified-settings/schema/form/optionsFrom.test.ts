import { parseSettingsSchema, type SettingsOptionsFrom } from '../model';
import { schemaItem } from '../testUtils';

import { MAX_REMOTE_OPTIONS, optionsQuery, optionsUrl, parseRemoteOptions } from './optionsFrom';

const BASE = '/api/plugins/my-app/resources';

function source(over: Partial<SettingsOptionsFrom> = {}): SettingsOptionsFrom {
  return { path: '/clusters', params: [], valueKey: 'value', labelKey: 'label', valueType: 'string', ...over };
}

describe('optionsQuery', () => {
  const params = [
    { name: 'region', key: 'region' },
    { name: 'tier', key: 'tier' },
  ];

  it('encodes the current values of the settings the list depends on', () => {
    expect(optionsQuery(source({ params }), { region: 'eu west&x=1', tier: 2, other: 'x' })).toBe(
      'region=eu+west%26x%3D1&tier=2'
    );
    expect(optionsQuery(source(), { region: 'eu' })).toBe('');
    expect(optionsQuery(source({ params: [{ name: 'on', key: 'flag' }] }), { flag: false })).toBe('on=false');
  });

  it('is undefined while one of them is empty or not a plain value', () => {
    for (const values of [{ region: 'eu' }, { region: 'eu', tier: '' }, { region: 'eu', tier: ['a'] }, {}]) {
      expect(optionsQuery(source({ params }), values)).toBeUndefined();
    }
  });

  it('reads own keys only', () => {
    expect(optionsQuery(source({ params: [{ name: 'c', key: 'constructor' }] }), {})).toBeUndefined();
  });
});

describe('optionsUrl', () => {
  it('appends the query to the resource path', () => {
    expect(optionsUrl(BASE, source(), 'region=eu')).toBe(`${BASE}/clusters?region=eu`);
    expect(optionsUrl(BASE, source(), '')).toBe(`${BASE}/clusters`);
  });

  it('refuses a path outside the plugin resources, even if the model was bypassed', () => {
    for (const path of ['/../../users', '/%2e%2e/admin', '//evil.example.com/x', 'clusters', '/a?b=1']) {
      expect(() => optionsUrl(BASE, source({ path }), '')).toThrow('outside the plugin resources');
    }
  });

  it('is never parsed from an unsafe schema path', () => {
    const model = parseSettingsSchema(
      schemaItem('p', { properties: { c: { type: 'string', 'x-grafana-options-from': { path: '/../x' } } } })
    );
    expect(model.fieldsByKey.c.optionsFrom).toBeUndefined();
    expect(model.fieldsByKey.c.kind).toBe('text');
  });
});

describe('parseRemoteOptions', () => {
  it('reads strings, numbers and objects, plain or under items', () => {
    expect(parseRemoteOptions(source(), ['a', 'b']).options).toEqual([
      { value: 'a', label: 'a', description: undefined },
      { value: 'b', label: 'b', description: undefined },
    ]);
    const objects = source({ valueKey: 'id', labelKey: 'name', descriptionKey: 'desc' });
    expect(
      parseRemoteOptions(objects, { items: [{ id: 'c1', name: 'Cluster 1', desc: 'First' }, { id: 'c2' }] })
    ).toEqual({
      options: [
        { value: 'c1', label: 'Cluster 1', description: 'First' },
        { value: 'c2', label: 'c2', description: undefined },
      ],
      truncated: false,
    });
  });

  it('drops items whose value does not fit the field type, and repeated values', () => {
    expect(parseRemoteOptions(source(), ['a', 1, null, 'a', { value: 'b' }]).options.map((o) => o.value)).toEqual([
      'a',
      'b',
    ]);
    expect(
      parseRemoteOptions(source({ valueType: 'integer' }), [1, 1.5, '2', Number.NaN, 3]).options.map((o) => o.value)
    ).toEqual([1, 3]);
    expect(parseRemoteOptions(source({ valueType: 'number' }), [1.5, Infinity]).options.map((o) => o.value)).toEqual([
      1.5,
    ]);
  });

  it('reads own keys of an item only', () => {
    expect(parseRemoteOptions(source({ valueKey: 'constructor' }), [{}]).options).toEqual([]);
  });

  it(`uses at most ${MAX_REMOTE_OPTIONS} items and says so`, () => {
    const items = Array.from({ length: MAX_REMOTE_OPTIONS + 5 }, (_, i) => `v${i}`);
    const parsed = parseRemoteOptions(source(), items);
    expect(parsed.options).toHaveLength(MAX_REMOTE_OPTIONS);
    expect(parsed.truncated).toBe(true);
    expect(parseRemoteOptions(source(), items.slice(0, MAX_REMOTE_OPTIONS)).truncated).toBe(false);
  });

  it('cuts long labels', () => {
    const [option] = parseRemoteOptions(source(), [{ value: 'a', label: 'x'.repeat(500) }]).options;
    expect(option.label).toHaveLength(200);
  });

  it('throws on anything that is not a list', () => {
    for (const data of [{ clusters: [] }, 'a', null, { items: 'a' }]) {
      expect(() => parseRemoteOptions(source(), data)).toThrow('not answer with a list');
    }
  });
});
