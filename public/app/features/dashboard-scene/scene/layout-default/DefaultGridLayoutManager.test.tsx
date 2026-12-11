import { testWithFeatureToggles } from 'test/test-utils';

import {
  type SceneGridItemLike,
  SceneGridLayout,
  SceneGridRow,
  SceneQueryRunner,
  SceneTimeRange,
  SceneVariableSet,
  VizPanel,
} from '@grafana/scenes';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { TABLE_TRANSFORMATIONS_OWNER } from 'app/features/table/constants';

import { renameElement } from '../../actions/element/renameElement';
import { getEditableElementFor } from '../../actions/utils/getEditableElementFor';
import { buildPanelEditScene } from '../../panel-edit/PanelEditor';
import { transformSceneToSaveModelSchemaV2 } from '../../serialization/transformSceneToSaveModelSchemaV2';
import { findVizPanelByKey } from '../../utils/findVizPanel';
import { getLayoutManagerFor } from '../../utils/getLayoutManagerFor';
import { getQueryRunnerFor } from '../../utils/getQueryRunnerFor';
import { DashboardScene } from '../DashboardScene';
import { AutoGridItem } from '../layout-auto-grid/AutoGridItem';
import { AutoGridLayout } from '../layout-auto-grid/AutoGridLayout';
import { AutoGridLayoutManager } from '../layout-auto-grid/AutoGridLayoutManager';
import { RowItem } from '../layout-rows/RowItem';
import { RowsLayoutManager } from '../layout-rows/RowsLayoutManager';
import { changeLayoutTo } from '../layouts-shared/utils';
import { type DashboardSceneState } from '../types/dashboard';

import { DashboardGridItem } from './DashboardGridItem';
import { DefaultGridLayoutManager } from './DefaultGridLayoutManager';

afterEach(() => setTestFlags({}));

