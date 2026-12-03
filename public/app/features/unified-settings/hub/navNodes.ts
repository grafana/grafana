import { type NavModelItem } from '@grafana/data';
import { t } from '@grafana/i18n';
import { NavID } from 'app/core/navtree/constants';
import { findNavById, pluginPageId, removeNavById, withAppSubUrl } from 'app/core/navtree/utils';

import {
  ORG_PREFERENCES_DESTINATION_ID,
  type SettingsDestination,
  type SettingsGroupId,
  SETTINGS_HUB_ROOT,
} from '../types';

import { destinationUrl, groupDestinations } from './destinations';

/** Every node this module adds carries this prefix, which is how a rebuild finds and replaces them */
export const HUB_NAV_PREFIX = 'settings-hub/';
export const HUB_OVERVIEW_NAV_ID = `${HUB_NAV_PREFIX}overview`;

export const hubNavId = (destination: SettingsDestination) => `${HUB_NAV_PREFIX}${destination.id}`;
const hubSectionNavId = (pluginId: string, sectionId: string) => `${HUB_NAV_PREFIX}${pluginId}/section/${sectionId}`;
const hubGroupNavId = (group: SettingsGroupId) => `${HUB_NAV_PREFIX}group/${group}`;

// Weights for the nav tree order: topic groups go after Administration's own groups
const GROUP_SORT_WEIGHT_BASE = 1000;

/** Administration's Default preferences node, and the legacy page it leads to without the hub */
const DEFAULT_PREFERENCES_NAV_ID = 'org-settings';
const LEGACY_DEFAULT_PREFERENCES_URL = '/org';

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
  const id = hubNavId(destination);
  // The page's other URLs are children the panel does not draw: they only let the chrome tell which page a URL is
  const aliases = destination.paths?.map((path, aliasIndex) => ({
    id: `${id}/path/${aliasIndex}`,
    text: destination.title,
    url: withAppSubUrl(path),
    hideFromTabs: true,
    hideFromBreadcrumbs: true,
  }));
  return {
    id,
    text: textOf(destination),
    subTitle: destination.description,
    ...(logo ? { img: logo } : { icon: destination.icon ?? 'plug' }),
    url: withAppSubUrl(destinationUrl(destination)),
    sortWeight: index + 1,
    ...(aliases?.length ? { children: aliases } : {}),
  };
}

/**
 * The nav lists a plugin once, by its first destination in the order given. A plugin with several settings
 * pages would otherwise fill the panel; the others stay one click away in the overview and in search.
 * A plugin that declares sections is the exception: all its pages are listed, under the plugin and their section.
 */
function navEntries(destinations: SettingsDestination[]): SettingsDestination[][] {
  const byPlugin = new Map<string, SettingsDestination[]>();
  for (const destination of destinations) {
    byPlugin.set(destination.pluginId, [...(byPlugin.get(destination.pluginId) ?? []), destination]);
  }
  return [...byPlugin.values()].map((own) => (own.length > 1 && own.some((page) => page.section) ? own : [own[0]]));
}

function sectionedNode(
  pages: SettingsDestination[],
  index: number,
  lookups: { logoOf: LogoLookup; textOf: (destination: SettingsDestination) => string }
): NavModelItem {
  const [first] = pages;
  const node = destinationNode(first, index, lookups);
  const pageLookups = { ...lookups, textOf: (page: SettingsDestination) => page.title };
  // The pages carry the plugin's mark in the container only, as a row per page would repeat it a dozen times
  const pageNodes = (own: SettingsDestination[]) =>
    own.map((page, i) => ({ ...destinationNode(page, i, pageLookups), img: undefined, icon: undefined }));
  const bySection = new Map<string, SettingsDestination[]>();
  for (const page of pages) {
    if (page.section) {
      bySection.set(page.section, [...(bySection.get(page.section) ?? []), page]);
    }
  }
  const headings: NavModelItem[] = [...bySection].map(([sectionId, own]) => ({
    id: hubSectionNavId(first.pluginId, sectionId),
    text: own[0].sectionTitle ?? sectionId,
    hideFromBreadcrumbs: true,
    children: pageNodes(own),
  }));
  return {
    id: `${HUB_NAV_PREFIX}${first.pluginId}`,
    text: node.text,
    img: node.img,
    icon: node.icon,
    sortWeight: node.sortWeight,
    children: [...pageNodes(pages.filter((page) => !page.section)), ...headings],
  };
}

