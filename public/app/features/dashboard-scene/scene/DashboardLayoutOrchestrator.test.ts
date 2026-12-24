import { type PointerEvent as ReactPointerEvent } from 'react';

import { getPanelPlugin } from '@grafana/data/test';
import { setPluginImportUtils } from '@grafana/runtime';
import { CustomVariable, SceneGridLayout, SceneGridRow, SceneVariableSet, VizPanel } from '@grafana/scenes';

import { moveGridItem } from '../actions/layout/moveGridItem';
import { reorderAutoGridItems } from '../actions/layout/reorderAutoGridItems';
import { movePanelsToLayout } from '../mutation-api/commands/movePanelsHelper';
import { activateFullSceneTree } from '../utils/test-utils';

import { DashboardLayoutOrchestrator } from './DashboardLayoutOrchestrator';
import { DashboardScene } from './DashboardScene';
import { AutoGridItem } from './layout-auto-grid/AutoGridItem';
import { AutoGridLayout } from './layout-auto-grid/AutoGridLayout';
import { AutoGridLayoutManager } from './layout-auto-grid/AutoGridLayoutManager';
import { DashboardGridItem } from './layout-default/DashboardGridItem';
import { DefaultGridLayoutManager } from './layout-default/DefaultGridLayoutManager';
import { RowRepeaterBehavior } from './layout-default/RowRepeaterBehavior';
import { RowItem } from './layout-rows/RowItem';
import { RowsLayoutManager } from './layout-rows/RowsLayoutManager';
import { TabItem } from './layout-tabs/TabItem';
import { TabsLayoutManager } from './layout-tabs/TabsLayoutManager';
import { DASHBOARD_DROP_TARGET_KEY_ATTR } from './types/DashboardDropTarget';
import { type DashboardLayoutManager } from './types/DashboardLayoutManager';

jest.mock('../actions/layout/moveGridItem', () => ({
  moveGridItem: jest.fn(),
}));
jest.mock('../actions/layout/reorderAutoGridItems', () => ({
  reorderAutoGridItems: jest.fn(),
}));

setPluginImportUtils({
  importPanelPlugin: () => Promise.resolve(getPanelPlugin({})),
  getPanelPluginFromCache: () => undefined,
});

const moveGridItemMock = jest.mocked(moveGridItem);
const reorderAutoGridItemsMock = jest.mocked(reorderAutoGridItems);

