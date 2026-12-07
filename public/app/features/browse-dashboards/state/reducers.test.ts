import { config } from '@grafana/runtime';
import { ManagerKind } from 'app/features/apiserver/types';
import { STARRED_FOLDERS_UID, TEAM_FOLDERS_UID } from 'app/features/search/constants';
import { type DashboardViewItem } from 'app/features/search/types';

import { sharedWithMeFolder, wellFormedDashboard, wellFormedFolder } from '../fixtures/dashboardsTreeItem.fixture';
import { fullyLoadedViewItemCollection } from '../fixtures/state.fixtures';
import { type BrowseDashboardsState } from '../types';

import {
  fetchNextChildrenPageFulfilled,
  setAllSelection,
  setFolderOpenState,
  setItemSelectionState,
  setItemsSelectionState,
} from './reducers';

function createInitialState(): BrowseDashboardsState {
  return {
    rootItems: undefined,
    childrenByParentUID: {},
    openFolders: {},
    selectedItems: {
      $all: false,
      dashboard: {},
      folder: {},
      panel: {},
    },
  };
}

describe('browse-dashboards reducers', () => {
  beforeAll(() => {
    config.sharedWithMeFolderUID = 'sharedwithme';
  });

  describe('fetchNextChildrenPageFulfilled', () => {
    it('loads first page of root items', () => {
      const pageSize = 50;
      const state = createInitialState();
      const children = new Array(pageSize).fill(0).map((_, index) => wellFormedFolder(index + 1).item);

      const action = {
        payload: {
          children,
          kind: 'folder' as const,
          page: 1,
          lastPageOfKind: false,
          generation: 0,
        },
        type: 'action-type',
        meta: {
          arg: {
            parentUID: undefined,
            pageSize: pageSize,
          },
          requestId: 'abc-123',
          requestStatus: 'fulfilled' as const,
        },
      };

      fetchNextChildrenPageFulfilled(state, action);

      expect(state.rootItems).toEqual({
        items: children,
        lastFetchedKind: 'folder',
        lastFetchedPage: 1,
        lastKindHasMoreItems: true,
        isFullyLoaded: false,
      });
    });

    it('loads last page of root items', () => {
      const pageSize = 50;
      const state = createInitialState();
      const firstPageChildren = new Array(20).fill(0).map((_, index) => wellFormedFolder(index + 1).item);
      state.rootItems = {
        items: firstPageChildren,
        lastFetchedKind: 'folder',
        lastFetchedPage: 1,
        lastKindHasMoreItems: false,
        isFullyLoaded: false,
      };

      const lastPageChildren = new Array(20).fill(0).map((_, index) => wellFormedDashboard(index + 51).item);
      const action = {
        payload: {
          children: lastPageChildren,
          kind: 'dashboard' as const,
          page: 1,
          lastPageOfKind: true,
          generation: 0,
        },
        type: 'action-type',
        meta: {
          arg: {
            parentUID: undefined,
            pageSize: pageSize,
          },
          requestId: 'abc-123',
          requestStatus: 'fulfilled' as const,
        },
      };

      fetchNextChildrenPageFulfilled(state, action);

      expect(state.rootItems).toEqual({
        items: [...firstPageChildren, ...lastPageChildren],
        lastFetchedKind: 'dashboard',
        lastFetchedPage: 1,
        lastKindHasMoreItems: false,
        isFullyLoaded: true,
      });
    });

    it('updates state correctly for items in folders', () => {
      const state = createInitialState();
      const parentFolder = wellFormedFolder(1).item;
      const children = [wellFormedFolder(2).item, wellFormedDashboard(3).item];

      const action = {
        payload: {
          children,
          kind: 'dashboard' as const,
          page: 1,
          lastPageOfKind: true,
          generation: 0,
        },
        type: 'action-type',
        meta: {
          arg: {
            parentUID: parentFolder.uid,
            pageSize: 999,
          },
          requestId: 'abc-123',
          requestStatus: 'fulfilled' as const,
        },
      };

      fetchNextChildrenPageFulfilled(state, action);

      expect(state.childrenByParentUID).toEqual({
        [parentFolder.uid]: {
          items: children,
          lastFetchedKind: 'dashboard',
          lastFetchedPage: 1,
          lastKindHasMoreItems: false,
          isFullyLoaded: true,
        },
      });
    });

    it('marks children as selected if the parent is selected, read-only plugin folders included', () => {
      const parentFolder = wellFormedFolder(1).item;

      const state = createInitialState();
      state.selectedItems.folder[parentFolder.uid] = true;

      const childFolder = wellFormedFolder(2).item;
      const childDashboard = wellFormedDashboard(3).item;
      const lockedFolder = { ...childFolder, uid: 'locked', managedBy: ManagerKind.Plugin, managerAllowsEdits: false };

      const action = {
        payload: {
          children: [childFolder, childDashboard, lockedFolder],
          kind: 'dashboard' as const,
          page: 1,
          lastPageOfKind: true,
          generation: 0,
        },
        type: 'action-type',
        meta: {
          arg: {
            parentUID: parentFolder.uid,
            pageSize: 999,
          },
          requestId: 'abc-123',
          requestStatus: 'fulfilled' as const,
        },
      };

      fetchNextChildrenPageFulfilled(state, action);

      expect(state.selectedItems).toEqual({
        $all: false,
        dashboard: {
          [childDashboard.uid]: true,
        },
        folder: {
          [parentFolder.uid]: true,
          [childFolder.uid]: true,
          [lockedFolder.uid]: true,
        },
        panel: {},
      });
    });
  });

  describe('read-only plugin folders', () => {
    // parent > locked > (dashboard, otherDashboard), parent > editable, and a locked folder at the root
    function setupTree() {
      const parent = wellFormedFolder(1).item;
      const locked = {
        ...wellFormedFolder(2).item,
        parentUID: parent.uid,
        managedBy: ManagerKind.Plugin,
        managerAllowsEdits: false,
      };
      const editable = {
        ...wellFormedFolder(3).item,
        parentUID: parent.uid,
        managedBy: ManagerKind.Plugin,
        managerAllowsEdits: true,
      };
      const dashboard = { ...wellFormedDashboard(4).item, parentUID: locked.uid };
      const otherDashboard = { ...wellFormedDashboard(5).item, parentUID: locked.uid };
      const lockedRoot = { ...locked, uid: 'locked-root', parentUID: undefined };
      const state = createInitialState();
      state.rootItems = fullyLoadedViewItemCollection([parent, lockedRoot]);
      state.childrenByParentUID[parent.uid] = fullyLoadedViewItemCollection([locked, editable]);
      state.childrenByParentUID[locked.uid] = fullyLoadedViewItemCollection([dashboard, otherDashboard]);
      return { state, parent, locked, editable, dashboard, otherDashboard, lockedRoot };
    }

    const select = (state: BrowseDashboardsState, item: DashboardViewItem, isSelected: boolean) =>
      setItemSelectionState(state, { type: 'setItemSelectionState', payload: { item, isSelected } });

    it.each([
      {
        name: 'select all',
        run: (state: BrowseDashboardsState) =>
          setAllSelection(state, { type: 'setAllSelection', payload: { isSelected: true, folderUID: undefined } }),
        all: true,
      },
      {
        name: 'selecting the parent',
        run: (state: BrowseDashboardsState, parent: DashboardViewItem) => select(state, parent, true),
        // Only select all checks the header: by hand, the locked root stays unselected
        all: false,
      },
    ])('$name covers a read-only plugin folder below the selected item, but not one in view', ({ run, all }) => {
      const { state, parent, locked, editable, dashboard, otherDashboard } = setupTree();

      run(state, parent);

      expect(state.selectedItems).toEqual({
        $all: all,
        folder: { [parent.uid]: true, [locked.uid]: true, [editable.uid]: true },
        dashboard: { [dashboard.uid]: true, [otherDashboard.uid]: true },
        panel: {},
      });
    });

    it('does not select a read-only plugin folder itself', () => {
      const { state, locked, lockedRoot } = setupTree();

      select(state, locked, true);
      select(state, lockedRoot, true);

      expect(state.selectedItems).toEqual({ $all: false, folder: {}, dashboard: {}, panel: {} });
    });

    it('unticking an item inside a covered read-only plugin folder unselects its ancestors only', () => {
      const { state, parent, locked, editable, dashboard, otherDashboard } = setupTree();
      select(state, parent, true);

      select(state, dashboard, false);

      expect(state.selectedItems.folder).toEqual({ [parent.uid]: false, [locked.uid]: false, [editable.uid]: true });
      expect(state.selectedItems.dashboard).toEqual({ [dashboard.uid]: false, [otherDashboard.uid]: true });
    });

    it('unticking a sibling also unselects the read-only plugin folders its parent covered, not the items in them', () => {
      const { state, parent, locked, editable, dashboard, otherDashboard } = setupTree();
      select(state, parent, true);

      select(state, editable, false);

      expect(state.selectedItems.folder).toEqual({ [parent.uid]: false, [locked.uid]: false, [editable.uid]: false });
      expect(state.selectedItems.dashboard).toEqual({ [dashboard.uid]: true, [otherDashboard.uid]: true });
    });

    it('keeps a dashboard selected in a locked folder when the parent was selected and a sibling is unticked', () => {
      const { state, parent, locked, editable, dashboard } = setupTree();
      select(state, dashboard, true);
      select(state, parent, true);

      select(state, editable, false);

      expect(state.selectedItems.dashboard[dashboard.uid]).toBe(true);
      expect(state.selectedItems.folder[locked.uid]).toBe(false);
      expect(state.selectedItems.folder[parent.uid]).toBe(false);
    });

    it('unselects nested read-only plugin folders through each other, but not an editable folder between them', () => {
      const { state, parent, locked, editable } = setupTree();
      const nestedLocked = { ...locked, uid: 'nested-locked', parentUID: locked.uid };
      const editableInLocked = { ...editable, uid: 'editable-in-locked', parentUID: locked.uid };
      const lockedInEditable = { ...locked, uid: 'locked-in-editable', parentUID: editableInLocked.uid };
      state.childrenByParentUID[locked.uid] = fullyLoadedViewItemCollection([nestedLocked, editableInLocked]);
      state.childrenByParentUID[editableInLocked.uid] = fullyLoadedViewItemCollection([lockedInEditable]);
      select(state, parent, true);

      select(state, editable, false);

      expect(state.selectedItems.folder).toEqual({
        [parent.uid]: false,
        [locked.uid]: false,
        [editable.uid]: false,
        [nestedLocked.uid]: false,
        [editableInLocked.uid]: true,
        [lockedInEditable.uid]: true,
      });
    });

    it('keeps an individually selected dashboard in a locked folder when an editable sibling is unticked', () => {
      const { state, editable, dashboard } = setupTree();
      select(state, dashboard, true);
      select(state, editable, true);

      select(state, editable, false);

      expect(state.selectedItems.dashboard[dashboard.uid]).toBe(true);
      expect(state.selectedItems.folder[editable.uid]).toBe(false);
    });

    it('deselecting a parent clears items selected inside its read-only plugin folder', () => {
      const { state, parent, dashboard } = setupTree();
      select(state, dashboard, true);
      select(state, parent, true);

      select(state, parent, false);

      expect(state.selectedItems.dashboard[dashboard.uid]).toBe(false);
      expect(state.selectedItems.folder[parent.uid]).toBe(false);
    });

    it('leaves select-all unchecked when the view contains only virtual, excluded and read-only folders', () => {
      const { state, parent, lockedRoot } = setupTree();
      state.rootItems = fullyLoadedViewItemCollection([
        sharedWithMeFolder().item,
        wellFormedFolder(6, undefined, { uid: STARRED_FOLDERS_UID }).item,
        wellFormedFolder(7, undefined, { uid: TEAM_FOLDERS_UID }).item,
        parent,
        lockedRoot,
      ]);

      setAllSelection(state, {
        type: 'setAllSelection',
        payload: { isSelected: true, folderUID: undefined, excludeFolderUIDs: [parent.uid] },
      });

      expect(state.selectedItems).toEqual({ $all: false, folder: {}, dashboard: {}, panel: {} });
    });

    it('leaves selection empty when every folder in view is locked', () => {
      const { lockedRoot } = setupTree();
      const state = createInitialState();
      state.rootItems = fullyLoadedViewItemCollection([lockedRoot]);

      setAllSelection(state, { type: 'setAllSelection', payload: { isSelected: true, folderUID: undefined } });

      expect(state.selectedItems).toEqual({ $all: false, folder: {}, dashboard: {}, panel: {} });
    });
  });

  describe('setFolderOpenState', () => {
    it('updates state correctly', () => {
      const state = createInitialState();
      const folderUID = 'abc-123';
      setFolderOpenState(state, { type: 'setFolderOpenState', payload: { folderUID, isOpen: true } });

      expect(state.openFolders).toEqual({ [folderUID]: true });
    });
  });

  describe('setItemsSelectionState', () => {
    it('selects several items and updates the select-all flag once', () => {
      const dashboards = [wellFormedDashboard(1).item, wellFormedDashboard(2).item];
      const state = createInitialState();
      state.rootItems = fullyLoadedViewItemCollection(dashboards);

      setItemsSelectionState(state, {
        type: 'setItemsSelectionState',
        payload: { items: dashboards, isSelected: true },
      });

      expect(state.selectedItems).toEqual({
        $all: true,
        dashboard: { [dashboards[0].uid]: true, [dashboards[1].uid]: true },
        folder: {},
        panel: {},
      });
    });
  });

  describe('setItemSelectionState', () => {
    it('marks items as selected', () => {
      const folder = wellFormedFolder(1).item;
      const dashboard = wellFormedDashboard(2).item;
      const state = createInitialState();
      state.rootItems = fullyLoadedViewItemCollection([folder, dashboard]);

      setItemSelectionState(state, { type: 'setItemSelectionState', payload: { item: dashboard, isSelected: true } });

      expect(state.selectedItems).toEqual({
        $all: false,
        dashboard: {
          [dashboard.uid]: true,
        },
        folder: {},
        panel: {},
      });
    });

    it('marks descendants as selected when the parent folder is selected', () => {
      const state = createInitialState();

      const rootDashboard = wellFormedDashboard(1).item;
      const parentFolder = wellFormedFolder(2).item;
      const childDashboard = wellFormedDashboard(3, {}, { parentUID: parentFolder.uid }).item;
      const childFolder = wellFormedFolder(4, {}, { parentUID: parentFolder.uid }).item;
      const grandchildDashboard = wellFormedDashboard(5, {}, { parentUID: childFolder.uid }).item;

      state.rootItems = fullyLoadedViewItemCollection([parentFolder, rootDashboard]);
      state.childrenByParentUID[parentFolder.uid] = fullyLoadedViewItemCollection([childDashboard, childFolder]);
      state.childrenByParentUID[childFolder.uid] = fullyLoadedViewItemCollection([grandchildDashboard]);

      setItemSelectionState(state, {
        type: 'setItemSelectionState',
        payload: { item: parentFolder, isSelected: true },
      });

      expect(state.selectedItems).toEqual({
        $all: false,
        dashboard: {
          [childDashboard.uid]: true,
          [grandchildDashboard.uid]: true,
        },
        folder: {
          [parentFolder.uid]: true,
          [childFolder.uid]: true,
        },
        panel: {},
      });
    });

    it('unselects parents when items are unselected', () => {
      const state = createInitialState();

      const parentFolder = wellFormedFolder(1).item;
      const childDashboard = wellFormedDashboard(2, {}, { parentUID: parentFolder.uid }).item;
      const childFolder = wellFormedFolder(3, {}, { parentUID: parentFolder.uid }).item;
      const grandchildDashboard = wellFormedDashboard(4, {}, { parentUID: childFolder.uid }).item;

      state.rootItems = fullyLoadedViewItemCollection([parentFolder]);
      state.childrenByParentUID[parentFolder.uid] = fullyLoadedViewItemCollection([childDashboard, childFolder]);
      state.childrenByParentUID[childFolder.uid] = fullyLoadedViewItemCollection([grandchildDashboard]);

      state.selectedItems.dashboard[childDashboard.uid] = true;
      state.selectedItems.dashboard[grandchildDashboard.uid] = true;
      state.selectedItems.folder[parentFolder.uid] = true;
      state.selectedItems.folder[childFolder.uid] = true;

      // Unselect the deepest grandchild dashboard
      setItemSelectionState(state, {
        type: 'setItemSelectionState',
        payload: { item: grandchildDashboard, isSelected: false },
      });

      expect(state.selectedItems).toEqual({
        $all: false,
        dashboard: {
          [childDashboard.uid]: true,
          [grandchildDashboard.uid]: false,
        },
        folder: {
          [parentFolder.uid]: false,
          [childFolder.uid]: false,
        },
        panel: {},
      });
    });

    it('selects the $all header checkbox when all descendants are now selected', () => {
      const state = createInitialState();

      const rootDashboard = wellFormedDashboard(1).item;
      const rootFolder = wellFormedFolder(2).item;
      const childDashboardA = wellFormedDashboard(3, {}, { parentUID: rootFolder.uid }).item;
      const childDashboardB = wellFormedDashboard(4, {}, { parentUID: rootFolder.uid }).item;

      state.rootItems = fullyLoadedViewItemCollection([rootFolder, rootDashboard]);
      state.childrenByParentUID[rootFolder.uid] = fullyLoadedViewItemCollection([childDashboardA, childDashboardB]);

      state.selectedItems.dashboard = { [rootDashboard.uid]: true, [childDashboardA.uid]: true };

      // Selects the root folder
      setItemSelectionState(state, {
        type: 'setItemSelectionState',
        payload: { item: rootFolder, isSelected: true },
      });

      expect(state.selectedItems.$all).toBeTruthy();
    });

    it('unselects the $all header checkbox if a descendant is unselected', () => {
      const state = createInitialState();

      const rootDashboard = wellFormedDashboard(1).item;
      const rootFolder = wellFormedFolder(2).item;
      const childDashboardA = wellFormedDashboard(3, {}, { parentUID: rootFolder.uid }).item;
      const childDashboardB = wellFormedDashboard(4, {}, { parentUID: rootFolder.uid }).item;

      state.rootItems = fullyLoadedViewItemCollection([rootFolder, rootDashboard]);
      state.childrenByParentUID[rootFolder.uid] = fullyLoadedViewItemCollection([childDashboardA, childDashboardB]);

      state.selectedItems.dashboard = {
        [rootDashboard.uid]: true,
        [childDashboardA.uid]: true,
        [childDashboardB.uid]: true,
      };
      state.selectedItems.folder = { [rootFolder.uid]: true };

      // Selected the deepest grandchild dashboard
      setItemSelectionState(state, {
        type: 'setItemSelectionState',
        payload: { item: childDashboardB, isSelected: false },
      });

      expect(state.selectedItems.$all).toBeFalsy();
    });

    it('does not allow the sharedwithme folder to be selected', () => {
      let seed = 1;
      const folder = wellFormedFolder(seed++).item;
      const dashboard = wellFormedDashboard(seed++).item;
      const sharedWithMe = sharedWithMeFolder(seed++).item;
      const sharedWithMeDashboard = wellFormedDashboard(seed++, {}, { parentUID: sharedWithMe.uid }).item;

      const state = createInitialState();
      state.rootItems = fullyLoadedViewItemCollection([sharedWithMe, folder, dashboard]);
      state.childrenByParentUID[sharedWithMe.uid] = fullyLoadedViewItemCollection([sharedWithMeDashboard]);

      setItemSelectionState(state, {
        type: 'setItemSelectionState',
        payload: { item: sharedWithMe, isSelected: true },
      });

      expect(state.selectedItems.folder[sharedWithMe.uid]).toBeFalsy();
    });

    it('does not allow the starred folders container or its children to be selected', () => {
      let seed = 1;
      const folder = wellFormedFolder(seed++).item;
      const starredFolders = wellFormedFolder(seed++, undefined, { uid: STARRED_FOLDERS_UID, url: undefined }).item;
      const starredChild = wellFormedFolder(seed++, undefined, {
        uid: `${STARRED_FOLDERS_UID}/real-folder`,
        parentUID: STARRED_FOLDERS_UID,
      }).item;

      const state = createInitialState();
      state.rootItems = fullyLoadedViewItemCollection([starredFolders, folder]);
      state.childrenByParentUID[STARRED_FOLDERS_UID] = fullyLoadedViewItemCollection([starredChild]);

      setItemSelectionState(state, {
        type: 'setItemSelectionState',
        payload: { item: starredFolders, isSelected: true },
      });
      setItemSelectionState(state, {
        type: 'setItemSelectionState',
        payload: { item: starredChild, isSelected: true },
      });

      expect(state.selectedItems.folder[STARRED_FOLDERS_UID]).toBeFalsy();
      expect(state.selectedItems.folder[starredChild.uid]).toBeFalsy();
    });
  });

  describe('setAllSelection', () => {
    let seed = 1;
    const topLevelDashboard = wellFormedDashboard(seed++).item;

    const sharedWithMe = sharedWithMeFolder(seed++).item;
    const sharedWithMeDashboard = wellFormedDashboard(seed++, {}, { parentUID: sharedWithMe.uid }).item;

    const topLevelFolder = wellFormedFolder(seed++).item;
    const childDashboard = wellFormedDashboard(seed++, {}, { parentUID: topLevelFolder.uid }).item;
    const childFolder = wellFormedFolder(seed++, {}, { parentUID: topLevelFolder.uid }).item;
    const grandchildDashboard = wellFormedDashboard(seed++, {}, { parentUID: childFolder.uid }).item;

    it('selects all items in the root folder', () => {
      const state = createInitialState();

      state.rootItems = fullyLoadedViewItemCollection([topLevelFolder, topLevelDashboard]);
      state.childrenByParentUID[topLevelFolder.uid] = fullyLoadedViewItemCollection([childDashboard, childFolder]);
      state.childrenByParentUID[childFolder.uid] = fullyLoadedViewItemCollection([grandchildDashboard]);

      state.selectedItems.folder[childFolder.uid] = false;
      state.selectedItems.dashboard[grandchildDashboard.uid] = true;

      setAllSelection(state, { type: 'setAllSelection', payload: { isSelected: true, folderUID: undefined } });

      expect(state.selectedItems).toEqual({
        $all: true,
        dashboard: {
          [topLevelDashboard.uid]: true,
          [childDashboard.uid]: true,
          [grandchildDashboard.uid]: true,
        },
        folder: {
          [topLevelFolder.uid]: true,
          [childFolder.uid]: true,
        },
        panel: {},
      });
    });

    it('selects all items when viewing a folder', () => {
      const state = createInitialState();

      state.rootItems = fullyLoadedViewItemCollection([topLevelFolder, topLevelDashboard]);
      state.childrenByParentUID[topLevelFolder.uid] = fullyLoadedViewItemCollection([childDashboard, childFolder]);
      state.childrenByParentUID[childFolder.uid] = fullyLoadedViewItemCollection([grandchildDashboard]);

      state.selectedItems.folder[childFolder.uid] = false;
      state.selectedItems.dashboard[grandchildDashboard.uid] = true;

      setAllSelection(state, { type: 'setAllSelection', payload: { isSelected: true, folderUID: topLevelFolder.uid } });

      expect(state.selectedItems).toEqual({
        $all: true,
        dashboard: {
          [childDashboard.uid]: true,
          [grandchildDashboard.uid]: true,
        },
        folder: {
          [childFolder.uid]: true,
        },
        panel: {},
      });
    });

    it('applies the folder exclude list to folders only', () => {
      const state = createInitialState();
      const excludedFolder = wellFormedFolder(seed++, {}, { uid: 'shared-uid' }).item;
      const sameUidDashboard = wellFormedDashboard(
        seed++,
        {},
        { uid: 'shared-uid', parentUID: topLevelFolder.uid }
      ).item;

      state.rootItems = fullyLoadedViewItemCollection([excludedFolder, topLevelFolder]);
      state.childrenByParentUID[topLevelFolder.uid] = fullyLoadedViewItemCollection([sameUidDashboard]);

      setAllSelection(state, {
        type: 'setAllSelection',
        payload: { isSelected: true, folderUID: undefined, excludeFolderUIDs: [excludedFolder.uid] },
      });

      expect(state.selectedItems).toEqual({
        $all: true,
        dashboard: { [sameUidDashboard.uid]: true },
        folder: { [topLevelFolder.uid]: true },
        panel: {},
      });
    });

    it('deselects all items', () => {
      const state = createInitialState();

      state.rootItems = fullyLoadedViewItemCollection([topLevelFolder, topLevelDashboard]);
      state.childrenByParentUID[topLevelFolder.uid] = fullyLoadedViewItemCollection([childDashboard, childFolder]);
      state.childrenByParentUID[childFolder.uid] = fullyLoadedViewItemCollection([grandchildDashboard]);

      state.selectedItems.folder[childFolder.uid] = false;
      state.selectedItems.dashboard[grandchildDashboard.uid] = true;

      setAllSelection(state, { type: 'setAllSelection', payload: { isSelected: false, folderUID: undefined } });

      // Deselecting only sets selection = false for things already selected
      expect(state.selectedItems).toEqual({
        $all: false,
        dashboard: {
          [grandchildDashboard.uid]: false,
        },
        folder: {
          [childFolder.uid]: false,
        },
        panel: {},
      });
    });

    it("doesn't select the sharedwithme folder when selecting all", () => {
      const state = createInitialState();

      state.rootItems = fullyLoadedViewItemCollection([topLevelFolder, sharedWithMe]);
      state.childrenByParentUID[sharedWithMe.uid] = fullyLoadedViewItemCollection([sharedWithMeDashboard]);
      state.childrenByParentUID[topLevelFolder.uid] = fullyLoadedViewItemCollection([childDashboard, childFolder]);

      setAllSelection(state, { type: 'setAllSelection', payload: { isSelected: true, folderUID: undefined } });

      expect(state.selectedItems.folder[sharedWithMe.uid]).toBeFalsy();
      expect(state.selectedItems.dashboard[sharedWithMeDashboard.uid]).toBeFalsy();
    });

    it("doesn't select anything when on the sharedwithme folder page", () => {
      const state = createInitialState();

      state.rootItems = fullyLoadedViewItemCollection([topLevelFolder, topLevelDashboard]);
      state.childrenByParentUID[topLevelFolder.uid] = fullyLoadedViewItemCollection([childDashboard, childFolder]);
      state.childrenByParentUID[childFolder.uid] = fullyLoadedViewItemCollection([grandchildDashboard]);

      setAllSelection(state, { type: 'setAllSelection', payload: { isSelected: true, folderUID: sharedWithMe.uid } });

      expect(state.selectedItems).toEqual({
        $all: false,
        dashboard: {},
        folder: {},
        panel: {},
      });
    });

    it("doesn't select the starred folders container or its children when selecting all", () => {
      const state = createInitialState();
      const starredFolders = wellFormedFolder(10, undefined, { uid: STARRED_FOLDERS_UID, url: undefined }).item;
      const starredChild = wellFormedFolder(11, undefined, {
        uid: `${STARRED_FOLDERS_UID}/real-folder`,
        parentUID: STARRED_FOLDERS_UID,
      }).item;

      state.rootItems = fullyLoadedViewItemCollection([topLevelFolder, starredFolders]);
      state.childrenByParentUID[STARRED_FOLDERS_UID] = fullyLoadedViewItemCollection([starredChild]);
      state.childrenByParentUID[topLevelFolder.uid] = fullyLoadedViewItemCollection([childDashboard, childFolder]);

      setAllSelection(state, { type: 'setAllSelection', payload: { isSelected: true, folderUID: undefined } });

      expect(state.selectedItems.folder[STARRED_FOLDERS_UID]).toBeFalsy();
      expect(state.selectedItems.folder[starredChild.uid]).toBeFalsy();
    });
  });
});
