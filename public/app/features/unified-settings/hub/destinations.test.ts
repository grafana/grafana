import { type SettingsDestination, type SettingsSchemaSummary } from '../types';

import { buildDestinations, destinationsFromSchema, destinationUrl, groupDestinations } from './destinations';

const manifestEntry = (overrides: Partial<SettingsDestination>): SettingsDestination => ({
  id: 'p/page',
  pluginId: 'p',
  pageId: 'page',
  title: 'Page',
  group: 'apps',
  source: { kind: 'link', url: '/a/p/settings' },
  ...overrides,
});

// What the server's summary list sends: the root annotation verbatim, plus the schema's title and description
const schemaItem = (
  placement: SettingsSchemaSummary['placement'],
  pluginId = 'grafana-llm-app'
): SettingsSchemaSummary => ({
  pluginId,
  name: 'LLM plugin',
  placement,
});

describe('destinationsFromSchema', () => {
  const first = (placement: SettingsSchemaSummary['placement']) => destinationsFromSchema(schemaItem(placement))[0];

  it('reads placement from the summary and falls back to the plugin name', () => {
    expect(
      first({ title: 'LLM', description: 'Configure providers', group: 'ai', weight: 10, keywords: ['openai'] })
    ).toMatchObject({
      id: 'grafana-llm-app/settings',
      title: 'LLM',
      description: 'Configure providers',
      group: 'ai',
      weight: 10,
      keywords: ['openai'],
      source: { kind: 'schema' },
    });
    expect(first({}).title).toBe('LLM plugin');
  });

  it('lists a schema with an unknown or malformed placement in the catch-all group instead of dropping it', () => {
    expect(first({ group: 'nonsense' }).group).toBe('apps');
    expect(first({ group: 7, weight: 'heavy', icon: 'not-an-icon' })).toMatchObject({
      group: 'apps',
      weight: undefined,
      icon: undefined,
    });
    expect(destinationsFromSchema({ ...schemaItem({}), placement: undefined as never })).toHaveLength(1);
  });

  it('adds the plugin pages as link destinations, in the plugin group, and drops the form on request', () => {
    const result = destinationsFromSchema(
      schemaItem({
        group: 'observability',
        weight: 5,
        form: false,
        pages: [
          { id: 'tokens', title: 'Access tokens', url: '/a/grafana-llm-app/settings/tokens', weight: 2 },
          { id: 'plain', title: 'Plain', url: '/plugins/grafana-llm-app?page=config' },
        ],
      })
    );
    expect(result.map((destination) => [destination.id, destination.group, destination.weight])).toEqual([
      ['grafana-llm-app/tokens', 'observability', 2],
      ['grafana-llm-app/plain', 'observability', 5],
    ]);
    expect(result[0].source).toEqual({ kind: 'link', url: '/a/grafana-llm-app/settings/tokens' });
  });

  it('refuses pages that point outside the plugin, and malformed ones', () => {
    const result = destinationsFromSchema(
      schemaItem({
        pages: [
          { id: 'other', title: 'Other plugin', url: '/a/grafana-other-app/settings' },
          { id: 'prefix', title: 'Prefix trick', url: '/a/grafana-llm-app-evil/settings' },
          { id: 'offsite', title: 'Offsite', url: 'https://example.com/a/grafana-llm-app' },
          { id: 'js', title: 'Script', url: 'javascript:alert(1)' },
          { id: 'bad id', title: 'Bad id', url: '/a/grafana-llm-app' },
          { id: 'untitled', url: '/a/grafana-llm-app' },
          'nonsense',
          { id: 'ok', title: 'Fine', url: '/a/grafana-llm-app' },
        ],
      })
    );
    expect(result.map((destination) => destination.pageId)).toEqual(['settings', 'ok']);
  });
});

