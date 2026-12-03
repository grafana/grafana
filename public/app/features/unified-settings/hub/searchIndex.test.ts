import { type SettingsSchema } from '@grafana/runtime/internal';

import { type SettingsDestination } from '../types';

import { buildSearchIndex, searchSettings } from './searchIndex';

const destination = (overrides: Partial<SettingsDestination>): SettingsDestination => ({
  id: 'p/settings',
  pluginId: 'p',
  pageId: 'settings',
  title: 'Plugin P',
  group: 'apps',
  source: { kind: 'schema' },
  ...overrides,
});

const schemaOf = (pluginId: string): SettingsSchema => ({
  kind: 'SettingsSchema',
  apiVersion: 'plugins.grafana.app/v0alpha1',
  metadata: { name: pluginId, namespace: 'default' },
  status: {},
  spec: {
    pluginId,
    version: '1.0.0',
    settings: {
      spec: {
        type: 'object',
        'x-grafana-sections': [{ id: 'auth', title: 'Authentication' }],
        properties: {
          apiToken: {
            type: 'string',
            title: 'API token',
            description: 'Used to call the service',
            writeOnly: true,
            'x-grafana-section': 'auth',
            'x-grafana-keywords': ['credential'],
          },
          retries: { type: 'integer', title: 'Retries', description: 'Repeats a failed token refresh' },
        },
      },
      secureValues: [{ key: 'apiToken' }],
    },
  },
});

const index = buildSearchIndex(
  [{ id: 'org-settings', title: 'Default preferences', section: 'General', url: '/org' }],
  [
    destination({}),
    destination({
      id: 'p/other',
      pageId: 'other',
      title: 'Remote settings',
      source: { kind: 'link', url: '/a/p/remote' },
    }),
  ],
  // A schema whose plugin lists no form has no page for its fields
  [schemaOf('p'), schemaOf('formless')]
);

describe('searchSettings', () => {
  it('finds a field by its keyword and links to it inside the form page of its plugin', () => {
    const [result] = searchSettings(index, 'credential');
    expect(result).toMatchObject({
      kind: 'field',
      title: 'API token',
      url: '/admin/plugin-settings/p#apiToken',
      context: 'Plugin P / Authentication',
    });
  });

  it('requires every term, and ranks a title match above a description match', () => {
    const results = searchSettings(index, 'token');
    expect(results.map((result) => result.title)).toEqual(['API token', 'Retries']);
    expect(searchSettings(index, 'token credential').map((result) => result.title)).toEqual(['API token']);
    expect(searchSettings(index, 'token nothing')).toEqual([]);
  });

  it('searches core destinations too and returns nothing for a blank query', () => {
    expect(searchSettings(index, 'preferences')[0]).toMatchObject({ kind: 'core', url: '/org' });
    expect(searchSettings(index, '   ')).toEqual([]);
  });

  it('leaves out the fields of a plugin that lists no form', () => {
    expect(searchSettings(index, 'retries').map((result) => result.url)).toEqual(['/admin/plugin-settings/p#retries']);
  });
});

describe('sectioned destinations', () => {
  it('say which plugin and section a page is in, and can be found by the section', () => {
    const items = buildSearchIndex(
      [],
      [
        destination({
          id: 'ai/rules',
          pluginId: 'ai',
          pluginName: 'Assistant',
          title: 'Rules',
          source: { kind: 'link', url: '/a/ai/rules' },
          section: 'custom',
          sectionTitle: 'Customize',
        }),
      ],
      []
    );
    expect(items[0].context).toBe('Assistant · Customize');
    expect(searchSettings(items, 'customize').map((item) => item.id)).toEqual(['ai/rules']);
  });
});

describe('tags', () => {
  const schema = schemaOf('p');
  schema.spec.settings.spec.properties.retries['x-grafana-tags'] = ['Reliability', 'acme'];
  // The form is placed by a page with a title of its own, and the other page has no section
  const items = buildSearchIndex(
    [],
    [
      destination({ pluginName: 'Acme', title: 'Connection' }),
      destination({
        id: 'p/other',
        pageId: 'other',
        pluginName: 'Acme',
        title: 'Remote settings',
        source: { kind: 'link', url: '/a/p/remote' },
      }),
    ],
    [schema]
  );

  it('give every page, section and field its plugin name, so the name finds them all', () => {
    expect(searchSettings(items, 'acme').map((item) => item.id)).toEqual([
      'p/settings',
      'p/other',
      'p#apiToken',
      'p#section:auth',
      'p#retries',
    ]);
  });

  it('add the tags a field declares, listing a tag only once', () => {
    expect(searchSettings(items, 'reliability')).toEqual([
      expect.objectContaining({ id: 'p#retries', tags: ['Acme', 'Reliability'] }),
    ]);
  });
});

describe('results that would read the same', () => {
  it('are told apart by their field key, and others are left as they are', () => {
    const schema = schemaOf('p');
    schema.spec.settings.spec = {
      type: 'object',
      properties: {
        apiKey: { type: 'string', title: 'API Key' },
        backupKey: { type: 'string', title: 'API Key' },
        retries: { type: 'integer', title: 'Retries' },
      },
    };
    const items = buildSearchIndex([], [destination({})], [schema]);
    const contexts = Object.fromEntries(
      items.filter((item) => item.kind === 'field').map((item) => [item.id, item.context])
    );
    expect(contexts).toEqual({
      'p#apiKey': 'Plugin P · apiKey',
      'p#backupKey': 'Plugin P · backupKey',
      'p#retries': 'Plugin P',
    });
  });
});
