import { parseSettingsJsonSchema, parseSettingsSchema } from './model';
import { fixtures, schemaItem } from './testUtils';

describe('parseSettingsSchema fixtures', () => {
  it('parses the research proof of concept schema, ignoring what is outside the vocabulary', () => {
    const model = parseSettingsSchema(fixtures.pocSettingsDemo());
    expect(model.sections.map((s) => [s.id, s.collapsed])).toEqual([
      ['connection', false],
      ['auth', false],
      ['advanced', true],
    ]);
    expect(Object.fromEntries(model.fields.map((f) => [f.key, f.kind]))).toEqual({
      url: 'text',
      region: 'text',
      authMode: 'radio',
      username: 'text',
      apiKey: 'secret',
      timeoutSeconds: 'slider',
      enableTelemetry: 'switch',
      defaultDatasourceUid: 'datasource-picker',
      advancedRules: 'escape',
    });
    expect(model.fieldsByKey.region.managed).toBe('cloud-optional');
    expect(model.fieldsByKey.enableTelemetry.managed).toBe('cloud');
    expect(model.fieldsByKey.timeoutSeconds).toMatchObject({ reload: true, default: 30 });
    expect(model.fieldsByKey.defaultDatasourceUid.datasourceType).toBe('prometheus');
    expect(model.postSaveCheck?.id).toBe('test');
    // `x-grafana-storage` is not part of the vocabulary, and this `x-grafana-options-from` has an older shape
    expect(model.issues.map((i) => i.message).join('\n')).toContain('x-grafana-storage');
    expect(model.issues.map((i) => i.message).join('\n')).toContain('x-grafana-options-from must be');
    expect(model.fieldsByKey.region.optionsFrom).toBeUndefined();
  });
});

