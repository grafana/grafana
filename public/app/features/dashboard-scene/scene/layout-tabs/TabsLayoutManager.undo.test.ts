import { VizPanel } from '@grafana/scenes';
import { appEvents } from 'app/core/app_events';

import { DashboardScene } from '../DashboardScene';
import { AutoGridItem } from '../layout-auto-grid/AutoGridItem';
import { AutoGridLayout } from '../layout-auto-grid/AutoGridLayout';
import { AutoGridLayoutManager } from '../layout-auto-grid/AutoGridLayoutManager';
import { DefaultGridLayoutManager } from '../layout-default/DefaultGridLayoutManager';
import { GridLayoutType } from '../layouts-shared/utils';
import { type DashboardLayoutManager } from '../types/DashboardLayoutManager';

import { TabItem } from './TabItem';
import { TabsLayoutManager } from './TabsLayoutManager';

function buildPanels(...keys: string[]) {
  return keys.map((key) => new VizPanel({ key, pluginId: 'text' }));
}

function setup(body: DashboardLayoutManager) {
  const dashboard = new DashboardScene({ isEditing: true, body });
  dashboard.activateSidebar();
  const sidebar = dashboard.state.sidebar;
  return { dashboard, sidebar, history: () => sidebar.state.undoStack.map((action) => action.description) };
}

function summarize(layout: DashboardLayoutManager) {
  const describeGrid = (grid: DashboardLayoutManager) => ({
    grid: grid.descriptor.id,
    panels: grid.getVizPanels().map((panel) => panel.state.key),
  });

  if (layout instanceof TabsLayoutManager) {
    return layout.state.tabs.map((tab) => ({ title: tab.state.title, ...describeGrid(tab.getLayout()) }));
  }

  return describeGrid(layout);
}

describe('TabsLayoutManager undo history', () => {
  afterEach(() => jest.restoreAllMocks());

  it.each([GridLayoutType.AutoGridLayout, GridLayoutType.GridLayout])(
    'undoes Ungroup tabs in one step when mixed grids are converted to %s',
    (gridLayoutType) => {
      const tabs = new TabsLayoutManager({
        tabs: [
          new TabItem({
            title: 'Tab A',
            layout: DefaultGridLayoutManager.fromVizPanels(buildPanels('panel-1', 'panel-2')),
          }),
          new TabItem({
            title: 'Tab B',
            layout: new AutoGridLayoutManager({
              layout: new AutoGridLayout({
                children: buildPanels('panel-3').map((body) => new AutoGridItem({ body })),
              }),
            }),
          }),
        ],
      });
      const { dashboard, sidebar, history } = setup(tabs);
      const publish = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});

      tabs.ungroupTabs();
      publish.mock.calls[0][0].payload.props.onSelect(gridLayoutType);

      expect(summarize(dashboard.getLayout())).toEqual({
        grid: gridLayoutType,
        panels: ['panel-1', 'panel-2', 'panel-3'],
      });
      expect(history()).toEqual(['Ungroup tabs']);

      sidebar.undoAction();

      expect(summarize(dashboard.getLayout())).toEqual([
        { title: 'Tab A', grid: 'GridLayout', panels: ['panel-1', 'panel-2'] },
        { title: 'Tab B', grid: 'AutoGridLayout', panels: ['panel-3'] },
      ]);
      expect(history()).toEqual([]);
    }
  );

  it('undoes a tab removal made before Ungroup tabs', () => {
    const tabs = new TabsLayoutManager({
      tabs: ['Tab A', 'Tab B', 'Tab C'].map(
        (title, index) =>
          new TabItem({ title, layout: DefaultGridLayoutManager.fromVizPanels(buildPanels(`panel-${index + 1}`)) })
      ),
    });
    const { dashboard, sidebar, history } = setup(tabs);

    tabs.removeTab(tabs.state.tabs[1]);
    tabs.ungroupTabs();
    sidebar.undoAction();
    sidebar.undoAction();

    expect(summarize(dashboard.getLayout())).toEqual([
      { title: 'Tab A', grid: 'GridLayout', panels: ['panel-1'] },
      { title: 'Tab B', grid: 'GridLayout', panels: ['panel-2'] },
      { title: 'Tab C', grid: 'GridLayout', panels: ['panel-3'] },
    ]);
    expect(history()).toEqual([]);
  });

  it('undoes and redoes removing the last tab together with a panel added afterwards', () => {
    const tab = new TabItem({ title: 'Tab A', layout: DefaultGridLayoutManager.fromVizPanels(buildPanels('panel-1')) });
    const { dashboard, sidebar, history } = setup(new TabsLayoutManager({ tabs: [tab] }));

    tab.onDelete();
    dashboard.addPanel(new VizPanel({ title: 'Added', pluginId: 'text' }));
    sidebar.undoAction();
    sidebar.undoAction();

    expect(summarize(dashboard.getLayout())).toEqual([{ title: 'Tab A', grid: 'GridLayout', panels: ['panel-1'] }]);
    expect(history()).toEqual([]);

    sidebar.redoAction();
    sidebar.redoAction();

    expect(
      dashboard
        .getLayout()
        .getVizPanels()
        .map((panel) => panel.state.title)
    ).toEqual(['Added']);
    expect(history()).toEqual(['Remove Tab', 'Add Panel']);
  });
});