describe('DefaultGridLayoutManager', () => {
  it('disables a freshly attached grid when it activates during review', () => {
    setTestFlags({ dashboardNewLayouts: true, 'grafana.dashboardPreviewMode': true });
    const manager = DefaultGridLayoutManager.createEmpty();
    new DashboardScene({ body: manager, isEditing: true, mode: 'view' });
    expect(manager.state.grid.state.isDraggable).toBe(true);

    const deactivate = manager.activate();
    expect(manager.state.grid.state.isDraggable).toBe(false);
    deactivate();
  });

  describe('edit presentation', () => {
    testWithFeatureToggles({ enable: ['dashboardNewLayouts'] });

    it('disables interaction immediately and cancels a pending enable when switching to review', () => {
      jest.useFakeTimers();
      try {
        const { manager, grid } = setup();
        grid.setState({ isDraggable: true, isResizable: true });
        manager.editModeChanged(true);
        manager.editModeChanged(false);

        expect(grid.state.isDraggable).toBe(false);
        expect(grid.state.isResizable).toBe(false);
        jest.runOnlyPendingTimers();
        expect(grid.state.isDraggable).toBe(false);
        expect(grid.state.isResizable).toBe(false);

        manager.editModeChanged(true);
        jest.runOnlyPendingTimers();
        expect(grid.state.isDraggable).toBe(true);
        expect(grid.state.isResizable).toBe(true);
      } finally {
        jest.useRealTimers();
      }
    });
  });

  describe('getVizPanels', () => {
    it('Should return all panels', () => {
      const { manager } = setup();
      const vizPanels = manager.getVizPanels();

      expect(vizPanels.length).toBe(4);
      expect(vizPanels[0].state.title).toBe('Panel A');
      expect(vizPanels[1].state.title).toBe('Panel B');
      expect(vizPanels[2].state.title).toBe('Panel C');
      expect(vizPanels[3].state.title).toBe('Panel D');
    });

    it('Should return an empty array when scene has no panels', () => {
      const { manager } = setup({ gridItems: [] });
      const vizPanels = manager.getVizPanels();
      expect(vizPanels.length).toBe(0);
    });
  });

  describe('addPanel', () => {
    it('Should add a new panel', () => {
      const { manager } = setup();

      const vizPanel = new VizPanel({
        title: 'Panel Title',
        pluginId: 'timeseries',
        $data: new SceneQueryRunner({ key: 'data-query-runner', queries: [{ refId: 'A' }] }),
      });

      manager.addPanel(vizPanel);

      const panel = findVizPanelByKey(manager, vizPanel.state.key)!;
      const gridItem = panel.parent as DashboardGridItem;

      expect(panel).toBeDefined();
      expect(gridItem.state.y).toBe(0);
    });
  });

  it('moves the original Auto grid panel and its repeat variable into the Custom grid', () => {
    const panel = new VizPanel({ key: 'panel-1', pluginId: 'table' });
    const autoGrid = new AutoGridLayoutManager({
      layout: new AutoGridLayout({ children: [new AutoGridItem({ body: panel, variableName: 'server' })] }),
    });
    const customGrid = DefaultGridLayoutManager.createEmpty();

    customGrid.mergeGrid(autoGrid);

    const [destination] = customGrid.state.grid.state.children;
    expect(customGrid.getVizPanels()[0] === panel).toBe(true);
    expect(panel.parent === destination).toBe(true);
    expect(destination.parent === customGrid.state.grid).toBe(true);
    expect(destination.state).toMatchObject({ variableName: 'server' });
  });

  describe('addNewRow', () => {
    it('Should create and add a new row to the dashboard', () => {
      const { manager, grid } = setup();
      const row = manager.addNewRow();

      expect(grid.state.children.length).toBe(2);
      expect(row.state.key).toBe('panel-4');
      expect(row.state.children[0].state.key).toBe('griditem-1');
      expect(row.state.children[1].state.key).toBe('griditem-2');
    });

    it('Should create a row and add all panels in the dashboard under it', () => {
      const { manager, grid } = setup({
        gridItems: [
          new DashboardGridItem({
            key: 'griditem-1',
            x: 0,
            body: new VizPanel({
              title: 'Panel A',
              key: 'panel-1',
              pluginId: 'table',
              $data: new SceneQueryRunner({ key: 'data-query-runner', queries: [{ refId: 'A' }] }),
            }),
          }),
          new DashboardGridItem({
            key: 'griditem-2',
            body: new VizPanel({
              title: 'Panel B',
              key: 'panel-2',
              pluginId: 'table',
            }),
          }),
        ],
      });

      const row = manager.addNewRow();

      expect(grid.state.children.length).toBe(1);
      expect(row.state.children.length).toBe(2);
    });

    it('Should create and add two new rows, but the second has no children', () => {
      const { manager, grid } = setup();
      const row1 = manager.addNewRow();
      const row2 = manager.addNewRow();

      expect(grid.state.children.length).toBe(3);
      expect(row1.state.children.length).toBe(2);
      expect(row2.state.children.length).toBe(0);
    });

    it('Should create an empty row when nothing else in dashboard', () => {
      const { manager, grid } = setup({ gridItems: [] });
      const row = manager.addNewRow();

      expect(grid.state.children.length).toBe(1);
      expect(row.state.children.length).toBe(0);
    });
  });

  describe('Remove row', () => {
    it('Should remove a row and move its children to the grid layout', () => {
      const { manager, grid } = setup();
      const row = grid.state.children[2] as SceneGridRow;

      manager.removeRow(row);

      expect(grid.state.children.length).toBe(4);
    });

    it('Should remove a row and its children', () => {
      const { manager, grid } = setup();
      const row = grid.state.children[2] as SceneGridRow;

      manager.removeRow(row, true);

      expect(grid.state.children.length).toBe(2);
    });

    it('Should remove an empty row from the layout', () => {
      const row = new SceneGridRow({ key: 'panel-1' });
      const { manager, grid } = setup({ gridItems: [row] });

      manager.removeRow(row);

      expect(grid.state.children.length).toBe(0);
    });
  });

  describe('removePanel', () => {
    it('Should remove grid item', () => {
      const { manager } = setup();
      const panel = findVizPanelByKey(manager, 'panel-1')!;
      manager.removePanel(panel);

      expect(findVizPanelByKey(manager, 'panel-1')).toBeNull();
    });

    it('Should remove a grid item within a row', () => {
      const { manager, grid } = setup();
      const vizPanel = findVizPanelByKey(manager, 'panel-within-row1')!;

      manager.removePanel(vizPanel);

      const gridRow = grid.state.children[2] as SceneGridRow;
      expect(gridRow.state.children.length).toBe(1);
    });
  });

  describe('duplicate', () => {
    it('returns a new DefaultGridLayoutManager instance', () => {
      const { manager } = setup();

      const duplicated = manager.duplicate() as DefaultGridLayoutManager;

      expect(duplicated).toBeInstanceOf(DefaultGridLayoutManager);
      expect(duplicated).not.toBe(manager);
      expect(duplicated.state.key).not.toBe(manager.state.key);
    });

    it('deep-clones all children', () => {
      const { manager, grid } = setup();
      const originalChildren = grid.state.children;

      const duplicated = manager.duplicate() as DefaultGridLayoutManager;
      const clonedChildren = duplicated.state.grid.state.children;

      expect(clonedChildren.length).toBe(originalChildren.length);

      expect(clonedChildren[0]).not.toBe(originalChildren[0]);
      expect((clonedChildren[0] as DashboardGridItem).state.body).not.toBe(
        (originalChildren[0] as DashboardGridItem).state.body
      );

      expect(clonedChildren[1]).not.toBe(originalChildren[1]);
      expect((clonedChildren[1] as DashboardGridItem).state.body).not.toBe(
        (originalChildren[1] as DashboardGridItem).state.body
      );

      expect(clonedChildren[2]).not.toBe(originalChildren[2]);
    });

    describe('when grid items contain panels', () => {
      it('assigns unique sequential panel keys, starting after the highest existing id', () => {
        const gridItems = [
          new DashboardGridItem({
            key: 'griditem-1',
            body: new VizPanel({
              key: 'panel-39',
              title: 'Panel A',
              pluginId: 'table',
            }),
          }),
          new DashboardGridItem({
            key: 'griditem-2',
            body: new VizPanel({
              key: 'panel-40',
              title: 'Panel B',
              pluginId: 'table',
            }),
          }),
        ];
        const { manager } = setup({ gridItems });

        const duplicated = manager.duplicate() as DefaultGridLayoutManager;

        const panelKeys = duplicated.getVizPanels().map((p) => p.state.key);
        expect(panelKeys).toEqual(['panel-41', 'panel-42']);
      });
    });
  });

  describe('switching from Auto grid to Custom', () => {
    testWithFeatureToggles({ enable: ['dashboardNewLayouts'] });

    describe.each(['dashboard', 'nested row'] as const)('in the %s', (scope) => {
      it.each([
        ['delete', 'removePanel', ['panel-2']],
        ['duplicate', 'duplicatePanel', ['panel-1', 'panel-3', 'panel-2']],
      ] as const)('can %s a panel after undoing the switch', (_operation, action, expectedKeys) => {
        const { dashboard, autoGrid, sidebar } = setupLayoutSwitch(scope);

        changeLayoutTo(autoGrid, DefaultGridLayoutManager.descriptor);
        sidebar.undoAction();
        dashboard[action](findVizPanelByKey(dashboard, 'panel-1')!);

        expect(
          dashboard
            .getLayout()
            .getVizPanels()
            .map((panel) => panel.state.key)
        ).toEqual(expectedKeys);
      });

      it('keeps cleared table transformations cleared on redo and carries new changes on undo', () => {
        const { dashboard, autoGrid, sidebar } = setupLayoutSwitch(scope);
        const tableTransformations = () => findVizPanelByKey(dashboard, 'panel-1')!.getRuntimeTransformations();
        findVizPanelByKey(dashboard, 'panel-1')!.setState({ pluginId: 'table' });
        const hideA = [{ id: 'organize', options: { excludeByName: { A: true } } }];
        const hideB = [{ id: 'organize', options: { excludeByName: { B: true } } }];
        tableTransformations().set(TABLE_TRANSFORMATIONS_OWNER, hideA);

        changeLayoutTo(autoGrid, DefaultGridLayoutManager.descriptor);
        sidebar.undoAction();
        expect(tableTransformations().get(TABLE_TRANSFORMATIONS_OWNER)).toEqual(hideA);
        tableTransformations().set(TABLE_TRANSFORMATIONS_OWNER, []);
        sidebar.redoAction();
        expect(tableTransformations().get(TABLE_TRANSFORMATIONS_OWNER)).toEqual([]);

        tableTransformations().set(TABLE_TRANSFORMATIONS_OWNER, hideB);
        sidebar.undoAction();
        expect(tableTransformations().get(TABLE_TRANSFORMATIONS_OWNER)).toEqual(hideB);
      });
    });

    it('discards panel edits from the saved dashboard model after undoing the switch', () => {
      const { dashboard, autoGrid, sidebar } = setupLayoutSwitch('dashboard');

      changeLayoutTo(autoGrid, DefaultGridLayoutManager.descriptor);
      sidebar.undoAction();

      const panel = findVizPanelByKey(dashboard, 'panel-1')!;
      const editor = buildPanelEditScene(panel);
      dashboard.setState({ editPanel: editor });
      dashboard.updatePanelTitle(panel, 'Discard this title');
      editor.onDiscard();

      expect(findVizPanelByKey(dashboard, 'panel-1')!.state.title).toBe('Panel A');
      expect(transformSceneToSaveModelSchemaV2(dashboard).elements['panel-1'].spec.title).toBe('Panel A');
    });

    it('preserves panel ownership and an earlier rename through undo and redo', () => {
      const { dashboard, autoGrid, sidebar } = setupLayoutSwitch('dashboard');
      const panel = findVizPanelByKey(dashboard, 'panel-1')!;
      const element = getEditableElementFor(panel)!;
      renameElement({ source: panel, element, oldName: 'Panel A', newName: 'Renamed panel' });

      changeLayoutTo(autoGrid, DefaultGridLayoutManager.descriptor);
      const customGrid = dashboard.getLayout();
      expect(customGrid.descriptor.id).toBe('GridLayout');
      expect(getLayoutManagerFor(findVizPanelByKey(dashboard, 'panel-1')!).descriptor.id).toBe('GridLayout');

      sidebar.undoAction();
      const restoredPanel = findVizPanelByKey(dashboard, 'panel-1')!;
      expect(restoredPanel === panel).toBe(true);
      expect(getLayoutManagerFor(restoredPanel).descriptor.id).toBe('AutoGridLayout');
      sidebar.undoAction();
      expect(findVizPanelByKey(dashboard, 'panel-1')!.state.title).toBe('Panel A');

      sidebar.redoAction();
      expect(findVizPanelByKey(dashboard, 'panel-1')!.state.title).toBe('Renamed panel');
      sidebar.redoAction();
      const redonePanel = findVizPanelByKey(dashboard, 'panel-1')!;
      expect(redonePanel.state.title).toBe('Renamed panel');
      expect(getLayoutManagerFor(redonePanel).descriptor.id).toBe('GridLayout');
    });
  });

  describe('createFromLayout', () => {
    it('preserves panel pluginId, title and options when creating from AutoGridLayoutManager', () => {
      const autoLayout = setupSceneWithAutoGrid();

      const defaultLayout = DefaultGridLayoutManager.createFromLayout(autoLayout);

      const children = defaultLayout.state.grid.state.children;
      expect(children).toHaveLength(1);
      const panel = (children[0] as DashboardGridItem).state.body;
      expect(panel.state.pluginId).toBe(panelPluginId);
      expect(panel.state.title).toBe(panelTitle);
      expect(panel.state.options).toEqual(panelOptions);
    });

    it('preserves panel queries when creating from AutoGridLayoutManager', () => {
      const autoLayout = setupSceneWithAutoGrid();

      const defaultLayout = DefaultGridLayoutManager.createFromLayout(autoLayout);

      const children = defaultLayout.state.grid.state.children;
      const panel = (children[0] as DashboardGridItem).state.body;
      const runner = getQueryRunnerFor(panel);
      expect(runner).toBeDefined();
      expect(runner?.state.queries).toEqual(queries);
    });

    it('preserves temporary table transformations when converting an Auto grid', () => {
      const panel = new VizPanel({ key: 'panel-1', pluginId: 'table' });
      const autoLayout = setupSceneWithAutoGrid([panel]);
      const transformations = [{ id: 'organize', options: { excludeByName: { A: true } } }];
      panel.getRuntimeTransformations().set(TABLE_TRANSFORMATIONS_OWNER, transformations);

      const layout = DefaultGridLayoutManager.createFromLayout(autoLayout);
      const [convertedPanel] = layout.getVizPanels();

      expect(convertedPanel.getRuntimeTransformations().get(TABLE_TRANSFORMATIONS_OWNER)).toEqual(transformations);
    });

    it('preserves order of panels when creating DefaultGridLayoutManager from AutoGridLayoutManager', () => {
      const panelA = new VizPanel({ key: 'panel-a', title: 'Panel A', pluginId: 'table' });
      const panelB = new VizPanel({ key: 'panel-b', title: 'Panel B', pluginId: 'timeseries' });
      const panelC = new VizPanel({ key: 'panel-c', title: 'Panel C', pluginId: 'stat' });

      const autoLayout = setupSceneWithAutoGrid([panelA, panelB, panelC]);

      const defaultLayout = DefaultGridLayoutManager.createFromLayout(autoLayout);

      const children = defaultLayout.state.grid.state.children;
      expect(children).toHaveLength(3);
      expect(children[0]).toBeInstanceOf(DashboardGridItem);
      expect(children[1]).toBeInstanceOf(DashboardGridItem);
      expect(children[2]).toBeInstanceOf(DashboardGridItem);
      expect((children[0] as DashboardGridItem).state.body.state.title).toBe('Panel A');
      expect((children[1] as DashboardGridItem).state.body.state.title).toBe('Panel B');
      expect((children[2] as DashboardGridItem).state.body.state.title).toBe('Panel C');
    });

    it('preserves repeat variable (variableName) when creating DefaultGridLayoutManager from AutoGridLayoutManager', () => {
      const variableName = 'myRepeatVar';

      const dashboard = new DashboardScene({
        $variables: new SceneVariableSet({ variables: [] }),
        $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
        isEditing: true,
        body: new AutoGridLayoutManager({
          layout: new AutoGridLayout({
            children: [new AutoGridItem({ key: `auto-grid-item-1`, body: getDefaultVizPanel(), variableName })],
          }),
        }),
      });

      const defaultLayout = DefaultGridLayoutManager.createFromLayout(dashboard.state.body);

      const children = defaultLayout.state.grid.state.children;
      expect(children).toHaveLength(1);
      expect(children[0]).toBeInstanceOf(DashboardGridItem);
      expect((children[0] as DashboardGridItem).state.variableName).toBe(variableName);
    });

    it('does not set variableName when DashboardGridItem has no repeat variable', () => {
      const autoLayout = setupSceneWithAutoGrid();
      const defaultLayout = DefaultGridLayoutManager.createFromLayout(autoLayout);

      const children = defaultLayout.state.grid.state.children;
      expect(children).toHaveLength(1);
      expect((children[0] as DashboardGridItem).state.variableName).toBeUndefined();
    });
  });
});