describe('DashboardLayoutOrchestrator', () => {
  describe('getItemLabel (via state)', () => {
    it('should extract panel title from AutoGridItem', () => {
      const panel = new VizPanel({
        title: 'My Panel Title',
        key: 'panel-1',
        pluginId: 'table',
      });

      const gridItem = new AutoGridItem({
        key: 'grid-item-1',
        body: panel,
      });

      // The label extraction happens internally, we can verify the panel structure
      expect(gridItem.state.body.state.title).toBe('My Panel Title');
    });

    it('should handle panel with empty title', () => {
      const panel = new VizPanel({
        title: '',
        key: 'panel-1',
        pluginId: 'table',
      });

      const gridItem = new AutoGridItem({
        key: 'grid-item-1',
        body: panel,
      });

      // Empty title should be falsy, which the orchestrator handles with fallback to 'Panel'
      expect(gridItem.state.body.state.title).toBe('');
      expect(gridItem.state.body.state.title || 'Panel').toBe('Panel');
    });
  });
  describe('triggers correct dashboard actions', () => {
    beforeEach(() => {
      moveGridItemMock.mockClear();
      reorderAutoGridItemsMock.mockClear();
    });

    it('commits a reorder when dropped back within the source layout', () => {
      const { orchestrator, manager, gridItem } = setup();
      const panel2 = new VizPanel({ title: 'Panel B', key: 'panel-2', pluginId: 'table' });
      const gridItem2 = new AutoGridItem({ key: 'grid-item-2', body: panel2 });
      manager.state.layout.setState({ children: [gridItem, gridItem2], draggedChildren: [gridItem2, gridItem] });
      orchestrator.setState({ draggingGridItem: gridItem.getRef() });

      // @ts-expect-error - accessing private property for testing
      orchestrator._sourceDropTarget = manager;
      // @ts-expect-error - accessing private property for testing
      orchestrator._lastDropTarget = manager;
      // @ts-expect-error - accessing private method for testing
      orchestrator._getDropTargetUnderMouse = jest.fn().mockReturnValue(manager);

      // @ts-expect-error - accessing private method for testing
      orchestrator._stopDraggingSync({ clientX: 0, clientY: 0 } as PointerEvent);

      expect(reorderAutoGridItemsMock).toHaveBeenCalledTimes(1);
      expect(reorderAutoGridItemsMock).toHaveBeenCalledWith({
        layout: manager.state.layout,
        movedItem: gridItem,
        fromIndex: 0,
        toIndex: 1,
      });
      expect(moveGridItemMock).not.toHaveBeenCalled();
    });

    it('moves the item when dropped onto a different layout', () => {
      jest.useFakeTimers();
      try {
        const { orchestrator, tab1Manager, tab2Manager, gridItem } = setupWithTwoTabs();
        orchestrator.setState({ draggingGridItem: gridItem.getRef() });

        // @ts-expect-error - accessing private property for testing
        orchestrator._sourceDropTarget = tab1Manager;
        // @ts-expect-error - accessing private property for testing
        orchestrator._lastDropTarget = tab2Manager;
        // @ts-expect-error - accessing private property for testing
        orchestrator._currentDropPosition = 2;
        // @ts-expect-error - accessing private method for testing
        orchestrator._getDropTargetUnderMouse = jest.fn().mockReturnValue(tab2Manager);

        // @ts-expect-error - accessing private method for testing
        orchestrator._stopDraggingSync({ clientX: 0, clientY: 0 } as PointerEvent);

        // The cross-layout move is deferred (see _stopDraggingSync) so that the legacy grid's own
        // native drag-stop handling finishes first.
        expect(moveGridItemMock).not.toHaveBeenCalled();
        jest.runAllTimers();

        expect(moveGridItemMock).toHaveBeenCalledTimes(1);
        expect(moveGridItemMock).toHaveBeenCalledWith({
          source: tab1Manager,
          destination: tab2Manager,
          gridItem,
          destinationIndex: 2,
          restoreSourceGrid: expect.any(Function),
        });
        expect(reorderAutoGridItemsMock).not.toHaveBeenCalled();
      } finally {
        jest.useRealTimers();
      }
    });

    it('commits a reorder (not a move) when dropped on the tab bar between headers', () => {
      const { orchestrator, tab1Manager, tabsManager, gridItem } = setupWithTwoTabs();
      const panel2 = new VizPanel({ title: 'Panel B', key: 'panel-tab1-b', pluginId: 'table' });
      const gridItem2 = new AutoGridItem({ key: 'grid-item-tab1-b', body: panel2 });
      tab1Manager.state.layout.setState({ children: [gridItem, gridItem2], draggedChildren: [gridItem2, gridItem] });
      orchestrator.setState({ draggingGridItem: gridItem.getRef() });

      // @ts-expect-error - accessing private property for testing
      orchestrator._sourceDropTarget = tab1Manager;
      // @ts-expect-error - accessing private property for testing
      orchestrator._lastDropTarget = tabsManager;
      // @ts-expect-error - accessing private method for testing
      orchestrator._getDropTargetUnderMouse = jest.fn().mockReturnValue(null);

      // @ts-expect-error - accessing private method for testing
      orchestrator._stopDraggingSync({ clientX: 0, clientY: 0 } as PointerEvent);

      expect(reorderAutoGridItemsMock).toHaveBeenCalledTimes(1);
      expect(reorderAutoGridItemsMock).toHaveBeenCalledWith({
        layout: tab1Manager.state.layout,
        movedItem: gridItem,
        fromIndex: 0,
        toIndex: 1,
      });
      expect(moveGridItemMock).not.toHaveBeenCalled();
    });
  });
});

