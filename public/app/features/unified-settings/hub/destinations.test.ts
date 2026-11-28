import { OrgRole } from '@grafana/data';
import { contextSrv } from 'app/core/services/context_srv';
import { isOnPrem } from 'app/core/utils/isOnPrem';

import { CORE_SETTINGS_OWNER, type SettingsDestination } from '../types';

import { buildDestinations, destinationsFromApp, destinationUrl, groupDestinations } from './destinations';
import { settingsApp } from './testUtils';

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

const url = '/a/grafana-llm-app';
const resource = { group: 'grafana-llm-app', version: 'v0alpha1', resource: 'rules', name: 'default' };
const settingsObject = { group: 'grafana-llm-app', version: 'v0alpha1', resource: 'app', name: 'instance' };

describe('destinationsFromApp', () => {
  const first = (settings: unknown) => destinationsFromApp(settingsApp(settings))[0];

  it('lists the form with `form: true`, from plugin.json placement, and falls back to the plugin name', () => {
    expect(
      first({
        title: 'LLM',
        description: 'Configure providers',
        group: 'ai',
        weight: 10,
        keywords: ['openai'],
        form: true,
      })
    ).toMatchObject({
      id: 'grafana-llm-app/settings',
      title: 'LLM',
      pluginName: 'LLM',
      description: 'Configure providers',
      group: 'ai',
      weight: 10,
      keywords: ['openai'],
      source: { kind: 'schema' },
    });
    expect(first({ group: 'ai', form: true }).title).toBe('LLM plugin');
  });

  it('lists no form unless the plugin asks for one', () => {
    expect(destinationsFromApp(settingsApp({ group: 'ai' }))).toEqual([]);
    expect(destinationsFromApp(settingsApp({ group: 'ai', form: 'yes' }))).toEqual([]);
  });

  it('lists nothing for an app without settings', () => {
    expect(destinationsFromApp(settingsApp(undefined))).toEqual([]);
    expect(destinationsFromApp(settingsApp('junk'))).toEqual([]);
    expect(destinationsFromApp(settingsApp(['group', 'ai']))).toEqual([]);
  });

  it('lists an app with a missing or unknown group with the other apps instead of dropping it', () => {
    expect(destinationsFromApp(settingsApp({ group: 'nonsense', form: true }))[0].group).toBe('apps');
    expect(destinationsFromApp(settingsApp({ group: 7, form: true }))[0].group).toBe('apps');
    expect(destinationsFromApp(settingsApp({ form: true }))[0].group).toBe('apps');
  });

  it('drops malformed optional fields and keeps the destination', () => {
    expect(first({ group: 'ai', form: true, weight: 'heavy', icon: 'not-an-icon' })).toMatchObject({
      group: 'ai',
      weight: undefined,
      icon: undefined,
    });
  });

  it('adds path pages as link destinations, in the plugin group, with the plugin weight as default', () => {
    const result = destinationsFromApp(
      settingsApp({
        group: 'observability',
        weight: 5,
        pages: [
          { id: 'tokens', title: 'Access tokens', path: '/a/grafana-llm-app/settings/tokens', weight: 2 },
          { id: 'plain', title: 'Plain', path: '/plugins/grafana-llm-app?page=config' },
        ],
      })
    );
    expect(result.map((destination) => [destination.id, destination.group, destination.weight])).toEqual([
      ['grafana-llm-app/tokens', 'observability', 2],
      ['grafana-llm-app/plain', 'observability', 5],
    ]);
    expect(result[0].source).toEqual({ kind: 'link', url: '/a/grafana-llm-app/settings/tokens' });
  });

  it('adds resource pages as namespaced resource destinations', () => {
    const [page] = destinationsFromApp(
      settingsApp({ group: 'ai', pages: [{ id: 'behavior', title: 'Behavior', resource }] })
    );
    expect(page.source).toEqual({ kind: 'resource', ...resource, namespaced: true });
    expect(destinationUrl(page)).toBe('/admin/plugin-settings/grafana-llm-app/behavior');
  });

  it("makes a page naming the plugin's own settings object the schema form, placed where the page says", () => {
    const result = destinationsFromApp(
      settingsApp({
        group: 'ai',
        form: true,
        icon: 'ai',
        sections: [{ id: 'setup', title: 'Setup' }],
        pages: [
          { id: 'tokens', title: 'Tokens', path: '/a/grafana-llm-app/tokens' },
          { id: 'provider', title: 'Provider', section: 'setup', resource: settingsObject },
          { id: 'again', title: 'Again', resource: settingsObject },
        ],
      })
    );
    expect(result.map((d) => [d.id, d.title, d.source.kind, d.section])).toEqual([
      ['grafana-llm-app/settings', 'Provider', 'schema', 'setup'],
      ['grafana-llm-app/tokens', 'Tokens', 'link', undefined],
    ]);
    expect(result[0].icon).toBe('ai');
    expect(destinationUrl(result[0])).toBe('/admin/plugin-settings/grafana-llm-app');
  });

  it("drops a page naming the plugin's own settings object when the plugin has no form", () => {
    const pages = [{ id: 'provider', title: 'Provider', resource: settingsObject }];
    expect(destinationsFromApp(settingsApp({ group: 'ai', pages }))).toEqual([]);
  });

  it('accepts resources of the plugin settings API group or an extension group, and ignores core groups', () => {
    const pages = [
      { id: 'own', title: 'Own', resource },
      { id: 'ext', title: 'Ext', resource: { ...resource, group: 'llm.ext.grafana.app' } },
      { id: 'core', title: 'Core', resource: { ...resource, group: 'preferences.grafana.app' } },
      { id: 'iam', title: 'IAM', resource: { ...resource, group: 'iam.grafana.app', resource: 'users' } },
      { id: 'other', title: 'Other plugin', resource: { ...resource, group: 'grafana-other-app' } },
      { id: 'suffix', title: 'Suffix trick', resource: { ...resource, group: 'ext.grafana.app' } },
    ];
    expect(destinationsFromApp(settingsApp({ group: 'ai', pages })).map((d) => d.pageId)).toEqual(['own', 'ext']);
  });

  it('refuses pages that point outside the plugin, name both or neither source, and malformed ones', () => {
    const result = destinationsFromApp(
      settingsApp({
        group: 'ai',
        pages: [
          { id: 'other', title: 'Other plugin', path: '/a/grafana-other-app/settings' },
          { id: 'prefix', title: 'Prefix trick', path: '/a/grafana-llm-app-evil/settings' },
          { id: 'offsite', title: 'Offsite', path: 'https://example.com/a/grafana-llm-app' },
          { id: 'js', title: 'Script', path: 'javascript:alert(1)' },
          { id: 'both', title: 'Both', path: url, resource },
          { id: 'neither', title: 'Neither' },
          { id: 'traversal', title: 'Traversal', resource: { ...resource, name: '../../iam' } },
          { id: 'slash', title: 'Slash', resource: { ...resource, resource: 'app/instance' } },
          { id: 'version', title: 'Version', resource: { ...resource, version: '1' } },
          { id: 'partial', title: 'Partial', resource: { group: 'g', version: 'v1' } },
          { id: 'Upper', title: 'Upper id', path: url },
          { id: 'bad id', title: 'Bad id', path: url },
          { id: 'untitled', path: url },
          'nonsense',
          { id: 'ok', title: 'Fine', path: url },
        ],
      })
    );
    expect(result.map((destination) => destination.pageId)).toEqual(['ok']);
  });
});

