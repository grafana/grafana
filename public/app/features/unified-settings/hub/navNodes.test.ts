import { type NavModelItem } from '@grafana/data';
import { findNavById } from 'app/core/navtree/utils';

import { ORG_PREFERENCES_DESTINATION_ID, type SettingsDestination } from '../types';

import { HUB_OVERVIEW_NAV_ID, addSettingsDestinations, removeReplacedSettings } from './navNodes';

const destination = (id: string, group: SettingsDestination['group'], url = `/a/${id}`): SettingsDestination => ({
  id: `${id}/page`,
  pluginId: id,
  pageId: 'page',
  title: id,
  group,
  source: { kind: 'link', url },
});

function adminTree(): NavModelItem[] {
  return [
    { id: 'home', text: 'Home' },
    {
      id: 'cfg',
      text: 'Administration',
      children: [
        {
          id: 'cfg/general',
          text: 'General',
          children: [
            { id: 'org-settings', text: 'Default preferences', url: '/org' },
            { id: 'provisioning', text: 'Provisioning', url: '/admin/provisioning' },
          ],
        },
        {
          id: 'cfg/plugins',
          text: 'Plugins and data',
          children: [{ id: 'plugins', text: 'Plugins', url: '/plugins' }],
        },
      ],
    },
  ];
}

const ids = (nodes: NavModelItem[] | undefined) => nodes?.map((node) => node.id);

describe('addSettingsDestinations', () => {
  it('adds topic groups after the existing groups, with only the topics that have destinations', () => {
    const tree = addSettingsDestinations(adminTree(), [destination('llm', 'ai'), destination('vuln', 'security')]);
    const admin = tree.find((node) => node.id === 'cfg');
    expect(ids(admin?.children)).toEqual([
      'cfg/general',
      'cfg/plugins',
      'settings-hub/group/ai',
      'settings-hub/group/security',
    ]);
    expect(ids(admin?.children?.[2].children)).toEqual(['settings-hub/llm/page']);
  });

  it('lists a plugin once in the nav, by its first destination', () => {
    const second = { ...destination('llm', 'ai'), id: 'llm/other', pageId: 'other' };
    const tree = addSettingsDestinations(adminTree(), [destination('llm', 'ai'), second]);
    const ai = tree.find((node) => node.id === 'cfg')?.children?.[2];
    expect(ids(ai?.children)).toEqual(['settings-hub/llm/page']);
  });

  it('names a plugin with several pages after the plugin, and a single-page plugin after its page', () => {
    const tree = adminTree();
    tree.push({ id: 'plugin-page-llm', text: 'LLM plugin' });
    const second = { ...destination('llm', 'ai'), id: 'llm/other', pageId: 'other', title: 'Tokens' };
    const only = { ...destination('solo', 'ai'), title: 'Solo page' };
    const result = addSettingsDestinations(tree, [destination('llm', 'ai'), second, only]);
    const ai = result.find((node) => node.id === 'cfg')?.children?.[2];
    expect(ai?.children?.map((node) => node.text)).toEqual(['LLM plugin', 'Solo page']);
  });

  it('lists Settings first and visible, and leads Administration and General to it', () => {
    const tree = addSettingsDestinations(adminTree(), []);
    const admin = tree.find((node) => node.id === 'cfg');
    const general = admin?.children?.[0];
    expect(ids(general?.children)).toEqual([HUB_OVERVIEW_NAV_ID, 'org-settings', 'provisioning']);
    expect(general?.children?.[0]).toMatchObject({ text: 'Settings', url: '/admin/plugin-settings' });
    expect(general?.children?.[0].hideFromTabs).toBeUndefined();
    expect(admin?.url).toBe('/admin/plugin-settings');
    expect(general?.url).toBe('/admin/plugin-settings');
  });

  it('replaces what an earlier pass added instead of duplicating it', () => {
    const once = addSettingsDestinations(adminTree(), [destination('llm', 'ai')]);
    const twice = addSettingsDestinations(once, [destination('llm', 'ai'), destination('agenthub', 'ai')]);
    const admin = twice.find((node) => node.id === 'cfg');
    expect(ids(admin?.children?.filter((child) => child.id?.startsWith('settings-hub/group')))).toEqual([
      'settings-hub/group/ai',
    ]);
    expect(ids(admin?.children?.[2].children)).toEqual(['settings-hub/llm/page', 'settings-hub/agenthub/page']);
    const general = admin?.children?.[0];
    expect(general?.children?.filter((child) => child.id === HUB_OVERVIEW_NAV_ID)).toHaveLength(1);
  });

  it('leaves a tree without Administration untouched', () => {
    const tree = [{ id: 'home', text: 'Home' }];
    expect(addSettingsDestinations(tree, [destination('llm', 'ai')])).toBe(tree);
  });

  it('does not mutate its input', () => {
    const tree = adminTree();
    const before = JSON.stringify(tree);
    addSettingsDestinations(tree, [destination('llm', 'ai')]);
    expect(JSON.stringify(tree)).toBe(before);
  });
});

