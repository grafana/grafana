import { parseSettingsSchema, type SettingsModel } from './model';
import { fixtures } from './testUtils';

/** Compact, reviewable projection of the model for golden snapshots */
function summarize(model: SettingsModel) {
  return {
    title: model.title,
    placement: model.placement,
    postSaveCheck: model.postSaveCheck?.id,
    sections: model.sections.map((section) => ({
      id: section.id,
      title: section.title,
      collapsed: section.collapsed,
      fields: section.fields.map((field) => ({
        key: field.key,
        kind: field.kind,
        type: field.valueType,
        title: field.title,
        required: field.required || undefined,
        secret: field.secret || undefined,
        managed: field.managed,
        requires: field.requires,
        reload: field.reload || undefined,
        readOnly: field.readOnly || undefined,
        order: field.order,
        options: field.options?.map((o) => o.value),
        hasWhen: field.when ? true : undefined,
        action: field.action?.id,
        escape: field.escape?.component,
        datasourceType: field.datasourceType,
        keywords: field.keywords.length ? field.keywords : undefined,
      })),
    })),
    issues: model.issues,
  };
}

describe('parseSettingsSchema golden models', () => {
  it.each(Object.entries(fixtures))('%s', (_name, load) => {
    expect(summarize(parseSettingsSchema(load()))).toMatchSnapshot();
  });
});

