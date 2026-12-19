import { CompletionContext, type CompletionSource } from '@codemirror/autocomplete';
import { forceParsing } from '@codemirror/language';
import { EditorState } from '@codemirror/state';
import { EditorView } from '@codemirror/view';
import { Draft07 } from 'json-schema-library';

import type { BackendSrv } from '@grafana/runtime';

import dashboardFixture from '../../../../../apps/dashboard/pkg/migration/conversion/testdata/input/v2beta1.complete.json';
import openApiV2 from '../../../../../packages/grafana-openapi/src/apis/dashboard.grafana.app-v2.json';
import openApiV2beta1 from '../../../../../packages/grafana-openapi/src/apis/dashboard.grafana.app-v2beta1.json';

// Only tooltip rendering needs Shiki's ESM/WASM runtime; validation runs unmocked.
jest.mock(require.resolve('codemirror-json-schema').replace('index.js', 'utils/markdown.js'), () => ({
  renderMarkdown: (text: string) => text,
}));

const PREFIX = 'com.github.grafana.grafana.apps.dashboard.pkg.apis.dashboard.v2beta1';

// Minimal OpenAPI schema that reproduces the generator's interface{} → { type: "object" } mismatch.
function buildMockOpenApiSchema() {
  return {
    components: {
      schemas: {
        [`${PREFIX}.Dashboard`]: {
          type: 'object',
          required: ['kind', 'spec'],
          properties: {
            kind: { type: 'string' },
            spec: { $ref: `#/components/schemas/${PREFIX}.DashboardSpec` },
          },
        },
        [`${PREFIX}.DashboardSpec`]: {
          type: 'object',
          properties: {
            elements: {
              type: 'object',
              additionalProperties: {
                allOf: [{ $ref: `#/components/schemas/${PREFIX}.DashboardPanelKind` }],
              },
            },
            variables: {
              type: 'array',
              items: { $ref: `#/components/schemas/${PREFIX}.DashboardQueryVariableKindOrTextVariableKind` },
            },
          },
        },
        [`${PREFIX}.DashboardPanelKind`]: {
          type: 'object',
          required: ['kind', 'spec'],
          properties: {
            kind: { type: 'string' },
            spec: { $ref: `#/components/schemas/${PREFIX}.DashboardPanelSpec` },
          },
        },
        [`${PREFIX}.DashboardPanelSpec`]: {
          type: 'object',
          properties: {
            vizConfig: { $ref: `#/components/schemas/${PREFIX}.DashboardVizConfigKind` },
          },
        },
        [`${PREFIX}.DashboardVizConfigKind`]: {
          type: 'object',
          required: ['kind', 'spec'],
          properties: {
            kind: { type: 'string' },
            spec: { $ref: `#/components/schemas/${PREFIX}.DashboardVizConfigSpec` },
          },
        },
        [`${PREFIX}.DashboardVizConfigSpec`]: {
          type: 'object',
          properties: {
            fieldConfig: { $ref: `#/components/schemas/${PREFIX}.DashboardFieldConfigSource` },
            options: {
              type: 'object',
              additionalProperties: { type: 'object' },
            },
          },
        },
        [`${PREFIX}.DashboardFieldConfigSource`]: {
          type: 'object',
          properties: {
            defaults: { $ref: `#/components/schemas/${PREFIX}.DashboardFieldConfig` },
            overrides: {
              type: 'array',
              items: { $ref: `#/components/schemas/${PREFIX}.DashboardFieldConfigOverride` },
            },
          },
        },
        [`${PREFIX}.DashboardFieldConfig`]: {
          type: 'object',
          properties: {
            custom: { type: 'object', additionalProperties: { type: 'object' } },
            color: { type: 'object', properties: { mode: { type: 'string' } } },
          },
        },
        [`${PREFIX}.DashboardFieldConfigOverride`]: {
          type: 'object',
          properties: {
            matcher: {
              allOf: [{ $ref: `#/components/schemas/${PREFIX}.DashboardMatcherConfig` }],
            },
            properties: {
              type: 'array',
              items: {
                allOf: [{ $ref: `#/components/schemas/${PREFIX}.DashboardDynamicConfigValue` }],
              },
            },
          },
        },
        [`${PREFIX}.DashboardMatcherConfig`]: {
          type: 'object',
          required: ['id'],
          properties: {
            id: { type: 'string' },
            options: { type: 'object' },
          },
        },
        [`${PREFIX}.DashboardDynamicConfigValue`]: {
          type: 'object',
          required: ['id'],
          properties: {
            id: { type: 'string' },
            value: { type: 'object' },
          },
        },
        [`${PREFIX}.DashboardDataTransformerConfig`]: {
          type: 'object',
          required: ['id', 'options'],
          properties: {
            id: { type: 'string' },
            options: { type: 'object' },
            filter: {
              allOf: [{ $ref: `#/components/schemas/${PREFIX}.DashboardMatcherConfig` }],
            },
          },
        },
        [`${PREFIX}.DashboardDataQueryKind`]: {
          type: 'object',
          required: ['kind', 'spec'],
          properties: {
            kind: { type: 'string' },
            spec: { type: 'object', additionalProperties: { type: 'object' } },
          },
        },
        [`${PREFIX}.DashboardAnnotationQuerySpec`]: {
          type: 'object',
          properties: {
            name: { type: 'string' },
            legacyOptions: { type: 'object', additionalProperties: { type: 'object' } },
          },
        },
        [`${PREFIX}.DashboardElementReference`]: {
          type: 'object',
          required: ['kind', 'name'],
          properties: {
            kind: { type: 'string' },
            name: { type: 'string' },
          },
        },
        [`${PREFIX}.DashboardQueryVariableKindOrTextVariableKind`]: {
          type: 'object',
          properties: {
            queryVariable: { $ref: `#/components/schemas/${PREFIX}.DashboardQueryVariableKind` },
            textVariable: { $ref: `#/components/schemas/${PREFIX}.DashboardTextVariableKind` },
          },
        },
        [`${PREFIX}.DashboardQueryVariableKind`]: {
          type: 'object',
          required: ['kind', 'spec'],
          properties: {
            kind: { type: 'string' },
            spec: {
              type: 'object',
              required: ['query'],
              properties: { query: { $ref: `#/components/schemas/${PREFIX}.DashboardDataQueryKind` } },
            },
          },
        },
        [`${PREFIX}.DashboardTextVariableKind`]: {
          type: 'object',
          required: ['kind', 'spec'],
          properties: {
            kind: { type: 'string' },
            spec: {
              type: 'object',
              required: ['query'],
              properties: { query: { $ref: `#/components/schemas/${PREFIX}.DashboardStringOrArrayOfString` } },
            },
          },
        },
        [`${PREFIX}.DashboardStringOrArrayOfString`]: {
          type: 'object',
          properties: { string: { type: 'string' }, arrayOfString: { type: 'array', items: { type: 'string' } } },
        },
      },
    },
  };
}

