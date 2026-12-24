import { act, render } from '@testing-library/react';
import { createElement, type PointerEvent as ReactPointerEvent } from 'react';
import { testWithFeatureToggles } from 'test/test-utils';

import { store } from '@grafana/data';
import { getPanelPlugin } from '@grafana/data/test';
import { setPluginImportUtils } from '@grafana/runtime';
import { CustomVariable, type MultiValueVariable, SceneGridLayout, VizPanel } from '@grafana/scenes';
import { LS_PANEL_COPY_KEY } from 'app/core/constants';

import { DashboardScene } from '../../scene/DashboardScene';
import { AutoGridItem } from '../../scene/layout-auto-grid/AutoGridItem';
import { AutoGridLayout } from '../../scene/layout-auto-grid/AutoGridLayout';
import { AutoGridLayoutManager } from '../../scene/layout-auto-grid/AutoGridLayoutManager';
import { DashboardGridItem } from '../../scene/layout-default/DashboardGridItem';
import { DefaultGridLayoutManager } from '../../scene/layout-default/DefaultGridLayoutManager';
import { RowItem } from '../../scene/layout-rows/RowItem';
import { RowItemRepeater } from '../../scene/layout-rows/RowItemRepeater';
import { RowsLayoutManager } from '../../scene/layout-rows/RowsLayoutManager';
import { TabItem } from '../../scene/layout-tabs/TabItem';
import { TabItemRepeater } from '../../scene/layout-tabs/TabItemRepeater';
import { TabsLayoutManager } from '../../scene/layout-tabs/TabsLayoutManager';
import { DASHBOARD_DROP_TARGET_KEY_ATTR } from '../../scene/types/DashboardDropTarget';
import { DashboardStateChangedEvent } from '../../sidebar/events';
import { activateFullSceneTree } from '../../utils/test-utils';

import { moveGridItem } from './moveGridItem';

