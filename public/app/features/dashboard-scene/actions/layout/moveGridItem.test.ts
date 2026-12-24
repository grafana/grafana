import { getPanelPlugin } from '@grafana/data/test';
import { setPluginImportUtils } from '@grafana/runtime';
import { CustomVariable, sceneGraph, SceneGridLayout, SceneVariableSet, VizPanel } from '@grafana/scenes';
import { type LibraryPanel } from '@grafana/schema';

import { ConditionalRenderingTimeRangeSize } from '../../conditional-rendering/conditions/ConditionalRenderingTimeRangeSize';
import { ConditionalRenderingGroup } from '../../conditional-rendering/group/ConditionalRenderingGroup';
import { movePanelsToLayout } from '../../mutation-api/commands/movePanelsHelper';
import { DashboardScene } from '../../scene/DashboardScene';
import { AutoGridItem } from '../../scene/layout-auto-grid/AutoGridItem';
import { AutoGridLayout } from '../../scene/layout-auto-grid/AutoGridLayout';
import { AutoGridLayoutManager } from '../../scene/layout-auto-grid/AutoGridLayoutManager';
import { DashboardGridItem } from '../../scene/layout-default/DashboardGridItem';
import { DefaultGridLayoutManager } from '../../scene/layout-default/DefaultGridLayoutManager';
import { RowItem } from '../../scene/layout-rows/RowItem';
import { RowsLayoutManager } from '../../scene/layout-rows/RowsLayoutManager';
import { TabItem } from '../../scene/layout-tabs/TabItem';
import { TabsLayoutManager } from '../../scene/layout-tabs/TabsLayoutManager';
import { type DashboardDropTarget, isDashboardDropTarget } from '../../scene/types/DashboardDropTarget';
import { activateFullSceneTree } from '../../utils/test-utils';
import { getLibraryPanelBehavior } from '../../utils/utils';

import { moveGridItem } from './moveGridItem';

setPluginImportUtils({
  importPanelPlugin: () => Promise.resolve(getPanelPlugin({})),
  getPanelPluginFromCache: () => undefined,
});

type GridManager = AutoGridLayoutManager | DefaultGridLayoutManager;

function buildTestScene() {
  const panel = new VizPanel({ title: 'Panel', key: 'panel-1', pluginId: 'table' });
  const gridItem = new AutoGridItem({ key: 'grid-item-1', body: panel });
  const source = new AutoGridLayoutManager({ key: 'source', layout: new AutoGridLayout({ children: [gridItem] }) });
  const destination = new AutoGridLayoutManager({ key: 'destination', layout: new AutoGridLayout({ children: [] }) });
  const tabsManager = new TabsLayoutManager({
    tabs: [
      new TabItem({ key: 'tab-1', title: 'Tab 1', layout: source }),
      new TabItem({ key: 'tab-2', title: 'Tab 2', layout: destination }),
    ],
  });
  const dashboard = new DashboardScene({ isEditing: true, body: tabsManager });

  return { dashboard, source, destination, gridItem, panel };
}

