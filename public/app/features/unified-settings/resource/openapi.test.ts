import { parseSettingsJsonSchema } from '../schema';
import { type SettingsResourceRef } from '../types';

// Recorded from the server's OpenAPI v3 for preferences.grafana.app/v1 (the snapshot kept under
// pkg/tests/apis/openapi_snapshots), trimmed to the object path and the schemas the kind uses
import preferencesOpenApi from './fixtures/preferences.grafana.app-v1.openapi.json';
import { findKindSchema, openApiUrl } from './openapi';

const PREFERENCES: SettingsResourceRef = {
  group: 'preferences.grafana.app',
  version: 'v1',
  resource: 'preferences',
  name: 'namespace',
  namespaced: true,
};

const KIND = 'com.example.v1.Widget';

function docWith(schemas: Record<string, unknown>, paths: Record<string, unknown> = {}) {
  return { openapi: '3.0.0', paths, components: { schemas } };
}

function widget(spec: unknown) {
  return {
    [KIND]: {
      type: 'object',
      properties: { spec },
      'x-kubernetes-group-version-kind': [{ group: 'example.grafana.app', version: 'v1', kind: 'Widget' }],
    },
  };
}

const WIDGETS: SettingsResourceRef = { group: 'example.grafana.app', version: 'v1', resource: 'widgets', name: 'w' };

describe('openApiUrl', () => {
  it('points at the group version document', () => {
    expect(openApiUrl(PREFERENCES)).toBe('/openapi/v3/apis/preferences.grafana.app/v1');
  });
});

describe('findKindSchema with the recorded preferences document', () => {
  const kind = findKindSchema(preferencesOpenApi, PREFERENCES)!;

  it('finds the kind through the object path and keeps its group version kind', () => {
    expect(kind.gvk).toEqual({ group: 'preferences.grafana.app', version: 'v1', kind: 'Preferences' });
  });

  it('inlines the spec, folding the allOf wrappers around every $ref', () => {
    const properties = kind.spec!.properties as Record<string, Record<string, unknown>>;
    expect(Object.keys(properties).sort()).toEqual([
      'homeDashboardUID',
      'homeURL',
      'language',
      'navbar',
      'queryHistory',
      'theme',
      'timezone',
      'weekStart',
    ]);
    expect(properties.navbar).toEqual({
      description: 'Navigation preferences',
      type: 'object',
      required: ['bookmarkUrls'],
      properties: { bookmarkUrls: { type: 'array', items: { type: 'string' } } },
    });
    expect(JSON.stringify(kind.spec)).not.toContain('$ref');
    expect(kind.issues).toEqual([]);
  });

  it('feeds the form parser, spec only', () => {
    const model = parseSettingsJsonSchema('preferences.grafana.app/preferences', { spec: kind.spec! });
    // Nested objects flatten after the top-level fields
    expect(model.fields.map((field) => [field.key, field.kind])).toEqual([
      ['homeDashboardUID', 'text'],
      ['homeURL', 'text'],
      ['language', 'text'],
      ['theme', 'text'],
      ['timezone', 'text'],
      ['weekStart', 'text'],
      ['navbar.bookmarkUrls', 'multi-select'],
      ['queryHistory.homeTab', 'text'],
    ]);
    expect(model.fieldsByKey.theme.description).toBe('user interface theme');
    // Required inside an optional object: only once something in it is set
    expect(model.fieldsByKey['navbar.bookmarkUrls']).toMatchObject({ required: true, optionalAncestor: 'navbar' });
    expect(model.issues).toEqual([]);
  });

  it('falls back to the group version kind extension without the path', () => {
    const { paths: _paths, ...withoutPaths } = preferencesOpenApi;
    expect(findKindSchema(withoutPaths, PREFERENCES)?.gvk.kind).toBe('Preferences');
  });

  it('answers undefined for a resource the document does not describe', () => {
    expect(findKindSchema(preferencesOpenApi, { ...PREFERENCES, resource: 'dashboards' })).toBeUndefined();
    expect(findKindSchema({ ...preferencesOpenApi, paths: {} }, { ...PREFERENCES, version: 'v2' })).toBeUndefined();
  });
});

