import { render, screen, waitFor } from 'test/test-utils';

import { DataFrameView, FieldType, toDataFrame } from '@grafana/data';
import { type DashboardQueryResult, type QueryResponse } from 'app/features/search/service/types';
import { initialState } from 'app/features/search/state/SearchStateManager';
import { type SearchState } from 'app/features/search/types';
import { configureStore } from 'app/store/configureStore';

import { MAX_SELECT_ALL_ITEMS, SELECT_ALL_PAGE_SIZE } from '../constants';
import { type BrowseDashboardsPermissions } from '../types';

import { SelectAllMatchingBanner } from './SelectAllMatchingBanner';

const mockNotifyError = jest.fn();
jest.mock('app/core/copy/appNotification', () => ({
  ...jest.requireActual('app/core/copy/appNotification'),
  useAppNotification: () => ({ error: mockNotifyError }),
}));

const allPermissions: BrowseDashboardsPermissions = {
  canDeleteFolders: true,
  canEditDashboards: true,
  canEditFolders: true,
  canDeleteDashboards: true,
};

const PAGE_SIZE = 50;

type Kind = 'dashboard' | 'folder';

const READ_ONLY_PLUGIN = { kind: 'plugin', id: 'my-app', allowEdits: false };

function makeResult(
  totalRows: number,
  initiallyLoaded = PAGE_SIZE,
  kindOf: (i: number) => Kind = () => 'dashboard',
  isReadOnlyPluginFolder: (i: number) => boolean = () => false
) {
  const frame = toDataFrame({
    fields: [
      { name: 'kind', type: FieldType.string, values: [] },
      { name: 'uid', type: FieldType.string, values: [] },
      { name: 'managedBy', type: FieldType.other, values: [] },
    ],
  });
  const [kinds, uids, managers] = frame.fields.map((field) => field.values);

  const addUpTo = (count: number) => {
    while (uids.length < Math.min(count, totalRows)) {
      const isLocked = isReadOnlyPluginFolder(uids.length);
      const kind = isLocked ? 'folder' : kindOf(uids.length);
      kinds.push(kind);
      managers.push(isLocked ? READ_ONLY_PLUGIN : undefined);
      uids.push(`${kind}-${uids.length}`);
    }
    frame.length = uids.length;
  };
  addUpTo(initiallyLoaded);

  const loadMoreItems = jest.fn(async (stopIndex: number) => {
    addUpTo(Math.ceil((stopIndex + 1) / PAGE_SIZE) * PAGE_SIZE);
  });

  const result: QueryResponse = {
    totalRows,
    loadMoreItems,
    isItemLoaded: (index: number) => index < uids.length,
    view: new DataFrameView<DashboardQueryResult>(frame),
  };

  return { result, loadMoreItems };
}

function searchStateFor(result: QueryResponse, overrides?: Partial<SearchState>): SearchState {
  return { ...initialState, result, ...overrides };
}

/** Pre-selects the editable rows among the first `selectedCount`. */
function setup(result: QueryResponse, { selectedCount = PAGE_SIZE, permissions = allPermissions } = {}) {
  const dashboard: Record<string, boolean> = {};
  const folder: Record<string, boolean> = {};
  for (let i = 0; i < selectedCount; i++) {
    const { kind, uid, managedBy } = result.view.get(i);
    if (managedBy) {
      continue;
    }
    if (kind === 'folder' && permissions.canEditFolders) {
      folder[uid] = true;
    } else if (kind === 'dashboard') {
      dashboard[uid] = true;
    }
  }

  const store = configureStore({
    browseDashboards: {
      rootItems: undefined,
      childrenByParentUID: {},
      openFolders: {},
      selectedItems: { $all: false, folder, dashboard, panel: {} },
    },
  });

  const renderBanner = (searchState: SearchState) => (
    <SelectAllMatchingBanner searchState={searchState} permissions={permissions} />
  );
  const rendered = render(renderBanner(searchStateFor(result)), { store });

  return {
    ...rendered,
    store,
    update: (searchState: SearchState) => rendered.rerender(renderBanner(searchState)),
  };
}

const selected = (store: ReturnType<typeof configureStore>, kind: Kind) =>
  Object.values(store.getState().browseDashboards.selectedItems[kind]).filter(Boolean).length;

