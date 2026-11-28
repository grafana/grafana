import type { SettingsSchemaSecureValue } from '@grafana/runtime/internal';

import { findUnsupportedKeyword, evaluateFragment, evaluateWhen } from './conditions';
import { buildPayload, buildInitialValues, valuesForPlugins } from './formState';
import { parseSettingsSchema } from './model';
import { getIn, setIn } from './paths';
import { schemaItem } from './testUtils';
import { validateSettings } from './validation';

function item(spec: Record<string, unknown>, secureValues?: SettingsSchemaSecureValue[]) {
  return schemaItem('p', spec, secureValues);
}

function deepNot(depth: number): Record<string, unknown> {
  let node: Record<string, unknown> = { required: ['a'] };
  for (let i = 0; i < depth; i++) {
    node = { not: node };
  }
  return node;
}

function deepObject(depth: number): Record<string, unknown> {
  let node: Record<string, unknown> = { type: 'string', title: 'leaf' };
  for (let i = 0; i < depth; i++) {
    node = { type: 'object', properties: { child: node } };
  }
  return node;
}

describe('hostile schemas', () => {
  it('keeps the other fields when one x-grafana-when is 9000 levels deep', () => {
    const model = parseSettingsSchema(
      item({
        properties: {
          fine: { type: 'string' },
          evil: { type: 'string', 'x-grafana-when': { visible: deepNot(9000) } },
          alsoFine: { type: 'string' },
        },
      })
    );
    expect(model.fields.map((f) => f.key)).toEqual(['fine', 'evil', 'alsoFine']);
    expect(model.fieldsByKey.evil.when).toBeUndefined();
    expect(model.issues).toContainEqual({ path: 'evil', message: expect.stringContaining('deeper than 32') });
  });

  it('keeps the siblings of a property nested 4900 levels deep and reports it', () => {
    const model = parseSettingsSchema(item({ properties: { fine: { type: 'string' }, deep: deepObject(4900) } }));
    expect(model.fields.map((f) => f.key)).toEqual(['fine']);
    expect(model.issues.some((i) => i.message.includes('deeper than 32'))).toBe(true);
  });

  it('accepts nesting up to the cap', () => {
    const model = parseSettingsSchema(item({ properties: { deep: deepObject(30) } }));
    expect(model.fields).toHaveLength(1);
  });

  it('skips a failing property and keeps the rest', () => {
    const hostile: Record<string, unknown> = { type: 'string' };
    Object.defineProperty(hostile, 'title', {
      enumerable: true,
      get() {
        throw new Error('getter exploded');
      },
    });
    const model = parseSettingsSchema(item({ properties: { bad: hostile, good: { type: 'string' } } }));
    expect(model.fields.map((f) => f.key)).toEqual(['good']);
    expect(model.issues).toContainEqual({ path: 'bad', message: expect.stringContaining('getter exploded') });
  });

  it('caps a schema at 500 fields and says so once', () => {
    const properties = Object.fromEntries(Array.from({ length: 5000 }, (_, i) => [`f${i}`, { type: 'string' }]));
    const model = parseSettingsSchema(item({ properties }));
    expect(model.fields).toHaveLength(500);
    expect(model.issues.filter((i) => i.message.includes('More than 500 fields'))).toHaveLength(1);
  });

  it('drops oversized defaults', () => {
    const big = Object.fromEntries(Array.from({ length: 201 }, (_, i) => [`k${i}`, 'v']));
    const model = parseSettingsSchema(
      item({
        properties: {
          headers: { type: 'object', additionalProperties: { type: 'string' }, default: big },
          ok: { type: 'object', additionalProperties: { type: 'string' }, default: { a: 'b' } },
          list: { type: 'array', items: { type: 'string' }, default: Array.from({ length: 201 }, () => 'x') },
        },
      })
    );
    expect(model.fieldsByKey.headers.default).toBeUndefined();
    expect(model.fieldsByKey.list.default).toBeUndefined();
    expect(model.fieldsByKey.ok.default).toEqual({ a: 'b' });
  });

  it('shortens very long titles and descriptions and says so', () => {
    const model = parseSettingsSchema(
      item({
        'x-grafana-sections': [{ id: 's', title: 'S'.repeat(500), description: 'd'.repeat(5000) }],
        properties: {
          a: { type: 'string', title: 'T'.repeat(300), description: 'D'.repeat(3000), 'x-grafana-section': 's' },
        },
      })
    );
    expect(model.fieldsByKey.a.title).toHaveLength(200);
    expect(model.fieldsByKey.a.description).toHaveLength(2000);
    expect(model.sections[0].title).toHaveLength(200);
    expect(model.sections[0].description).toHaveLength(2000);
    expect(model.issues.filter((i) => i.message.includes('shortened')).length).toBeGreaterThanOrEqual(4);
  });

  it('rejects action paths with a semicolon or more than 512 characters', () => {
    const withPath = (path: string) =>
      parseSettingsSchema(
        item({
          properties: {
            a: {
              type: 'string',
              'x-grafana-action': { id: 'x', label: 'X', kind: 'test', request: { method: 'GET', path } },
            },
          },
        })
      ).fieldsByKey.a.action;
    expect(withPath('/health;jsessionid=1')).toBeUndefined();
    expect(withPath(`/${'a'.repeat(512)}`)).toBeUndefined();
    expect(withPath(`/${'a'.repeat(511)}`)).toBeDefined();
  });
});

