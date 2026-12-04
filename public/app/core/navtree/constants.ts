import { type NavModelItem } from '@grafana/data';

// The order (and therefore sort weight) of every nav section, mirroring the
// WeightX iota constants in pkg/services/navtree/models.go. It MUST stay in
// lockstep with the Go order: the client- and server-built trees are merged
// for plugin/enterprise items that carry server-assigned weights, so if a
// section is added on only one side those items interleave differently and
// nothing catches it (until a golden parity test lands).
//
// It is kept separate from NavID (rather than deriving order from it) because
// it also positions weight-only anchors that have no NavID (assistant, sigil,
// workflows, aiAndMl, cmab, application, asserts, dataConnections, plugin, ...) and groups
// several NavIDs under one weight (savedItems ← starred/bookmarks, config ←
// cfg, dataConnections ← connections).
const NAV_ORDER = [
  'home',
  'bookmarks',
  'savedItems',
  'dashboards',
  'notebooks',
  'explore',
  'drilldown',
  'assistant',
  'sigil',
  'alerting',
  'alertsAndIncidents',
  'workflows',
  'aiAndMl',
  'adaptiveTelemetry',
  'cmab',
  'testingAndSynthetics',
  'observability',
  'cloudServiceProviders',
  'infrastructure',
  'application',
  'asserts',
  'dataConnections',
  'apps',
  'plugin',
  'config',
  'profile',
  'help',
] as const;

/**
 * Turns the order above into sortWeight values. Explicit weights, rather than
 * array order, are what let plugin and enterprise items insert themselves
 * between static items at merge time. Weights are negative so items without
 * one (default 0) always sort below the ordered set.
 */
function computeNavWeights(): Record<(typeof NAV_ORDER)[number], number> {
  const weights: Record<string, number> = {};
  NAV_ORDER.forEach((key, index) => {
    // Mirrors Go's `WeightHome = (iota - 40) * 100` (pkg/services/navtree/models.go):
    // the -40 offset keeps the ordered sections negative so unweighted items sort below.
    weights[key] = (index - 40) * 100;
  });
  return weights;
}

export const NavWeight = computeNavWeights();

// Hoisted pages without a pinned slot sort above the section's app entries
// (which sit at small positive weights) while keeping their own relative order
export const HOISTED_PAGE_WEIGHT_OFFSET = -100;

// The values (slashes included, e.g. 'dashboards/browse') are load-bearing:
// the rest of the app looks nav items up by these strings (navIndex consumers,
// breadcrumbs, registered nav entries, preferences), so they form an app-wide
// contract and are not renameable here. While the server-built tree still
// exists behind grafana.multiTenantNavTree, these must also match the ids it
// emits so lookups resolve regardless of which tree produced a page.
export const NavID = {
  root: 'root',
  dashboards: 'dashboards/browse',
  dashboardsLibraryPanels: 'dashboards/library-panels',
  dashboardsVariables: 'dashboards/variables',
  dashboardsRecentlyDeleted: 'dashboards/recently-deleted',
  explore: 'explore',
  drilldown: 'drilldown',
  notebooks: 'notebooks',
  adaptiveTelemetry: 'adaptive-telemetry',
  cfg: 'cfg',
  alertsAndIncidents: 'alerts-and-incidents',
  testingAndSynthetics: 'testing-and-synthetics',
  alerting: 'alerting',
  observability: 'observability',
  infrastructure: 'infrastructure',
  apps: 'apps',
  cfgGeneral: 'cfg/general',
  cfgPlugins: 'cfg/plugins',
  cfgAccess: 'cfg/access',
  bookmarks: 'bookmarks',
  connections: 'connections',
  starred: 'starred',
  home: 'home',
  help: 'help',
  profile: 'profile',
} as const;

/**
 * The Dashboards pages shown as tabs on the browse view rather than as menu
 * items, in tab order. Read by the tab bar and by the mega menu's hidden list,
 * so the two cannot disagree: an id in one and not the other leaves a page
 * hidden with no tab, or a tab still in the menu.
 */
