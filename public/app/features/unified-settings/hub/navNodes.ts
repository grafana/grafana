import { type NavModelItem } from '@grafana/data';
import { t } from '@grafana/i18n';
import { NavID } from 'app/core/navtree/constants';
import { findNavById, pluginPageId, removeNavById, withAppSubUrl } from 'app/core/navtree/utils';

import { type SettingsDestination, type SettingsGroupId, SETTINGS_HUB_ROOT } from '../types';

import { destinationUrl, groupDestinations } from './destinations';

/** Every node this module adds carries this prefix, which is how a rebuild finds and replaces them */
export const HUB_NAV_PREFIX = 'settings-hub/';
export const HUB_OVERVIEW_NAV_ID = `${HUB_NAV_PREFIX}overview`;

export const hubNavId = (destination: SettingsDestination) => `${HUB_NAV_PREFIX}${destination.id}`;
const hubGroupNavId = (group: SettingsGroupId) => `${HUB_NAV_PREFIX}group/${group}`;

// Weights for the nav tree order: topic groups go after Administration's own groups
const GROUP_SORT_WEIGHT_BASE = 1000;

export function getGroupTitle(group: SettingsGroupId): string {
  switch (group) {
    case 'ai':
      return t('unified-settings.groups.ai', 'AI');
    case 'observability':
      return t('unified-settings.groups.observability', 'Observability');
    case 'cost':
      return t('unified-settings.groups.cost', 'Cost and telemetry');
    case 'incident':
      return t('unified-settings.groups.incident', 'Incident response');
    case 'security':
      return t('unified-settings.groups.security', 'Security');
    case 'apps':
      return t('unified-settings.groups.apps', 'Other apps');
  }
}

type LogoLookup = (pluginId: string) => string | undefined;

// The plugin's own logo marks its destinations, so a list that mixes dozens of plugins can be scanned by eye.
// A plugin with no logo gets a generic icon so every row has a leading mark
function destinationNode(
  destination: SettingsDestination,
  index: number,
  { logoOf, textOf }: { logoOf: LogoLookup; textOf: (destination: SettingsDestination) => string }
): NavModelItem {
  const logo = logoOf(destination.pluginId);
  return {
    id: hubNavId(destination),
    text: textOf(destination),
    subTitle: destination.description,
    ...(logo ? { img: logo } : { icon: destination.icon ?? 'plug' }),
    url: withAppSubUrl(destinationUrl(destination)),
    sortWeight: index + 1,
  };
}

/**
 * The nav lists a plugin once, by its first destination in the order given. A plugin with several settings
 * pages would otherwise fill the panel; the others stay one click away in the overview and in search.
 */
function primaryDestinations(destinations: SettingsDestination[]): SettingsDestination[] {
  const seen = new Set<string>();
  return destinations.filter((destination) => {
    if (seen.has(destination.pluginId)) {
      return false;
    }
    seen.add(destination.pluginId);
    return true;
  });
}

/**
 * Adds the hub to Administration's nav: an "All settings" entry leading General, and one group per topic
 * that has destinations, after Administration's own groups. Pure, and idempotent: nodes added by an earlier
 * call are removed first, so the async schema list can be applied over the manifest-only first pass.
 * Returns the tree unchanged when Administration is missing (no permission, or a stripped-down build).
 */
export function addSettingsDestinations(tree: NavModelItem[], destinations: SettingsDestination[]): NavModelItem[] {
  const clean = stripHubNodes(tree);
  const admin = findNavById(clean, NavID.cfg);
  if (!admin) {
    return tree;
  }

  // The logos are already in the tree: the server puts each app's page there with its logo
  const logoOf: LogoLookup = (pluginId) => findNavById(clean, pluginPageId(pluginId))?.img;
  // A plugin listed once says what it is for ('LLM provider'); one with several pages is listed under the
  // plugin's own name, as 'Configuration' alone would not say whose it is
  const pageCounts = new Map<string, number>();
  destinations.forEach((destination) =>
    pageCounts.set(destination.pluginId, (pageCounts.get(destination.pluginId) ?? 0) + 1)
  );
  const textOf = (destination: SettingsDestination) =>
    (pageCounts.get(destination.pluginId) ?? 0) > 1
      ? (findNavById(clean, pluginPageId(destination.pluginId))?.text ?? destination.title)
      : destination.title;
  const groups: NavModelItem[] = groupDestinations(primaryDestinations(destinations)).map((group, groupIndex) => {
    const children = group.destinations.map((destination, index) =>
      destinationNode(destination, index, { logoOf, textOf })
    );
    return {
      id: hubGroupNavId(group.id),
      text: getGroupTitle(group.id),
      url: children[0]?.url,
      hideFromBreadcrumbs: true,
      sortWeight: GROUP_SORT_WEIGHT_BASE + groupIndex,
      children,
    };
  });

  const overview: NavModelItem = {
    id: HUB_OVERVIEW_NAV_ID,
    text: t('unified-settings.overview.title', 'Search settings'),
    subTitle: t(
      'unified-settings.overview.subtitle',
      'Find and manage settings for Grafana and the plugins installed on this stack'
    ),
    icon: 'search',
    url: withAppSubUrl(SETTINGS_HUB_ROOT),
  };

  const addOverview = (general: NavModelItem): NavModelItem => {
    // Physical order, not sortWeight: the tree was sorted before tweaks run. Right after Default
    // preferences, which the section nav lands on and lists first
    const own = general.children ?? [];
    const after = own.findIndex((child) => child.id === 'org-settings') + 1;
    return { ...general, children: [...own.slice(0, after), overview, ...own.slice(after)] };
  };

  return clean.map((node) => {
    if (node.id !== NavID.cfg) {
      return node;
    }
    const children = (node.children ?? []).map((child) => (child.id === NavID.cfgGeneral ? addOverview(child) : child));
    return { ...node, children: [...children, ...groups] };
  });
}

function stripHubNodes(tree: NavModelItem[]): NavModelItem[] {
  const ids: string[] = [];
  const collect = (nodes: NavModelItem[]) =>
    nodes.forEach((node) => {
      if (node.id?.startsWith(HUB_NAV_PREFIX)) {
        ids.push(node.id);
      } else if (node.children) {
        collect(node.children);
      }
    });
  collect(tree);
  return ids.reduce((current, id) => removeNavById(current, id), tree);
}