describe('dragging a panel out of a custom grid', () => {
  let deactivate: () => void;

  beforeEach(() => {
    jest.useFakeTimers();
    moveGridItemMock.mockImplementation(jest.requireActual('../actions/layout/moveGridItem').moveGridItem);
  });

  afterEach(() => {
    deactivate();
    moveGridItemMock.mockReset();
    Reflect.deleteProperty(document, 'elementsFromPoint');
    jest.useRealTimers();
  });

  it('is one undo step that restores the grid as it was before the drag', () => {
    const { dashboard, grid, sidebar, getUndoSteps, dragPanelToDestination } = setupCustomGridDrag();
    const layoutBefore = dashboard.state.body.serialize();

    dragPanelToDestination();
    const layoutAfter = dashboard.state.body.serialize();
    expect(getUndoSteps()).toEqual(['Move Panel']);
    expect(getPositions(grid)).toEqual([['item-2', 0, 0]]);

    sidebar.undoAction();
    expect(getUndoSteps()).toEqual([]);
    expect(getPositions(grid)).toEqual([
      ['item-1', 0, 0],
      ['item-2', 0, 8],
    ]);
    expect(dashboard.state.body.serialize()).toEqual(layoutBefore);

    sidebar.redoAction();
    expect(getUndoSteps()).toEqual(['Move Panel']);
    expect(getPositions(grid)).toEqual([['item-2', 0, 0]]);
    expect(dashboard.state.body.serialize()).toEqual(layoutAfter);
  });

  it('leaves the panel in one row when repeated after undo', () => {
    const { source, destination, undoAll, dragPanelToDestination } = setupCustomGridDrag();
    dragPanelToDestination();
    undoAll();

    dragPanelToDestination();

    expect(getPanelKeys(source)).toEqual(['panel-2']);
    expect(getPanelKeys(destination)).toEqual(['panel-3', 'panel-1']);
  });

  it('lets the panel be removed after undo', () => {
    const { dashboard, source, panel, undoAll, dragPanelToDestination } = setupCustomGridDrag();
    dragPanelToDestination();
    undoAll();
    expect(getPanelKeys(source)).toEqual(['panel-1', 'panel-2']);

    dashboard.removePanel(panel);

    expect(getPanelKeys(source)).toEqual(['panel-2']);
  });

  it('keeps the panels that were added to the grid after the drag', () => {
    const { source, destination, sidebar, dragPanelToDestination } = setupCustomGridDrag();
    dragPanelToDestination();
    movePanelsToLayout([new VizPanel({ key: 'panel-4', pluginId: 'table' })], source);

    sidebar.undoAction();
    expect(getPanelKeys(source)).toEqual(['panel-1', 'panel-2', 'panel-4']);

    sidebar.redoAction();
    expect(getPanelKeys(source)).toEqual(['panel-2', 'panel-4']);
    expect(getPanelKeys(destination)).toEqual(['panel-3', 'panel-1']);
  });

  it('records the next drag inside the grid as its own undo step', () => {
    const { grid, getUndoSteps, dragPanelToDestination } = setupCustomGridDrag();
    dragPanelToDestination();

    const dropped = { i: 'item-2', x: 12, y: 0, w: 12, h: 8 };
    grid.onDragStop([dropped], dropped, dropped, dropped, new MouseEvent('mouseup'), document.body);

    expect(getUndoSteps()).toEqual(['Move Panel', 'Move panel']);
  });

  describe.each([{ inTabs: false }, { inTabs: true }])('that has a legacy row (in tabs: $inTabs)', ({ inTabs }) => {
    it.each([
      {
        name: 'from above the row, after the grid has put it into the row',
        legacyRow: 'single' as const,
        draggedKey: 'panel-1',
        yAtDrop: { 'legacy-row': 0, 'item-2': 1, 'item-1': 9 },
        before: 'item-1@0 legacy-row@8[item-2@9]',
        after: 'legacy-row@8[item-2@9]',
      },
      {
        name: 'from the row, after the grid has pushed the other panels down',
        legacyRow: 'single' as const,
        draggedKey: 'panel-2',
        yAtDrop: { 'item-1': 4, 'legacy-row': 12, 'item-2': 13 },
        before: 'item-1@0 legacy-row@8[item-2@9]',
        after: 'item-1@4 legacy-row@12[]',
      },
      {
        name: 'and updates the copies if the row repeats',
        legacyRow: 'repeated' as const,
        draggedKey: 'panel-2',
        yAtDrop: { 'item-1': 4, 'legacy-row': 12, 'item-2': 13 },
        before: 'item-1@0 legacy-row@8[item-2@9] legacy-row-clone-1@17[legacy-row-clone-1item-2@18]',
        after: 'item-1@4 legacy-row@12[] legacy-row-clone-1@13[]',
      },
    ])('moves only the panel, $name', ({ legacyRow, draggedKey, yAtDrop, before, after }) => {
      const { grid, destination, sidebar, getUndoSteps, dragPanelToDestination } = setupCustomGridDrag({
        inTabs,
        legacyRow,
      });
      let drawnItems = '';
      grid.subscribeToState(() => (drawnItems = describeItems(grid)));

      dragPanelToDestination({ draggedKey, yAtDrop });
      expect(getUndoSteps()).toEqual(['Move Panel']);
      expect(drawnItems).toBe(after);
      expect(getPanelKeys(destination)).toEqual(['panel-3', draggedKey]);

      sidebar.undoAction();
      expect(drawnItems).toBe(before);
      expect(getPanelKeys(destination)).toEqual(['panel-3']);

      sidebar.redoAction();
      expect(drawnItems).toBe(after);
      expect(getPanelKeys(destination)).toEqual(['panel-3', draggedKey]);
    });
  });

  it('ignores the panel in the copy of a repeated legacy row', () => {
    const { dashboard, grid, source, destination } = setupCustomGridDrag({ legacyRow: 'repeated' });
    const copy = source.getVizPanels()[2];
    const layoutBefore = describeItems(grid);
    expect(copy.parent?.state.key).toBe('legacy-row-clone-1item-2');

    grid.getDragHooks().onDragStart?.({ clientX: 0, clientY: 0 } as ReactPointerEvent, copy);
    document.body.dispatchEvent(new MouseEvent('pointerup', { bubbles: true }));
    jest.runAllTimers();

    expect(getPanelKeys(destination)).toEqual(['panel-3']);
    expect(describeItems(grid)).toBe(layoutBefore);
    expect(dashboard.state.sidebar.state.undoStack).toEqual([]);
  });

  function setupCustomGridDrag({ inTabs, legacyRow }: { inTabs?: boolean; legacyRow?: 'single' | 'repeated' } = {}) {
    const buildPanel = (id: number) => new VizPanel({ key: `panel-${id}`, title: `Panel ${id}`, pluginId: 'table' });
    const buildItem = (id: number, y: number) =>
      new DashboardGridItem({ key: `item-${id}`, body: buildPanel(id), x: 0, y, width: 12, height: 8 });
    const draggedItem = buildItem(1, 0);
    const panel = draggedItem.state.body;
    const buildLegacyRow = () =>
      new SceneGridRow({
        key: 'legacy-row',
        y: 8,
        children: [buildItem(2, 9)],
        $behaviors: legacyRow === 'repeated' ? [new RowRepeaterBehavior({ variableName: 'server' })] : [],
      });
    const grid = new SceneGridLayout({
      isDraggable: true,
      children: [draggedItem, legacyRow ? buildLegacyRow() : buildItem(2, 8)],
    });
    const source = new DefaultGridLayoutManager({ grid });
    const destination = new AutoGridLayoutManager({
      layout: new AutoGridLayout({ children: [new AutoGridItem({ body: buildPanel(3) })] }),
    });
    const server = new CustomVariable({
      name: 'server',
      query: 'a,b',
      isMulti: true,
      value: ['a', 'b'],
      text: ['a', 'b'],
    });
    const dashboard = new DashboardScene({
      isEditing: true,
      $variables: new SceneVariableSet({ variables: [server] }),
      body: inTabs
        ? new TabsLayoutManager({
            tabs: [new TabItem({ layout: source }), new TabItem({ key: 'destination', layout: destination })],
          })
        : new RowsLayoutManager({
            rows: [new RowItem({ layout: source }), new RowItem({ key: 'destination', layout: destination })],
          }),
    });
    deactivate = activateFullSceneTree(dashboard);

    const dropTarget = document.createElement('div');
    dropTarget.setAttribute(DASHBOARD_DROP_TARGET_KEY_ATTR, 'destination');
    document.elementsFromPoint = () => [dropTarget];

    const dragPanelToDestination = ({
      draggedKey = 'panel-1',
      yAtDrop = { 'item-2': 0, 'item-1': 8 },
    }: { draggedKey?: string; yAtDrop?: Record<string, number> } = {}) => {
      const dragged = source.getVizPanels().find(({ state }) => state.key === draggedKey)!;
      const draggedItemKey = dragged.parent!.state.key;
      grid.getDragHooks().onDragStart?.({ clientX: 0, clientY: 0 } as ReactPointerEvent, dragged);
      document.body.dispatchEvent(new MouseEvent('pointerup', { bubbles: true }));

      const layout = Object.entries(yAtDrop).map(([i, y]) => ({ i, x: 0, y, w: 12, h: 8 }));
      const dropped = layout.find(({ i }) => i === draggedItemKey)!;
      grid.onDragStop(layout, dropped, dropped, dropped, new MouseEvent('mouseup'), document.body);
      jest.runAllTimers();
    };

    const { sidebar } = dashboard.state;
    const getUndoSteps = () => sidebar.state.undoStack.map(({ description }) => description);
    const undoAll = () => {
      while (getUndoSteps().length > 0) {
        sidebar.undoAction();
      }
    };

    return { dashboard, grid, source, destination, panel, sidebar, getUndoSteps, undoAll, dragPanelToDestination };
  }

  function describeItems({ state }: SceneGridLayout | SceneGridRow): string {
    return state.children
      .map(
        (item) => `${item.state.key}@${item.state.y}${item instanceof SceneGridRow ? `[${describeItems(item)}]` : ''}`
      )
      .join(' ');
  }

  function getPositions(grid: SceneGridLayout) {
    return grid.state.children.map(({ state }) => [state.key, state.x, state.y]);
  }

  function getPanelKeys(layout: DashboardLayoutManager) {
    return layout.getVizPanels().map(({ state }) => state.key);
  }
});