describe('destinationsFromSchema limits', () => {
  it('keeps the first of two pages with the same id, caps the page count and truncates long text', () => {
    const pages = Array.from({ length: 80 }, (_, index) => ({
      id: `p${index}`,
      title: 'T'.repeat(500),
      description: 'D'.repeat(5000),
      url: '/a/grafana-llm-app',
    }));
    const result = destinationsFromSchema(
      schemaItem({
        form: false,
        pages: [
          { id: 'dup', title: 'First', url: '/a/grafana-llm-app' },
          { id: 'dup', title: 'Second', url: '/a/grafana-llm-app' },
          ...pages,
        ],
      })
    );
    expect(result).toHaveLength(50);
    expect(result[0].title).toBe('First');
    expect(result[1].title).toHaveLength(200);
    expect(result[1].description).toHaveLength(2000);
  });
});

describe('buildDestinations', () => {
  const installed = new Set(['p', 'grafana-llm-app']);
  const isInstalled = (id: string) => installed.has(id);

  it('drops manifest entries for plugins that are not installed', () => {
    const result = buildDestinations({
      manifest: [manifestEntry({}), manifestEntry({ id: 'gone/page', pluginId: 'gone' })],
      schemas: [],
      isInstalled,
    });
    expect(result.map((destination) => destination.id)).toEqual(['p/page']);
  });

  it('lets a schema destination replace a manifest entry with the same id', () => {
    const result = buildDestinations({
      manifest: [manifestEntry({ id: 'grafana-llm-app/settings', pluginId: 'grafana-llm-app', title: 'Old' })],
      schemas: [schemaItem({ title: 'New' })],
      isInstalled,
    });
    expect(result).toHaveLength(1);
    expect(result[0]).toMatchObject({ title: 'New', source: { kind: 'schema' } });
  });

  it('orders by topic, then weight, then title', () => {
    const result = buildDestinations({
      manifest: [
        manifestEntry({ id: 'p/a', pageId: 'a', title: 'Zed', group: 'ai', weight: 5 }),
        manifestEntry({ id: 'p/b', pageId: 'b', title: 'Alpha', group: 'ai', weight: 5 }),
        manifestEntry({ id: 'p/c', pageId: 'c', title: 'First', group: 'ai', weight: 1 }),
        manifestEntry({ id: 'p/d', pageId: 'd', title: 'Sec', group: 'security' }),
      ],
      schemas: [],
      isInstalled,
    });
    expect(result.map((destination) => destination.pageId)).toEqual(['c', 'b', 'a', 'd']);
  });
});

describe('buildDestinations ordering of plugin pages', () => {
  it("keeps a plugin's pages together even when another plugin's weights fall between them", () => {
    const page = (pluginId: string, pageId: string, weight: number) =>
      manifestEntry({ id: `${pluginId}/${pageId}`, pluginId, pageId, title: pageId, weight });
    const result = buildDestinations({
      manifest: [page('b', 'one', 10), page('a', 'second', 30), page('a', 'first', 5), page('b', 'two', 40)],
      schemas: [],
      isInstalled: () => true,
    });
    expect(result.map((destination) => destination.id)).toEqual(['a/first', 'a/second', 'b/one', 'b/two']);
  });
});

describe('destinationUrl', () => {
  it('routes each source kind to where it renders', () => {
    expect(destinationUrl(manifestEntry({}))).toBe('/a/p/settings');
    expect(destinationUrl(manifestEntry({ source: { kind: 'configPage', configPageId: 'cfg' } }))).toBe(
      '/admin/plugin-settings/p/cfg'
    );
    expect(destinationUrl(manifestEntry({ source: { kind: 'schema' } }))).toBe('/admin/plugin-settings/p');
  });
});

describe('groupDestinations', () => {
  it('returns only topics that have destinations, in topic order', () => {
    const groups = groupDestinations([
      manifestEntry({ id: 'p/1', group: 'security' }),
      manifestEntry({ id: 'p/2', group: 'ai' }),
    ]);
    expect(groups.map((group) => group.id)).toEqual(['ai', 'security']);
  });
});
