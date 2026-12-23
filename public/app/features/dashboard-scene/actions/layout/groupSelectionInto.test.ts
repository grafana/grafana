import { getPanelPlugin } from '@grafana/data/test';
import { setPluginImportUtils } from '@grafana/runtime';
import { sceneGraph, SceneTimeRange, VizPanel } from '@grafana/scenes';

import { DashboardScene } from '../../scene/DashboardScene';
import { AutoGridItem } from '../../scene/layout-auto-grid/AutoGridItem';
import { AutoGridLayout } from '../../scene/layout-auto-grid/AutoGridLayout';
import { AutoGridLayoutManager } from '../../scene/layout-auto-grid/AutoGridLayoutManager';
import { RowItem } from '../../scene/layout-rows/RowItem';
import { RowsLayoutManager } from '../../scene/layout-rows/RowsLayoutManager';
import { TabsLayoutManager } from '../../scene/layout-tabs/TabsLayoutManager';
import { type DashboardLayoutManager } from '../../scene/types/DashboardLayoutManager';
import { activateFullSceneTree } from '../../utils/test-utils';

import { groupSelectionInto } from './groupSelectionInto';
import { removePanel } from './removePanels';

setPluginImportUtils({
  importPanelPlugin: (id: string) => Promise.resolve(getPanelPlugin({})),
  getPanelPluginFromCache: (id: string) => undefined,
});

function setupAutoGrid(...keys: string[]) {
  const panels = keys.map((key) => new VizPanel({ key, pluginId: 'text' }));
  const dashboard = new DashboardScene({
    isEditing: true,
    body: new AutoGridLayoutManager({
      layout: new AutoGridLayout({ children: panels.map((body) => new AutoGridItem({ body })) }),
    }),
  });
  dashboard.activateSidebar();
  return { dashboard, sidebar: dashboard.state.sidebar, panels };
}

function panelKeys(layout: DashboardLayoutManager) {
  return layout.getVizPanels().map((panel) => panel.state.key);
}

describe('groupSelectionInto', () => {
  it('groups the selection into a tab and supports undo/redo', () => {
    const p1 = new VizPanel({ key: 'panel-1', title: 'panel-1', pluginId: 'text' });
    const p2 = new VizPanel({ key: 'panel-2', title: 'panel-2', pluginId: 'text' });
    const p3 = new VizPanel({ key: 'panel-3', title: 'panel-3', pluginId: 'text' });
    const grid = new AutoGridLayoutManager({
      layout: new AutoGridLayout({
        children: [new AutoGridItem({ body: p1 }), new AutoGridItem({ body: p2 }), new AutoGridItem({ body: p3 })],
      }),
    });

    const dashboard = new DashboardScene({
      $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
      isEditing: true,
      body: grid,
    });

    activateFullSceneTree(dashboard);

    groupSelectionInto({ source: dashboard, items: [p1, p3], target: 'tab' });

    const body = dashboard.state.body;
    expect(body).toBeInstanceOf(TabsLayoutManager);

    if (!(body instanceof TabsLayoutManager)) {
      throw new Error('expected tabs layout');
    }

    // The selection is grouped into the first tab; the untouched panel is partitioned into a second.
    expect(body.state.tabs).toHaveLength(2);

    const [tab1Panel1, tab1panel2] = body.state.tabs[0].getLayout().getVizPanels();
    const [tab2Panel3] = body.state.tabs[1].getLayout().getVizPanels();

    expect(tab1Panel1).toBe(p1);
    expect(tab1panel2).toBe(p3);
    expect(tab2Panel3).toBe(p2);

    expect(dashboard.state.sidebar.getSelectedObject()).toBe(body.state.tabs[0]);

    dashboard.state.sidebar.undoAction();

    expect(dashboard.state.body === grid).toBe(true);
    expect(grid.getVizPanels().map((panel) => [p1, p2, p3].indexOf(panel))).toEqual([0, 1, 2]);

    expect(dashboard.state.sidebar.getSelectedObject()).toBeUndefined();

    dashboard.state.sidebar.redoAction();

    expect(dashboard.state.body).toBeInstanceOf(TabsLayoutManager);
  });

  it('undoes a panel removal made before the grouping', () => {
    const { dashboard, sidebar, panels } = setupAutoGrid('panel-1', 'panel-2', 'panel-3');

    removePanel(panels[1], 'actions_popover');
    groupSelectionInto({ source: dashboard, items: [panels[0]], target: 'row' });
    sidebar.undoAction();
    sidebar.undoAction();

    expect(panelKeys(dashboard.getLayout())).toEqual(['panel-1', 'panel-2', 'panel-3']);
  });

  it('redoes the same groups after a later ungroup was undone', () => {
    const { dashboard, sidebar, panels } = setupAutoGrid('panel-1', 'panel-2', 'panel-3', 'panel-4');

    groupSelectionInto({ source: dashboard, items: [panels[0], panels[2]], target: 'row' });
    sceneGraph.findDescendents(dashboard, RowsLayoutManager)[0].ungroupRows();
    sidebar.undoAction();
    sidebar.undoAction();
    sidebar.redoAction();

    expect(sceneGraph.findDescendents(dashboard, RowItem).map((row) => panelKeys(row.getLayout()))).toEqual([
      ['panel-1', 'panel-3'],
      ['panel-2', 'panel-4'],
    ]);
  });
});