describe('parseSettingsSchema', () => {
  it('never throws on garbage and reports it', () => {
    for (const spec of [undefined, null, 'x', 5, [], { properties: 'nope' }, { properties: { a: null } }]) {
      const model = parseSettingsSchema(schemaItem('p', spec as never));
      expect(model.fields).toEqual([]);
    }
    const model = parseSettingsSchema({ metadata: { name: 'p' }, spec: undefined } as never);
    expect(model.issues.length).toBeGreaterThan(0);
    expect(model.pluginId).toBe('p');
  });

  it('offers the dashboard and timezone pickers for strings only', () => {
    const model = parseSettingsSchema(
      schemaItem('p', {
        properties: {
          home: {
            type: 'string',
            'x-grafana-widget': 'dashboard-picker',
            oneOf: [{ const: 'global-home', title: 'Grafana home' }],
          },
          zone: { type: 'string', 'x-grafana-widget': 'timezone' },
          count: { type: 'integer', 'x-grafana-widget': 'timezone' },
        },
      })
    );
    expect(model.fieldsByKey.home).toMatchObject({
      kind: 'dashboard-picker',
      options: [{ value: 'global-home', label: 'Grafana home' }],
    });
    expect(model.fieldsByKey.zone.kind).toBe('timezone');
    expect(model.fieldsByKey.count.kind).toBe('number');
    expect(model.issues.map((issue) => issue.path)).toEqual(['count']);
  });

  it('parses a bare JSON schema under the id it is given', () => {
    const model = parseSettingsJsonSchema('preferences.grafana.app/preferences', {
      spec: { properties: { theme: { type: 'string' } } },
    });
    expect(model.pluginId).toBe('preferences.grafana.app/preferences');
    expect(model.fields.map((field) => field.key)).toEqual(['theme']);
  });

  it('reports a placement left in the schema: it belongs in plugin.json now', () => {
    const model = parseSettingsSchema(schemaItem('p', { 'x-grafana-settings': { group: 'ai' }, properties: {} }));
    expect(model.issues.map((issue) => issue.message).join('\n')).toContain('x-grafana-settings');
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

    it('reads the title from the schema', () => {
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
      expect(reasons('').join('\n')).toContain('x-grafana-settings');
    });
  });

  it('accepts and ignores x-grafana-scope silently', () => {
    const model = parseSettingsSchema(
      schemaItem('p', { properties: { a: { type: 'string', 'x-grafana-scope': { layers: ['stack'] } } } })
    );
    expect(model.issues).toEqual([]);
    expect(model.fields).toHaveLength(1);
  });

  it('uses plain defaults by type and format when no widget is given', () => {
    const model = parseSettingsSchema(
      schemaItem('p', {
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
      })
    );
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

  it('gives a plugin component its frozen schema node', () => {
    const node = { type: 'object', title: 'Rules', 'x-grafana-escape': { component: 'acme-app/rules' } };
    const model = parseSettingsSchema(schemaItem('p', { properties: { rules: node } }));
    const schema = model.fieldsByKey.rules.escape?.schema;
    expect(schema).toEqual(node);
    expect(schema).not.toBe(node);
    expect(Object.isFrozen(schema)).toBe(true);
    expect(Object.isFrozen(schema?.['x-grafana-escape'])).toBe(true);
  });

  describe('x-grafana-options-from', () => {
    const parse = (properties: Record<string, object>, secureValues?: Array<{ key: string }>) =>
      parseSettingsSchema(schemaItem('p', { properties }, secureValues));
    const region = { type: 'string' };

    it('makes a select of a string or number, and a closed multi-select of an array', () => {
      const model = parse({
        region,
        cluster: {
          type: 'string',
          'x-grafana-options-from': { path: '/clusters', params: { region: 'region' }, value: 'id', label: 'name' },
        },
        explicit: { type: 'string', 'x-grafana-widget': 'select', 'x-grafana-options-from': { path: '/a' } },
        size: { type: 'integer', 'x-grafana-options-from': { path: '/sizes', description: 'help' } },
        tags: { type: 'array', items: { type: 'string' }, 'x-grafana-options-from': { path: '/tags' } },
        ports: { type: 'array', items: { type: 'number' }, 'x-grafana-options-from': { path: '/ports' } },
      });
      expect(model.issues).toEqual([]);
      expect(Object.fromEntries(model.fields.map((f) => [f.key, f.kind]))).toEqual({
        region: 'text',
        cluster: 'select',
        explicit: 'select',
        size: 'select',
        tags: 'multi-select',
        ports: 'multi-select',
      });
      expect(model.fieldsByKey.cluster.optionsFrom).toEqual({
        path: '/clusters',
        params: [{ name: 'region', key: 'region' }],
        valueKey: 'id',
        labelKey: 'name',
        descriptionKey: undefined,
        valueType: 'string',
      });
      expect(model.fieldsByKey.size.optionsFrom).toMatchObject({
        valueKey: 'value',
        labelKey: 'label',
        descriptionKey: 'help',
        valueType: 'integer',
      });
      expect(model.fieldsByKey.ports.optionsFrom?.valueType).toBe('number');
      // The list is the plugin's: no free values, and no static options to check against
      expect(model.fieldsByKey.tags.allowCustomValues).toBeUndefined();
      expect(model.fieldsByKey.tags.options).toBeUndefined();
    });

    it.each([
      ['an unsafe path', { type: 'string', 'x-grafana-options-from': { path: '/a/../b' } }, 'plain path'],
      ['a query in the path', { type: 'string', 'x-grafana-options-from': { path: '/a?x=1' } }, 'plain path'],
      ['no path', { type: 'string', 'x-grafana-options-from': {} }, 'plain path'],
      ['a boolean', { type: 'boolean', 'x-grafana-options-from': { path: '/a' } }, 'applies to strings'],
      ['enum as well', { type: 'string', enum: ['a'], 'x-grafana-options-from': { path: '/a' } }, 'enum or oneOf'],
      [
        'another widget',
        { type: 'string', 'x-grafana-widget': 'radio', 'x-grafana-options-from': { path: '/a' } },
        'select widget',
      ],
      [
        'an unknown property',
        { type: 'string', 'x-grafana-options-from': { path: '/a', params: { r: 'ghost' } } },
        'root property',
      ],
      [
        'a secret',
        { type: 'string', 'x-grafana-options-from': { path: '/a', params: { k: 'apiKey' } } },
        'not a secret',
      ],
      [
        'a bad param name',
        { type: 'string', 'x-grafana-options-from': { path: '/a', params: { 'a b': 'region' } } },
        'plain name',
      ],
      ['a bad item key', { type: 'string', 'x-grafana-options-from': { path: '/a', label: 5 } }, 'label must'],
    ])('ignores it with %s and says why', (_name, node, fragment) => {
      const model = parse({ region, apiKey: { type: 'string', writeOnly: true }, field: node }, [{ key: 'apiKey' }]);
      expect(model.fieldsByKey.field?.optionsFrom).toBeUndefined();
      expect(
        model.issues
          .filter((i) => i.path === 'field')
          .map((i) => i.message)
          .join('\n')
      ).toContain(fragment);
    });

    it('skips an array of numbers whose options-from was ignored, like one without choices', () => {
      const model = parse({
        ports: { type: 'array', items: { type: 'number' }, 'x-grafana-options-from': { path: '/a?b' } },
      });
      expect(model.fieldsByKey.ports).toBeUndefined();
    });
  });
});