describe('AutoGridLayoutManager as DashboardDropTarget', () => {
  describe('draggedGridItemInside', () => {
    it('should add item at the end when no position specified', () => {
      const { manager } = setupAutoGrid();
      const newPanel = new VizPanel({ title: 'New Panel', key: 'panel-new', pluginId: 'table' });
      const newItem = new AutoGridItem({ key: 'new-item', body: newPanel });

      manager.draggedGridItemInside(newItem);

      const children = manager.state.layout.state.children;
      expect(children.length).toBe(3);
      expect(children[2]).toBe(newItem);
    });

    it('should insert item at specified position', () => {
      const { manager } = setupAutoGrid();
      const newPanel = new VizPanel({ title: 'New Panel', key: 'panel-new', pluginId: 'table' });
      const newItem = new AutoGridItem({ key: 'new-item', body: newPanel });

      manager.draggedGridItemInside(newItem, 1);

      const children = manager.state.layout.state.children;
      expect(children.length).toBe(3);
      expect(children[1]).toBe(newItem);
    });

    it('should insert at beginning when position is 0', () => {
      const { manager } = setupAutoGrid();
      const newPanel = new VizPanel({ title: 'New Panel', key: 'panel-new', pluginId: 'table' });
      const newItem = new AutoGridItem({ key: 'new-item', body: newPanel });

      manager.draggedGridItemInside(newItem, 0);

      const children = manager.state.layout.state.children;
      expect(children.length).toBe(3);
      expect(children[0]).toBe(newItem);
    });

    it('should clear dropPosition and isDropTarget after insertion', () => {
      const { manager } = setupAutoGrid();
      manager.setState({ dropPosition: 1, isDropTarget: true });

      const newPanel = new VizPanel({ title: 'New Panel', key: 'panel-new', pluginId: 'table' });
      const newItem = new AutoGridItem({ key: 'new-item', body: newPanel });

      manager.draggedGridItemInside(newItem, 1);

      expect(manager.state.dropPosition).toBeNull();
      expect(manager.state.isDropTarget).toBe(false);
    });

    it('should convert DashboardGridItem to AutoGridItem', () => {
      const { manager } = setupAutoGrid();
      const panel = new VizPanel({ title: 'Dashboard Panel', key: 'panel-dgi', pluginId: 'table' });
      const dashboardGridItem = new DashboardGridItem({ key: 'dgi-1', body: panel });

      manager.draggedGridItemInside(dashboardGridItem, 1);

      const children = manager.state.layout.state.children;
      expect(children.length).toBe(3);
      // The inserted item should be an AutoGridItem containing the panel
      expect(children[1]).toBeInstanceOf(AutoGridItem);
      expect(children[1].state.body).toBe(panel);
    });
  });

  describe('draggedGridItemOutside', () => {
    it('should remove item from children', () => {
      const { manager, gridItem1 } = setupAutoGrid();

      manager.draggedGridItemOutside(gridItem1);

      const children = manager.state.layout.state.children;
      expect(children.length).toBe(1);
      expect(children.includes(gridItem1)).toBe(false);
    });

    it('should clear isDropTarget state', () => {
      const { manager, gridItem1 } = setupAutoGrid();
      manager.setState({ isDropTarget: true });

      manager.draggedGridItemOutside(gridItem1);

      expect(manager.state.isDropTarget).toBe(false);
    });
  });

  describe('setDropPosition', () => {
    it('should set dropPosition state', () => {
      const { manager } = setupAutoGrid();

      manager.setDropPosition(2);

      expect(manager.state.dropPosition).toBe(2);
    });

    it('should clear dropPosition when set to null', () => {
      const { manager } = setupAutoGrid();
      manager.setState({ dropPosition: 2 });

      manager.setDropPosition(null);

      expect(manager.state.dropPosition).toBeNull();
    });
  });

  describe('setIsDropTarget', () => {
    it('should set isDropTarget state', () => {
      const { manager } = setupAutoGrid();

      manager.setIsDropTarget(true);

      expect(manager.state.isDropTarget).toBe(true);
    });
  });
});