interface TestOptions {
  gridItems: SceneGridItemLike[];
}

function setup(options?: TestOptions) {
  const gridItems = options?.gridItems ?? [
    new DashboardGridItem({
      key: 'griditem-1',
      x: 0,
      body: new VizPanel({
        title: 'Panel A',
        key: 'panel-1',
        pluginId: 'table',
        $data: new SceneQueryRunner({ key: 'data-query-runner', queries: [{ refId: 'A' }] }),
      }),
    }),
    new DashboardGridItem({
      key: 'griditem-2',
      body: new VizPanel({
        title: 'Panel B',
        key: 'panel-2',
        pluginId: 'table',
      }),
    }),
    new SceneGridRow({
      key: 'panel-3',
      title: 'row',
      children: [
        new DashboardGridItem({
          body: new VizPanel({
            title: 'Panel C',
            key: 'panel-within-row1',
            pluginId: 'table',
          }),
        }),
        new DashboardGridItem({
          body: new VizPanel({
            title: 'Panel D',
            key: 'panel-within-row2',
            pluginId: 'table',
          }),
        }),
      ],
    }),
  ];

  const grid = new SceneGridLayout({ children: gridItems });
  const manager = new DefaultGridLayoutManager({ grid: grid });

  const scene = new DashboardScene({ body: manager });
  // add/remove/duplicate publish edit actions that the sidebar performs.
  scene.activateSidebar();

  return { manager, grid, scene };
}

