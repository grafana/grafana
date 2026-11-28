import { type SettingsDestination, type SettingsSchemaItem } from '../types';

import { buildDestinations, destinationFromSchema, destinationUrl, groupDestinations } from './destinations';

const manifestEntry = (overrides: Partial<SettingsDestination>): SettingsDestination => ({
  id: 'p/page',
  pluginId: 'p',
  pageId: 'page',
  title: 'Page',
  group: 'apps',
  source: { kind: 'link', url: '/a/p/settings' },
  ...overrides,
});

const schemaItem = (spec: Record<string, unknown>, pluginId = 'grafana-llm-app'): SettingsSchemaItem => ({
  pluginId,
  name: 'LLM plugin',
  schema: { spec },
});

describe('destinationFromSchema', () => {
  it('reads placement from the root annotation and falls back to the schema and plugin names', () => {
    const placed = destinationFromSchema(
      schemaItem({
        title: 'LLM',
        description: 'Configure providers',
        'x-grafana-settings': { group: 'ai', weight: 10, keywords: ['openai'], icon: 'ai-sparkle' },
      })
    );
    expect(placed).toMatchObject({
      id: 'grafana-llm-app/settings',
      title: 'LLM',
      description: 'Configure providers',
      group: 'ai',
      weight: 10,
      keywords: ['openai'],
      source: { kind: 'schema' },
    });

    expect(destinationFromSchema(schemaItem({})).title).toBe('LLM plugin');
  });

  it('lists a schema with an unknown or missing group in the catch-all group instead of dropping it', () => {
    expect(destinationFromSchema(schemaItem({ 'x-grafana-settings': { group: 'nonsense' } })).group).toBe('apps');
    expect(destinationFromSchema(schemaItem({ 'x-grafana-settings': 'oops' })).group).toBe('apps');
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
