import { type NavModelItem } from '@grafana/data';

/**
 * One name for each kind of page across the apps' menu entries, while the apps' own plugin.json files catch up.
 * Their labels reach the menu from the backend, so every app names its pages itself: a settings page is called
 * Configuration, Config or Settings, and some labels are in Title Case while the menu uses sentence case. This
 * table renames those entries in the menu, the breadcrumbs, the page titles Grafana shows and the browser tab.
 *
 * Each entry matches an app's menu entry by its exact current label, so it stops applying the moment the app's
 * plugin.json says the new label, and can then be deleted. Pages that print their own heading keep it.
 */

/** The one name for an app's settings page. Teams don't agree on it yet; this is where to settle it. */
export const APP_SETTINGS_LABEL = 'Settings';

interface LabelChange {
  /** The app's plugin id: its pages live under /a/<id>. */
  app: string;
  from: string;
  to: string;
}

const settings = (app: string, from = 'Configuration'): LabelChange => ({ app, from, to: APP_SETTINGS_LABEL });

export const APP_NAV_LABEL_CHANGES: readonly LabelChange[] = [
  settings('grafana-adaptive-metrics-app'),
  settings('grafana-app-observability-app'),
  settings('grafana-dbo11y-app'),
  settings('grafana-kowalski-app'),
  settings('grafana-k8s-app'),
  settings('grafana-asserts-app'),
  settings('k6-app'),
  settings('grafana-synthetic-monitoring-app', 'Config'),
  { app: 'grafana-app-observability-app', from: 'Service Map', to: 'Service map' },
  { app: 'grafana-cmab-app', from: 'Kubernetes Hosts', to: 'Kubernetes hosts' },
  { app: 'grafana-cmab-app', from: 'Kubernetes Containers', to: 'Kubernetes containers' },
  { app: 'grafana-cmab-app', from: 'Logs Retention', to: 'Logs retention' },
  { app: 'grafana-cmab-app', from: 'Enterprise Plugins', to: 'Enterprise plugins' },
  { app: 'grafana-cmab-app', from: 'Billable Users', to: 'Billable users' },
  { app: 'grafana-cmab-app', from: 'Usage Alerts', to: 'Usage alerts' },
  { app: 'grafana-demodashboards-app', from: 'Root Page', to: 'Root page' },
  { app: 'grafana-assistant-app', from: 'Assistant Workspace', to: 'Assistant workspace' },
  { app: 'grafana-assistant-app', from: 'Agentic Testing', to: 'Agentic testing' },
  { app: 'grafana-labels-app', from: 'Grafana IRM Labels', to: 'Grafana IRM labels' },
  { app: 'grafana-k8s-app', from: 'Kubernetes Overview', to: 'Kubernetes overview' },
  { app: 'grafana-maintenancewindows-app', from: 'Maintenance Window', to: 'Maintenance window' },
  { app: 'k6-app', from: 'Performance Testing', to: 'Performance testing' },
  { app: 'grafana-slo-app', from: 'Get Started', to: 'Get started' },
  { app: 'grafana-slo-app', from: 'Report Details', to: 'Report details' },
  { app: 'grafana-synthetic-monitoring-app', from: 'Alerts (Legacy)', to: 'Alerts (legacy)' },
];

function appOf(item: NavModelItem): string | undefined {
  return item.pluginId ?? item.url?.match(/^(?:.*?)\/a\/([^/?#]+)/)?.[1];
}

/** The menu with each app's entries renamed by the table; entries that no longer match are left alone. */
export function applyNavLabelConsistency(
  tree: NavModelItem[],
  changes: readonly LabelChange[] = APP_NAV_LABEL_CHANGES
): NavModelItem[] {
  return tree.map((item) => {
    const app = appOf(item);
    const change = app ? changes.find((c) => c.app === app && c.from === item.text) : undefined;
    return {
      ...item,
      ...(change ? { text: change.to } : {}),
      ...(item.children ? { children: applyNavLabelConsistency(item.children, changes) } : {}),
    };
  });
}