const panelOptions = { legend: { displayMode: 'list', placement: 'bottom' } };
const panelTitle = 'Test panel';
const panelPluginId = 'timeseries';
const queries = [{ refId: 'A', datasource: { type: 'test', uid: 'ds1' } }];

const getDefaultVizPanel = () =>
  new VizPanel({
    key: 'panel-1',
    pluginId: panelPluginId,
    title: panelTitle,
    options: panelOptions,
    $data: new SceneQueryRunner({ key: 'test', queries }),
  });

function setupSceneWithAutoGrid(panels = [getDefaultVizPanel()], sceneOptions?: Partial<DashboardSceneState>) {
  const dashboard = new DashboardScene({
    $variables: new SceneVariableSet({ variables: [] }),
    $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
    ...sceneOptions,
    body: new AutoGridLayoutManager({
      layout: new AutoGridLayout({
        children: panels.map((panel, index) => new AutoGridItem({ key: `auto-grid-item-${index + 1}`, body: panel })),
      }),
    }),
  });
  return dashboard.state.body;
}

function setupLayoutSwitch(scope: 'dashboard' | 'nested row') {
  const autoGrid = new AutoGridLayoutManager({
    layout: new AutoGridLayout({
      children: [
        new AutoGridItem({ body: new VizPanel({ key: 'panel-1', title: 'Panel A', pluginId: 'text' }) }),
        new AutoGridItem({ body: new VizPanel({ key: 'panel-2', title: 'Panel B', pluginId: 'text' }) }),
      ],
    }),
  });
  const body =
    scope === 'dashboard'
      ? autoGrid
      : new RowsLayoutManager({
          rows: [
            new RowItem({
              title: 'Outer row',
              layout: new RowsLayoutManager({ rows: [new RowItem({ title: 'Inner row', layout: autoGrid })] }),
            }),
          ],
        });
  const dashboard = new DashboardScene({ isEditing: true, mode: 'edit', body });
  dashboard.activateSidebar();
  return { dashboard, autoGrid, sidebar: dashboard.state.sidebar };
}
