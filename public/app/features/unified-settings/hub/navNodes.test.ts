import { type NavModelItem } from '@grafana/data';

import { type SettingsDestination } from '../types';

import { HUB_OVERVIEW_NAV_ID, addSettingsDestinations } from './navNodes';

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

  it('puts Search settings right after Default preferences, the first destination of the panel', () => {
    const tree = addSettingsDestinations(adminTree(), []);
    const general = tree.find((node) => node.id === 'cfg')?.children?.[0];
    expect(ids(general?.children)).toEqual(['org-settings', HUB_OVERVIEW_NAV_ID, 'provisioning']);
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