describe('findKindSchema on hostile documents', () => {
  it('never throws on garbage', () => {
    for (const doc of [undefined, null, 'x', [], { components: 5 }, { components: { schemas: [] } }]) {
      expect(findKindSchema(doc, WIDGETS)).toBeUndefined();
    }
    expect(findKindSchema(docWith(widget('nope')), WIDGETS)).toMatchObject({ spec: undefined });
  });

  it('breaks reference cycles and reports them', () => {
    const doc = docWith({
      ...widget({ $ref: '#/components/schemas/Node' }),
      Node: { type: 'object', properties: { name: { type: 'string' }, child: { $ref: '#/components/schemas/Node' } } },
    });
    const kind = findKindSchema(doc, WIDGETS)!;
    expect(kind.spec).toEqual({ type: 'object', properties: { name: { type: 'string' }, child: {} } });
    expect(kind.issues).toEqual([{ path: 'child', message: 'Recursive $ref Node; skipped' }]);
    const model = parseSettingsJsonSchema('w', { spec: kind.spec! });
    expect(model.fields.map((field) => field.key)).toEqual(['name']);
  });

  it('stops at a bounded depth', () => {
    let spec: Record<string, unknown> = { type: 'string' };
    for (let i = 0; i < 100; i++) {
      spec = { type: 'object', properties: { a: spec } };
    }
    const kind = findKindSchema(docWith(widget(spec)), WIDGETS)!;
    expect(kind.issues.map((issue) => issue.message)).toContain('Schema nested too deeply or too large; skipped');
  });

  it('caps how much a document reusing definitions can expand to', () => {
    const schemas: Record<string, unknown> = { L0: { type: 'string' } };
    for (let i = 1; i <= 20; i++) {
      const previous = { $ref: `#/components/schemas/L${i - 1}` };
      schemas[`L${i}`] = { type: 'object', properties: { a: previous, b: previous } };
    }
    const kind = findKindSchema(docWith({ ...schemas, ...widget({ $ref: '#/components/schemas/L20' }) }), WIDGETS)!;
    expect(kind.issues.map((issue) => issue.message)).toContain('Schema nested too deeply or too large; skipped');
  });

  it('skips references it cannot resolve', () => {
    const kind = findKindSchema(
      docWith(
        widget({
          type: 'object',
          properties: {
            remote: { $ref: 'https://example.com/schema.json' },
            missing: { $ref: '#/components/schemas/Missing' },
            ok: { type: 'string' },
          },
        })
      ),
      WIDGETS
    )!;
    expect(kind.issues.map((issue) => issue.path)).toEqual(['remote', 'missing']);
    expect(parseSettingsJsonSchema('w', { spec: kind.spec! }).fields.map((field) => field.key)).toEqual(['ok']);
  });

  it('drops actions: a resource has no plugin resources to call', () => {
    const kind = findKindSchema(
      docWith(
        widget({
          type: 'object',
          properties: {
            url: {
              type: 'string',
              'x-grafana-action': { id: 't', label: 'T', kind: 'test', request: { method: 'GET', path: '/x' } },
            },
          },
        })
      ),
      WIDGETS
    )!;
    expect(parseSettingsJsonSchema('w', { spec: kind.spec! }).fieldsByKey.url.action).toBeUndefined();
    expect(kind.issues[0].message).toContain('x-grafana-action');
  });

  it('keeps hostile property names as plain own keys', () => {
    const properties = JSON.parse('{"__proto__":{"type":"string"},"constructor":{"type":"string"}}');
    const kind = findKindSchema(docWith(widget({ type: 'object', properties })), WIDGETS)!;
    const resolved = kind.spec!.properties as Record<string, unknown>;
    expect(Object.hasOwn(resolved, '__proto__')).toBe(true);
    expect(Object.getPrototypeOf(resolved)).toBe(Object.prototype);
    expect(Object.keys(Object.prototype)).toEqual([]);
  });
});
