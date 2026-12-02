import { type NavModelItem } from '@grafana/data';
import { config } from '@grafana/runtime';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import { addDataSourcesNav } from 'app/features/unified-settings/hub/dataSourcesNav';
import { isLegacySettingsHidden, isSettingsHubEnabled } from 'app/features/unified-settings/hub/enabled';
import { addSettingsDestinations, removeReplacedSettings } from 'app/features/unified-settings/hub/navNodes';
import { getPreloadedDestinations } from 'app/features/unified-settings/hub/preloaded';

import { NavID, NavWeight } from './constants';
import { findNavById, moveNavItemToSection, pluginPageId } from './utils';

/**
 * Transitional nav adjustments, every one of them meant to be deleted. Each
 * carries its own gate, so they need not share a flag or go at the same time.
 *
 * Permanent structure belongs elsewhere: app placement in APP_NAV_CONFIG, and
 * the cross-plugin adjustments the server makes too in PLUGIN_NAV_OVERRIDES.
 * Hiding an item from the menu alone belongs in HIDDEN_NAV_ITEMS.
 */
const isInfoArchRefresh = () =>
  getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaNavigationInfoArchRefresh, false);

interface NavTweak {
  when: () => boolean;
  apply: (tree: NavModelItem[]) => NavModelItem[];
}

const isAdminSubNav = () => getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaNavigationAdminSubNav, false);

// Weights below General's own destinations (Stats and license carries -1), so
// these lead it whatever weight they arrived with, in this order
const ADMIN_GENERAL_LEADING = [
  { id: 'org-settings', sortWeight: -30 },
  { id: 'migrate-to-cloud', sortWeight: -20 },
  { id: 'provisioning', sortWeight: -10 },
];

// Weights well above General's own destinations, so the moved items land after
// them whatever weight they arrived with, in this order
const ADMIN_GENERAL_TRAILING = [
  { id: 'authentication', sortWeight: 1000 },
  { id: pluginPageId('grafana-advisor-app'), sortWeight: 1001 },
  { id: 'secrets-management', sortWeight: 1002 },
];

const NAV_TWEAKS: NavTweak[] = [
  {
    // Temporarily list Machine Learning's pages directly under More apps for the refreshed IA.
    when: isInfoArchRefresh,
    apply: (tree) =>
      moveNavItemToSection(tree, pluginPageId('grafana-ml-app'), NavID.apps, {
        sortWeight: NavWeight.plugin,
        hoistPages: true,
      }),
  },
  {
    // With Administration folded to one mega menu row, its destinations are read
    // as groups in the section nav, so the ones that sat ungrouped join General
    // and General's destinations are put in the order the section nav shows.
    // A missing item is left out rather than failing the rest. Any other
    // destination left ungrouped, such as an app's page, joins General too, as the
    // section nav has no place for it otherwise.
    when: isAdminSubNav,
    apply: (tree) => {
      const placed = [...ADMIN_GENERAL_LEADING, ...ADMIN_GENERAL_TRAILING].reduce(
        (current, { id, sortWeight }) => moveNavItemToSection(current, id, NavID.cfgGeneral, { sortWeight }),
        tree
      );
      const regrouped = ungroupedAdministrationIds(placed).reduce(
        (current, id) => moveNavItemToSection(current, id, NavID.cfgGeneral),
        placed
      );
      return landOnFirstDestination(regrouped);
    },
  },
  {
    // Plugin settings destinations, by topic, as app.ts prepared them before the store was built. Runs after
    // the regrouping above, so it sees Administration as the section nav will.
    when: isSettingsHubEnabled,
    apply: (tree) =>
      addDataSourcesNav(
        addSettingsDestinations(tree, getPreloadedDestinations()),
        // The nav is built before the data source services are seeded from the same boot data, and it is not
        // rebuilt when a data source is added: a reload shows it
        // eslint-disable-next-line @grafana/no-config-datasources -- boot data is all there is at this point
        Object.values(config.datasources)
      ),
  },
  {
    when: isLegacySettingsHidden,
    apply: (tree) => removeReplacedSettings(tree, getPreloadedDestinations()),
  },
];

function ungroupedAdministrationIds(tree: NavModelItem[]): string[] {
  return (findNavById(tree, NavID.cfg)?.children ?? [])
    .filter((child) => !child.children && !child.isCreateAction && child.id)
    .map((child) => child.id!);
}

/**
 * The first destination the section nav lists: the first link of the first
 * group that has one, in the order the nav tree already holds.
 */
function firstAdministrationDestination(tree: NavModelItem[]): NavModelItem | undefined {
  return (findNavById(tree, NavID.cfg)?.children ?? [])
    .filter((group) => !group.isCreateAction)
    .flatMap((group) => (group.children ?? []).filter((child) => !child.isCreateAction))
    .find((child) => child.url);
}

/**
 * Points Administration at the first destination the section nav lists, and
 * General at its own first, so neither needs a landing page of its own, and
 * drops General from breadcrumbs for the same reason. That is Default
 * preferences for anyone who has it. Left alone when there is no destination.
 */
function landOnFirstDestination(tree: NavModelItem[]): NavModelItem[] {
  const url = firstAdministrationDestination(tree)?.url;
  if (!url) {
    return tree;
  }
  const generalUrl = (findNavById(tree, NavID.cfgGeneral)?.children ?? []).find(
    (child) => !child.isCreateAction && child.url
  )?.url;
  const retarget = (nodes: NavModelItem[]): NavModelItem[] =>
    nodes.map((node) => ({
      ...node,
      ...(node.id === NavID.cfg ? { url } : {}),
      ...(node.id === NavID.cfgGeneral && generalUrl ? { url: generalUrl, hideFromBreadcrumbs: true } : {}),
      ...(node.children ? { children: retarget(node.children) } : {}),
    }));
  return retarget(tree);
}

/** Applies independently gated tweaks without letting one failure abort store creation. */
export function applyNavTweaks(tree: NavModelItem[], tweaks: NavTweak[] = NAV_TWEAKS): NavModelItem[] {
  return tweaks.reduce((current, tweak, index) => {
    try {
      return tweak.when() ? tweak.apply(current) : current;
    } catch (error) {
      console.warn('[navtree] nav tweak failed', index, error);
      return current;
    }
  }, tree);
}
