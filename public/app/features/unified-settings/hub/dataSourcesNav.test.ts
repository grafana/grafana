import { type NavModelItem } from '@grafana/data';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';

import { addDataSourcesNav, DATA_SOURCES_NAV_ID, type DataSourceNavSource } from './dataSourcesNav';
import { addSettingsDestinations } from './navNodes';
import { buildSearchIndex, searchSettings } from './searchIndex';
import { coreEntries, dataSourceEntries } from './useSettingsSearch';

const source = (uid: string, name: string, overrides: Partial<DataSourceNavSource> = {}): DataSourceNavSource => ({
  uid,
  name,
  type: 'prometheus',
  isDefault: false,
  meta: { name: 'Prometheus', info: { logos: { small: `/logos/${uid}.svg` } } },
  ...overrides,
});

const tree = (): NavModelItem[] => [
  {
    id: 'cfg',
    text: 'Administration',
    children: [
      { id: 'cfg/general', text: 'General', children: [{ id: 'org-settings', text: 'Prefs', url: '/org' }] },
      { id: 'cfg/plugins', text: 'Plugins and data', children: [{ id: 'plugins', text: 'Plugins', url: '/plugins' }] },
    ],
  },
];

const container = (result: NavModelItem[]) =>
  result[0].children?.find((group) => group.id === 'cfg/plugins')?.children?.find((c) => c.id === DATA_SOURCES_NAV_ID);

describe('addDataSourcesNav', () => {
  let has: jest.SpyInstance;
  beforeEach(() => {
    has = jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
  });
  afterEach(() => has.mockRestore());

  it('leads Plugins and data with a container: the list, add, then the default and the rest by name', () => {
    const result = addDataSourcesNav(tree(), [
      source('b', 'Beta'),
      source('d', 'Zed default', { isDefault: true }),
      source('a', 'alpha'),
    ]);
    const group = result[0].children?.[1];
    expect(group?.children?.map((child) => child.id)).toEqual([DATA_SOURCES_NAV_ID, 'plugins']);
    const node = container(result);
    expect(node).toMatchObject({ text: 'Data sources', icon: 'database' });
    expect(node?.url).toBeUndefined();
    expect(node?.children?.map((section) => section.text)).toEqual(['Manage', 'Configuration']);
    expect(
      node?.children?.flatMap((section) => section.children ?? []).map((child) => [child.text, child.url])
    ).toEqual([
      ['All data sources', '/connections/datasources'],
      ['Add new data source', '/connections/datasources/new'],
      ['Zed default', '/connections/datasources/edit/d'],
      ['alpha', '/connections/datasources/edit/a'],
      ['Beta', '/connections/datasources/edit/b'],
    ]);
    expect(node?.children?.[1].children?.[0]).toMatchObject({ id: `${DATA_SOURCES_NAV_ID}/d`, img: '/logos/d.svg' });
  });

  it('falls back to the database icon without a logo, skips built-in sources, and encodes the uid', () => {
    const result = addDataSourcesNav(tree(), [
      source('a/b c?', 'Odd', { meta: { name: 'X', info: {} } }),
      source('-- Mixed --', 'Mixed', { meta: { name: 'Mixed', builtIn: true, info: {} } }),
    ]);
    const pages = container(result)?.children?.[1].children;
    expect(pages).toHaveLength(1);
    expect(pages?.[0]).toMatchObject({ icon: 'database', url: '/connections/datasources/edit/a%2Fb%20c%3F' });
    expect(pages?.[0].img).toBeUndefined();
  });

  it('leaves out "Add new" without permission to create, and everything without permission to read', () => {
    has.mockImplementation((action) => action === AccessControlAction.DataSourcesRead);
    const bare = container(addDataSourcesNav(tree(), []));
    expect(bare?.children?.map((section) => section.text)).toEqual(['Manage']);
    expect(bare?.children?.[0].children?.map((c) => c.text)).toEqual(['All data sources']);

    has.mockReturnValue(false);
    expect(container(addDataSourcesNav(tree(), [source('a', 'A')]))).toBeUndefined();
  });

  it('skips silently when the group is missing', () => {
    const bare = [{ id: 'cfg', text: 'Administration', children: [] }];
    expect(addDataSourcesNav(bare, [source('a', 'A')])).toEqual(bare);
  });

  it('is idempotent, also on top of the hub nodes', () => {
    const once = addDataSourcesNav(addSettingsDestinations(tree(), []), [source('a', 'A')]);
    const twice = addDataSourcesNav(addSettingsDestinations(once, []), [source('a', 'A')]);
    expect(JSON.stringify(twice)).toBe(JSON.stringify(once));
    expect(JSON.stringify(addDataSourcesNav(once, [source('a', 'A')]))).toBe(JSON.stringify(once));
  });

  it('feeds search by name and by kind, and gives the overview one card', () => {
    const result = addDataSourcesNav(tree(), [source('a', 'Production', { meta: { name: 'Loki', info: {} } })]);
    const admin = result[0];
    const entries = dataSourceEntries(admin);
    expect(entries).toEqual([
      expect.objectContaining({
        title: 'Production',
        section: 'Data sources · Loki',
        url: '/connections/datasources/edit/a',
      }),
    ]);
    const index = buildSearchIndex(entries, [], []);
    expect(searchSettings(index, 'produc')).toHaveLength(1);
    expect(searchSettings(index, 'loki')).toHaveLength(1);

    expect(coreEntries(admin).filter((entry) => entry.id === 'data-sources')).toEqual([
      expect.objectContaining({ title: 'Data sources', section: 'Plugins and data', url: '/connections/datasources' }),
    ]);
  });
});
