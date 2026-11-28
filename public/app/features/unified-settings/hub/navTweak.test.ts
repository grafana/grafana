import { type NavModelItem } from '@grafana/data';
import { config } from '@grafana/runtime';
import { getInitialNavTree } from 'app/core/navtree/buildNavTree';
import { NavID } from 'app/core/navtree/constants';
import { appPluginConfig, navIds, setupNavTestApps, setupNavTestState } from 'app/core/navtree/test-utils';
import { findNavById } from 'app/core/navtree/utils';
import { AccessControlAction } from 'app/types/accessControl';

import { SETTINGS_HUB_ROOT } from '../types';

import { resetSettingsApiCacheForTests } from './api';
import { HUB_OVERVIEW_NAV_ID } from './navNodes';

const administration = (): NavModelItem[] => [
  {
    id: NavID.cfg,
    text: 'Administration',
    url: '/admin',
    children: [
      {
        id: NavID.cfgGeneral,
        text: 'General',
        url: '/admin/general',
        children: [
          { id: 'org-settings', text: 'Default preferences', url: '/org' },
          { id: 'provisioning', text: 'Provisioning', url: '/admin/provisioning' },
        ],
      },
    ],
  },
];

const hubIds = (tree: NavModelItem[]) => {
  const found: string[] = [];
  const visit = (nodes: NavModelItem[]) =>
    nodes.forEach((node) => {
      if (node.id?.startsWith('settings-hub/')) {
        found.push(node.id);
      }
      visit(node.children ?? []);
    });
  visit(tree);
  return found;
};

function setup(flags: Record<string, boolean>, permissions: string[] = [AccessControlAction.PluginsWrite]) {
  setupNavTestState({ permissions, openFeatureFlags: flags });
  setupNavTestApps([appPluginConfig('grafana-k8s-app', 'Kubernetes', [])]);
  config.bootData = { ...config.bootData, navTree: administration() };
}

describe('the unified settings nav tweak', () => {
  afterEach(() => {
    resetSettingsApiCacheForTests();
    setupNavTestApps();
  });

  it('adds nothing when its flag is off, or Administration has no section nav', () => {
    setup({ 'grafana.navigationAdminSubNav': true, 'grafana.unifiedSettings': false });
    expect(hubIds(getInitialNavTree())).toEqual([]);

    setup({ 'grafana.navigationAdminSubNav': false, 'grafana.unifiedSettings': true });
    expect(hubIds(getInitialNavTree())).toEqual([]);
  });

  it('adds nothing for a user who cannot write plugin settings', () => {
    setup({ 'grafana.navigationAdminSubNav': true, 'grafana.unifiedSettings': true }, []);
    expect(hubIds(getInitialNavTree())).toEqual([]);
  });

  it('lists manifest destinations of installed plugins only, and the search entry after Default preferences', () => {
    setup({ 'grafana.navigationAdminSubNav': true, 'grafana.unifiedSettings': true });
    const tree = getInitialNavTree();

    const general = findNavById(tree, NavID.cfgGeneral);
    expect(navIds(general?.children ?? [])).toEqual(['org-settings', HUB_OVERVIEW_NAV_ID, 'provisioning']);
    expect(findNavById(tree, HUB_OVERVIEW_NAV_ID)?.url).toBe(SETTINGS_HUB_ROOT);

    // Kubernetes is installed, so its manifest entry is listed (once, as the plugin's first page); apps that are
    // not installed here are not
    const hub = hubIds(tree).filter((id) => id.startsWith('settings-hub/grafana-'));
    expect(hub).toHaveLength(1);
    expect(hub[0]).toContain('grafana-k8s-app/');
  });
});