function setup() {
  const panel = new VizPanel({
    title: 'Panel A',
    key: 'panel-1',
    pluginId: 'table',
  });

  const gridItem = new AutoGridItem({
    key: 'grid-item-1',
    body: panel,
  });

  const manager = new AutoGridLayoutManager({
    layout: new AutoGridLayout({ children: [gridItem] }),
  });

  const orchestrator = new DashboardLayoutOrchestrator();

  new DashboardScene({
    body: manager,
    layoutOrchestrator: orchestrator,
  });

  return { orchestrator, manager, gridItem, panel };
}

function setupAutoGrid() {
  const panel1 = new VizPanel({
    title: 'Panel A',
    key: 'panel-1',
    pluginId: 'table',
  });

  const panel2 = new VizPanel({
    title: 'Panel B',
    key: 'panel-2',
    pluginId: 'table',
  });

  const gridItem1 = new AutoGridItem({
    key: 'grid-item-1',
    body: panel1,
  });

  const gridItem2 = new AutoGridItem({
    key: 'grid-item-2',
    body: panel2,
  });

  const manager = new AutoGridLayoutManager({
    layout: new AutoGridLayout({ children: [gridItem1, gridItem2] }),
  });

  new DashboardScene({ body: manager });

  return { manager, gridItem1, gridItem2, panel1, panel2 };
}