setPluginImportUtils({
  importPanelPlugin: () => Promise.resolve(getPanelPlugin({})),
  getPanelPluginFromCache: () => undefined,
});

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

  describe.each(['row', 'tab'])('drop on a repeated %s', (kind) => {
    testWithFeatureToggles({ enable: ['dashboardNewLayouts'] });
    const elementsFromPoint = document.elementsFromPoint;

    afterEach(() => {
      store.delete(LS_PANEL_COPY_KEY);
      document.elementsFromPoint = elementsFromPoint;
      jest.useRealTimers();
      jest.restoreAllMocks();
    });

    function setupDrop(sameSource: boolean, autoGrid?: AutoGridLayoutManager) {
      // Mount the repeater subscriptions without rendering the panel editors and grids.
      jest.spyOn(RowItem, 'Component').mockImplementation(() => createElement('div'));
      jest.spyOn(TabItem, 'Component').mockImplementation(() => createElement('div'));

      const panel = new VizPanel({ key: 'panel-1', title: 'Moved panel', pluginId: 'table' });
      const item = new DashboardGridItem({ body: panel, x: 0, y: 0, width: 12, height: 8 });
      const source = new DefaultGridLayoutManager({ grid: new SceneGridLayout({ children: [item] }) });
      const layout = autoGrid ?? (sameSource ? source : DefaultGridLayoutManager.createEmpty());
      const variable = new CustomVariable({
        name: 'server',
        isMulti: true,
        value: ['a', 'b'],
        text: ['a', 'b'],
      }) as unknown as MultiValueVariable;
      const section = { key: 'section', layout, repeatByVariable: 'server' };
      const body =
        kind === 'row'
          ? new RowsLayoutManager({
              rows: [...(sameSource ? [] : [new RowItem({ layout: source })]), new RowItem(section)],
            })
          : new TabsLayoutManager({
              tabs: [...(sameSource ? [] : [new TabItem({ layout: source })]), new TabItem(section)],
            });
      const dashboard = new DashboardScene({ isEditing: true, body });
      deactivate = activateFullSceneTree(dashboard);
      jest.useFakeTimers();

      let mount: () => ReturnType<typeof render>;
      let getCopy: () => RowItem | TabItem;
      if (body instanceof RowsLayoutManager) {
        const row = body.state.rows[sameSource ? 0 : 1];
        mount = () => render(createElement(RowItemRepeater, { row, manager: body, variable }));
        getCopy = () => row.state.repeatedRows![0];
      } else {
        const tab = body.state.tabs[sameSource ? 0 : 1];
        mount = () => render(createElement(TabItemRepeater, { tab, manager: body, variable }));
        getCopy = () => tab.state.repeatedTabs![0];
      }
      const { unmount } = mount();
      act(() => {
        jest.runOnlyPendingTimers();
      });
      const target = document.createElement('div');
      target.setAttribute(DASHBOARD_DROP_TARGET_KEY_ATTR, getCopy().state.key!);
      document.elementsFromPoint = () => [target];

      const copyTitles = () =>
        getCopy()
          .getLayout()
          .getVizPanels()
          .map((panel) => panel.state.title);
      const { layoutOrchestrator, sidebar } = dashboard.state;
      return {
        dashboard,
        body,
        source,
        layout,
        item,
        sidebar,
        layoutOrchestrator,
        copyTitles,
        getCopy,
        mount,
        unmount,
      };
    }

    function dropPanel(sameSource: boolean) {
      const scene = setupDrop(sameSource);
      act(() => {
        scene.layoutOrchestrator.startDraggingSync({ clientX: 0, clientY: 0 } as ReactPointerEvent, scene.item);
        document.body.dispatchEvent(new MouseEvent('pointerup'));
        jest.runOnlyPendingTimers();
      });
      return scene;
    }

    it('adds a new panel to the original section and refreshes its copy', async () => {
      const { body, layout, layoutOrchestrator, copyTitles, sidebar, mount, unmount } = setupDrop(false);
      const hovered = body instanceof RowsLayoutManager ? body.state.rows[0] : body.state.tabs[0];
      const previous = document.createElement('div');
      previous.setAttribute(DASHBOARD_DROP_TARGET_KEY_ATTR, hovered.state.key!);
      const atDrop = document.elementsFromPoint;

      await act(async () => {
        layoutOrchestrator.startDraggingNewPanel('newPanel');
        document.elementsFromPoint = () => [previous];
        document.body.dispatchEvent(new MouseEvent('pointermove'));
        expect(hovered.state.isDropTarget).toBe(true);
        document.elementsFromPoint = atDrop;
        // The last pointermove can be coalesced before the drop.
        document.body.dispatchEvent(new MouseEvent('pointerup'));
        await jest.runOnlyPendingTimersAsync();
      });

      expect(hovered.state.isDropTarget).toBe(false);
      expect(layout.getVizPanels().length).toBe(1);
      expect(copyTitles()).toEqual([layout.getVizPanels()[0].state.title]);
      unmount();
      act(() => sidebar.undoAction());
      mount();
      act(() => {
        jest.runOnlyPendingTimers();
      });
      expect(copyTitles()).toEqual([]);
    });

    it('discards pasted panels when undo runs while the repeater is unmounted', async () => {
      const { layoutOrchestrator, copyTitles, sidebar, mount, unmount } = setupDrop(false);
      store.set(LS_PANEL_COPY_KEY, JSON.stringify({ id: 2, type: 'table', title: 'Pasted panel' }));
      await act(async () => {
        layoutOrchestrator.startDraggingNewPanel('paste');
        document.body.dispatchEvent(new MouseEvent('pointerup'));
        await jest.runOnlyPendingTimersAsync();
      });
      expect(copyTitles()).toEqual(['Pasted panel']);
      unmount();
      act(() => sidebar.undoAction());
      mount();
      act(() => {
        jest.runOnlyPendingTimers();
      });
      expect(copyTitles()).toEqual([]);
    });

    it('does not persist a drag from a repeated copy', () => {
      const { getCopy, sidebar, copyTitles } = setupDrop(true);
      const source = getCopy().getLayout();
      const gridItem = source.getVizPanels()[0].parent;
      if (!(gridItem instanceof DashboardGridItem)) {
        throw new Error('Expected a custom grid item');
      }
      const destination = Object.assign(DefaultGridLayoutManager.createEmpty(), {
        setDropPosition: jest.fn(),
        setIsDropTarget: jest.fn(),
      });
      act(() => moveGridItem({ source: getCopy(), destination, gridItem, originalIndex: 0 }));
      expect(destination.setDropPosition).toHaveBeenCalledWith(null);
      expect(destination.setIsDropTarget).toHaveBeenCalledWith(false);
      expect(destination.getVizPanels()).toHaveLength(0);
      expect(copyTitles()).toEqual(['Moved panel']);
      expect(sidebar.state.undoStack).toHaveLength(0);
    });

    it('keeps the original panel in place without recording a move from the same section', () => {
      const { source, item, sidebar, copyTitles } = dropPanel(true);

      expect(source.state.grid.state.children[0] === item).toBe(true);
      expect(copyTitles()).toEqual(['Moved panel']);
      expect(sidebar.state.undoStack).toHaveLength(0);
    });

    it('refreshes the custom grid copy on move and undo', () => {
      const { source, layout, item, sidebar, copyTitles } = dropPanel(false);

      expect(source.state.grid.state.children.length).toBe(0);
      expect(layout.getVizPanels()[0] === item.state.body).toBe(true);
      expect(copyTitles()).toEqual(['Moved panel']);

      act(() => sidebar.undoAction());
      expect(source.state.grid.state.children[0] === item).toBe(true);
      expect(layout.getVizPanels().length).toBe(0);
      expect(copyTitles()).toEqual([]);
    });

    it('rebuilds the copy after undo while the destination is unmounted', () => {
      const { sidebar, copyTitles, mount, unmount } = dropPanel(false);
      expect(copyTitles()).toEqual(['Moved panel']);
      unmount();
      act(() => sidebar.undoAction());
      mount();
      act(() => {
        jest.runOnlyPendingTimers();
      });
      expect(copyTitles()).toEqual([]);
    });

    it('refreshes mounted source copies during a history probe without sidebar events', () => {
      const { body, item, sidebar, copyTitles } = dropPanel(false);
      const sections = body instanceof RowsLayoutManager ? body.state.rows : body.state.tabs;
      act(() => moveGridItem({ source: sections[1], destination: sections[0], gridItem: item, originalIndex: 0 }));
      const action = sidebar.state.undoStack[sidebar.state.undoStack.length - 1];
      act(() => action.undo());
      expect(copyTitles()).toEqual(['Moved panel']);
      act(() => action.perform());
      expect(copyTitles()).toEqual([]);
    });

    it('rebuilds the source copy after moving out of an unmounted section', () => {
      const { body, item, copyTitles, mount, unmount } = dropPanel(false);
      const sections = body instanceof RowsLayoutManager ? body.state.rows : body.state.tabs;
      expect(copyTitles()).toEqual(['Moved panel']);
      unmount();
      act(() => moveGridItem({ source: sections[1], destination: sections[0], gridItem: item, originalIndex: 0 }));
      mount();
      act(() => {
        jest.runOnlyPendingTimers();
      });
      expect(copyTitles()).toEqual([]);
    });

    it('refreshes the copy when the destination is the nested auto grid', () => {
      const destination = AutoGridLayoutManager.createEmpty();
      const { dashboard, body, item, sidebar, copyTitles } = setupDrop(false, destination);
      const source = body instanceof RowsLayoutManager ? body.state.rows[0] : body.state.tabs[0];
      const changed = jest.fn();
      dashboard.subscribeToEvent(DashboardStateChangedEvent, changed);

      act(() => moveGridItem({ source, destination, gridItem: item, originalIndex: 0 }));
      expect(copyTitles()).toEqual(['Moved panel']);
      expect(changed).toHaveBeenCalledTimes(1);

      act(() => sidebar.undoAction());
      expect(copyTitles()).toEqual([]);
      expect(changed).toHaveBeenCalledTimes(2);
    });
  });

  describe('when moveGridItem is called', () => {
    test('the panel moves from source to destination', () => {
      const { dashboard, source, destination, gridItem, panel } = buildTestScene();
      deactivate = activateFullSceneTree(dashboard);

      moveGridItem({ source, destination, gridItem, originalIndex: 0 });

      expect(source.state.layout.state.children).toHaveLength(0);
      expect(destination.state.layout.state.children).toHaveLength(1);
      expect(destination.state.layout.state.children[0].state.body).toBe(panel);
    });

    test('the panel is not selected', () => {
      const { dashboard, source, destination, gridItem } = buildTestScene();
      deactivate = activateFullSceneTree(dashboard);

      moveGridItem({ source, destination, gridItem, originalIndex: 0 });

      expect(dashboard.state.sidebar.getSelectedObject()).toBeUndefined();
    });
  });

  describe('when undo is called after moveGridItem', () => {
    test('the panel moves back to source', () => {
      const { dashboard, source, destination, gridItem, panel } = buildTestScene();
      deactivate = activateFullSceneTree(dashboard);
      moveGridItem({ source, destination, gridItem, originalIndex: 0 });

      dashboard.state.sidebar.undoAction();

      expect(source.state.layout.state.children).toHaveLength(1);
      expect(source.state.layout.state.children[0].state.body).toBe(panel);
      expect(destination.state.layout.state.children).toHaveLength(0);
    });

    test('the panel is still not selected', () => {
      const { dashboard, source, destination, gridItem } = buildTestScene();
      deactivate = activateFullSceneTree(dashboard);
      moveGridItem({ source, destination, gridItem, originalIndex: 0 });

      dashboard.state.sidebar.undoAction();

      expect(dashboard.state.sidebar.getSelectedObject()).toBeUndefined();
    });
  });

  describe('when redo is called after undo', () => {
    test('the panel moves to destination again', () => {
      const { dashboard, source, destination, gridItem, panel } = buildTestScene();
      deactivate = activateFullSceneTree(dashboard);
      moveGridItem({ source, destination, gridItem, originalIndex: 0 });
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

      moveGridItem({ source: tab1, destination, gridItem, originalIndex: 0 });
      dashboard.state.sidebar.undoAction();
      dashboard.state.sidebar.redoAction();

      expect(source.state.grid.state.children).toHaveLength(0);
      expect(destination.state.layout.state.children).toHaveLength(1);
      expect(destination.state.layout.state.children[0].state.body).toBe(panel);
    });
  });
});
