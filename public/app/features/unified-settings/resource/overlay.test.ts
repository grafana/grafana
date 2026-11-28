import { parseSettingsJsonSchema, type SettingsIssue } from '../schema';
import { type SettingsResourceRef } from '../types';

import preferencesOpenApi from './fixtures/preferences.grafana.app-v1.openapi.json';
import { findKindSchema } from './openapi';
import { applyResourceUi } from './overlay';

const PREFERENCES: SettingsResourceRef = {
  group: 'preferences.grafana.app',
  version: 'v1',
  resource: 'preferences',
  name: 'namespace',
  namespaced: true,
};
const preferencesSpec = findKindSchema(preferencesOpenApi, PREFERENCES)!.spec!;

const spec = {
  type: 'object',
  required: ['name', 'mode', 'secretish'],
  properties: {
    name: { type: 'string', description: 'raw Go comment', maxLength: 10 },
    mode: { type: 'string', enum: ['a', 'b'] },
    tab: { type: 'string' },
    secretish: { type: 'string' },
  },
};

function apply(ui: Parameters<typeof applyResourceUi>[1]) {
  const issues: SettingsIssue[] = [];
  const result = applyResourceUi(structuredClone(spec), ui, issues);
  return { result, issues, properties: result.properties as Record<string, Record<string, unknown>> };
}

describe('applyResourceUi', () => {
  it('returns the schema unchanged without an overlay', () => {
    expect(apply(undefined).result).toEqual(spec);
  });

  it('merges presentation over the OpenAPI node and keeps its data shape', () => {
    const { properties, issues } = apply({
      fields: {
        name: {
          title: 'Display name',
          description: '',
          examples: ['Ops'],
          'x-grafana-widget': 'textarea',
          type: 'number',
          maxLength: 99,
        },
      },
    });
    expect(properties.name).toEqual({
      type: 'string',
      maxLength: 10,
      title: 'Display name',
      description: '',
      examples: ['Ops'],
      'x-grafana-widget': 'textarea',
    });
    expect(issues.map((issue) => issue.message)).toEqual([
      'The overlay may not change type; ignored',
      'The overlay may not change maxLength; ignored',
    ]);
  });

  it('only narrows choices: values the kind does not accept are left out, the empty value means not set', () => {
    const { properties, issues } = apply({
      fields: {
        mode: {
          oneOf: [
            { const: '', title: 'Default' },
            { const: 'a', title: 'Alpha' },
            { const: 'z', title: 'Not accepted' },
          ],
        },
      },
    });
    expect(properties.mode.oneOf).toEqual([
      { const: '', title: 'Default' },
      { const: 'a', title: 'Alpha' },
    ]);
    expect(properties.mode.enum).toEqual(['a', 'b']);
    expect(issues[0]).toMatchObject({ path: 'mode' });
  });

  it('hides listed fields and drops their required', () => {
    const { properties, result } = apply({ hidden: ['tab', 'secretish'] });
    expect(Object.keys(properties)).toEqual(['name', 'mode']);
    expect(result.required).toEqual(['name', 'mode']);
  });

  it('with an order, shows only the ordered and overlaid fields, ordered first', () => {
    const { properties, result } = apply({ order: ['mode'], fields: { name: { title: 'Name' } } });
    expect(Object.keys(properties)).toEqual(['mode', 'name']);
    expect(result.required).toEqual(['name', 'mode']);
  });

  it('reports overlay entries that are not properties, and cannot add them', () => {
    const { properties, issues } = apply({ order: ['ghost', 'name'], fields: { phantom: { title: 'x' } } });
    expect(Object.keys(properties)).toEqual(['name']);
    expect(issues.map((issue) => issue.path)).toEqual(['ghost', 'phantom']);
  });

  it('does not let a hostile key reach the prototype', () => {
    const hostile = JSON.parse('{"__proto__":{"title":"polluted"}}');
    const issues: SettingsIssue[] = [];
    const result = applyResourceUi(
      { type: 'object', properties: JSON.parse('{"__proto__":{"type":"string"}}') },
      { fields: hostile },
      issues
    );
    expect(Object.hasOwn(result.properties as object, '__proto__')).toBe(true);
    expect(({} as Record<string, unknown>).title).toBeUndefined();
  });

  it('turns the preferences kind into the fields people expect', () => {
    const issues: SettingsIssue[] = [];
    const shaped = applyResourceUi(
      preferencesSpec,
      {
        order: ['theme', 'weekStart'],
        fields: {
          theme: { title: 'Interface theme', 'x-grafana-widget': 'radio', oneOf: [{ const: 'dark', title: 'Dark' }] },
        },
      },
      issues
    );
    const model = parseSettingsJsonSchema('preferences.grafana.app/preferences', { spec: shaped });
    expect(model.fields.map((field) => [field.key, field.title, field.kind])).toEqual([
      ['theme', 'Interface theme', 'radio'],
      ['weekStart', 'Week start', 'text'],
    ]);
    // navbar.bookmarkUrls was required inside navbar; with navbar hidden nothing asks for it
    expect(model.fieldsByKey['navbar.bookmarkUrls']).toBeUndefined();
    expect(issues).toEqual([]);
  });
});
