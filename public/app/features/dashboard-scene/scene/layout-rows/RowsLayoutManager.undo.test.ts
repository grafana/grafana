import { VizPanel } from '@grafana/scenes';
import { appEvents } from 'app/core/app_events';

import { renameElement } from '../../actions/element/renameElement';
import { getEditableElementFor } from '../../actions/utils/getEditableElementFor';
import { DashboardScene } from '../DashboardScene';
import { AutoGridItem } from '../layout-auto-grid/AutoGridItem';
import { AutoGridLayout } from '../layout-auto-grid/AutoGridLayout';
import { AutoGridLayoutManager } from '../layout-auto-grid/AutoGridLayoutManager';
import { DefaultGridLayoutManager } from '../layout-default/DefaultGridLayoutManager';
import { TabItem } from '../layout-tabs/TabItem';
import { TabsLayoutManager } from '../layout-tabs/TabsLayoutManager';
import { GridLayoutType } from '../layouts-shared/utils';
import { type DashboardLayoutManager } from '../types/DashboardLayoutManager';

import { RowItem } from './RowItem';
import { RowsLayoutManager } from './RowsLayoutManager';

function buildPanels(...keys: string[]) {
  return keys.map((key) => new VizPanel({ key, pluginId: 'text' }));
}

function buildRows({ autoGridInRowB = false } = {}) {
  const rowBLayout = autoGridInRowB
    ? new AutoGridLayoutManager({
        layout: new AutoGridLayout({ children: buildPanels('panel-3').map((body) => new AutoGridItem({ body })) }),
      })
    : DefaultGridLayoutManager.fromVizPanels(buildPanels('panel-3'));

  return new RowsLayoutManager({
    rows: [
      new RowItem({
        title: 'Row A',
        layout: DefaultGridLayoutManager.fromVizPanels(buildPanels('panel-1', 'panel-2')),
      }),
      new RowItem({ title: 'Row B', layout: rowBLayout }),
      new RowItem({ title: 'Row C', layout: DefaultGridLayoutManager.fromVizPanels(buildPanels('panel-4')) }),
    ],
  });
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

  if (layout instanceof RowsLayoutManager) {
    return layout.state.rows.map((row) => ({ title: row.state.title, ...describeGrid(row.getLayout()) }));
  }

  return describeGrid(layout);
}

describe('RowsLayoutManager undo history', () => {
  afterEach(() => jest.restoreAllMocks());

  it.each(['dashboard', 'tab'] as const)(
    'undoes Ungroup rows in one step when the rows belong to the %s',
    (container) => {
      const rows = buildRows();
      const tab = container === 'tab' ? new TabItem({ title: 'Tab', layout: rows }) : undefined;
      const { dashboard, sidebar, history } = setup(tab ? new TabsLayoutManager({ tabs: [tab] }) : rows);
      const parent = tab ?? dashboard;

      rows.ungroupRows();

      expect(summarize(parent.getLayout())).toEqual({
        grid: 'GridLayout',
        panels: ['panel-1', 'panel-2', 'panel-3', 'panel-4'],
      });
      expect(history()).toEqual(['Ungroup rows']);

      sidebar.undoAction();

      expect(summarize(parent.getLayout())).toEqual([
        { title: 'Row A', grid: 'GridLayout', panels: ['panel-1', 'panel-2'] },
        { title: 'Row B', grid: 'GridLayout', panels: ['panel-3'] },
        { title: 'Row C', grid: 'GridLayout', panels: ['panel-4'] },
      ]);
      expect(history()).toEqual([]);
    }
  );

  it.each([GridLayoutType.AutoGridLayout, GridLayoutType.GridLayout])(
    'undoes Ungroup rows in one step when mixed grids are converted to %s',
    (gridLayoutType) => {
      const rows = buildRows({ autoGridInRowB: true });
      const { dashboard, sidebar, history } = setup(rows);
      const publish = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});

      rows.ungroupRows();
      publish.mock.calls[0][0].payload.props.onSelect(gridLayoutType);

      expect(summarize(dashboard.getLayout())).toEqual({
        grid: gridLayoutType,
        panels: ['panel-1', 'panel-2', 'panel-3', 'panel-4'],
      });
      expect(history()).toEqual(['Ungroup rows']);

      sidebar.undoAction();

      expect(summarize(dashboard.getLayout())).toEqual([
        { title: 'Row A', grid: 'GridLayout', panels: ['panel-1', 'panel-2'] },
        { title: 'Row B', grid: 'AutoGridLayout', panels: ['panel-3'] },
        { title: 'Row C', grid: 'GridLayout', panels: ['panel-4'] },
      ]);
      expect(history()).toEqual([]);
    }
  );

  it('undoes and redoes a row removal made before Ungroup rows', () => {
    const rows = buildRows();
    const { dashboard, sidebar, history } = setup(rows);

    rows.removeRow(rows.state.rows[1]);
    rows.ungroupRows();
    sidebar.undoAction();
    sidebar.undoAction();

    expect(summarize(dashboard.getLayout())).toEqual([
      { title: 'Row A', grid: 'GridLayout', panels: ['panel-1', 'panel-2'] },
      { title: 'Row B', grid: 'GridLayout', panels: ['panel-3'] },
      { title: 'Row C', grid: 'GridLayout', panels: ['panel-4'] },
    ]);
    expect(history()).toEqual([]);

    sidebar.redoAction();
    sidebar.redoAction();

    const panels = dashboard.getLayout().getVizPanels();
    expect(panels.map((panel) => panel.state.key)).toEqual(['panel-1', 'panel-2', 'panel-4']);
  });

  it.each([
    ['rows', () => new RowsLayoutManager({ rows: [new RowItem({ title: 'Overview' })] })],
    ['tabs', () => new TabsLayoutManager({ tabs: [new TabItem({ title: 'Overview' })] })],
  ])('undoes a row rename made before Ungroup rows moves nested %s up', (_, buildNested) => {
    const row = new RowItem({ title: 'Details' });
    const rows = new RowsLayoutManager({ rows: [new RowItem({ title: 'Outer', layout: buildNested() }), row] });
    const { dashboard, sidebar } = setup(rows);

    renameElement({ source: row, element: getEditableElementFor(row)!, oldName: 'Details', newName: 'Overview' });
    rows.ungroupRows();
    sidebar.undoAction();

    expect(summarize(dashboard.getLayout())).toMatchObject([{ title: 'Outer' }, { title: 'Overview' }]);

    sidebar.undoAction();

    expect(summarize(dashboard.getLayout())).toMatchObject([{ title: 'Outer' }, { title: 'Details' }]);
  });

  it('undoes and redoes removing the last row together with a panel added afterwards', () => {
    const row = new RowItem({ title: 'Row A', layout: DefaultGridLayoutManager.fromVizPanels(buildPanels('panel-1')) });
    const { dashboard, sidebar, history } = setup(new RowsLayoutManager({ rows: [row] }));

    row.onDelete();
    dashboard.addPanel(new VizPanel({ title: 'Added', pluginId: 'text' }));
    sidebar.undoAction();
    sidebar.undoAction();

    expect(summarize(dashboard.getLayout())).toEqual([{ title: 'Row A', grid: 'GridLayout', panels: ['panel-1'] }]);
    expect(history()).toEqual([]);

    sidebar.redoAction();
    sidebar.redoAction();

    expect(
      dashboard
        .getLayout()
        .getVizPanels()
        .map((panel) => panel.state.title)
    ).toEqual(['Added']);
    expect(history()).toEqual(['Remove Row', 'Add Panel']);
  });
});
