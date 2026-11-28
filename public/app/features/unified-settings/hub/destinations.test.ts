import { contextSrv } from 'app/core/services/context_srv';
import { isOnPrem } from 'app/core/utils/isOnPrem';

import { type SettingsDestination, type SettingsSchemaSummary } from '../types';

import { buildDestinations, destinationsFromSchema, destinationUrl, groupDestinations } from './destinations';

jest.mock('app/core/utils/isOnPrem', () => ({ isOnPrem: jest.fn(() => true) }));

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

describe('plugin sections, requires and env', () => {
  const url = '/a/grafana-llm-app';
  const sectioned = (
    pages: unknown[],
    sections: unknown = [
      { id: 'one', title: 'One' },
      { id: 'two', title: 'Two' },
    ]
  ) => schemaItem({ form: false, sections, pages });
  const build = (item: SettingsSchemaSummary) =>
    buildDestinations({ manifest: [], schemas: [item], isInstalled: () => true });

  afterEach(() => {
    jest.restoreAllMocks();
    jest.mocked(isOnPrem).mockReturnValue(true);
  });

  it('sets the section and its title, and lists pages without one first, then section by section as declared', () => {
    const result = build(
      sectioned([
        { id: 'z2', section: 'two', title: 'Z2', url },
        { id: 'a1', section: 'one', title: 'B first declared', url },
        { id: 'loose', title: 'Loose', url },
        { id: 'a2', section: 'one', title: 'A second declared', url },
      ])
    );
    expect(result.map((d) => [d.pageId, d.section, d.sectionTitle])).toEqual([
      ['loose', undefined, undefined],
      ['a1', 'one', 'One'],
      ['a2', 'one', 'One'],
      ['z2', 'two', 'Two'],
    ]);
  });

  it('drops the section of a page that names one the plugin did not declare, and keeps the page', () => {
    const result = destinationsFromSchema(sectioned([{ id: 'x', section: 'ghost', title: 'X', url }]));
    expect(result).toHaveLength(1);
    expect(result[0]).toMatchObject({ pageId: 'x', section: undefined, sectionTitle: undefined });
  });

  it('ignores malformed sections, duplicates and anything past ten, and truncates long titles', () => {
    const many = Array.from({ length: 14 }, (_, index) => ({ id: `s${index}`, title: `S${index}` }));
    const result = destinationsFromSchema(
      sectioned(
        [
          { id: 'a', section: 'Upper', title: 'A', url },
          { id: 'b', section: 's11', title: 'B', url },
          { id: 'c', section: 's1', title: 'C', url },
        ],
        [
          { id: 'Upper', title: 'No' },
          { id: '-x', title: 'No' },
          { id: 'ok' },
          'junk',
          ...many,
          { id: 's1', title: 'Dup' },
        ]
      )
    );
    expect(result.map((d) => d.section)).toEqual([undefined, undefined, 's1']);
    expect(result[2].sectionTitle).toBe('S1');
    expect(
      destinationsFromSchema(
        sectioned([{ id: 'a', section: 'long', title: 'A', url }], [{ id: 'long', title: 'T'.repeat(300) }])
      )[0].sectionTitle
    ).toHaveLength(100);
  });

  it('lists a page that requires an action only for a user who has it', () => {
    const pages = [
      { id: 'open', title: 'Open', url },
      { id: 'rules', title: 'Rules', url, requires: 'rules.user:read' },
    ];
    const has = jest.spyOn(contextSrv, 'hasPermission');

    has.mockReturnValue(false);
    expect(build(sectioned(pages)).map((d) => d.pageId)).toEqual(['open']);
    has.mockImplementation((action) => action === 'rules.user:read');
    expect(build(sectioned(pages)).map((d) => d.pageId)).toEqual(['open', 'rules']);
  });

  it('lists a page that requires any one of several actions when the user has one of them', () => {
    const pages = [{ id: 'multi', title: 'Multi', url, requires: ['a:read', 'b:read'] }];
    const has = jest.spyOn(contextSrv, 'hasPermission');

    has.mockReturnValue(false);
    expect(build(sectioned(pages))).toHaveLength(0);
    has.mockImplementation((action) => action === 'b:read');
    expect(build(sectioned(pages)).map((d) => d.pageId)).toEqual(['multi']);
  });

  it('lists a page limited to cloud or to on-prem only there', () => {
    const pages = [
      { id: 'cloud', title: 'Cloud', url, env: 'cloud' },
      { id: 'onprem', title: 'On-prem', url, env: 'onprem' },
      { id: 'both', title: 'Both', url },
    ];
    jest.mocked(isOnPrem).mockReturnValue(false);
    expect(
      build(sectioned(pages))
        .map((d) => d.pageId)
        .sort()
    ).toEqual(['both', 'cloud']);
    jest.mocked(isOnPrem).mockReturnValue(true);
    expect(
      build(sectioned(pages))
        .map((d) => d.pageId)
        .sort()
    ).toEqual(['both', 'onprem']);
  });

  it('leaves out a page whose condition cannot be read, rather than showing it to everyone', () => {
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
    const result = build(
      sectioned([
        { id: 'a', title: 'A', url, requires: 'has space' },
        { id: 'b', title: 'B', url, requires: 7 },
        { id: 'e1', title: 'E1', url, requires: ['ok:read', 'has space'] },
        { id: 'e2', title: 'E2', url, requires: ['a', 'b', 'c', 'd', 'e', 'f'] },
        { id: 'e3', title: 'E3', url, requires: [] },
        { id: 'c', title: 'C', url, env: 'Cloud' },
        { id: 'd', title: 'D', url },
      ])
    );
    expect(result.map((d) => d.pageId)).toEqual(['d']);
  });
});

describe('page paths', () => {
  const url = '/a/grafana-llm-app/settings/skills';
  const paths = (value: unknown) =>
    destinationsFromSchema(
      schemaItem({ form: false, pages: [{ id: 'skills', title: 'Skills', url, paths: value }] })
    )[0].paths;

  it('keeps own-plugin aliases, and drops the ones that point elsewhere', () => {
    expect(
      paths([
        '/a/grafana-llm-app/settings/agent-skills',
        '/a/other-app/x',
        'https://example.com/a/grafana-llm-app',
        7,
        '/plugins/grafana-llm-app/../x',
      ])
    ).toEqual(['/a/grafana-llm-app/settings/agent-skills']);
  });

  it('keeps at most five, and none when there is nothing usable', () => {
    const many = Array.from({ length: 8 }, (_, index) => `/a/grafana-llm-app/p${index}`);
    expect(paths(many)).toHaveLength(5);
    expect(paths(['/a/other-app'])).toBeUndefined();
    expect(paths('/a/grafana-llm-app/x')).toBeUndefined();
  });
});