describe('SelectAllMatchingBanner', () => {
  beforeEach(() => {
    mockNotifyError.mockClear();
  });

  it('shows only the selected count when every result is already loaded', () => {
    const { result } = makeResult(PAGE_SIZE);
    setup(result);

    expect(screen.getByText('50 items selected')).toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });

  it('shows only the selected count when a loaded row is not selected', () => {
    const { result } = makeResult(120);
    setup(result, { selectedCount: PAGE_SIZE - 1 });

    expect(screen.getByText('49 items selected')).toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });

  it('loads and selects every match when under the cap', async () => {
    const { result, loadMoreItems } = makeResult(120);
    const { user, store } = setup(result);

    await user.click(screen.getByRole('button', { name: 'Select all 120 items matching this search' }));

    expect(loadMoreItems).toHaveBeenCalledWith(119, SELECT_ALL_PAGE_SIZE);
    expect(await screen.findByText('120 items selected')).toBeInTheDocument();
    expect(selected(store, 'dashboard')).toBe(120);
  });

  it('selects no more than the cap when there are more matches', async () => {
    const { result, loadMoreItems } = makeResult(MAX_SELECT_ALL_ITEMS + 80);
    const { user, store } = setup(result);

    await user.click(
      screen.getByRole('button', {
        name: `Select the first ${MAX_SELECT_ALL_ITEMS} of ${MAX_SELECT_ALL_ITEMS + 80} items`,
      })
    );

    expect(loadMoreItems).toHaveBeenCalledWith(MAX_SELECT_ALL_ITEMS - 1, SELECT_ALL_PAGE_SIZE);
    expect(await screen.findByText('Only the first 500 of 580 items are selected.')).toBeInTheDocument();
    expect(selected(store, 'dashboard')).toBe(MAX_SELECT_ALL_ITEMS);
  });

  it('does not offer to select again once the capped selection is already in place', () => {
    const { result } = makeResult(MAX_SELECT_ALL_ITEMS + 1, MAX_SELECT_ALL_ITEMS);
    setup(result, { selectedCount: MAX_SELECT_ALL_ITEMS });

    expect(screen.getByText('500 items selected')).toBeInTheDocument();
    expect(screen.getByText('Only the first 500 of 501 items are selected.')).toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });

  it('does not offer to select more, or claim a cap, when rows past the cap are selected', () => {
    const { result } = makeResult(1000, 600);
    setup(result, { selectedCount: 600 });

    expect(screen.getByText('600 items selected')).toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
    expect(screen.queryByText(/Only the first/)).not.toBeInTheDocument();
  });

  it('only selects the folders and dashboards the user can edit', async () => {
    const permissions = { ...allPermissions, canEditFolders: false, canDeleteFolders: false };
    const { result } = makeResult(120, PAGE_SIZE, (i) => (i % 2 === 0 ? 'folder' : 'dashboard'));
    const { user, store } = setup(result, { permissions });

    await user.click(screen.getByRole('button', { name: 'Select all 120 items matching this search' }));

    await waitFor(() => expect(selected(store, 'dashboard')).toBe(60));
    expect(selected(store, 'folder')).toBe(0);
  });

  it('offers to select every match when only a read-only plugin folder among the loaded rows is unselected', () => {
    const { result } = makeResult(120, PAGE_SIZE, undefined, (i) => i === 3);
    setup(result);

    expect(screen.getByText('49 items selected')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Select all 120 items matching this search' })).toBeInTheDocument();
  });

  it('does not select a read-only plugin folder among the rows it loads', async () => {
    const { result } = makeResult(120, PAGE_SIZE, undefined, (i) => i === 80);
    const { user, store } = setup(result);

    await user.click(screen.getByRole('button', { name: 'Select all 120 items matching this search' }));

    await waitFor(() => expect(selected(store, 'dashboard')).toBe(119));
    expect(store.getState().browseDashboards.selectedItems.folder).toEqual({});
  });

  it('reports a failed load and lets the user try again', async () => {
    const { result, loadMoreItems } = makeResult(120);
    loadMoreItems.mockRejectedValueOnce(new Error('boom'));
    const { user, store } = setup(result);

    await user.click(screen.getByRole('button', { name: 'Select all 120 items matching this search' }));

    await waitFor(() => expect(mockNotifyError).toHaveBeenCalledWith('Failed to load all matching items'));
    expect(selected(store, 'dashboard')).toBe(PAGE_SIZE);
    expect(screen.getByRole('button', { name: 'Select all 120 items matching this search' })).toBeEnabled();
  });

  describe('when the search changes while loading', () => {
    async function startLoad() {
      const { result, loadMoreItems } = makeResult(120);
      const loadRows = loadMoreItems.getMockImplementation()!;
      let finishLoading = () => {};
      loadMoreItems.mockImplementationOnce(async (stopIndex: number) => {
        await new Promise<void>((resolve) => {
          finishLoading = resolve;
        });
        await loadRows(stopIndex);
      });

      const rendered = setup(result);
      await rendered.user.click(screen.getByRole('button', { name: 'Select all 120 items matching this search' }));
      return { result, finishLoading: () => finishLoading(), ...rendered };
    }

    it('does not select rows from the replaced result, and re-enables the button', async () => {
      const { result, finishLoading, store, update } = await startLoad();

      update(searchStateFor(makeResult(300).result));
      finishLoading();

      await waitFor(() => expect(result.view.length).toBe(120));
      expect(selected(store, 'dashboard')).toBe(PAGE_SIZE);
      expect(screen.getByRole('button', { name: 'Select all 300 items matching this search' })).toBeEnabled();
    });

    it('does not select rows when a new search started but its result has not arrived', async () => {
      const { result, finishLoading, store, update } = await startLoad();

      update(searchStateFor(result, { loading: true, query: 'edited' }));
      finishLoading();

      await waitFor(() => expect(result.view.length).toBe(120));
      expect(selected(store, 'dashboard')).toBe(PAGE_SIZE);
    });

    it('does not report a load failure for the replaced result', async () => {
      const { result, loadMoreItems } = makeResult(120);
      let failLoading = () => {};
      loadMoreItems.mockImplementationOnce(
        () =>
          new Promise<void>((_, reject) => {
            failLoading = () => reject(new Error('boom'));
          })
      );
      const { user, update } = setup(result);
      await user.click(screen.getByRole('button', { name: 'Select all 120 items matching this search' }));

      update(searchStateFor(makeResult(300).result));
      failLoading();

      await waitFor(() =>
        expect(screen.getByRole('button', { name: 'Select all 300 items matching this search' })).toBeEnabled()
      );
      expect(mockNotifyError).not.toHaveBeenCalled();
    });

    it('does not select rows after unmounting', async () => {
      const { result, finishLoading, store, unmount } = await startLoad();

      unmount();
      finishLoading();

      await waitFor(() => expect(result.view.length).toBe(120));
      expect(selected(store, 'dashboard')).toBe(PAGE_SIZE);
    });
  });
});
