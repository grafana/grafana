import { getPanelPlugin } from '@grafana/data/test';
import { setPluginImportUtils } from '@grafana/runtime';
import {
  CustomVariable,
  sceneGraph,
  SceneGridLayout,
  SceneGridRow,
  type SceneObject,
  SceneVariableSet,
  VizPanel,
} from '@grafana/scenes';
import { type LibraryPanel } from '@grafana/schema';

import { ConditionalRenderingTimeRangeSize } from '../../conditional-rendering/conditions/ConditionalRenderingTimeRangeSize';
import { ConditionalRenderingGroup } from '../../conditional-rendering/group/ConditionalRenderingGroup';
import { DashboardMutationClient } from '../../mutation-api/DashboardMutationClient';
import { DashboardScene } from '../../scene/DashboardScene';
import { AutoGridItem } from '../../scene/layout-auto-grid/AutoGridItem';
import { AutoGridLayout } from '../../scene/layout-auto-grid/AutoGridLayout';
import { AutoGridLayoutManager } from '../../scene/layout-auto-grid/AutoGridLayoutManager';
import { DashboardGridItem } from '../../scene/layout-default/DashboardGridItem';
import { DefaultGridLayoutManager } from '../../scene/layout-default/DefaultGridLayoutManager';
import { RowRepeaterBehavior } from '../../scene/layout-default/RowRepeaterBehavior';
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

    test.each([
      { moved: 'it', index: 1 },
      { moved: 'another panel', index: 0 },
    ])('undo of moving $moved keeps the height of a repeated panel for the current variable values', ({ index }) => {
      const source = buildCustomGrid(1, 2);
      const { dashboard, variable, move } = buildRowsScene(source, buildAutoGrid(3));
      const items = source.state.grid.state.children as DashboardGridItem[];
      const repeated = items[1];
      repeated.setRepeatByVariable('server');
      repeated.handleVariableName();
      expect(repeated.state.height).toBe(16);

      move(items[index]);
      variable.changeValueTo(['a']);
      repeated.setState({ y: 4 });
      dashboard.state.sidebar.undoAction();

      expect(getItemKeys(source)).toEqual(['item-1', 'item-2']);
      expect([repeated.state.y, repeated.state.height]).toEqual([0, 8]);
    });

    describe.each([
      { from: buildAutoGrid, to: buildCustomGrid, name: 'an auto grid to a custom grid' },
      { from: buildCustomGrid, to: buildAutoGrid, name: 'a custom grid to an auto grid' },
      { from: buildCustomGrid, to: buildCustomGrid, name: 'a custom grid to another' },
      { from: buildAutoGrid, to: buildAutoGrid, name: 'an auto grid to another' },
    ])('from $name, when the Assistant removes a row', ({ from, to }) => {
      test.each([
        {
          change: 'the target row, moving its panels to another row',
          command: { path: '/rows/1', moveContentTo: '/rows/2' },
          undone: { Source: [1, 2], Other: [4, 3] },
          redone: { Source: [2], Other: [4, 3, 1] },
        },
        {
          change: 'the target row, moving its panels to the source row',
          command: { path: '/rows/1', moveContentTo: '/rows/0' },
          undone: { Source: [1, 2, 3], Other: [4] },
          redone: { Source: [2, 3, 1], Other: [4] },
        },
        {
          change: 'the target row and its panels',
          command: { path: '/rows/1' },
          undone: { Source: [1, 2], Other: [4] },
          redone: { Source: [1, 2], Other: [4] },
        },
        {
          change: 'the source row',
          command: { path: '/rows/0', moveContentTo: '/rows/2' },
          undone: { Destination: [3, 1], Other: [4, 2] },
          redone: { Destination: [3, 1], Other: [4, 2] },
        },
        {
          change: 'another row, moving its panels to the source row',
          command: { path: '/rows/2', moveContentTo: '/rows/0' },
          undone: { Source: [1, 2, 4], Destination: [3] },
          redone: { Source: [2, 4], Destination: [3, 1] },
        },
        {
          change: 'another row, moving its panels to the target row',
          command: { path: '/rows/2', moveContentTo: '/rows/1' },
          undone: { Source: [1, 2], Destination: [3, 4] },
          redone: { Source: [2], Destination: [3, 1, 4] },
        },
      ])('undo and redo move only the moved panel: $change', async ({ command, undone, redone }) => {
        const source = from(1, 2);
        const { dashboard, move } = buildRowsScene(source, to(3), buildAutoGrid(4));

        move(getItems(source)[0]);
        await runAssistantCommand(dashboard, 'REMOVE_ROW', command);
        dashboard.state.sidebar.undoAction();
        expect(getPanelsByRow(dashboard)).toEqual(undone);

        dashboard.state.sidebar.redoAction();
        expect(getPanelsByRow(dashboard)).toEqual(redone);
      });

      test.each([
        {
          change: 'the target row',
          command: { path: '/rows/1', moveContentTo: '/rows/0' },
          redone: { Source: [1, 2, 3], Other: [4] },
          undone: { Source: [1, 2, 3], Other: [4] },
        },
        {
          change: 'the source row, moving its panels to the target row',
          command: { path: '/rows/0', moveContentTo: '/rows/1' },
          redone: { Destination: [3, 1, 2], Other: [4] },
          undone: { Destination: [3, 1, 2], Other: [4] },
        },
        {
          change: 'the source row, moving its panels to another row',
          command: { path: '/rows/0', moveContentTo: '/rows/2' },
          redone: { Destination: [3, 1], Other: [4, 2] },
          undone: { Destination: [3], Other: [4, 1, 2] },
        },
      ])('redo after that moves only the moved panel: $change', async ({ command, redone, undone }) => {
        const source = from(1, 2);
        const { dashboard, move } = buildRowsScene(source, to(3), buildAutoGrid(4));

        move(getItems(source)[0]);
        dashboard.state.sidebar.undoAction();
        await runAssistantCommand(dashboard, 'REMOVE_ROW', command);
        dashboard.state.sidebar.redoAction();
        expect(getPanelsByRow(dashboard)).toEqual(redone);

        dashboard.state.sidebar.undoAction();
        expect(getPanelsByRow(dashboard)).toEqual(undone);
      });
    });

    test.each([
      { grid: 'the grid that the panel left', id: 2, index: 0 },
      { grid: 'the grid that the panel was dropped in', id: 3, index: 1 },
    ])(
      'undo and redo keep the place and size that the Assistant gave another panel in $grid',
      async ({ id, index }) => {
        const grids = [buildCustomGrid(1, 2), buildCustomGrid(3)];
        const { dashboard, move } = buildRowsScene(grids[0], grids[1]);
        const getOtherPanel = () => getItems(grids[index]).find(({ state }) => state.key === `item-${id}`)?.state;

        move(getItems(grids[0])[0]);
        await runAssistantCommand(dashboard, 'MOVE_PANEL', {
          element: { name: dashboard.serializer.getElementIdForPanel(id) },
          layoutItem: { spec: { x: 12, y: 20, width: 12, height: 4 } },
        });
        dashboard.state.sidebar.undoAction();
        expect(getPanelsByRow(dashboard)).toEqual({ Source: [1, 2], Destination: [3], Other: [] });
        expect(getOtherPanel()).toMatchObject({ x: 12, y: 20, width: 12, height: 4 });

        dashboard.state.sidebar.redoAction();
        expect(getPanelsByRow(dashboard)).toEqual({ Source: [2], Destination: [3, 1], Other: [] });
        expect(getOtherPanel()).toMatchObject({ x: 12, y: 20, width: 12, height: 4 });
      }
    );

    test.each([
      { build: buildAutoGrid, name: 'an auto grid' },
      { build: buildCustomGrid, name: 'a custom grid' },
    ])('undo and redo restore $name when the panel is dropped on the tab around it', ({ build }) => {
      const grid = build(1, 2, 3);
      const rows = new RowsLayoutManager({ rows: [new RowItem({ title: 'Row', layout: grid })] });
      const tab = new TabItem({ title: 'Tab', layout: rows });
      const dashboard = new DashboardScene({ isEditing: true, body: new TabsLayoutManager({ tabs: [tab] }) });
      deactivate = activateFullSceneTree(dashboard);
      const layoutBefore = dashboard.state.body.serialize();

      moveGridItem({ source: getDropTarget(grid), destination: tab, gridItem: getItems(grid)[0] });
      const layoutAfter = dashboard.state.body.serialize();
      expect(getItemKeys(grid)).toEqual(['item-2', 'item-3', 'item-1']);

      dashboard.state.sidebar.undoAction();
      expect(getItemKeys(grid)).toEqual(['item-1', 'item-2', 'item-3']);
      expect(dashboard.state.body.serialize()).toEqual(layoutBefore);

      dashboard.state.sidebar.redoAction();
      expect(getItemKeys(grid)).toEqual(['item-2', 'item-3', 'item-1']);
      expect(dashboard.state.body.serialize()).toEqual(layoutAfter);
    });

    test('redo leaves the panel alone when the undo before it had no row to move it to', async () => {
      const source = buildAutoGrid(1, 2);
      const destination = buildAutoGrid(3);
      const { dashboard } = buildRowsScene(buildAutoGrid(4), destination);
      const rows = dashboard.state.body as RowsLayoutManager;

      rows.addNewRow(new RowItem({ title: 'Added', layout: source }));
      moveGridItem({ source, destination, gridItem: getItems(source)[0] });
      await runAssistantCommand(dashboard, 'REMOVE_ROW', { path: '/rows/3' });
      dashboard.state.sidebar.undoAction();
      dashboard.state.sidebar.undoAction();
      dashboard.state.sidebar.redoAction();
      dashboard.state.sidebar.redoAction();

      expect(getPanelsByRow(dashboard)).toEqual({ Source: [4], Destination: [3, 1], Other: [], Added: [2] });
    });

    test('undo leaves the panel alone when the redo before it had no row to move it to', async () => {
      const source = buildAutoGrid(1, 2);
      const { dashboard, move } = buildRowsScene(source, buildAutoGrid(3));
      const rows = dashboard.state.body as RowsLayoutManager;

      move(getItems(source)[0]);
      rows.removeRow(rows.state.rows[1]);
      dashboard.state.sidebar.undoAction();
      dashboard.state.sidebar.undoAction();
      await runAssistantCommand(dashboard, 'REMOVE_ROW', { path: '/rows/1' });
      dashboard.state.sidebar.redoAction();
      dashboard.state.sidebar.redoAction();
      dashboard.state.sidebar.undoAction();
      dashboard.state.sidebar.undoAction();

      expect(getPanelsByRow(dashboard)).toEqual({ Source: [1, 2], Destination: [3], Other: [] });
    });

    test('undo takes the moved panel and not its outdated copy in a repeated legacy row', async () => {
      const copiedRow = new SceneGridRow({
        repeatSourceKey: 'legacy-row',
        children: [new DashboardGridItem({ body: buildPanel(1) })],
      });
      const grid = new SceneGridLayout({ children: [new SceneGridRow({ key: 'legacy-row' }), copiedRow] });
      const source = buildAutoGrid(1, 2);
      const { dashboard, move } = buildRowsScene(source, buildAutoGrid(3), new DefaultGridLayoutManager({ grid }));

      move(getItems(source)[0]);
      await runAssistantCommand(dashboard, 'REMOVE_ROW', { path: '/rows/1', moveContentTo: '/rows/2' });
      dashboard.state.sidebar.undoAction();

      expect(copiedRow.state.children).toHaveLength(1);
      expect(getPanelsByRow(dashboard)).toEqual({ Source: [1, 2], Other: [1, 3] });
    });

    test('the copies of a repeated legacy row follow it even if it is not on screen', () => {
      const source = buildCustomGrid(1);
      const [gridItem] = getItems(source);
      const { dashboard, move } = buildRowsScene(source, buildAutoGrid(2));
      const legacyRow = new SceneGridRow({
        key: 'legacy-row',
        $behaviors: [new RowRepeaterBehavior({ variableName: 'server' })],
      });
      source.state.grid.setState({ children: [legacyRow] });
      gridItem.clearParent();
      legacyRow.setState({ children: [gridItem as DashboardGridItem] });
      const showOnScreen = () => legacyRow.activate()();
      const getPanelsPerRow = () =>
        source.state.grid.state.children.map((row) => row instanceof SceneGridRow && row.state.children.length);

      showOnScreen();
      expect(getPanelsPerRow()).toEqual([1, 1, 1, 1, 1]);

      move(gridItem);
      expect(getPanelsPerRow()).toEqual([0, 0, 0, 0, 0]);

      dashboard.state.sidebar.undoAction();
      showOnScreen();
      expect(getPanelsPerRow()).toEqual([1, 1, 1, 1, 1]);

      dashboard.state.sidebar.redoAction();
      expect(getPanelsPerRow()).toEqual([0, 0, 0, 0, 0]);
    });

    test('undo leaves another panel with the same key where it is', () => {
      const source = buildAutoGrid(1, 1, 2);
      const { dashboard, move } = buildRowsScene(source, buildCustomGrid(3));
      const [other, panel] = source.getVizPanels();

      move(getItems(source)[1]);
      dashboard.state.sidebar.undoAction();

      expect(source.getVizPanels().map((current) => [other, panel].indexOf(current))).toEqual([0, 1, -1]);
    });

    test.each([
      { from: buildCustomGrid, to: buildAutoGrid, name: 'a custom grid to an auto grid' },
      { from: buildAutoGrid, to: buildCustomGrid, name: 'an auto grid to a custom grid' },
    ])('undo and redo repeat the panel as it is now: $name', ({ from, to }) => {
      const source = from(1);
      const destination = to(2);
      const { dashboard, move } = buildRowsScene(source, destination);
      const [repeated] = getItems(source);
      repeated.setRepeatByVariable('server');
      repeated.performRepeat();
      const layoutBefore = dashboard.state.body.serialize();

      move(repeated);
      repeated.state.body.setState({ title: 'Renamed' });
      dashboard.state.sidebar.undoAction();
      expect(getRepeatedTitles(getItems(source)[0])).toEqual(Array(4).fill('Renamed'));
      expect(dashboard.state.body.serialize()).toEqual(layoutBefore);

      getItems(source)[0].state.body.setState({ title: 'Renamed again' });
      dashboard.state.sidebar.redoAction();
      expect(getRepeatedTitles(getItems(destination)[1])).toEqual(Array(4).fill('Renamed again'));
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

    function buildRowsScene(source: GridManager, destination: GridManager, other: GridManager = buildAutoGrid()) {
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
        meta: { canEdit: true },
        $variables: new SceneVariableSet({ variables: [variable] }),
        body: new RowsLayoutManager({
          rows: [
            new RowItem({ title: 'Source', layout: source }),
            new RowItem({ title: 'Destination', layout: destination }),
            new RowItem({ title: 'Other', layout: other }),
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

    function getRepeatedTitles({ state }: AutoGridItem | DashboardGridItem) {
      return state.repeatedPanels?.map((panel) => panel.state.title);
    }

    function getPanelsByRow({ state }: DashboardScene) {
      const { rows } = (state.body as RowsLayoutManager).state;

      return Object.fromEntries(
        rows.map((row) => {
          const panels = row.getLayout().getVizPanels();
          const ownPanels = panels.filter((panel) => sceneGraph.getAncestor(panel, RowItem) === row);
          return [row.state.title, ownPanels.map((panel) => Number(panel.state.key?.replace('panel-', '')))];
        })
      );
    }

    function getLibraryPanelUid(panel: VizPanel) {
      return getLibraryPanelBehavior(panel)?.state.uid;
    }

    function getPositions(layout: DefaultGridLayoutManager) {
      return layout.state.grid.state.children.map(({ state }) => [state.key, state.x, state.y]);
    }
  });

  describe('when dropping a panel on an empty rows layout', () => {
    test('the panel itself moves to a new row', () => {
      const { destination, gridItem, move } = buildEmptyRowsScene();

      move();

      const [panel] = destination.getVizPanels();
      expect(panel === gridItem.state.body).toBe(true);
    });

    test('undo removes only the created row', () => {
      const { dashboard, source, destination, move } = buildEmptyRowsScene();

      move();
      const [createdRow] = destination.state.rows;
      const addedRow = new RowItem({ title: 'Added', layout: DefaultGridLayoutManager.fromVizPanels([]) });
      destination.setState({ rows: [createdRow, addedRow] });
      dashboard.state.sidebar.undoAction();

      expect(getKeys(destination.state.rows)).toEqual([addedRow.state.key]);
      expect(getKeys(source.state.layout.state.children)).toEqual(['item-1']);

      dashboard.state.sidebar.redoAction();

      expect(getKeys(destination.state.rows)).toEqual([createdRow.state.key, addedRow.state.key]);
      expect(getKeys(source.state.layout.state.children)).toEqual([]);
    });

    test('undo keeps the created row when the Assistant moved other panels into it', async () => {
      const { dashboard, source, destination, move } = buildEmptyRowsScene();

      move();
      await runAssistantCommand(dashboard, 'REMOVE_ROW', { path: '/tabs/2/rows/0', moveContentTo: '/tabs/1/rows/0' });
      dashboard.state.sidebar.undoAction();

      expect(getKeys(source.getVizPanels())).toEqual(['panel-1']);
      expect(getKeys(destination.getVizPanels())).toEqual(['panel-2']);

      dashboard.state.sidebar.redoAction();

      expect(getKeys(source.getVizPanels())).toEqual([]);
      expect(getKeys(destination.getVizPanels())).toEqual(['panel-1', 'panel-2']);
    });

    test('undo and redo follow the created row when the Assistant moved it to another tab', async () => {
      const { dashboard, source, destination, otherRows, move } = buildEmptyRowsScene();

      move();
      await moveRowAsAssistant(dashboard, '/tabs/1/rows/0', '/tabs/2');
      dashboard.state.sidebar.undoAction();

      expect(getKeys(source.getVizPanels())).toEqual(['panel-1']);
      expect(getKeys(otherRows.getVizPanels())).toEqual(['panel-2']);
      expect(otherRows.state.rows).toHaveLength(1);

      dashboard.state.sidebar.redoAction();

      expect(getKeys(source.getVizPanels())).toEqual([]);
      expect(getKeys(otherRows.getVizPanels())).toEqual(['panel-2', 'panel-1']);
      expect(destination.state.rows).toHaveLength(0);
    });

    function buildEmptyRowsScene() {
      const gridItem = new AutoGridItem({ key: 'item-1', body: new VizPanel({ key: 'panel-1', pluginId: 'table' }) });
      const source = new AutoGridLayoutManager({ layout: new AutoGridLayout({ children: [gridItem] }) });
      const destination = new RowsLayoutManager({ rows: [] });
      const otherPanel = new VizPanel({ key: 'panel-2', pluginId: 'table' });
      const otherRows = new RowsLayoutManager({
        rows: [new RowItem({ title: 'Other', layout: DefaultGridLayoutManager.fromVizPanels([otherPanel]) })],
      });
      const dashboard = new DashboardScene({
        isEditing: true,
        meta: { canEdit: true },
        body: new TabsLayoutManager({
          tabs: [
            new TabItem({ title: 'Source', layout: source }),
            new TabItem({ title: 'Destination', layout: destination }),
            new TabItem({ title: 'Other', layout: otherRows }),
          ],
        }),
      });
      deactivate = activateFullSceneTree(dashboard);

      return {
        dashboard,
        source,
        destination,
        otherRows,
        gridItem,
        move: () => moveGridItem({ source, destination, gridItem }),
      };
    }

    function getKeys(objects: SceneObject[]) {
      return objects.map(({ state }) => state.key);
    }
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

  test('redo stays on the open tab when the Assistant moved the target row there and removed its tab', async () => {
    const gridItem = new AutoGridItem({ body: new VizPanel({ key: 'panel-1', pluginId: 'table' }) });
    const source = new AutoGridLayoutManager({ layout: new AutoGridLayout({ children: [gridItem] }) });
    const row = new RowItem({ title: 'Row', layout: DefaultGridLayoutManager.fromVizPanels([]) });
    const destination = new TabItem({ title: 'Destination', layout: new RowsLayoutManager({ rows: [row] }) });
    const other = new TabItem({ title: 'Other', layout: new RowsLayoutManager({ rows: [] }) });
    const tabs = new TabsLayoutManager({
      tabs: [new TabItem({ title: 'Source', layout: source }), destination, other],
    });
    const dashboard = new DashboardScene({ isEditing: true, meta: { canEdit: true }, body: tabs });
    deactivate = activateFullSceneTree(dashboard);

    moveGridItem({ source, destination, gridItem });
    dashboard.state.sidebar.undoAction();
    await moveRowAsAssistant(dashboard, '/tabs/1/rows/0', '/tabs/2');
    await runAssistantCommand(dashboard, 'REMOVE_TAB', { path: '/tabs/1' });
    tabs.switchToTab(other);
    dashboard.state.sidebar.redoAction();

    expect(other.getLayout().getVizPanels()).toHaveLength(1);
    expect(tabs.getCurrentTab()?.state.title).toBe('Other');
  });

  async function moveRowAsAssistant(dashboard: DashboardScene, path: string, toParent: string) {
    const warn = jest.spyOn(console, 'warn').mockImplementation();
    await runAssistantCommand(dashboard, 'MOVE_ROW', { path, toParent });
    warn.mockRestore();
  }

  async function runAssistantCommand(dashboard: DashboardScene, type: string, payload: object) {
    const { error } = await new DashboardMutationClient(dashboard).execute({ type, payload });
    expect(error).toBeUndefined();
  }
});