function setupWithTwoTabs() {
  // Create panel for Tab 1
  const panel1 = new VizPanel({
    title: 'Panel in Tab 1',
    key: 'panel-tab1',
    pluginId: 'table',
  });

  const gridItem = new AutoGridItem({
    key: 'grid-item-tab1',
    body: panel1,
  });

  const tab1Manager = new AutoGridLayoutManager({
    key: 'tab1-manager',
    layout: new AutoGridLayout({ children: [gridItem] }),
  });

  const tab1 = new TabItem({
    key: 'tab-1',
    title: 'Tab 1',
    layout: tab1Manager,
  });

  // Create empty Tab 2
  const tab2Manager = new AutoGridLayoutManager({
    key: 'tab2-manager',
    layout: new AutoGridLayout({ children: [] }),
  });

  const tab2 = new TabItem({
    key: 'tab-2',
    title: 'Tab 2',
    layout: tab2Manager,
  });

  const tabsManager = new TabsLayoutManager({
    tabs: [tab1, tab2],
  });

  const dashboard = new DashboardScene({ body: tabsManager });
  const orchestrator = dashboard.state.layoutOrchestrator!;

  // Activate the scene hierarchy to set up parent relationships
  dashboard.activate();

  return {
    orchestrator,
    tabsManager,
    tab1,
    tab2,
    tab1Manager,
    tab2Manager,
    gridItem,
    panel1,
    dashboard,
  };
}