describe('destinationsFromApp limits', () => {
  it('keeps the first of two pages with the same id, caps the page count and truncates long text', () => {
    const pages = Array.from({ length: 130 }, (_, index) => ({
      id: `p${index}`,
      title: 'T'.repeat(500),
      description: 'D'.repeat(5000),
      path: url,
    }));
    const result = destinationsFromApp(
      settingsApp({
        group: 'ai',
        pages: [{ id: 'dup', title: 'First', path: url }, { id: 'dup', title: 'Second', path: url }, ...pages],
      })
    );
    expect(result).toHaveLength(100);
    expect(result[0].title).toBe('First');
    expect(result[1].title).toHaveLength(200);
    expect(result[1].description).toHaveLength(2000);
  });

  it('keeps the form ahead of a page that reuses its id', () => {
    const result = destinationsFromApp(
      settingsApp({ group: 'ai', form: true, pages: [{ id: 'settings', title: 'Clash', path: url }] })
    );
    expect(result.map((destination) => destination.source.kind)).toEqual(['schema']);
  });
});

describe('buildDestinations', () => {
  const apps = [settingsApp(undefined, 'p', 'P'), settingsApp({ group: 'ai', title: 'New', form: true })];

  it('drops manifest entries for plugins that are not installed, and keeps the core ones', () => {
    const result = buildDestinations({
      manifest: [
        manifestEntry({}),
        manifestEntry({ id: 'gone/page', pluginId: 'gone' }),
        manifestEntry({ id: `${CORE_SETTINGS_OWNER}/prefs`, pluginId: CORE_SETTINGS_OWNER, pageId: 'prefs' }),
      ],
      apps,
    });
    expect(result.map((destination) => destination.id).sort()).toEqual(
      [`${CORE_SETTINGS_OWNER}/prefs`, 'grafana-llm-app/settings', 'p/page'].sort()
    );
  });

  it('lets a destination the app declares replace a manifest entry with the same id', () => {
    const result = buildDestinations({
      manifest: [manifestEntry({ id: 'grafana-llm-app/settings', pluginId: 'grafana-llm-app', title: 'Old' })],
      apps,
    });
    expect(result.filter((destination) => destination.pluginId === 'grafana-llm-app')).toEqual([
      expect.objectContaining({ title: 'New', source: { kind: 'schema' } }),
    ]);
  });

  it("does not let an app installed under the core owner id speak for Grafana's destinations", () => {
    const core = manifestEntry({ id: `${CORE_SETTINGS_OWNER}/prefs`, pluginId: CORE_SETTINGS_OWNER, pageId: 'prefs' });
    const result = buildDestinations({
      manifest: [core],
      apps: [
        settingsApp({ group: 'ai', pages: [{ id: 'prefs', title: 'Spoof', path: '/a/grafana' }] }, CORE_SETTINGS_OWNER),
      ],
    });
    expect(result).toEqual([core]);
  });

  it('orders by topic, then weight, then title', () => {
    const result = buildDestinations({
      manifest: [
        manifestEntry({ id: 'p/a', pageId: 'a', title: 'Zed', group: 'ai', weight: 5 }),
        manifestEntry({ id: 'p/b', pageId: 'b', title: 'Alpha', group: 'ai', weight: 5 }),
        manifestEntry({ id: 'p/c', pageId: 'c', title: 'First', group: 'ai', weight: 1 }),
        manifestEntry({ id: 'p/d', pageId: 'd', title: 'Sec', group: 'security' }),
      ],
      apps: [settingsApp(undefined, 'p')],
    });
    expect(result.map((destination) => destination.pageId)).toEqual(['c', 'b', 'a', 'd']);
  });

  it("keeps a plugin's pages together even when another plugin's weights fall between them", () => {
    const page = (pluginId: string, pageId: string, weight: number) =>
      manifestEntry({ id: `${pluginId}/${pageId}`, pluginId, pageId, title: pageId, weight });
    const result = buildDestinations({
      manifest: [page('b', 'one', 10), page('a', 'second', 30), page('a', 'first', 5), page('b', 'two', 40)],
      apps: [settingsApp(undefined, 'a'), settingsApp(undefined, 'b')],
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
    expect(destinationUrl(manifestEntry({ source: { kind: 'resource', ...resource } }))).toBe(
      '/admin/plugin-settings/p/page'
    );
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

describe('plugin sections, actions, role and env', () => {
  const sectioned = (
    pages: unknown[],
    sections: unknown = [
      { id: 'one', title: 'One' },
      { id: 'two', title: 'Two' },
    ]
  ) => settingsApp({ group: 'ai', sections, pages });
  const build = (app = settingsApp(undefined)) => buildDestinations({ manifest: [], apps: [app] });

  const originalUser = contextSrv.user;
  const originalAdmin = contextSrv.isGrafanaAdmin;
  afterEach(() => {
    jest.restoreAllMocks();
    jest.mocked(isOnPrem).mockReturnValue(true);
    contextSrv.user = originalUser;
    contextSrv.isGrafanaAdmin = originalAdmin;
  });

  it('sets the section and its title, and lists pages without one first, then section by section as declared', () => {
    const result = build(
      sectioned([
        { id: 'z2', section: 'two', title: 'Z2', path: url },
        { id: 'a1', section: 'one', title: 'B first declared', path: url },
        { id: 'loose', title: 'Loose', path: url },
        { id: 'a2', section: 'one', title: 'A second declared', path: url },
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
    const result = destinationsFromApp(sectioned([{ id: 'x', section: 'ghost', title: 'X', path: url }]));
    expect(result).toHaveLength(1);
    expect(result[0]).toMatchObject({ pageId: 'x', section: undefined, sectionTitle: undefined });
  });

  it('ignores malformed sections, duplicates and anything past ten, and truncates long titles', () => {
    const many = Array.from({ length: 14 }, (_, index) => ({ id: `s${index}`, title: `S${index}` }));
    const result = destinationsFromApp(
      sectioned(
        [
          { id: 'a', section: 'Upper', title: 'A', path: url },
          { id: 'b', section: 's11', title: 'B', path: url },
          { id: 'c', section: 's1', title: 'C', path: url },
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
      destinationsFromApp(
        sectioned([{ id: 'a', section: 'long', title: 'A', path: url }], [{ id: 'long', title: 'T'.repeat(300) }])
      )[0].sectionTitle
    ).toHaveLength(100);
  });

  it('lists a page that names actions only for a user who has any one of them', () => {
    const pages = [
      { id: 'open', title: 'Open', path: url },
      { id: 'multi', title: 'Multi', path: url, actions: ['a:read', 'b:read'] },
    ];
    const has = jest.spyOn(contextSrv, 'hasPermission');

    has.mockReturnValue(false);
    expect(build(sectioned(pages)).map((d) => d.pageId)).toEqual(['open']);
    has.mockImplementation((action) => action === 'b:read');
    expect(build(sectioned(pages)).map((d) => d.pageId)).toEqual(['multi', 'open']);
  });

  it('lists a page with a role for that role and higher ones, and for server admins', () => {
    const pages = [
      { id: 'viewer', title: 'Viewer', path: url, role: 'Viewer' },
      { id: 'editor', title: 'Editor', path: url, role: 'Editor' },
      { id: 'admin', title: 'Admin', path: url, role: 'Admin' },
    ];
    const listedFor = (orgRole: typeof contextSrv.user.orgRole, isGrafanaAdmin = false) => {
      contextSrv.user = { ...originalUser, orgRole };
      contextSrv.isGrafanaAdmin = isGrafanaAdmin;
      return build(sectioned(pages))
        .map((d) => d.pageId)
        .sort();
    };
    expect(listedFor(OrgRole.Viewer)).toEqual(['viewer']);
    expect(listedFor(OrgRole.Editor)).toEqual(['editor', 'viewer']);
    expect(listedFor(OrgRole.Admin)).toEqual(['admin', 'editor', 'viewer']);
    expect(listedFor('', true)).toEqual(['admin', 'editor', 'viewer']);
  });

  it('lists a page limited to cloud or to on-prem only there', () => {
    const pages = [
      { id: 'cloud', title: 'Cloud', path: url, env: 'cloud' },
      { id: 'onprem', title: 'On-prem', path: url, env: 'onprem' },
      { id: 'both', title: 'Both', path: url },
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
    contextSrv.isGrafanaAdmin = true;
    const result = build(
      sectioned([
        { id: 'a', title: 'A', path: url, actions: 'single:read' },
        { id: 'b', title: 'B', path: url, actions: [7] },
        { id: 'e1', title: 'E1', path: url, actions: ['ok:read', 'has space'] },
        { id: 'e2', title: 'E2', path: url, actions: ['a', 'b', 'c', 'd', 'e', 'f'] },
        { id: 'e3', title: 'E3', path: url, actions: [] },
        { id: 'r', title: 'R', path: url, role: 'Owner' },
        { id: 'c', title: 'C', path: url, env: 'Cloud' },
        { id: 'd', title: 'D', path: url },
      ])
    );
    expect(result.map((d) => d.pageId)).toEqual(['d']);
  });
});

describe('page paths', () => {
  const path = '/a/grafana-llm-app/settings/skills';
  const paths = (value: unknown) =>
    destinationsFromApp(settingsApp({ group: 'ai', pages: [{ id: 'skills', title: 'Skills', path, paths: value }] }))[0]
      .paths;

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