describe('moveGridItem', () => {
  let deactivate: (() => void) | undefined;

  afterEach(() => {
    deactivate?.();
    deactivate = undefined;
  });

  describe('when moveGridItem is called', () => {
    test('the panel moves from source to destination', () => {
      const { dashboard, source, destination, gridItem, panel } = buildTestScene();
      deactivate = activateFullSceneTree(dashboard);

      moveGridItem({ source, destination, gridItem });

      expect(source.state.layout.state.children).toHaveLength(0);
      expect(destination.state.layout.state.children).toHaveLength(1);
      expect(destination.state.layout.state.children[0].state.body).toBe(panel);
    });

    test('the panel is not selected', () => {
      const { dashboard, source, destination, gridItem } = buildTestScene();
      deactivate = activateFullSceneTree(dashboard);

      moveGridItem({ source, destination, gridItem });

      expect(dashboard.state.sidebar.getSelectedObject()).toBeUndefined();
    });
  });

  describe('when undo is called after moveGridItem', () => {
    test('the panel moves back to source', () => {
      const { dashboard, source, destination, gridItem, panel } = buildTestScene();
      deactivate = activateFullSceneTree(dashboard);
      moveGridItem({ source, destination, gridItem });

      dashboard.state.sidebar.undoAction();

      expect(source.state.layout.state.children).toHaveLength(1);
      expect(source.state.layout.state.children[0].state.body).toBe(panel);
      expect(destination.state.layout.state.children).toHaveLength(0);
    });

    test('the panel is still not selected', () => {
      const { dashboard, source, destination, gridItem } = buildTestScene();
      deactivate = activateFullSceneTree(dashboard);
      moveGridItem({ source, destination, gridItem });

      dashboard.state.sidebar.undoAction();

      expect(dashboard.state.sidebar.getSelectedObject()).toBeUndefined();
    });
  });

  describe('when redo is called after undo', () => {
    test('the panel moves to destination again', () => {
      const { dashboard, source, destination, gridItem, panel } = buildTestScene();
      deactivate = activateFullSceneTree(dashboard);
      moveGridItem({ source, destination, gridItem });
      dashboard.state.sidebar.undoAction();

      dashboard.state.sidebar.redoAction();

      expect(source.state.layout.state.children).toHaveLength(0);
      expect(destination.state.layout.state.children).toHaveLength(1);
      expect(destination.state.layout.state.children[0].state.body).toBe(panel);
    });
  });

  describe('when moving between grid types that convert the wrapper (legacy grid <-> auto grid)', () => {
    function buildMixedGridScene() {
      const panel = new VizPanel({ title: 'Panel', key: 'panel-1', pluginId: 'table' });
      const gridItem = new DashboardGridItem({ body: panel, x: 0, y: 0, width: 12, height: 8 });
      const source = new DefaultGridLayoutManager({
        grid: new SceneGridLayout({ children: [gridItem], isDraggable: true, isResizable: true }),
      });
      const destination = new AutoGridLayoutManager({
        key: 'destination',
        layout: new AutoGridLayout({ children: [] }),
      });
      const tabsManager = new TabsLayoutManager({
        tabs: [
          new TabItem({ key: 'tab-1', title: 'Tab 1', layout: source }),
          new TabItem({ key: 'tab-2', title: 'Tab 2', layout: destination }),
        ],
      });
      const dashboard = new DashboardScene({ isEditing: true, body: tabsManager });

      return { dashboard, source, destination, gridItem, panel, tab1: tabsManager.state.tabs[0] };
    }

    test('redo after undo does not leave a stale wrapper behind in source', () => {
      const { dashboard, source, destination, gridItem, panel, tab1 } = buildMixedGridScene();
      deactivate = activateFullSceneTree(dashboard);

      moveGridItem({ source: tab1, destination, gridItem });
      dashboard.state.sidebar.undoAction();
      dashboard.state.sidebar.redoAction();

      expect(source.state.grid.state.children).toHaveLength(0);
      expect(destination.state.layout.state.children).toHaveLength(1);
      expect(destination.state.layout.state.children[0].state.body).toBe(panel);
    });
  });

  describe('when moving between rows', () => {
    test.each([
      { from: buildAutoGrid, to: buildCustomGrid, name: 'an auto grid to a custom grid' },
      { from: buildCustomGrid, to: buildAutoGrid, name: 'a custom grid to an auto grid' },
      { from: buildCustomGrid, to: buildCustomGrid, name: 'a custom grid to another' },
      { from: buildAutoGrid, to: buildAutoGrid, name: 'an auto grid to another' },
    ])('undo and redo restore the same grid items: $name', ({ from, to }) => {
      const source = from(1, 2, 3);
      const destination = to(4, 5);
      const { dashboard, move } = buildRowsScene(source, destination);
      const layoutBefore = dashboard.state.body.serialize();

      move(getItems(source)[1]);
      const layoutAfter = dashboard.state.body.serialize();
      const destinationAfter = getItemKeys(destination);
      dashboard.state.sidebar.undoAction();

      expect(getItemKeys(source)).toEqual(['item-1', 'item-2', 'item-3']);
      expect(getItemKeys(destination)).toEqual(['item-4', 'item-5']);
      expect(getItems(source)[1].state.body.parent?.state.key).toBe('item-2');
      expect(dashboard.state.body.serialize()).toEqual(layoutBefore);

      dashboard.state.sidebar.redoAction();

      expect(getItemKeys(source)).toEqual(['item-1', 'item-3']);
      expect(getItemKeys(destination)).toEqual(destinationAfter);
      expect(getItems(destination)[2].state.body.parent?.state.key).toBe(destinationAfter[2]);
      expect(dashboard.state.body.serialize()).toEqual(layoutAfter);
    });

    test('undo and redo restore the panels that the custom grid moved to make room', () => {
      const source = buildAutoGrid(1);
      const destination = buildCustomGrid(2, 3);
      const { dashboard, move } = buildRowsScene(source, destination);

      move(getItems(source)[0]);
      const [, neighbour, moved] = getItems(destination);
      neighbour.setState({ y: 8 });
      moved.setState({ x: 8, y: 0 });
      dashboard.state.sidebar.undoAction();

      expect(getPositions(destination)).toEqual([
        ['item-2', 0, 0],
        ['item-3', 8, 0],
      ]);

      dashboard.state.sidebar.redoAction();

      expect(getPositions(destination)).toEqual([
        ['item-2', 0, 0],
        ['item-3', 8, 8],
        [moved.state.key, 8, 0],
      ]);
    });

    test('undo keeps the height that a repeated panel has for the current variable values', () => {
      const source = buildCustomGrid(1, 2);
      const { dashboard, variable, move } = buildRowsScene(source, buildAutoGrid(3));
      const [gridItem, repeated] = source.state.grid.state.children as DashboardGridItem[];
      repeated.setRepeatByVariable('server');
      repeated.handleVariableName();
      expect(repeated.state.height).toBe(16);

      move(gridItem);
      variable.changeValueTo(['a']);
      dashboard.state.sidebar.undoAction();

      expect(getItemKeys(source)).toEqual(['item-1', 'item-2']);
      expect(repeated.state.height).toBe(8);
    });

    test('undo and redo keep the panels added to either row after the move', () => {
      const source = buildAutoGrid(1, 2);
      const destination = buildCustomGrid(3);
      const { dashboard, move } = buildRowsScene(source, destination);

      move(getItems(source)[0]);
      movePanelsToLayout([buildPanel(4)], source);
      movePanelsToLayout([buildPanel(5)], destination);
      dashboard.state.sidebar.undoAction();

      expect(getPanelKeys(source)).toEqual(['panel-1', 'panel-2', 'panel-4']);
      expect(getPanelKeys(destination)).toEqual(['panel-3', 'panel-5']);

      dashboard.state.sidebar.redoAction();

      expect(getPanelKeys(source)).toEqual(['panel-2', 'panel-4']);
      expect(getPanelKeys(destination)).toEqual(['panel-3', 'panel-1', 'panel-5']);
    });

    test('undo and redo keep the library panel created from the panel after the move', () => {
      const source = buildCustomGrid(1);
      const destination = buildAutoGrid(2);
      const { dashboard, move } = buildRowsScene(source, destination);
      const [panel] = source.getVizPanels();

      move(getItems(source)[0]);
      dashboard.createLibraryPanel(panel, { uid: 'library-1', name: 'Library panel' } as LibraryPanel);
      dashboard.state.sidebar.undoAction();

      expect(source.getVizPanels().map(getLibraryPanelUid)).toEqual(['library-1']);

      dashboard.state.sidebar.redoAction();

      expect(destination.getVizPanels().map(getLibraryPanelUid)).toEqual([undefined, 'library-1']);
    });

    function buildPanel(id: number) {
      return new VizPanel({ key: `panel-${id}`, title: `Panel ${id}`, pluginId: 'table' });
    }

    function buildAutoGrid(...ids: number[]) {
      const children = ids.map(
        (id) =>
          new AutoGridItem({
            key: `item-${id}`,
            body: buildPanel(id),
            conditionalRendering: new ConditionalRenderingGroup({
              condition: 'and',
              visibility: 'show',
              conditions: [ConditionalRenderingTimeRangeSize.createEmpty()],
              result: true,
              renderHidden: false,
            }),
          })
      );
      return new AutoGridLayoutManager({ layout: new AutoGridLayout({ children }) });
    }

    function buildCustomGrid(...ids: number[]) {
      const children = ids.map(
        (id, index) =>
          new DashboardGridItem({
            key: `item-${id}`,
            body: buildPanel(id),
            x: index * 8,
            y: 0,
            width: 8,
            height: 8,
            itemHeight: 8,
          })
      );
      return new DefaultGridLayoutManager({ grid: new SceneGridLayout({ children }) });
    }

    function buildRowsScene(source: GridManager, destination: GridManager) {
      const values = ['a', 'b', 'c', 'd', 'e'];
      const variable = new CustomVariable({
        name: 'server',
        query: values.join(),
        isMulti: true,
        value: values,
        text: values,
      });
      const dashboard = new DashboardScene({
        isEditing: true,
        $variables: new SceneVariableSet({ variables: [variable] }),
        body: new RowsLayoutManager({
          rows: [
            new RowItem({ title: 'Source', layout: source }),
            new RowItem({ title: 'Destination', layout: destination }),
          ],
        }),
      });
      deactivate = activateFullSceneTree(dashboard);

      const move = (gridItem: AutoGridItem | DashboardGridItem) =>
        moveGridItem({ source: getDropTarget(source), destination: getDropTarget(destination), gridItem });

      return { dashboard, variable, move };
    }

    function getDropTarget(layout: GridManager) {
      return sceneGraph.findObject(layout, isDashboardDropTarget) as DashboardDropTarget;
    }

    function getItems(layout: GridManager) {
      const { children } =
        layout instanceof AutoGridLayoutManager ? layout.state.layout.state : layout.state.grid.state;
      return children as Array<AutoGridItem | DashboardGridItem>;
    }

    function getItemKeys(layout: GridManager) {
      return getItems(layout).map(({ state }) => state.key);
    }

    function getPanelKeys(layout: GridManager) {
      return layout.getVizPanels().map(({ state }) => state.key);
    }

    function getLibraryPanelUid(panel: VizPanel) {
      return getLibraryPanelBehavior(panel)?.state.uid;
    }

    function getPositions(layout: DefaultGridLayoutManager) {
      return layout.state.grid.state.children.map(({ state }) => [state.key, state.x, state.y]);
    }
  });

  test('undo removes only the row created by dropping a panel on an empty rows layout', () => {
    const panel = new VizPanel({ title: 'Panel', key: 'panel-1', pluginId: 'table' });
    const gridItem = new AutoGridItem({ key: 'item-1', body: panel });
    const source = new AutoGridLayoutManager({ layout: new AutoGridLayout({ children: [gridItem] }) });
    const destination = new RowsLayoutManager({ rows: [] });
    const dashboard = new DashboardScene({
      isEditing: true,
      body: new TabsLayoutManager({
        tabs: [new TabItem({ title: 'Tab 1', layout: source }), new TabItem({ title: 'Tab 2', layout: destination })],
      }),
    });
    deactivate = activateFullSceneTree(dashboard);

    const getRowKeys = () => destination.state.rows.map(({ state }) => state.key);
    const getSourceItemKeys = () => source.state.layout.state.children.map(({ state }) => state.key);

    moveGridItem({ source, destination, gridItem });
    const [createdRow] = destination.state.rows;
    const addedRow = new RowItem({ title: 'Added', layout: DefaultGridLayoutManager.fromVizPanels([]) });
    destination.setState({ rows: [createdRow, addedRow] });
    dashboard.state.sidebar.undoAction();

    expect(getRowKeys()).toEqual([addedRow.state.key]);
    expect(getSourceItemKeys()).toEqual(['item-1']);

    dashboard.state.sidebar.redoAction();

    expect(getRowKeys()).toEqual([createdRow.state.key, addedRow.state.key]);
    expect(getSourceItemKeys()).toEqual([]);
  });

  test('undo takes the panel out of the first row of a tab and leaves the order of the rows alone', () => {
    const gridItem = new AutoGridItem({ body: new VizPanel({ key: 'panel-1', pluginId: 'table' }) });
    const source = new AutoGridLayoutManager({ layout: new AutoGridLayout({ children: [gridItem] }) });
    const [first, second, added] = ['First', 'Second', 'Added'].map(
      (title) => new RowItem({ title, layout: DefaultGridLayoutManager.fromVizPanels([]) })
    );
    const rows = new RowsLayoutManager({ rows: [first, second] });
    const destination = new TabItem({ title: 'Destination', layout: rows });
    const dashboard = new DashboardScene({
      isEditing: true,
      body: new TabsLayoutManager({ tabs: [new TabItem({ title: 'Source', layout: source }), destination] }),
    });
    deactivate = activateFullSceneTree(dashboard);

    moveGridItem({ source, destination, gridItem });
    expect(first.getLayout().getVizPanels()).toHaveLength(1);
    rows.setState({ rows: [added, second, first] });
    dashboard.state.sidebar.undoAction();

    expect(source.getVizPanels().map(({ state }) => state.key)).toEqual(['panel-1']);
    expect(first.getLayout().getVizPanels()).toHaveLength(0);
    expect(rows.state.rows.map(({ state }) => state.title)).toEqual(['Added', 'Second', 'First']);
  });

  test('undo and redo show the tab that the panel moves to', () => {
    const gridItem = new DashboardGridItem({ body: new VizPanel({ key: 'panel-1', pluginId: 'table' }) });
    const source = new TabItem({ title: 'Source', layout: DefaultGridLayoutManager.fromGridItems([gridItem]) });
    const destination = new TabItem({ title: 'Destination', layout: DefaultGridLayoutManager.fromGridItems([]) });
    const tabs = new TabsLayoutManager({ tabs: [source, destination] });
    const dashboard = new DashboardScene({ isEditing: true, body: tabs });
    deactivate = activateFullSceneTree(dashboard);

    moveGridItem({ source, destination, gridItem });
    expect(tabs.getCurrentTab()?.state.title).toBe('Destination');

    dashboard.state.sidebar.undoAction();
    expect(tabs.getCurrentTab()?.state.title).toBe('Source');

    dashboard.state.sidebar.redoAction();
    expect(tabs.getCurrentTab()?.state.title).toBe('Destination');
  });
});
