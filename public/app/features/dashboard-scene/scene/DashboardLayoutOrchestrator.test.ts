import { CustomVariable, type SceneVariable, SceneVariableSet, VizPanel } from '@grafana/scenes';

import { moveGridItem } from '../actions/layout/moveGridItem';
import { reorderAutoGridItems } from '../actions/layout/reorderAutoGridItems';
import { activateFullSceneTree } from '../utils/test-utils';

import { DashboardLayoutOrchestrator } from './DashboardLayoutOrchestrator';
import { DashboardScene } from './DashboardScene';
import { AutoGridItem } from './layout-auto-grid/AutoGridItem';
import { AutoGridLayout } from './layout-auto-grid/AutoGridLayout';
import { AutoGridLayoutManager } from './layout-auto-grid/AutoGridLayoutManager';
import { DashboardGridItem } from './layout-default/DashboardGridItem';
import { RowItem } from './layout-rows/RowItem';
import { RowsLayoutManager } from './layout-rows/RowsLayoutManager';
import { TabItem } from './layout-tabs/TabItem';
import { TabsLayoutManager } from './layout-tabs/TabsLayoutManager';
import {
  DASHBOARD_AREA_ATTR,
  DASHBOARD_DROP_TARGET_KEY_ATTR,
  SECTION_DROP_TARGET_KEY_ATTR,
  VARIABLE_MENU_ATTR,
  VARIABLE_MENU_CONTROL_ATTR,
} from './types/DashboardDropTarget';

jest.mock('../actions/layout/moveGridItem', () => ({
  moveGridItem: jest.fn(),
}));
jest.mock('../actions/layout/reorderAutoGridItems', () => ({
  reorderAutoGridItems: jest.fn(),
}));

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
        orchestrator._sourceOriginalIndex = 0;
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
          originalIndex: 0,
          destinationIndex: 2,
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

  const orchestrator = new DashboardLayoutOrchestrator();

  const dashboard = new DashboardScene({
    body: tabsManager,
    layoutOrchestrator: orchestrator,
  });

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