// The shape the API serves when the manifest OpenAPI replaces the Go-generated one: unions are a
// oneOf of references, nullable values use OpenAPI's `nullable`, and objects are closed.
function buildManifestOpenApiSchema() {
  const ref = (name: string) => ({ $ref: `#/components/schemas/${PREFIX}.${name}` });
  const kindResource = (spec: string) => ({
    type: 'object',
    required: ['kind', 'spec'],
    properties: { kind: { type: 'string' }, spec: ref(spec) },
    additionalProperties: false,
  });
  return {
    components: {
      schemas: {
        [`${PREFIX}.Dashboard`]: kindResource('DashboardSpec'),
        [`${PREFIX}.DashboardSpec`]: {
          type: 'object',
          properties: { elements: { type: 'object', additionalProperties: ref('DashboardElement') } },
          additionalProperties: false,
        },
        [`${PREFIX}.DashboardElement`]: { oneOf: [ref('DashboardPanelKind'), ref('DashboardLibraryPanelKind')] },
        [`${PREFIX}.DashboardPanelKind`]: kindResource('DashboardPanelSpec'),
        [`${PREFIX}.DashboardPanelSpec`]: {
          type: 'object',
          required: ['title'],
          properties: { title: { type: 'string' }, mappings: { type: 'array', items: ref('DashboardRangeMap') } },
          additionalProperties: false,
        },
        [`${PREFIX}.DashboardLibraryPanelKind`]: kindResource('DashboardLibraryPanelKindSpec'),
        [`${PREFIX}.DashboardLibraryPanelKindSpec`]: {
          type: 'object',
          required: ['id', 'title'],
          properties: { id: { type: 'number' }, title: { type: 'string' } },
          additionalProperties: false,
        },
        [`${PREFIX}.DashboardRangeMap`]: {
          type: 'object',
          required: ['options'],
          properties: {
            options: {
              type: 'object',
              required: ['from', 'to'],
              properties: { from: { type: 'number', nullable: true }, to: { type: 'number', nullable: true } },
              additionalProperties: false,
            },
          },
          additionalProperties: false,
        },
      },
    },
  };
}