export const DASHBOARDS_TAB_NAV_IDS = [
  NavID.dashboardsLibraryPanels,
  NavID.dashboardsVariables,
  NavID.dashboardsRecentlyDeleted,
];

/** The set of known nav ids (the literal values of NavID). */
export type NavId = (typeof NavID)[keyof typeof NavID];

/** Id prefix of the Starred section's children, `starred/<kind>/<uid>`; the menu derives them from the stars query. */
export const STARRED_ID_PREFIX = `${NavID.starred}/`;

/** A child of the Starred section: the link to one starred object. */
export interface StarredNavItem extends NavModelItem {
  /**
   * The object's kind, as the stars registry names it: `dashboard`, `folder`, `notebook`, or an app kind's
   * `group/Kind`.
   */
  starredKind: string;
}

export function isStarredNavItem(item: NavModelItem): item is StarredNavItem {
  return 'starredKind' in item;
}

/**
 * A nav section that exists only to group app plugins, built on demand by the
 * first plugin that targets it rather than declared as a static entry.
 */
export interface PluginSectionShell {
  /** The section node created when the first plugin targeting it is merged in */
  shell: NavModelItem;
  /** Core sections that move inside this one when it is created (e.g. Alerting into Alerts & IRM) */
  absorbs?: Array<{ id: string; sortWeight: number }>;
  /** Take the section's img from the placed app's large logo */
  imgFromAppLogo?: boolean;
}

// The sections that only exist to group plugin nav items: created on demand
// when the first plugin targeting them is merged in. Urls are app-sub-url
// relative; children (and any dynamic fields) are filled at creation time.
export const PLUGIN_SECTION_SHELLS: Record<string, PluginSectionShell> = {
  [NavID.apps]: {
    shell: {
      text: 'More apps',
      icon: 'layer-group',
      subTitle: 'App plugins that extend the Grafana experience',
      id: NavID.apps,
      sortWeight: NavWeight.apps,
      url: '/apps',
    },
  },
  [NavID.observability]: {
    shell: {
      text: 'Observability',
      id: NavID.observability,
      subTitle:
        "Monitor infrastructure and applications in real time with Grafana Cloud's fully managed observability suite",
      icon: 'heart-rate',
      sortWeight: NavWeight.observability,
      url: '/observability',
    },
  },
  [NavID.infrastructure]: {
    shell: {
      text: 'Infrastructure',
      id: NavID.infrastructure,
      subTitle: "Understand your infrastructure's health",
      icon: 'heart-rate',
      sortWeight: NavWeight.infrastructure,
      url: '/infrastructure',
    },
  },
  [NavID.alertsAndIncidents]: {
    shell: {
      text: 'Alerts & IRM',
      id: NavID.alertsAndIncidents,
      subTitle: 'Alerting and incident management apps',
      icon: 'bell',
      sortWeight: NavWeight.alertsAndIncidents,
      url: '/alerts-and-incidents',
    },
    absorbs: [{ id: NavID.alerting, sortWeight: 2 }],
  },
  [NavID.testingAndSynthetics]: {
    shell: {
      text: 'Testing & synthetics',
      id: NavID.testingAndSynthetics,
      subTitle: 'Optimize performance with k6 and Synthetic Monitoring insights',
      icon: 'k6',
      sortWeight: NavWeight.testingAndSynthetics,
      url: '/testing-and-synthetics',
    },
  },
  [NavID.adaptiveTelemetry]: {
    shell: {
      text: 'Adaptive Telemetry',
      id: NavID.adaptiveTelemetry,
      subTitle:
        'Reduce noise, cut costs, and accelerate troubleshooting by intelligently ingesting only the telemetry data that matters most.',
      icon: 'adaptive-telemetry',
      sortWeight: NavWeight.adaptiveTelemetry,
      url: 'adaptive-telemetry',
    },
    // Icon URL comes from the Adaptive Telemetry plugins' logos (they all match)
    imgFromAppLogo: true,
  },
};