describe('conditions on hostile fragments', () => {
  it('treats fragments nested beyond the cap as unsupported, and never evaluates them as true', () => {
    expect(findUnsupportedKeyword(deepNot(9000))).toContain('deeper than 32');
    // The parser never lets such a fragment through; evaluating one anyway must not exhaust the stack
    expect(() => evaluateFragment(deepNot(9000), {})).not.toThrow();
    expect(() => evaluateWhen({ visible: deepNot(9000) }, {})).not.toThrow();
  });

  it('does not satisfy required or properties with inherited names', () => {
    expect(evaluateFragment({ required: ['constructor'] }, {})).toBe(false);
    expect(evaluateFragment({ required: ['__proto__'] }, {})).toBe(false);
    expect(evaluateFragment({ required: ['toString'] }, {})).toBe(false);
    expect(evaluateFragment({ properties: { constructor: { const: 1 } } }, {})).toBe(true);
    expect(evaluateFragment({ required: ['__proto__'] }, JSON.parse('{"__proto__": 1}'))).toBe(true);
  });
});

describe('validation of hostile patterns', () => {
  const model = parseSettingsSchema(
    item({
      properties: {
        evil: { type: 'string', pattern: '^(a+)+$' },
        plain: { type: 'string', pattern: '^[a-z]+$' },
      },
    })
  );

  it('leaves patterns with groups to the server', () => {
    const started = Date.now();
    expect(validateSettings(model, { evil: `${'a'.repeat(40)}!` }, {})).toEqual({});
    expect(Date.now() - started).toBeLessThan(500);
  });

  it('still checks group-free patterns up to 1024 characters', () => {
    expect(validateSettings(model, { plain: 'ABC' }, {})).toEqual({ plain: 'Does not match the expected format' });
    expect(validateSettings(model, { plain: `${'a'.repeat(1025)}1` }, {})).toEqual({});
  });
});

describe('property names that are also object prototype members', () => {
  const names = ['__proto__', 'constructor', 'toString', 'hasOwnProperty'];

  it('are ordinary keys in the model', () => {
    const properties = JSON.parse(JSON.stringify(Object.fromEntries(names.map((n) => [n, { type: 'string' }]))));
    Object.defineProperty(properties, '__proto__', { value: { type: 'string' }, enumerable: true });
    const model = parseSettingsSchema(item({ properties }));
    expect(model.fields.map((f) => f.key).sort()).toEqual([...names].sort());
    for (const name of names) {
      expect(Object.hasOwn(model.fieldsByKey, name)).toBe(true);
    }
    expect(Object.getPrototypeOf(model.fieldsByKey)).toBeNull();
    expect(({} as Record<string, unknown>).type).toBeUndefined();
  });

  it('can be set and read without touching prototypes', () => {
    const values = setIn({}, ['__proto__'], 'x');
    expect(Object.hasOwn(values, '__proto__')).toBe(true);
    expect(getIn(values, ['__proto__'])).toBe('x');
    expect(Object.getPrototypeOf(values)).toBe(Object.prototype);
    expect(getIn({}, ['constructor'])).toBeUndefined();
    const nested = setIn({}, ['__proto__', 'polluted'], 'yes');
    expect(({} as Record<string, unknown>).polluted).toBeUndefined();
    expect(getIn(nested, ['__proto__', 'polluted'])).toBe('yes');
  });

  it('are saved with their value and pollute nothing', () => {
    const properties = JSON.parse('{"constructor":{"type":"string"}}');
    Object.defineProperty(properties, '__proto__', { value: { type: 'string' }, enumerable: true });
    const model = parseSettingsSchema(item({ properties }));
    const stored = JSON.parse('{"__proto__":"stored","constructor":"kept"}');
    const values = buildInitialValues(model, stored);
    expect(getIn(values, ['__proto__'])).toBe('stored');

    const edited = setIn(values, ['__proto__'], 'edited');
    const payload = buildPayload(
      model,
      { jsonData: stored, secureJsonFields: {}, annotations: {} },
      edited,
      {},
      () => true
    );
    expect(Object.hasOwn(payload.jsonData, '__proto__')).toBe(true);
    expect(getIn(payload.jsonData, ['__proto__'])).toBe('edited');
    expect(getIn(payload.jsonData, ['constructor'])).toBe('kept');
    expect(JSON.parse(JSON.stringify(payload.jsonData))).toEqual(
      JSON.parse('{"__proto__":"edited","constructor":"kept"}')
    );
    expect(Object.getPrototypeOf(payload.jsonData)).toBe(Object.prototype);
    expect(({} as Record<string, unknown>).edited).toBeUndefined();
    expect(Object.prototype).not.toHaveProperty('edited');
  });

  it('reach plugin components as own keys of a frozen copy, without secrets', () => {
    const model = parseSettingsSchema(
      item({ properties: { apiKey: { type: 'string', writeOnly: true }, nested: { type: 'string' } } }, [
        { key: 'apiKey' },
      ])
    );
    const values = JSON.parse('{"__proto__":{"polluted":"yes"},"apiKey":"stray","nested":{"a":[1]}}');
    const seen = valuesForPlugins(model, values);
    expect(Object.hasOwn(seen, '__proto__')).toBe(true);
    expect(Object.getPrototypeOf(seen)).toBe(Object.prototype);
    expect(seen).not.toHaveProperty('apiKey');
    expect(Object.isFrozen(seen)).toBe(true);
    expect(Object.isFrozen(getIn(seen, ['nested', 'a']))).toBe(true);
    expect(() => Object.assign(seen, { apiKey: 'x' })).toThrow();
    expect(getIn(seen, ['nested', 'a'])).not.toBe(values.nested.a);
    expect(({} as Record<string, unknown>).polluted).toBeUndefined();
  });
});