const DEF_PREFIX = PREFIX.replace(/\./g, '_');

const mockGet = jest.fn();
const mockResolve = jest.fn();
let mockSchemaVersion = 'v2beta1';

jest.mock('@grafana/runtime', () => ({
  getBackendSrv: (): Partial<BackendSrv> => ({ get: mockGet }),
}));

jest.mock('app/features/dashboard/api/DashboardAPIVersionResolver', () => ({
  dashboardAPIVersionResolver: {
    resolve: () => mockResolve(),
  },
}));

jest.mock('app/features/dashboard/api/v2', () => ({
  getK8sV2DashboardApiConfig: () => ({
    group: 'dashboard.grafana.app',
    version: mockSchemaVersion,
    resource: 'dashboards',
  }),
}));

import { createDashboardSchemaExtensions, createDashboardSchemaValidator } from './dashboardSchemaExtensions';
import { fetchDashboardSchema } from './dashboardSchemaFetcher';

type Definitions = Record<string, { type?: string; properties?: Record<string, Record<string, unknown>> }>;

describe('dashboardSchemaFetcher', () => {
  let definitions: Definitions;
  let validate: ReturnType<typeof createDashboardSchemaValidator>;

  beforeAll(async () => {
    mockResolve.mockResolvedValue({ v1: 'v1beta1', v2: 'v2beta1' });
    mockGet.mockResolvedValue(buildMockOpenApiSchema());

    const schema = await fetchDashboardSchema();
    definitions = schema.definitions as unknown as Definitions;
    validate = createDashboardSchemaValidator(schema);
  });

  describe('CodeMirror compatibility with the fetched Dashboard schema', () => {
    it('accepts plugin options and override values without changing the resource', () => {
      const text = JSON.stringify({
        kind: 'Dashboard',
        spec: {
          elements: {
            panel: {
              kind: 'Panel',
              spec: {
                vizConfig: {
                  kind: 'VizConfig',
                  spec: {
                    options: { enabled: true, count: 5, label: 'example', values: [1, null] },
                    fieldConfig: {
                      defaults: { custom: { enabled: true } },
                      overrides: [
                        { matcher: { id: 'byName', options: 'cpu' }, properties: [{ id: 'unit', value: 'bytes' }] },
                      ],
                    },
                  },
                },
              },
            },
          },
        },
      });
      expect(validate(text)).toEqual({ diagnostics: [], hasErrors: false, hasParseError: false, json: text });
    });

    it.each([
      { kind: 'TextVariable', spec: { query: 'example' } },
      { kind: 'TextVariable', spec: { query: ['one', 'two'] } },
      { kind: 'QueryVariable', spec: { query: { kind: 'DataQuery', spec: { expr: 'up', instant: true } } } },
    ])('accepts the corrected $kind discriminated union and scalar union', (variable) => {
      expect(validate(JSON.stringify({ kind: 'Dashboard', spec: { variables: [variable] } })).hasErrors).toBe(false);
    });

    it.each([
      { kind: 'TextVariable', spec: { query: 123 } },
      { kind: 'QueryVariable', spec: { query: 'not a query resource' } },
      { kind: 'UnknownVariable', spec: { query: '' } },
      { kind: 'TextVariable', spec: {} },
    ])('rejects an invalid $kind variant using Draft 7 rules', (variable) => {
      const result = validate(JSON.stringify({ kind: 'Dashboard', spec: { variables: [variable] } }));
      expect(result).toMatchObject({ hasErrors: true, hasParseError: false });
      expect(result.diagnostics[0]).toMatchObject({ severity: 'error', source: 'Dashboard schema' });
    });

    it('rejects a wrong constant kind through a rewritten component reference', () => {
      const text = JSON.stringify({ kind: 'Dashboard', spec: { elements: { panel: { kind: 'Other', spec: {} } } } });
      const result = validate(text);
      expect(result.hasErrors).toBe(true);
      expect(result.diagnostics[0].message).toContain('Panel');
      expect(text.slice(result.diagnostics[0].from, result.diagnostics[0].to)).toBe('"Other"');
    });
  });

  describe('fixAnyValueProperties — interface{} fields that accept any JSON type', () => {
    it('DashboardDynamicConfigValue.value accepts any type (string, number, boolean, array, object)', () => {
      const def = definitions[`${DEF_PREFIX}_DashboardDynamicConfigValue`];
      expect(def).toBeDefined();
      expect(def.properties!.value).toEqual({});
    });

    it('DashboardMatcherConfig.options accepts any type', () => {
      const def = definitions[`${DEF_PREFIX}_DashboardMatcherConfig`];
      expect(def).toBeDefined();
      expect(def.properties!.options).toEqual({});
    });

    it('DashboardDataTransformerConfig.options accepts any type', () => {
      const def = definitions[`${DEF_PREFIX}_DashboardDataTransformerConfig`];
      expect(def).toBeDefined();
      expect(def.properties!.options).toEqual({});
    });
  });

  describe('fixOpaqueMaps — map[string]interface{} as object with any values', () => {
    it('DashboardVizConfigSpec.options is an opaque object', () => {
      const def = definitions[`${DEF_PREFIX}_DashboardVizConfigSpec`];
      expect(def.properties!.options).toEqual({ type: 'object', additionalProperties: true });
    });

    it('DashboardFieldConfig.custom is an opaque object', () => {
      const def = definitions[`${DEF_PREFIX}_DashboardFieldConfig`];
      expect(def.properties!.custom).toEqual({ type: 'object', additionalProperties: true });
    });

    it('DashboardDataQueryKind.spec is an opaque object', () => {
      const def = definitions[`${DEF_PREFIX}_DashboardDataQueryKind`];
      expect(def.properties!.spec).toEqual({ type: 'object', additionalProperties: true });
    });

    it('DashboardAnnotationQuerySpec.legacyOptions is an opaque object', () => {
      const def = definitions[`${DEF_PREFIX}_DashboardAnnotationQuerySpec`];
      expect(def.properties!.legacyOptions).toEqual({ type: 'object', additionalProperties: true });
    });
  });

  describe('fixKindConstraints', () => {
    it('adds const for DashboardElementReference.kind', () => {
      const def = definitions[`${DEF_PREFIX}_DashboardElementReference`];
      expect(def.properties!.kind.const).toBe('ElementReference');
    });
  });

  describe('API version resolution', () => {
    it('awaits version resolution before fetching schema', () => {
      // resolve() should have been called before get()
      expect(mockResolve).toHaveBeenCalledTimes(1);
      expect(mockGet).toHaveBeenCalledTimes(1);
      const resolveOrder = mockResolve.mock.invocationCallOrder[0];
      const getOrder = mockGet.mock.invocationCallOrder[0];
      expect(resolveOrder).toBeLessThan(getOrder);
    });

    it('fetches from the correct OpenAPI endpoint', () => {
      expect(mockGet).toHaveBeenCalledWith('/openapi/v3/apis/dashboard.grafana.app/v2beta1');
    });
  });
});