describe('parseSettingsSchema', () => {
  it('never throws on garbage and reports it', () => {
    for (const spec of [undefined, null, 'x', 5, [], { properties: 'nope' }, { properties: { a: null } }]) {
      const model = parseSettingsSchema({ pluginId: 'p', name: 'P', schema: { spec: spec as never } });
      expect(model.fields).toEqual([]);
    }
    const model = parseSettingsSchema({ pluginId: 'p', name: 'P', schema: undefined as never });
    expect(model.issues.length).toBeGreaterThan(0);
  });

  describe('reference plugin schema', () => {
    const model = parseSettingsSchema(fixtures.reference());

    it('has no issues', () => {
      expect(model.issues).toEqual([]);
    });

    it('picks widgets by type, format and annotation', () => {
      const kinds = Object.fromEntries(model.fields.map((f) => [f.key, f.kind]));
      expect(kinds).toEqual({
        url: 'text',
        connectionStatus: 'status',
        region: 'select',
        authMode: 'radio',
        username: 'text',
        apiKey: 'secret',
        timeout: 'duration',
        maxRetries: 'slider',
        enableTelemetry: 'switch',
        defaultDatasourceUid: 'datasource-picker',
        notes: 'textarea',
        headers: 'kv-list',
        queryTemplate: 'code',
        advancedRules: 'escape',
      });
    });

    it('orders sections as declared and fields by x-grafana-order', () => {
      expect(model.sections.map((s) => s.id)).toEqual(['connection', 'authentication', 'behavior', 'advanced']);
      expect(model.sections[0].fields.map((f) => f.key)).toEqual(['url', 'connectionStatus', 'region']);
      expect(model.sections[3].collapsed).toBe(true);
    });

    it('marks secrets only through writeOnly plus secureValues', () => {
      const apiKey = model.fieldsByKey.apiKey;
      expect(apiKey).toMatchObject({ secret: true, requires: 'plugins:write', required: false });
      expect(model.fields.filter((f) => f.secret)).toHaveLength(1);
    });

    it('turns oneOf into labelled options and keeps defaults', () => {
      expect(model.fieldsByKey.authMode.options).toEqual([
        { value: 'none', label: 'None', description: 'Anonymous access' },
        { value: 'apiKey', label: 'API key', description: 'Send a key in the Authorization header' },
        { value: 'basic', label: 'Basic auth', description: 'Username and password' },
      ]);
      expect(model.fieldsByKey.authMode.default).toBe('none');
      expect(model.fieldsByKey.timeout.default).toBe('30s');
    });

    it('treats status widgets as read only and links the post save check', () => {
      expect(model.fieldsByKey.connectionStatus.readOnly).toBe(true);
      expect(model.postSaveCheck).toMatchObject({ id: 'test', request: { method: 'GET', path: '/health-check' } });
    });

    it('reads placement from the root annotation', () => {
      expect(model.placement).toMatchObject({ group: 'apps', weight: 100, icon: 'sliders-v-alt' });
      expect(model.title).toBe('Settings reference');
    });
  });

  describe('nested schema', () => {
    const model = parseSettingsSchema(fixtures.llmNested());

    it('nests keys and flattens nested objects into the section of the object', () => {
      expect(model.fieldsByKey['openAI.apiPath']).toMatchObject({
        path: ['openAI', 'apiPath'],
        sectionId: 'provider',
        default: '/v1',
        required: true,
        optionalAncestor: 'openAI',
      });
      expect(model.fieldsByKey['openAI.organization'].required).toBe(false);
    });

    it('inherits the order of the object and keeps declaration order for ties', () => {
      expect(model.sections.find((s) => s.id === 'provider')?.fields.map((f) => f.key)).toEqual([
        'provider',
        'openAI.apiPath',
        'openAI.organization',
        'apiKey',
      ]);
    });

    it('takes the secret requirement from secureValues', () => {
      expect(model.fieldsByKey.apiKey).toMatchObject({ secret: true, required: true });
      expect(model.fieldsByKey.apiKey.description).toBe('Key for the provider');
    });

    it('maps arrays of enums and free strings to multi-select', () => {
      expect(model.fieldsByKey.models).toMatchObject({ kind: 'multi-select', allowCustomValues: undefined });
      expect(model.fieldsByKey.models.options?.map((o) => o.value)).toEqual(['small', 'large']);
      expect(model.fieldsByKey.stopWords).toMatchObject({ kind: 'multi-select', allowCustomValues: true });
    });

    it('puts fields without a valid section in an implicit, untitled first section', () => {
      expect(model.sections[0]).toMatchObject({ id: '_default', title: '' });
      expect(model.sections.find((s) => s.id === '_default')?.fields.map((f) => f.key)).toEqual(['email', 'orphan']);
      expect(model.issues).toContainEqual({ path: 'orphan', message: expect.stringContaining('Unknown section') });
    });

    it('derives titles from keys', () => {
      expect(model.fieldsByKey.stopWords.title).toBe('Stop words');
      expect(model.fieldsByKey['openAI.organization'].title).toBe('Organization');
    });
  });

  describe('invalid nodes', () => {
    const model = parseSettingsSchema(fixtures.invalidNodes());
    const reasons = (path: string) => model.issues.filter((i) => i.path === path).map((i) => i.message);

    it('keeps only what is usable', () => {
      expect(model.fields.map((f) => f.key)).toEqual([
        'ok',
        'badWidget',
        'needsOptions',
        'badWhen',
        'badPattern',
        'badAction',
        'wrongDefault',
      ]);
    });

    it.each([
      ['refd', '$ref'],
      ['multiType', 'exactly one type'],
      ['notAnObject', 'must be an object'],
      ['leakyKey', 'not listed in secureValues'],
      ['secretWithoutWriteOnly', 'not writeOnly'],
      ['fakeSecretWidget', 'writeOnly'],
      ['objectOfObjects', 'Objects need'],
      ['arrayOfObjects', 'arrays of strings or numbers'],
      ['badEscape', 'x-grafana-escape'],
    ])('skips %s and says why', (path, fragment) => {
      expect(model.fieldsByKey[path]).toBeUndefined();
      expect(reasons(path).join('\n')).toContain(fragment);
    });

    it('falls back instead of failing for recoverable problems', () => {
      expect(model.fieldsByKey.badWidget.kind).toBe('switch');
      expect(model.fieldsByKey.needsOptions.kind).toBe('text');
      expect(model.fieldsByKey.badWhen.when).toBeUndefined();
      expect(model.fieldsByKey.badPattern.constraints.pattern).toBeUndefined();
      expect(model.fieldsByKey.wrongDefault.default).toBeUndefined();
      expect(model.fieldsByKey.badAction.action).toBeUndefined();
      expect(reasons('badAction').join('\n')).toContain('x-grafana-action');
    });

    it('reports secure values without a property, unknown annotations and unknown groups', () => {
      expect(reasons('secureValues').join('\n')).toContain('ghost');
      expect(reasons('secureValues').join('\n')).toContain('need a key');
      expect(reasons('').join('\n')).toContain('x-grafana-unknown-root');
      expect(reasons('wrongDefault').join('\n')).toContain('x-grafana-misc');
      expect(reasons('x-grafana-settings').join('\n')).toContain('nonsense');
      expect(model.placement).toMatchObject({ weight: 5 });
      expect(model.placement.group).toBeUndefined();
    });
  });

  it('accepts and ignores x-grafana-scope silently', () => {
    const model = parseSettingsSchema({
      pluginId: 'p',
      name: 'P',
      schema: { spec: { properties: { a: { type: 'string', 'x-grafana-scope': { layers: ['stack'] } } } } },
    });
    expect(model.issues).toEqual([]);
    expect(model.fields).toHaveLength(1);
  });

  it('uses plain defaults by type and format when no widget is given', () => {
    const model = parseSettingsSchema({
      pluginId: 'p',
      name: 'P',
      schema: {
        spec: {
          properties: {
            text: { type: 'string' },
            long: { type: 'string', maxLength: 1000 },
            duration: { type: 'string', format: 'duration' },
            choice: { type: 'string', enum: ['a', 'b'] },
            count: { type: 'integer' },
            amount: { type: 'number', enum: [1, 2] },
            flag: { type: 'boolean' },
            map: { type: 'object', additionalProperties: { type: 'string' } },
          },
        },
      },
    });
    expect(Object.fromEntries(model.fields.map((f) => [f.key, f.kind]))).toEqual({
      text: 'text',
      long: 'textarea',
      duration: 'duration',
      choice: 'select',
      count: 'number',
      amount: 'select',
      flag: 'switch',
      map: 'kv-list',
    });
    expect(model.fieldsByKey.choice.options).toEqual([
      { value: 'a', label: 'a' },
      { value: 'b', label: 'b' },
    ]);
  });
});