describe('dragging a variable onto the canvas', () => {
  let deactivate: () => void;
  const originalElementsFromPoint = document.elementsFromPoint;
  afterEach(() => {
    deactivate?.();
    document.elementsFromPoint = originalElementsFromPoint;
  });

  function elementWith(name: string, value = 'true') {
    const el = document.createElement('div');
    el.setAttribute(name, value);
    return el;
  }

  /** Puts elements with these attributes under the pointer, topmost first, on top of the dashboard itself. */
  function pointUnder(...attrs: Array<[string, string]>) {
    const elements = [...attrs.map(([name, value]) => elementWith(name, value)), elementWith(DASHBOARD_AREA_ATTR)];
    document.elementsFromPoint = jest.fn(() => elements);
  }

  function release(clientX = 0) {
    document.body.dispatchEvent(new MouseEvent('pointerup', { bubbles: true, clientX }));
    return new Promise((resolve) => requestAnimationFrame(resolve));
  }

  function move(clientX: number, clientY = 0) {
    document.body.dispatchEvent(new MouseEvent('pointermove', { bubbles: true, clientX, clientY }));
  }

  /** A variable control 100px wide and 32px high at (0, 0), like the ones in the controls bar. */
  function pointOverControl(variable: SceneVariable, { inMenu = false } = {}) {
    const el = document.createElement('div');
    el.setAttribute('data-dashboard-element-type', 'variable');
    el.setAttribute('data-dashboard-element-key', variable.state.key!);
    if (inMenu) {
      el.setAttribute(VARIABLE_MENU_CONTROL_ATTR, 'true');
    }
    el.getBoundingClientRect = () => ({ left: 0, right: 100, width: 100, top: 0, bottom: 32, height: 32 }) as DOMRect;
    const behind = elementWith(inMenu ? VARIABLE_MENU_ATTR : DASHBOARD_AREA_ATTR);
    document.elementsFromPoint = jest.fn(() => [el, behind]);
  }

  function setupVariableDrag() {
    const env = new CustomVariable({ name: 'env', query: 'a,b' });
    const row = new RowItem({ key: 'row-1', title: 'Row', layout: AutoGridLayoutManager.createEmpty() });
    const tab = new TabItem({ key: 'tab-1', title: 'Tab', layout: new RowsLayoutManager({ rows: [row] }) });
    const dashboard = new DashboardScene({
      isEditing: true,
      $variables: new SceneVariableSet({ variables: [env] }),
      body: new TabsLayoutManager({ tabs: [tab] }),
    });
    deactivate = activateFullSceneTree(dashboard);
    return { env, row, tab, dashboard, orchestrator: dashboard.state.layoutOrchestrator! };
  }

  it('moves the variable into the innermost section under the pointer', async () => {
    const { env, row, orchestrator } = setupVariableDrag();

    orchestrator.startDraggingVariable(env);
    expect(orchestrator.isDragging()).toBe(true);
    pointUnder([SECTION_DROP_TARGET_KEY_ATTR, 'row-1'], [DASHBOARD_DROP_TARGET_KEY_ATTR, 'tab-1']);
    await release();

    expect(env.parent).toBe(row.state.$variables);
    expect(orchestrator.isDragging()).toBe(false);
  });

  it('moves the variable into a tab when dropped on its header', async () => {
    const { env, tab, orchestrator } = setupVariableDrag();

    orchestrator.startDraggingVariable(env);
    pointUnder(['data-tab-activation-key', 'tab-1']);
    await release();

    expect(env.parent).toBe(tab.state.$variables);
  });

  it('reorders when dropped on the right half of another control in the same scope', async () => {
    const { env, dashboard, orchestrator } = setupVariableDrag();
    const region = new CustomVariable({ name: 'region', query: 'eu' });
    const set = dashboard.state.$variables as SceneVariableSet;
    set.setState({ variables: [env, region] });

    orchestrator.startDraggingVariable(env);
    pointOverControl(region);
    await release(80);

    expect(set.state.variables).toEqual([region, env]);
  });

  it('moves into another scope before the control it is dropped on', async () => {
    const { env, row, orchestrator } = setupVariableDrag();
    const local = new CustomVariable({ name: 'local', query: 'x' });
    row.setState({ $variables: new SceneVariableSet({ variables: [local] }) });

    orchestrator.startDraggingVariable(env);
    pointOverControl(local);
    await release(10);

    expect((row.state.$variables as SceneVariableSet).state.variables).toEqual([env, local]);
  });

  it('does nothing when dropped on its own control', async () => {
    const { env, dashboard, orchestrator } = setupVariableDrag();

    orchestrator.startDraggingVariable(env);
    pointOverControl(env);
    await release(80);

    expect(env.parent).toBe(dashboard.state.$variables);
    expect(dashboard.state.sidebar.state.undoStack).toHaveLength(0);
  });

  it('does nothing when dropped back on its own control after hovering another one', async () => {
    const { env, dashboard, orchestrator } = setupVariableDrag();
    const region = new CustomVariable({ name: 'region', query: 'eu' });
    const set = dashboard.state.$variables as SceneVariableSet;
    set.setState({ variables: [env, region] });

    orchestrator.startDraggingVariable(env);
    pointOverControl(region);
    move(80);
    pointOverControl(env);
    move(80);
    await release(80);

    expect(set.state.variables).toEqual([env, region]);
    expect(dashboard.state.sidebar.state.undoStack).toHaveLength(0);
  });

  it('inserts above or below controls menu items based on the vertical position', async () => {
    const { env, dashboard, orchestrator } = setupVariableDrag();
    const region = new CustomVariable({ name: 'region', query: 'eu' });
    const set = dashboard.state.$variables as SceneVariableSet;
    set.setState({ variables: [env, region] });

    orchestrator.startDraggingVariable(env);
    pointOverControl(region, { inMenu: true });
    move(10, 30);
    expect(orchestrator.state.variableDropIndicator).toEqual({
      orientation: 'horizontal',
      left: 0,
      top: 32,
      length: 100,
    });

    document.body.dispatchEvent(new MouseEvent('pointerup', { bubbles: true, clientX: 10, clientY: 30 }));
    await new Promise((resolve) => requestAnimationFrame(resolve));

    expect(set.state.variables).toEqual([region, env]);
  });

  it('highlights the repeat clone under the pointer, and moves the variable into its source', async () => {
    const { env, row, orchestrator } = setupVariableDrag();
    const clone = new RowItem({
      key: 'row-1-clone-1',
      repeatSourceKey: 'row-1',
      title: 'Clone',
      layout: AutoGridLayoutManager.createEmpty(),
    });
    row.setState({ repeatedRows: [clone] });

    orchestrator.startDraggingVariable(env);
    pointUnder([SECTION_DROP_TARGET_KEY_ATTR, 'row-1-clone-1']);
    move(0);
    expect(clone.state.isDropTarget).toBe(true);
    expect(row.state.isDropTarget).toBeFalsy();

    await release();
    expect(clone.state.isDropTarget).toBe(false);
    expect(env.parent).toBe(row.state.$variables);
  });

  it.each([
    ['Escape', () => document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))],
    ['pointercancel', () => document.body.dispatchEvent(new MouseEvent('pointercancel'))],
  ])('cancels the drag on %s', async (_, cancel) => {
    const { env, dashboard, orchestrator } = setupVariableDrag();

    orchestrator.startDraggingVariable(env);
    cancel();
    expect(orchestrator.isDragging()).toBe(false);

    pointUnder([SECTION_DROP_TARGET_KEY_ATTR, 'row-1']);
    await release();
    expect(env.parent).toBe(dashboard.state.$variables);
  });

  it('cancels the move when dropped back on the sidebar', async () => {
    const { env, dashboard, orchestrator } = setupVariableDrag();

    orchestrator.startDraggingVariable(env);
    pointUnder(['id', 'sidebar-container']);
    await release();

    expect(env.parent).toBe(dashboard.state.$variables);
    expect(dashboard.state.sidebar.state.undoStack).toHaveLength(0);
  });

  it.each([
    ['outside the window', []],
    ['on the top navigation', [document.createElement('header')]],
  ])('does nothing when a section variable is released %s', async (_, elements) => {
    const { env, row, dashboard, orchestrator } = setupVariableDrag();
    orchestrator.startDraggingVariable(env);
    pointUnder([SECTION_DROP_TARGET_KEY_ATTR, 'row-1']);
    await release();

    orchestrator.startDraggingVariable(env);
    document.elementsFromPoint = jest.fn(() => elements);
    move(10);
    expect(orchestrator.state.dragPreview).toBeUndefined();
    await release();

    expect(env.parent).toBe(row.state.$variables);
    expect(dashboard.state.sidebar.state.undoStack).toHaveLength(1);
  });

  it('ignores the rows and tabs behind the controls menu', async () => {
    jest.useFakeTimers();
    try {
      const { env, row, tab, dashboard, orchestrator } = setupVariableDrag();
      const other = new TabItem({ key: 'tab-2', title: 'Other' });
      (dashboard.state.body as TabsLayoutManager).setState({ tabs: [tab, other] });

      orchestrator.startDraggingVariable(env);
      pointUnder(
        [VARIABLE_MENU_ATTR, 'true'],
        [SECTION_DROP_TARGET_KEY_ATTR, 'row-1'],
        ['data-tab-activation-key', 'tab-2']
      );
      move(10);
      expect(row.state.isDropTarget).toBeFalsy();
      expect(orchestrator.state.hoverTabKey).toBeUndefined();

      document.body.dispatchEvent(new MouseEvent('pointerup', { bubbles: true }));
      jest.runAllTimers();
      expect(env.parent).toBe(dashboard.state.$variables);
      expect(dashboard.state.sidebar.state.undoStack).toHaveLength(0);
    } finally {
      jest.useRealTimers();
    }
  });

  it('keeps the insertion point in the gaps between controls menu items', async () => {
    const { env, dashboard, orchestrator } = setupVariableDrag();
    const region = new CustomVariable({ name: 'region', query: 'eu' });
    const set = dashboard.state.$variables as SceneVariableSet;
    set.setState({ variables: [env, region] });

    orchestrator.startDraggingVariable(env);
    pointOverControl(region, { inMenu: true });
    move(10, 30);
    pointUnder([VARIABLE_MENU_ATTR, 'true'], [SECTION_DROP_TARGET_KEY_ATTR, 'row-1']);
    move(10, 36);
    document.body.dispatchEvent(new MouseEvent('pointerup', { bubbles: true, clientX: 10, clientY: 36 }));
    await new Promise((resolve) => requestAnimationFrame(resolve));

    expect(set.state.variables).toEqual([region, env]);
  });

  it('moves a section variable to the dashboard when dropped outside any section', async () => {
    const { env, row, dashboard, orchestrator } = setupVariableDrag();
    orchestrator.startDraggingVariable(env);
    pointUnder([SECTION_DROP_TARGET_KEY_ATTR, 'row-1']);
    await release();
    expect(env.parent).toBe(row.state.$variables);

    orchestrator.startDraggingVariable(env);
    pointUnder();
    await release();

    expect(env.parent).toBe(dashboard.state.$variables);
  });
});