describe('removeReplacedSettings', () => {
  const tree = (): NavModelItem[] => [
    {
      id: 'cfg',
      text: 'Administration',
      children: [
        {
          id: 'cfg/general',
          text: 'General',
          children: [{ id: 'server-settings', text: 'Settings', url: '/admin/settings' }],
        },
      ],
    },
    {
      id: 'plugin-page-acme',
      text: 'Acme',
      children: [
        { id: 'acme-home', text: 'Home', url: '/a/acme' },
        { id: 'acme-settings', text: 'Settings', url: '/a/acme/settings' },
      ],
    },
  ];

  it('removes server settings and the app nav item of a page the hub lists, by path', () => {
    const result = removeReplacedSettings(tree(), [destination('acme', 'apps', '/a/acme/settings?tab=general')]);
    expect(findNavById(result, 'server-settings')).toBeUndefined();
    expect(findNavById(result, 'acme-settings')).toBeUndefined();
    expect(findNavById(result, 'acme-home')).toBeDefined();
  });

  it('keeps app nav items the hub does not list', () => {
    const result = removeReplacedSettings(tree(), [{ ...destination('acme', 'apps'), source: { kind: 'schema' } }]);
    expect(findNavById(result, 'acme-settings')).toBeDefined();
    expect(findNavById(result, 'acme-home')).toBeDefined();
  });
});

describe('addSettingsDestinations for plugins with sections', () => {
  const page = (pageId: string, section?: string): SettingsDestination => ({
    id: `ai/${pageId}`,
    pluginId: 'ai',
    pageId,
    title: `Page ${pageId}`,
    group: 'ai',
    source: { kind: 'link', url: `/a/ai/${pageId}` },
    section,
    sectionTitle: section && `Section ${section}`,
  });
  const pages = [page('home'), page('rules', 'custom'), page('skills', 'custom'), page('slack', 'conn')];

  const aiGroup = (tree: NavModelItem[]) => tree.find((node) => node.id === 'cfg')?.children?.[2];

  it('lists the plugin once, with its loose pages and then one heading per section', () => {
    const tree = adminTree();
    tree.push({ id: 'plugin-page-ai', text: 'Assistant', img: '/logo.svg' });
    const group = aiGroup(addSettingsDestinations(tree, [...pages, { ...destination('other', 'ai') }]));

    expect(ids(group?.children)).toEqual(['settings-hub/ai', 'settings-hub/other/page']);
    const plugin = group?.children?.[0];
    expect(plugin).toMatchObject({ text: 'Assistant', img: '/logo.svg' });
    expect(plugin?.url).toBeUndefined();
    expect(ids(plugin?.children)).toEqual([
      'settings-hub/ai/home',
      'settings-hub/ai/section/custom',
      'settings-hub/ai/section/conn',
    ]);
    const heading = plugin?.children?.[1];
    expect(heading).toMatchObject({ text: 'Section custom' });
    expect(heading?.url).toBeUndefined();
    expect(heading?.children?.map((node) => [node.id, node.text, node.url])).toEqual([
      ['settings-hub/ai/rules', 'Page rules', '/a/ai/rules'],
      ['settings-hub/ai/skills', 'Page skills', '/a/ai/skills'],
    ]);
    expect(group?.url).toBe('/a/ai/home');
  });

  it('falls back to the first page url for the group when the plugin has no loose page', () => {
    const group = aiGroup(addSettingsDestinations(adminTree(), pages.slice(1)));
    expect(group?.url).toBe('/a/ai/rules');
  });

  it('lists a plugin whose pages declare no section by its first page only', () => {
    const group = aiGroup(addSettingsDestinations(adminTree(), [page('home'), page('more')]));
    expect(ids(group?.children)).toEqual(['settings-hub/ai/home']);
  });

  it('replaces its own nodes when applied again', () => {
    const once = addSettingsDestinations(adminTree(), pages);
    const twice = addSettingsDestinations(once, pages.slice(0, 3));
    expect(ids(aiGroup(twice)?.children?.[0].children)).toEqual([
      'settings-hub/ai/home',
      'settings-hub/ai/section/custom',
    ]);
    expect(JSON.stringify(addSettingsDestinations(twice, pages.slice(0, 3)))).toBe(JSON.stringify(twice));
  });
});

