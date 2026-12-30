import { act, renderHook } from '@testing-library/react';
import { getWrapper } from 'test/test-utils';

import { DataFrameView } from '@grafana/data';
import { config } from '@grafana/runtime';
import { provisioningAPIv0alpha1 } from 'app/api/clients/provisioning/v0alpha1';
import { ManagerKind } from 'app/features/apiserver/types';
import { fullyLoadedViewItemCollection } from 'app/features/browse-dashboards/fixtures/state.fixtures';
import { type BrowseDashboardsState, type DashboardTreeSelection } from 'app/features/browse-dashboards/types';
import { type DashboardQueryResult, type QueryResponse } from 'app/features/search/service/types';
import { type SearchHit, toDashboardResults } from 'app/features/search/service/unified';
import { useSearchStateManager } from 'app/features/search/state/SearchStateManager';
import { configureStore } from 'app/store/configureStore';

import { setupProvisioningMswServer } from '../mocks/server';

import { useSelectionProvisioningStatus } from './useSelectionProvisioningStatus';

// No handler answers a request for a single folder or dashboard, so a status that passes here was
// read from data that is already loaded.
setupProvisioningMswServer();

type Kind = 'folder' | 'dashboard';
type Selection = Omit<DashboardTreeSelection, 'panel' | '$all'>;

const REPO = { kind: ManagerKind.Repo, id: 'my-repo' };
const OTHER_REPO = { kind: ManagerKind.Repo, id: 'other-repo' };
const PROVISIONED = { hasProvisioned: true, hasNonProvisioned: false };
const NOT_PROVISIONED = { hasProvisioned: false, hasNonProvisioned: true };

const hit = (kind: Kind, uid: string, managedBy?: SearchHit['managedBy']): SearchHit => ({
  resource: `${kind}s`,
  name: uid,
  title: uid,
  folder: 'general',
  tags: [],
  field: {},
  url: '',
  managedBy,
});

const HITS = [
  // An unmanaged hit comes first
  hit('folder', 'f-plain'),
  hit('folder', 'f-repo', REPO),
  hit('dashboard', 'd-plain'),
  hit('dashboard', 'd-repo', REPO),
  // A dashboard can share its folder's UID
  hit('folder', 'shared', REPO),
  hit('dashboard', 'shared'),
  // A second repository manages this one
  hit('dashboard', 'd-other', OTHER_REPO),
];

/** A loaded search result that holds `hits`, built the way the searcher builds it. */
function loadedRows(hits: SearchHit[] = HITS): QueryResponse {
  return {
    view: new DataFrameView<DashboardQueryResult>(toDashboardResults({ totalHits: hits.length, hits }, '')),
    totalRows: hits.length,
    loadMoreItems: () => Promise.resolve(),
    isItemLoaded: () => true,
  };
}

/**
 * The browse tree, which holds none of `HITS` but `d-plain`. The repository `my-repo` manages the
 * folder `tree-repo` and `d-plain`. Three dashboards sit in that folder: `tree-dash` names no
 * manager, `tree-other` names another repository, and `tree-unnamed` is managed without naming one.
 */
const TREE: BrowseDashboardsState = {
  rootItems: fullyLoadedViewItemCollection([
    { kind: 'folder', uid: 'tree-repo', title: 'tree-repo', managedBy: ManagerKind.Repo, managerId: 'my-repo' },
    { kind: 'dashboard', uid: 'tree-plain', title: 'tree-plain' },
    { kind: 'dashboard', uid: 'd-plain', title: 'd-plain', managedBy: ManagerKind.Repo, managerId: 'my-repo' },
  ]),
  childrenByParentUID: {
    'tree-repo': fullyLoadedViewItemCollection([
      { kind: 'dashboard', uid: 'tree-dash', title: 'tree-dash', parentUID: 'tree-repo' },
      {
        kind: 'dashboard',
        uid: 'tree-other',
        title: 'tree-other',
        parentUID: 'tree-repo',
        managedBy: ManagerKind.Repo,
        managerId: 'other-repo',
      },
      {
        kind: 'dashboard',
        uid: 'tree-unnamed',
        title: 'tree-unnamed',
        parentUID: 'tree-repo',
        managedBy: ManagerKind.Repo,
      },
    ]),
  },
  openFolders: {},
  selectedItems: { $all: false, folder: {}, dashboard: {}, panel: {} },
};

