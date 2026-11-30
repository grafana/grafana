import { render, screen, waitFor } from 'test/test-utils';

import { type QueryResponse } from 'app/features/search/service/types';
import { configureStore } from 'app/store/configureStore';

import { MAX_SELECT_ALL_ITEMS } from '../constants';
import { type BrowseDashboardsPermissions } from '../types';

import { SelectAllMatchingBanner } from './SelectAllMatchingBanner';

const permissions: BrowseDashboardsPermissions = {
  canDeleteFolders: true,
  canEditDashboards: true,
  canEditFolders: true,
  canDeleteDashboards: true,
};

const PAGE_SIZE = 50;

function makeResult(totalRows: number, initiallyLoaded = PAGE_SIZE) {
  const uids: string[] = [];
  const addUpTo = (count: number) => {
    while (uids.length < Math.min(count, totalRows)) {
      uids.push(`dash-${uids.length}`);
    }
  };
  addUpTo(initiallyLoaded);

  const loadMoreItems = jest.fn(async (stopIndex: number) => {
    addUpTo(Math.ceil((stopIndex + 1) / PAGE_SIZE) * PAGE_SIZE);
  });

  const result = {
    totalRows,
    loadMoreItems,
    isItemLoaded: (index: number) => index < uids.length,
    view: {
      get length() {
        return uids.length;
      },
      get: (index: number) => ({ kind: 'dashboard', uid: uids[index] }),
    },
  };

  return { result: result as unknown as QueryResponse, loadMoreItems, uids };
}

function setup(result: QueryResponse, selectedCount = PAGE_SIZE) {
  const dashboard: Record<string, boolean> = {};
  for (let i = 0; i < selectedCount; i++) {
    dashboard[`dash-${i}`] = true;
  }

  const store = configureStore({
    browseDashboards: {
      rootItems: undefined,
      childrenByParentUID: {},
      openFolders: {},
      selectedItems: { $all: false, folder: {}, dashboard, panel: {} },
    },
  });

  return { ...render(<SelectAllMatchingBanner result={result} permissions={permissions} />, { store }), store };
}

describe('SelectAllMatchingBanner', () => {
  it('shows only the selected count when every result is already loaded', () => {
    const { result } = makeResult(PAGE_SIZE);
    setup(result);

    expect(screen.getByText('50 items selected')).toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });

  it('shows only the selected count when a loaded row is not selected', () => {
    const { result } = makeResult(120);
    setup(result, PAGE_SIZE - 1);

    expect(screen.getByText('49 items selected')).toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });

  it('loads and selects every match when under the cap', async () => {
    const { result, loadMoreItems } = makeResult(120);
    const { user, store } = setup(result);

    expect(screen.getByText('50 items selected')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Select all 120 items matching this search' }));

    expect(loadMoreItems).toHaveBeenCalledWith(119);
    expect(await screen.findByText('120 items selected')).toBeInTheDocument();
    expect(Object.values(store.getState().browseDashboards.selectedItems.dashboard).filter(Boolean)).toHaveLength(120);
  });

  it('selects no more than the cap when there are more matches', async () => {
    const { result, loadMoreItems } = makeResult(MAX_SELECT_ALL_ITEMS + 80);
    const { user, store } = setup(result);

    await user.click(
      screen.getByRole('button', {
        name: `Select the first ${MAX_SELECT_ALL_ITEMS} of ${MAX_SELECT_ALL_ITEMS + 80} items`,
      })
    );

    expect(loadMoreItems).toHaveBeenCalledWith(MAX_SELECT_ALL_ITEMS - 1);
    expect(await screen.findByText(/^Only the first 500 of 580 items are selected/)).toBeInTheDocument();
    expect(Object.values(store.getState().browseDashboards.selectedItems.dashboard).filter(Boolean)).toHaveLength(
      MAX_SELECT_ALL_ITEMS
    );
  });

  it('does not offer to select again once the capped selection is already in place', () => {
    const { result } = makeResult(MAX_SELECT_ALL_ITEMS + 1, MAX_SELECT_ALL_ITEMS);
    setup(result, MAX_SELECT_ALL_ITEMS);

    expect(screen.getByText('500 items selected')).toBeInTheDocument();
    expect(screen.getByText('Only the first 500 of 501 items are selected.')).toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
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

    const selectedCount = (store: ReturnType<typeof configureStore>) =>
      Object.values(store.getState().browseDashboards.selectedItems.dashboard).filter(Boolean).length;

    it('does not select rows from the replaced result, and re-enables the button', async () => {
      const { result, finishLoading, store, rerender } = await startLoad();

      rerender(<SelectAllMatchingBanner result={makeResult(300).result} permissions={permissions} />);
      finishLoading();

      await waitFor(() => expect(result.view.length).toBe(120));
      expect(selectedCount(store)).toBe(PAGE_SIZE);
      expect(screen.getByRole('button', { name: 'Select all 300 items matching this search' })).toBeEnabled();
    });

    it('does not select rows when a new search started but its result has not arrived', async () => {
      const { result, finishLoading, store, rerender } = await startLoad();

      rerender(<SelectAllMatchingBanner result={result} permissions={permissions} searchLoading />);
      finishLoading();

      await waitFor(() => expect(result.view.length).toBe(120));
      expect(selectedCount(store)).toBe(PAGE_SIZE);
    });
  });

  it('does not offer to select more when the cap is already loaded and selected', () => {
    const { result } = makeResult(1000, 600);
    setup(result, 600);

    expect(screen.getByText('600 items selected')).toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
    expect(screen.queryByText(/Only the first/)).not.toBeInTheDocument();
  });
});