describe('addSettingsDestinations parent row of a plugin with sections', () => {
  const dest = (pageId: string, section?: string): SettingsDestination => ({
    id: `ai/${pageId}`,
    pluginId: 'ai',
    pageId,
    title: pageId,
    group: 'ai',
    source: { kind: 'link', url: `/a/ai/${pageId}` },
    section,
    sectionTitle: section && section.toUpperCase(),
  });
  const aiGroup = (destinations: SettingsDestination[]) =>
    addSettingsDestinations(adminTree(), destinations)
      .find((node) => node.id === 'cfg')
      ?.children?.find((node) => node.id === 'settings-hub/group/ai');

  it('has the plugin row when every page is in a section', () => {
    const group = aiGroup([dest('a', 'one'), dest('b', 'one'), dest('c', 'two')]);
    expect(ids(group?.children)).toEqual(['settings-hub/ai']);
    expect(ids(group?.children?.[0].children)).toEqual(['settings-hub/ai/section/one', 'settings-hub/ai/section/two']);
  });

  it('has the plugin row when a page outside any section is listed next to the sections', () => {
    const group = aiGroup([dest('a', 'one'), dest('loose'), dest('c', 'two')]);
    expect(ids(group?.children)).toEqual(['settings-hub/ai']);
    expect(ids(group?.children?.[0].children)).toEqual([
      'settings-hub/ai/loose',
      'settings-hub/ai/section/one',
      'settings-hub/ai/section/two',
    ]);
  });
});

describe('addSettingsDestinations with page aliases', () => {
  const aliased: SettingsDestination = {
    id: 'ai/skills',
    pluginId: 'ai',
    pageId: 'skills',
    title: 'Skills',
    group: 'ai',
    source: { kind: 'link', url: '/a/ai/skills' },
    paths: ['/a/ai/agent-skills'],
  };

  it('adds each alias as a hidden child of the page node', () => {
    const tree = addSettingsDestinations(adminTree(), [aliased]);
    const node = tree.find((n) => n.id === 'cfg')?.children?.[2].children?.[0];
    expect(node?.url).toBe('/a/ai/skills');
    expect(node?.children).toEqual([
      expect.objectContaining({ id: 'settings-hub/ai/skills/path/0', url: '/a/ai/agent-skills', hideFromTabs: true }),
    ]);
  });
});

describe('addSettingsDestinations with organization preferences', () => {
  const orgPreferences: SettingsDestination = {
    id: ORG_PREFERENCES_DESTINATION_ID,
    pluginId: 'grafana',
    pageId: 'org-preferences',
    title: 'Default preferences',
    group: 'apps',
    source: {
      kind: 'resource',
      group: 'preferences.grafana.app',
      version: 'v1',
      resource: 'preferences',
      name: 'namespace',
    },
  };
  const defaultPreferences = (tree: NavModelItem[]) =>
    findNavById(tree, 'cfg/general')?.children?.find((child) => child.id === 'org-settings');

  it('leads Default preferences to it and lists it in no topic', () => {
    const tree = addSettingsDestinations(adminTree(), [orgPreferences, destination('llm', 'ai')]);
    expect(defaultPreferences(tree)?.url).toBe('/admin/plugin-settings/grafana/org-preferences');
    expect(findNavById(tree, 'settings-hub/group/apps')).toBeUndefined();
    expect(findNavById(tree, `settings-hub/${ORG_PREFERENCES_DESTINATION_ID}`)).toBeUndefined();
  });

  it('leads back to the legacy page when a rebuild no longer lists it', () => {
    const tree = addSettingsDestinations(addSettingsDestinations(adminTree(), [orgPreferences]), []);
    expect(defaultPreferences(tree)?.url).toBe('/org');
  });
});