describe('CodeMirror compatibility with checked-in Dashboard OpenAPI schemas', () => {
  const checkedInSchemas = [
    ['v2beta1', openApiV2beta1],
    ['v2', openApiV2],
  ] as const;

  function mockCheckedInSchema(version: string, openApi: (typeof checkedInSchemas)[number][1]) {
    mockSchemaVersion = version;
    const prefix = `com.github.grafana.grafana.apps.dashboard.pkg.apis.dashboard.${version}`;
    // Client generation shortens component names; the backend returns qualified names.
    const schemas = Object.fromEntries(
      Object.entries(openApi.components.schemas).map(([name, schema]) => [
        `${prefix}.${name}`,
        JSON.parse(JSON.stringify(schema).replaceAll('"#/components/schemas/', `"#/components/schemas/${prefix}.`)),
      ])
    );
    mockGet.mockResolvedValue({ components: { schemas } });
  }

  // This is migration INPUT: normalize its historical row, nil-slice, and
  // transformation shapes to what the current scene serializer writes.
  function completeResource(version: string) {
    const resource = JSON.parse(JSON.stringify(dashboardFixture));
    resource.apiVersion = `dashboard.grafana.app/${version}`;
    resource.spec.layout.spec.rows[0].kind = 'RowsLayoutRow';
    for (const item of resource.spec.layout.spec.rows[0].spec.conditionalRendering.spec.items) {
      if (item.spec.operator === 'includes') {
        item.spec.operator = 'matches';
      }
    }
    for (const variable of resource.spec.variables) {
      if (variable.spec.options === null) {
        variable.spec.options = [];
      }
      if (variable.spec.sort === 'alphabetical') {
        variable.spec.sort = 'alphabeticalAsc';
      }
      if (variable.spec.refresh === 'load') {
        variable.spec.refresh = 'onDashboardLoad';
      }
    }
    for (const transformation of resource.spec.elements['panel-1'].spec.data.spec.transformations) {
      transformation.group = transformation.kind;
      transformation.kind = 'Transformation';
    }
    return resource;
  }

  it.each(checkedInSchemas)('accepts open-ended thresholds and range mappings against %s', async (version, openApi) => {
    mockCheckedInSchema(version, openApi);
    await jest.isolateModulesAsync(async () => {
      const { fetchDashboardSchema } = await import('./dashboardSchemaFetcher');
      const validate = createDashboardSchemaValidator(await fetchDashboardSchema());
      const withDefaults = (defaults: Record<string, unknown>) => {
        const resource = completeResource(version);
        Object.assign(resource.spec.elements['panel-1'].spec.vizConfig.spec.fieldConfig.defaults, defaults);
        return JSON.stringify(resource);
      };
      const result = { text: 'Out of range' };

      // null is what the API returns; a missing value is what the scene serializer writes.
      const open = withDefaults({
        thresholds: { mode: 'absolute', steps: [{ value: null, color: 'green' }, { color: 'blue' }] },
        mappings: [
          { type: 'range', options: { from: 10, to: null, result } },
          { type: 'range', options: { from: null, to: 0, result } },
          { type: 'range', options: { from: 20, result } },
        ],
      });
      expect(validate(open).diagnostics).toEqual([]);

      const notANumber = validate(
        withDefaults({ mappings: [{ type: 'range', options: { from: 'low', to: 0, result } }] })
      );
      expect(notANumber.hasErrors).toBe(true);
      expect(notANumber.diagnostics[0].message).toContain('/options/from');
    });
  });

  it.each(checkedInSchemas)('validates a complete Dashboard resource against %s', async (version, openApi) => {
    mockCheckedInSchema(version, openApi);
    await jest.isolateModulesAsync(async () => {
      const { fetchDashboardSchema } = await import('./dashboardSchemaFetcher');
      const schema = await fetchDashboardSchema();
      const validate = createDashboardSchemaValidator(schema);
      const resource = completeResource(version);
      const text = JSON.stringify(resource);
      const result = validate(text);
      expect(result.diagnostics).toEqual([]);
      expect(result).toMatchObject({ hasErrors: false, hasParseError: false, json: text });

      const invalid = JSON.parse(text);
      invalid.spec.title = 123;
      const invalidResult = validate(JSON.stringify(invalid));
      expect(invalidResult).toMatchObject({ hasErrors: true, hasParseError: false });
      expect(invalidResult.diagnostics[0].message).toContain('/spec/title');

      const doc = '{"spec":{"layout":{"kind":"","spec":{}}}}';
      const state = EditorState.create({ doc, extensions: createDashboardSchemaExtensions(schema) });
      const pos = doc.indexOf('""') + 1;
      const [complete] = state.languageDataAt<CompletionSource>('autocomplete', pos);
      const completions = await complete(new CompletionContext(state, pos, true));
      expect(completions?.options.map((option) => option.label).sort()).toEqual([
        'AutoGridLayout',
        'GridLayout',
        'RowsLayout',
        'TabsLayout',
      ]);

      const editing = JSON.parse(text);
      editing.spec.title = 'New dashboard';
      const editingText = JSON.stringify(editing);
      const editingView = new EditorView({
        state: EditorState.create({ doc: editingText, extensions: createDashboardSchemaExtensions(schema) }),
      });
      const editingPos = editingText.indexOf('New dashboard') + 3;
      const resolveSchema = jest.spyOn(Draft07.prototype, 'getSchema');
      const compileSchema = jest.spyOn(Draft07.prototype, 'setSchema');
      try {
        forceParsing(editingView, editingView.state.doc.length, 1000);
        const [editingComplete] = editingView.state.languageDataAt<CompletionSource>('autocomplete', editingPos);
        await editingComplete(new CompletionContext(editingView.state, editingPos, false));
        expect(resolveSchema).toHaveBeenCalledTimes(1);

        delete editing.spec.title;
        editing.spec.ti = '';
        const propertyText = JSON.stringify(editing);
        editingView.dispatch({ changes: { from: 0, to: editingView.state.doc.length, insert: propertyText } });
        forceParsing(editingView, editingView.state.doc.length, 1000);
        const propertyPos = propertyText.indexOf('"ti"') + 3;
        const propertyCompletions = await editingComplete(new CompletionContext(editingView.state, propertyPos, true));
        expect(resolveSchema).toHaveBeenCalledTimes(2);
        expect(propertyCompletions?.options.map((option) => option.label)).toContain('title');

        const layoutText = JSON.stringify(resource);
        editingView.dispatch({ changes: { from: 0, to: editingView.state.doc.length, insert: layoutText } });
        forceParsing(editingView, editingView.state.doc.length, 1000);
        const layoutPos = layoutText.indexOf('RowsLayout"') + 1;
        const layoutCompletions = await editingComplete(new CompletionContext(editingView.state, layoutPos, true));
        expect(resolveSchema).toHaveBeenCalledTimes(3);
        expect(layoutCompletions?.options.map((option) => option.label)).toContain('RowsLayout');
        expect(compileSchema).not.toHaveBeenCalled();
      } finally {
        resolveSchema.mockRestore();
        compileSchema.mockRestore();
        editingView.destroy();
      }
    });
  });
});

