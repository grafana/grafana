import { type CustomVariableValue, type FormatVariable, type SceneObject } from '@grafana/scenes';

import { DashboardScene } from './DashboardScene';
import { RowsLayoutManager } from './layout-rows/RowsLayoutManager';
import { TabsLayoutManager } from './layout-tabs/TabsLayoutManager';
import { type AnyDashboardLayoutManager } from './types/DashboardLayoutManager';

export class DashboardTabStateMacro implements FormatVariable {
  private static resolving = new WeakSet<DashboardScene>();
  public state: FormatVariable['state'];

  public constructor(
    name: string,
    private sceneObject: SceneObject
  ) {
    this.state = { name, type: 'url_macro' };
  }

  public getValue(): CustomVariableValue | undefined {
    const dashboard = this.sceneObject.getRoot();
    // Tab and row slugs interpolate their titles, which can reference this macro.
    if (!(dashboard instanceof DashboardScene) || DashboardTabStateMacro.resolving.has(dashboard)) {
      return;
    }

    DashboardTabStateMacro.resolving.add(dashboard);
    try {
      const params = getTabUrlState(dashboard);
      return { formatter: () => params.toString() };
    } finally {
      DashboardTabStateMacro.resolving.delete(dashboard);
    }
  }
}

/** URL params describing which tab is currently selected at every level of the dashboard. */
export function getTabUrlState(dashboard: DashboardScene): URLSearchParams {
  const params = new URLSearchParams();
  collectTabState(dashboard.getLayout(), params);
  return params;
}

function collectTabState(layout: AnyDashboardLayoutManager, params: URLSearchParams) {
  if (layout instanceof TabsLayoutManager) {
    const tab = layout.getCurrentTab();
    // URL sync can set the slug before repeated tabs have been built.
    const slug = tab?.getSlug() ?? layout.state.currentTabSlug;
    if (slug) {
      params.set(layout.getUrlKey(), slug);
    }
    if (tab) {
      collectTabState(tab.getLayout(), params);
    }
  } else if (layout instanceof RowsLayoutManager) {
    for (const row of layout.state.rows) {
      collectTabState(row.getLayout(), params);
      for (const repeat of row.state.repeatedRows ?? []) {
        collectTabState(repeat.getLayout(), params);
      }
    }
  }
}
