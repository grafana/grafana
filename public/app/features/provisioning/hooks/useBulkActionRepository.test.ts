import { act, renderHook, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { getWrapper } from 'test/test-utils';

import { DataFrameView } from '@grafana/data';
import { config } from '@grafana/runtime';
import { PROVISIONING_API_BASE as BASE } from '@grafana/test-utils/handlers';
import server from '@grafana/test-utils/server';
import { type RepositoryView, provisioningAPIv0alpha1 } from 'app/api/clients/provisioning/v0alpha1';
import { AnnoKeyManagerIdentity, AnnoKeyManagerKind, ManagerKind } from 'app/features/apiserver/types';
import { fullyLoadedViewItemCollection } from 'app/features/browse-dashboards/fixtures/state.fixtures';
import { type BrowseDashboardsState } from 'app/features/browse-dashboards/types';
import { type DashboardQueryResult, type QueryResponse } from 'app/features/search/service/types';
import { type SearchHit, toDashboardResults } from 'app/features/search/service/unified';
import { useSearchStateManager } from 'app/features/search/state/SearchStateManager';
import { type DashboardViewItem } from 'app/features/search/types';
import { configureStore } from 'app/store/configureStore';

import { setupProvisioningMswServer } from '../mocks/server';

import { useBulkActionRepository } from './useBulkActionRepository';

setupProvisioningMswServer();

const repository = (name: string): RepositoryView => ({
  name,
  title: name,
  type: 'github',
  target: 'folder',
  workflows: ['branch', 'write'],
});

const dashboard = (uid: string, repositoryName: string): SearchHit => ({
  resource: 'dashboards',
  name: uid,
  title: uid,
  folder: 'general',
  tags: [],
  field: {},
  url: '',
  managedBy: { kind: ManagerKind.Repo, id: repositoryName },
});

const HITS = [dashboard('a-1', 'repo-a'), dashboard('a-2', 'repo-a'), dashboard('b-1', 'repo-b')];

/** A search result holding `hits`, built the way the searcher builds it. */
function searchResult(hits: SearchHit[]): QueryResponse {
  return {
    view: new DataFrameView<DashboardQueryResult>(toDashboardResults({ totalHits: hits.length, hits }, '')),
    totalRows: hits.length,
    loadMoreItems: () => Promise.resolve(),
    isItemLoaded: () => true,
  };
}

/** A browse tree that holds one root folder, with `children` loaded under it. */
const browseTree = (rootFolder: DashboardViewItem, children: DashboardViewItem[]): BrowseDashboardsState => ({
  rootItems: fullyLoadedViewItemCollection([rootFolder]),
  childrenByParentUID: { [rootFolder.uid]: fullyLoadedViewItemCollection(children) },
  openFolders: {},
  selectedItems: { $all: false, folder: {}, dashboard: {}, panel: {} },
});

/** The root folder of the `repo-a` folder repository, with the dashboard `in-tree` loaded under it. */
const REPO_A_TREE = browseTree(
  { kind: 'folder', uid: 'repo-a', title: 'repo-a', managedBy: ManagerKind.Repo, managerId: 'repo-a' },
  [
    {
      kind: 'dashboard',
      uid: 'in-tree',
      title: 'in-tree',
      parentUID: 'repo-a',
      managedBy: ManagerKind.Repo,
      managerId: 'repo-a',
    },
  ]
);

/** Answers the request for the folder `uid`, as a folder that `repositoryName` manages. */
const folderManagedBy = (uid: string, repositoryName: string) =>
  http.get(`/apis/folder.grafana.app/:version/namespaces/:namespace/folders/${uid}`, () =>
    HttpResponse.json({
      metadata: {
        name: uid,
        annotations: { [AnnoKeyManagerKind]: ManagerKind.Repo, [AnnoKeyManagerIdentity]: repositoryName },
      },
      spec: { title: uid },
    })
  );

describe('useBulkActionRepository', () => {
  const originalProvisioningEnabled = config.provisioningEnabled;
  let searchStateManager: ReturnType<typeof useSearchStateManager>[1];

  beforeEach(() => {
    config.provisioningEnabled = true;
    server.use(
      http.get(`${BASE}/settings`, () => HttpResponse.json({ items: [repository('repo-a'), repository('repo-b')] })),
      folderManagedBy('repo-a', 'repo-a')
    );

    [, searchStateManager] = renderHook(() => useSearchStateManager()).result.current;
    act(() => searchStateManager.setState({ query: 'dash', result: searchResult(HITS) }));
  });

  afterEach(() => {
    config.provisioningEnabled = originalProvisioningEnabled;
  });

  /**
   * Renders the hook for the selected dashboards, on the root page unless `folderUid` is given.
   * `browseDashboards` is what the browse tree holds: nothing unless given.
   */
  async function renderRepository(
    dashboards: string[],
    { folderUid, browseDashboards }: { folderUid?: string; browseDashboards?: BrowseDashboardsState } = {}
  ) {
    const store = configureStore(browseDashboards && { browseDashboards });
    // With the repositories loaded, a selection resolves in the first render
    await store.dispatch(provisioningAPIv0alpha1.endpoints.getFrontendSettings.initiate());

    const selectedItems = { folder: {}, dashboard: Object.fromEntries(dashboards.map((uid) => [uid, true])) };
    return renderHook(() => useBulkActionRepository(folderUid, selectedItems), { wrapper: getWrapper({ store }) });
  }

  it('finds the repository of selected search results, which are not in the browse tree', async () => {
    const { result } = await renderRepository(['a-1', 'a-2']);

    expect(result.current.repository?.name).toBe('repo-a');
  });

  it('finds the repository that an item of the browse tree shares with a search result', async () => {
    const { result } = await renderRepository(['in-tree', 'a-1'], { browseDashboards: REPO_A_TREE });

    expect(result.current.repository?.name).toBe('repo-a');
  });

  it('keeps the repository once the search re-runs without the selected results', async () => {
    const { result } = await renderRepository(['a-1', 'a-2']);

    act(() => searchStateManager.setState({ result: searchResult([]) }));

    expect(result.current.repository?.name).toBe('repo-a');
  });

  it.each([
    { name: 'results of two repositories', dashboards: ['a-1', 'b-1'], hits: HITS },
    { name: 'a result that the search rows do not hold', dashboards: ['a-1', 'gone'], hits: HITS },
    {
      name: 'a result that the search rows hold twice, next to one they do not hold',
      dashboards: ['a-1', 'gone'],
      hits: [dashboard('a-1', 'repo-a'), dashboard('a-1', 'repo-a')],
    },
    {
      name: 'an item of the browse tree next to a search result of another repository',
      dashboards: ['in-tree', 'b-1'],
      hits: HITS,
    },
  ])('finds no repository for $name', async ({ dashboards, hits }) => {
    act(() => searchStateManager.setState({ result: searchResult(hits) }));

    const { result } = await renderRepository(dashboards, { browseDashboards: REPO_A_TREE });

    expect(result.current.isMissingRepo).toBe(true);
  });

  it('reads the browse tree alone when no search is active', async () => {
    // Rows left from an earlier search, which name another repository for the same dashboard
    act(() => searchStateManager.setState({ query: '', result: searchResult([dashboard('in-tree', 'repo-b')]) }));

    const { result } = await renderRepository(['in-tree'], { browseDashboards: REPO_A_TREE });

    expect(result.current.repository?.name).toBe('repo-a');
  });

  it('finds the repository of an item that carries no manager id through its root provisioned folder', async () => {
    // A folderless repository: the UID of its root folder is not its name
    const tree = browseTree(
      { kind: 'folder', uid: 'top-folder', title: 'top-folder', managedBy: ManagerKind.Repo, managerId: 'repo-a' },
      [
        {
          kind: 'dashboard',
          uid: 'in-tree',
          title: 'in-tree',
          parentUID: 'top-folder',
          managedBy: ManagerKind.Repo,
          managerId: 'repo-a',
        },
        { kind: 'dashboard', uid: 'no-manager', title: 'no-manager', parentUID: 'top-folder' },
      ]
    );

    const { result } = await renderRepository(['in-tree', 'no-manager'], { browseDashboards: tree });

    expect(result.current.repository?.name).toBe('repo-a');
  });

  it('looks the repository up by the root provisioned folder when that folder carries no manager id either', async () => {
    const tree = browseTree({ kind: 'folder', uid: 'repo-a', title: 'repo-a', managedBy: ManagerKind.Repo }, [
      { kind: 'dashboard', uid: 'in-tree', title: 'in-tree', parentUID: 'repo-a' },
    ]);

    const { result } = await renderRepository(['in-tree'], { browseDashboards: tree });

    await waitFor(() => expect(result.current.repository?.name).toBe('repo-a'));
  });

  describe('on a folder page', () => {
    beforeEach(() => {
      server.use(folderManagedBy('in-view', 'repo-a'));
    });

    it.each([
      { name: 'selected items that name its repository', dashboards: ['a-1', 'a-2'] },
      { name: 'a selected item that names no repository', dashboards: ['a-1', 'names-none'] },
    ])('follows the folder in view for $name', async ({ dashboards }) => {
      const { result } = await renderRepository(dashboards, { folderUid: 'in-view' });

      await waitFor(() => expect(result.current.repository?.name).toBe('repo-a'));
    });

    it('finds no repository when a selected item names another one than the folder in view', async () => {
      const { result } = await renderRepository(['a-1', 'b-1'], { folderUid: 'in-view' });

      await waitFor(() => expect(result.current.isMissingRepo).toBe(true));
      expect(result.current.repository).toBeUndefined();
    });
  });
});