describe('CodeMirror compatibility with the manifest-shaped Dashboard OpenAPI', () => {
  let validate: ReturnType<typeof createDashboardSchemaValidator>;
  const dashboard = (elements: Record<string, unknown>) => JSON.stringify({ kind: 'Dashboard', spec: { elements } });
  const panel = (spec: Record<string, unknown>) => ({ a: { kind: 'Panel', spec: { title: 'A', ...spec } } });

  beforeAll(async () => {
    mockSchemaVersion = 'v2beta1';
    mockResolve.mockResolvedValue({ v1: 'v1beta1', v2: 'v2beta1' });
    mockGet.mockResolvedValue(buildManifestOpenApiSchema());
    await jest.isolateModulesAsync(async () => {
      const { fetchDashboardSchema } = await import('./dashboardSchemaFetcher');
      validate = createDashboardSchemaValidator(await fetchDashboardSchema());
    });
  });

  it('accepts every member of a oneOf kind union', () => {
    const elements = { ...panel({}), b: { kind: 'LibraryPanel', spec: { id: 1, title: 'B' } } };
    expect(validate(dashboard(elements)).diagnostics).toEqual([]);
  });

  it('reports errors inside the member that kind picks, not the whole union', () => {
    const { diagnostics } = validate(dashboard({ a: { kind: 'LibraryPanel', spec: { title: 'A' } } }));
    expect(diagnostics.map((d) => d.message)).toEqual([
      'The required property `id` is missing at `/spec/elements/a/spec`',
    ]);
  });

  it('lists the union kinds when kind is outside the union', () => {
    const { diagnostics } = validate(dashboard({ a: { kind: 'Other', spec: {} } }));
    expect(diagnostics[0].message).toContain('/spec/elements/a/kind');
    expect(diagnostics[0].message).toContain('["Panel","LibraryPanel"]');
  });

  it('accepts a nullable value that is null or missing', () => {
    const mappings = [{ options: { from: 1, to: null } }, { options: { from: 1 } }];
    expect(validate(dashboard(panel({ mappings }))).diagnostics).toEqual([]);
    expect(validate(dashboard(panel({ mappings: [{ options: { from: 'low' } }] }))).hasErrors).toBe(true);
  });

  it('accepts unknown properties in closed objects, since the API drops them', () => {
    expect(validate(dashboard(panel({ extra: true }))).diagnostics).toEqual([]);
  });
});