describe('cross-tab row dragging', () => {
  let deactivate: () => void;
  afterEach(() => deactivate?.());

  it('keeps the row in its source until drop and records an undoable move', () => {
    const { row, source, sourceTab, destination, tabs, dashboard, orchestrator } = setupRowDrag();

    orchestrator.startRowDrag(row);
    // Exercise the hover timer's callback without relying on DOM hit testing.
    orchestrator['_activateTab'](destination.state.key!);
    expect(tabs.getCurrentTab()).toBe(destination);
    expect(source.state.rows).toEqual([row]);
    expect(row.parent).toBe(source);
    expect(dashboard.state.sidebar.state.undoStack).toHaveLength(0);

    // Unmounting the source drag context must leave pointerup in charge of the move.
    orchestrator.stopRowDrag();
    document.body.dispatchEvent(new Event('pointerup', { bubbles: true }));

    expect((destination.getLayout() as RowsLayoutManager).state.rows).toEqual([row]);
    expect(dashboard.state.sidebar.state.undoStack).toHaveLength(1);
    expect(orchestrator.state.draggingRow).toBeUndefined();

    dashboard.state.sidebar.undoAction();
    expect(sourceTab.getLayout()).toBe(source);
    expect(source.state.rows).toEqual([row]);
    expect(tabs.getCurrentTab()).toBe(destination);
  });

  it('leaves the row in its source without recording a move when dropped back on the source tab', () => {
    const { row, source, sourceTab, destination, tabs, dashboard, orchestrator } = setupRowDrag();

    orchestrator.startRowDrag(row);
    // Exercise the hover timer's callback without relying on DOM hit testing.
    orchestrator['_activateTab'](destination.state.key!);
    expect(tabs.getCurrentTab()).toBe(destination);
    expect(source.state.rows).toEqual([row]);
    expect(row.parent).toBe(source);
    expect(dashboard.state.sidebar.state.undoStack).toHaveLength(0);

    // Unmounting the source drag context must leave pointerup in charge of the move.
    orchestrator.stopRowDrag();
    orchestrator['_activateTab'](sourceTab.state.key!);
    document.body.dispatchEvent(new Event('pointerup', { bubbles: true }));

    expect(sourceTab.getLayout()).toBe(source);
    expect(source.state.rows).toEqual([row]);
    expect(row.parent).toBe(source);
    expect(tabs.getCurrentTab()).toBe(sourceTab);
    expect(dashboard.state.sidebar.state.undoStack).toHaveLength(0);
    expect(orchestrator.state.draggingRow).toBeUndefined();
  });

  function setupRowDrag() {
    const row = new RowItem({ title: 'Dragged row', layout: AutoGridLayoutManager.createEmpty() });
    const source = new RowsLayoutManager({ rows: [row] });
    const sourceTab = new TabItem({ key: 'source-tab', title: 'Source', layout: source });
    const destination = new TabItem({
      key: 'destination-tab',
      title: 'Destination',
      layout: AutoGridLayoutManager.createEmpty(),
    });
    const tabs = new TabsLayoutManager({ tabs: [sourceTab, destination] });
    const dashboard = new DashboardScene({ isEditing: true, body: tabs });
    deactivate = activateFullSceneTree(dashboard);
    const orchestrator = dashboard.state.layoutOrchestrator!;

    return { row, source, sourceTab, destination, tabs, dashboard, orchestrator };
  }
});