const firstUrl = (node: NavModelItem | undefined): string | undefined =>
  node?.url ?? node?.children?.map(firstUrl).find(Boolean);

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
      ? (destination.pluginName ?? findNavById(clean, pluginPageId(destination.pluginId))?.text ?? destination.title)
      : destination.title;
  const lookups = { logoOf, textOf };
  const groups: NavModelItem[] = groupDestinations(destinations).map((group, groupIndex) => {
    const children = navEntries(group.destinations).map((pages, index) =>
      pages.length > 1 ? sectionedNode(pages, index, lookups) : destinationNode(pages[0], index, lookups)
    );
    return {
      id: hubGroupNavId(group.id),
      text: getGroupTitle(group.id),
      url: firstUrl(children[0]),
      hideFromBreadcrumbs: true,
      sortWeight: GROUP_SORT_WEIGHT_BASE + groupIndex,
      children,
    };
  });

  const overview: NavModelItem = {
    id: HUB_OVERVIEW_NAV_ID,
    text: t('unified-settings.overview.title', 'Settings'),
    subTitle: t(
      'unified-settings.overview.subtitle',
      'Find and manage settings for Grafana and the plugins installed on this stack'
    ),
    icon: 'sliders-v-alt',
    url: withAppSubUrl(SETTINGS_HUB_ROOT),
  };

  // Physical order, not sortWeight: the tree was sorted before tweaks run. First, so the hub is the entry point
  const addOverview = (general: NavModelItem): NavModelItem => ({
    ...general,
    children: [overview, ...(general.children ?? [])],
  });

  // Organization preferences is Default preferences: the node leads to it, and a rebuild without it leads back
  const orgPreferences = destinations.find((destination) => destination.id === ORG_PREFERENCES_DESTINATION_ID);
  const defaultPreferencesUrl = withAppSubUrl(
    orgPreferences ? destinationUrl(orgPreferences) : LEGACY_DEFAULT_PREFERENCES_URL
  );
  const retarget = (general: NavModelItem): NavModelItem => ({
    ...general,
    children: general.children?.map((child) =>
      child.id === DEFAULT_PREFERENCES_NAV_ID ? { ...child, url: defaultPreferencesUrl } : child
    ),
  });

  return clean.map((node) => {
    if (node.id !== NavID.cfg) {
      return node;
    }
    const children = (node.children ?? []).map((child) =>
      child.id === NavID.cfgGeneral ? { ...addOverview(retarget(child)), url: overview.url } : child
    );
    return { ...node, url: overview.url, children: [...children, ...groups] };
  });
}

/** Administration's server settings page: a read-only view of the Grafana config */
export const SERVER_SETTINGS_NAV_ID = 'server-settings';

const pathOf = (url: string) => url.split(/[?#]/)[0].replace(/\/+$/, '');

/**
 * Removes the nav items the hub replaces: server settings, and an app's own nav item for a page the hub lists, so
 * a page is reached one way.
 */
export function removeReplacedSettings(tree: NavModelItem[], destinations: SettingsDestination[]): NavModelItem[] {
  const ids = [SERVER_SETTINGS_NAV_ID];
  for (const destination of destinations) {
    if (destination.source.kind !== 'link') {
      continue;
    }
    const path = pathOf(withAppSubUrl(destination.source.url) ?? '');
    const app = findNavById(tree, pluginPageId(destination.pluginId));
    for (const child of app?.children ?? []) {
      if (child.id && child.url && pathOf(child.url) === path) {
        ids.push(child.id);
      }
    }
  }
  return ids.reduce((current, id) => removeNavById(current, id), tree);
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
