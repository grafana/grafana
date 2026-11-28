import { type SettingsDestination, type SettingsSchemaItem } from '../types';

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

const schema: SettingsSchemaItem = {
  pluginId: 'p',
  name: 'Plugin P',
  placement: {},
  schema: {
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
};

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
  [schema]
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