const select = ({ folder = [], dashboard = [] }: Partial<Record<Kind, string[]>>): Selection => ({
  folder: Object.fromEntries(folder.map((uid) => [uid, true])),
  dashboard: Object.fromEntries(dashboard.map((uid) => [uid, true])),
});

describe('useSelectionProvisioningStatus', () => {
  const originalProvisioningEnabled = config.provisioningEnabled;
  let store: ReturnType<typeof configureStore>;
  let searchStateManager: ReturnType<typeof useSearchStateManager>[1];

  beforeEach(async () => {
    config.provisioningEnabled = true;

    [, searchStateManager] = renderHook(() => useSearchStateManager()).result.current;
    act(() => searchStateManager.setState({ query: 'dash', result: loadedRows() }));

    store = configureStore({ browseDashboards: TREE });
    // Loaded up front, so that their arrival does not re-render the hook after a test has ended
    await store.dispatch(provisioningAPIv0alpha1.endpoints.getFrontendSettings.initiate());
  });

  afterEach(() => {
    config.provisioningEnabled = originalProvisioningEnabled;
  });

  /** Renders the hook over a search that has loaded `HITS`, with `TREE` as the browse tree. */
  const renderStatus = (selection: Selection) =>
    renderHook((selectedItems: Selection) => useSelectionProvisioningStatus(selectedItems, false), {
      initialProps: selection,
      wrapper: getWrapper({ store }),
    });

  it.each([
    {
      name: 'repository-managed search rows as provisioned',
      selection: select({ folder: ['f-repo'], dashboard: ['d-repo'] }),
      expected: PROVISIONED,
    },
    {
      name: 'unmanaged search rows as not provisioned',
      selection: select({ folder: ['f-plain'] }),
      expected: NOT_PROVISIONED,
    },
    {
      name: 'a dashboard by its own row when a managed folder shares its UID',
      selection: select({ dashboard: ['shared'] }),
      expected: NOT_PROVISIONED,
    },
    {
      name: 'a dashboard by its row on screen, whatever the browse tree says about it',
      selection: select({ dashboard: ['d-plain'] }),
      expected: NOT_PROVISIONED,
    },
  ])('reports $name', ({ selection, expected }) => {
    const { result } = renderStatus(selection);

    expect(result.current).toMatchObject(expected);
  });

  it.each([
    { name: 'a managed folder', selection: select({ folder: ['tree-repo'] }), expected: PROVISIONED },
    { name: 'a dashboard in a managed folder', selection: select({ dashboard: ['tree-dash'] }), expected: PROVISIONED },
    { name: 'an unmanaged dashboard', selection: select({ dashboard: ['tree-plain'] }), expected: NOT_PROVISIONED },
  ])('reads $name from the browse tree when no search row holds it', ({ selection, expected }) => {
    const { result } = renderStatus(selection);

    expect(result.current).toMatchObject(expected);
  });

  it('counts an item that neither the search rows nor the browse tree know as not provisioned', () => {
    const { result } = renderStatus(select({ dashboard: ['unknown'] }));

    expect(result.current).toMatchObject(NOT_PROVISIONED);
  });

  it('keeps what a search row said about a selected item once a new search no longer holds it', () => {
    const { result, rerender } = renderStatus(select({ dashboard: ['d-repo'] }));
    expect(result.current).toMatchObject(PROVISIONED);

    act(() => searchStateManager.setState({ result: loadedRows([hit('folder', 'f-plain')]) }));
    rerender(select({ folder: ['f-plain'], dashboard: ['d-repo'] }));

    expect(result.current).toMatchObject({ hasProvisioned: true, hasNonProvisioned: true });
  });

  it('keeps what the search said about a selected item once the search is cleared', () => {
    const { result } = renderStatus(select({ dashboard: ['d-repo'] }));
    expect(result.current).toMatchObject(PROVISIONED);

    act(() => searchStateManager.setState({ query: '' }));

    expect(result.current).toMatchObject(PROVISIONED);
  });

  it('does not let a row answer for an item that was not selected when the row was on screen', () => {
    const { result, rerender } = renderStatus(select({ folder: ['f-plain'] }));
    expect(result.current).toMatchObject(NOT_PROVISIONED);

    // `d-repo` was on screen as repository-managed, but nobody had selected it
    act(() => searchStateManager.setState({ result: loadedRows([hit('folder', 'f-plain')]) }));
    rerender(select({ dashboard: ['d-repo'] }));

    expect(result.current).toMatchObject(NOT_PROVISIONED);
  });

  it('prefers the browse tree to what a search row said earlier', () => {
    const { result } = renderStatus(select({ dashboard: ['d-plain'] }));
    expect(result.current).toMatchObject(NOT_PROVISIONED);

    act(() => searchStateManager.setState({ result: loadedRows([hit('folder', 'f-plain')]) }));

    expect(result.current).toMatchObject(PROVISIONED);
  });

  describe('the repository that manages every selected item', () => {
    it.each([
      {
        name: 'search results that the browse tree does not hold',
        selection: select({ folder: ['f-repo'], dashboard: ['d-repo'] }),
      },
      {
        name: 'a browse tree item next to a search result',
        selection: select({ folder: ['tree-repo'], dashboard: ['d-repo'] }),
      },
      {
        name: 'a dashboard that names no manager, in a folder that does',
        selection: select({ dashboard: ['tree-dash'] }),
      },
      {
        name: 'a managed dashboard that names no repository, in a folder that does',
        selection: select({ dashboard: ['tree-unnamed'] }),
      },
    ])('names it for $name', ({ selection }) => {
      const { result } = renderStatus(selection);

      expect(result.current.getRepositoryName()).toBe('my-repo');
    });

    it('names the repository that a dashboard names itself, whatever its folder names', () => {
      const { result } = renderStatus(select({ dashboard: ['tree-other'] }));

      expect(result.current.getRepositoryName()).toBe('other-repo');
    });

    it.each([
      { name: 'items of two repositories', selection: select({ dashboard: ['d-repo', 'd-other'] }) },
      {
        name: 'a browse tree item next to a search result of another repository',
        selection: select({ folder: ['tree-repo'], dashboard: ['d-other'] }),
      },
      {
        name: 'an item that no repository manages',
        selection: select({ folder: ['f-plain'], dashboard: ['d-repo'] }),
      },
      {
        name: 'an item that neither the search rows nor the browse tree know',
        selection: select({ dashboard: ['d-repo', 'unknown'] }),
      },
      {
        name: 'a dashboard that names another repository than its folder, next to one that names none',
        selection: select({ dashboard: ['tree-other', 'tree-dash'] }),
      },
    ])('names none for $name', ({ selection }) => {
      const { result } = renderStatus(selection);

      expect(result.current.getRepositoryName()).toBeUndefined();
    });

    it('still names it once a new search no longer holds the selected item', () => {
      const { result, rerender } = renderStatus(select({ dashboard: ['d-repo'] }));

      // The user searches again and selects another result
      act(() => searchStateManager.setState({ result: loadedRows([hit('folder', 'f-repo', REPO)]) }));
      rerender(select({ folder: ['f-repo'], dashboard: ['d-repo'] }));

      expect(result.current.getRepositoryName()).toBe('my-repo');
    });

    it('prefers the browse tree to the repository that a search row named earlier', () => {
      // The row names another repository than the browse tree does for the same dashboard
      act(() => searchStateManager.setState({ result: loadedRows([hit('dashboard', 'd-plain', OTHER_REPO)]) }));
      const { result } = renderStatus(select({ dashboard: ['d-plain'] }));
      expect(result.current.getRepositoryName()).toBe('other-repo');

      act(() => searchStateManager.setState({ query: '' }));

      expect(result.current.getRepositoryName()).toBe('my-repo');
    });

    it('names none for an item that was not selected when its row was on screen', () => {
      const { result, rerender } = renderStatus(select({ folder: ['f-plain'] }));

      act(() => searchStateManager.setState({ result: loadedRows([hit('folder', 'f-plain')]) }));
      rerender(select({ dashboard: ['d-repo'] }));

      expect(result.current.getRepositoryName()).toBeUndefined();
    });

    it('reads no row while no search is active', () => {
      // The rows of the last search stay in the search state
      act(() => searchStateManager.setState({ query: '' }));
      const { result } = renderStatus(select({ dashboard: ['d-repo'] }));

      expect(result.current.getRepositoryName()).toBeUndefined();
    });
  });
});
