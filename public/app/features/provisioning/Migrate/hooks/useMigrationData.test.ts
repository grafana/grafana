import { HttpResponse, http } from 'msw';
import { act, getWrapper, renderHook, waitFor } from 'test/test-utils';

import { type DashboardHit } from '@grafana/api-clients/rtkq/dashboard/v0alpha1';
import { OrgRole } from '@grafana/data';
import { config } from '@grafana/runtime';
import { setAPIDiscoveryForTesting } from '@grafana/runtime/internal';
import { getCustomSearchHandler, searchRoute } from '@grafana/test-utils/handlers';
import server from '@grafana/test-utils/server';
import { type SupportedResource } from 'app/api/clients/provisioning/v0alpha1';
import { CORE_KINDS } from 'app/core/kinds/coreKinds';
import { AnnoKeyFolder, AnnoKeyManagerKind, ManagerKind } from 'app/features/apiserver/types';

import { setupProvisioningMswServer } from '../../mocks/server';
import { getMigratableKinds, listKind } from '../../utils/resourceKinds';

import { useMigrationData } from './useMigrationData';

setupProvisioningMswServer();

const PLAYLISTS_ROUTE = '/apis/playlist.grafana.app/v1/namespaces/:namespace/playlists';
const LIBRARY_PANELS_ROUTE = '/apis/dashboard.grafana.app/v0alpha1/namespaces/:namespace/librarypanels';

// Kinds are derived from the registry. With no availableResources only the
// always-on base (dashboards) is migratable; declaring the playlist kind brings
// it in too.
const dashboardKinds = getMigratableKinds(undefined);
const playlistAvailable: SupportedResource[] = [
  { group: 'dashboard.grafana.app', kind: 'Dashboard' },
  { group: 'playlist.grafana.app', kind: 'Playlist' },
];
const dashboardAndPlaylistKinds = getMigratableKinds(playlistAvailable);

// Render with the app providers; the searcher and the playlist apiserver list
// are both driven through MSW.
let wrapper: ReturnType<typeof getWrapper>;
beforeEach(() => {
  wrapper = getWrapper({});
});

function folder(name: string, parent = ''): DashboardHit {
  return { resource: 'folders', name, title: name, folder: parent, field: {} };
}

function dashboard(name: string, parent = '', managedBy?: ManagerKind): DashboardHit {
  return {
    resource: 'dashboards',
    name,
    title: name,
    folder: parent,
    field: {},
    ...(managedBy ? { managedBy: { kind: managedBy } } : {}),
  };
}

function mockSearch(hits: DashboardHit[]) {
  server.use(getCustomSearchHandler(hits));
}

interface PlaylistItem {
  metadata: { name: string; annotations?: Record<string, string> };
  spec: { title: string; interval: string; items: [] };
}
function playlist(name: string, title: string, managedBy?: ManagerKind): PlaylistItem {
  return {
    metadata: { name, ...(managedBy ? { annotations: { [AnnoKeyManagerKind]: managedBy } } : {}) },
    spec: { title, interval: '5m', items: [] },
  };
}
function mockPlaylists(items: PlaylistItem[]) {
  server.use(http.get(PLAYLISTS_ROUTE, () => HttpResponse.json({ items, metadata: {} })));
}

describe('useMigrationData (folder-scoped kinds)', () => {
  it('nests unmanaged dashboards under the folder directly containing them (not recursively)', async () => {
    mockSearch([folder('parent'), folder('child', 'parent'), dashboard('d1', 'parent'), dashboard('d2', 'child')]);

    const { result } = renderHook(() => useMigrationData(dashboardKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    const parent = result.current.data.find((f) => f.uid === 'parent');
    expect(parent?.directResources.map((d) => d.uid)).toEqual(['d1']);
    expect(result.current.data.find((f) => f.uid === 'child')?.directResources.map((d) => d.uid)).toEqual(['d2']);
  });

  it('returns every folder, including those with nothing to migrate, with their parents', async () => {
    // "empty" holds no dashboards, so it has no row. A folder with only unsupported resources looks
    // the same, and the unsupported-resource roll-up still has to see it.
    mockSearch([folder('parent'), folder('empty', 'parent'), dashboard('d1', 'parent')]);

    const { result } = renderHook(() => useMigrationData(dashboardKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.data.map((f) => f.uid)).toEqual(['parent']);
    expect(result.current.allFolders).toEqual(
      expect.arrayContaining([
        { uid: 'parent', title: 'parent', parentUid: undefined },
        { uid: 'empty', title: 'empty', parentUid: 'parent' },
      ])
    );
    expect(result.current.allFolders).toHaveLength(2);
  });

  it('records the ancestor path for nested folders and leaves root/general rows pathless', async () => {
    mockSearch([
      folder('grandparent'),
      folder('parent', 'grandparent'),
      folder('child', 'parent'),
      dashboard('d1', 'child'),
      dashboard('r1', ''),
    ]);

    const { result } = renderHook(() => useMigrationData(dashboardKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    // The deeply-nested folder carries its ancestors, outermost first, excluding itself.
    expect(result.current.data.find((f) => f.uid === 'child')?.path).toEqual(['grandparent', 'parent']);
    // Root resources roll into the pathless General row.
    expect(result.current.data.find((f) => f.uid === 'general')?.path).toEqual([]);
  });

  it('stops the ancestor walk when a parent folder is not in the listed folders', async () => {
    // `orphan` points at a parent (`ghost`) that the search never returned, so
    // the walk can't resolve it. The path ends up empty rather than throwing.
    mockSearch([folder('orphan', 'ghost'), dashboard('d1', 'orphan')]);

    const { result } = renderHook(() => useMigrationData(dashboardKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.data.find((f) => f.uid === 'orphan')?.path).toEqual([]);
  });

  it('falls back to the folder uid and an empty path when the containing folder is not listed', async () => {
    // The dashboard names a parent folder that search never returned as a folder
    // row. The row still renders, keyed by the parent uid it references, with the
    // uid used as the title (no folder title to resolve) and no ancestor path.
    mockSearch([dashboard('d1', 'unlisted')]);

    const { result } = renderHook(() => useMigrationData(dashboardKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.data).toHaveLength(1);
    const [row] = result.current.data;
    // Unresolved folder: the title falls back to the uid and the path is empty.
    expect(row.title).toBe(row.uid);
    expect(row.path).toEqual([]);
    expect(row.directResources.map((d) => d.uid)).toEqual(['d1']);
  });

  it('does not loop forever on a cyclic parent reference', async () => {
    // A malformed hierarchy where `a` and `b` are each other's parent. The seen
    // guard stops the walk after one hop instead of spinning indefinitely.
    mockSearch([folder('a', 'b'), folder('b', 'a'), dashboard('d1', 'a')]);

    const { result } = renderHook(() => useMigrationData(dashboardKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.data.find((f) => f.uid === 'a')?.path).toEqual(['b']);
  });

  it('returns resource-less ancestors as containers, outside the selectable rows', async () => {
    // Only `frank` holds dashboards. `users` above it is returned as a container
    // so the tree can nest it, but it must not become a selectable row.
    mockSearch([folder('users'), folder('frank', 'users'), dashboard('d1', 'frank')]);

    const { result } = renderHook(() => useMigrationData(dashboardKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.data.map((f) => f.uid)).toEqual(['frank']);
    expect(result.current.data[0].parentUid).toBe('users');
    expect(result.current.containers).toEqual([
      expect.objectContaining({ uid: 'users', parentUid: undefined, resourceCount: 0, directResources: [] }),
    ]);
  });

  it('does not duplicate an ancestor that is already a row', async () => {
    mockSearch([folder('parent'), folder('child', 'parent'), dashboard('d1', 'parent'), dashboard('d2', 'child')]);

    const { result } = renderHook(() => useMigrationData(dashboardKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.containers).toEqual([]);
  });

  it('terminates when building containers over a cyclic parent reference', async () => {
    mockSearch([folder('a', 'b'), folder('b', 'a'), dashboard('d1', 'a')]);

    const { result } = renderHook(() => useMigrationData(dashboardKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.containers.map((f) => f.uid)).toEqual(['b']);
  });

  it('rolls root-level dashboards into a synthetic General row and excludes managed ones', async () => {
    mockSearch([
      folder('a'),
      dashboard('r1', 'general'),
      dashboard('r2', ''),
      dashboard('a1', 'a'),
      dashboard('m1', 'a', ManagerKind.Repo),
    ]);

    const { result } = renderHook(() => useMigrationData(dashboardKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.data.find((f) => f.uid === 'general')?.resourceCount).toBe(2);
    // Folder `a` keeps only the unmanaged a1 (m1 is dropped).
    expect(result.current.data.find((f) => f.uid === 'a')?.directResources.map((d) => d.uid)).toEqual(['a1']);
  });

  it('excludes app-generated (SLO app) dashboards and folders from the selectable set', async () => {
    mockSearch([
      folder('a'),
      folder('grafana_slo_app-slofolder'),
      dashboard('a1', 'a'),
      dashboard('grafana_slo_app-slodash', 'a'), // app-generated dashboard in a normal folder
      dashboard('grafana_slo_app-slodash2', 'grafana_slo_app-slofolder'), // app-generated dash in the SLO folder
    ]);

    const { result } = renderHook(() => useMigrationData(dashboardKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    // The SLO folder never surfaces as a selectable row.
    expect(result.current.data.find((f) => f.uid === 'grafana_slo_app-slofolder')).toBeUndefined();
    // Folder `a` keeps only the unmanaged, non-app-generated dashboard.
    expect(result.current.data.find((f) => f.uid === 'a')?.directResources.map((d) => d.uid)).toEqual(['a1']);
    // No app-generated resource appears in any row.
    const allUids = result.current.data.flatMap((f) => f.directResources.map((d) => d.uid));
    expect(allUids.some((uid) => uid.startsWith('grafana_slo_app-'))).toBe(false);
  });

  it('sets isError when the search request fails', async () => {
    server.use(http.get(searchRoute, () => HttpResponse.json({ message: 'boom' }, { status: 500 })));

    const { result } = renderHook(() => useMigrationData(dashboardKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.isError).toBe(true);
    expect(result.current.data).toEqual([]);
  });

  it('reloads the data when refetch is called', async () => {
    mockSearch([folder('a'), dashboard('d1', 'a')]);

    const { result } = renderHook(() => useMigrationData(dashboardKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(result.current.data).toHaveLength(1);

    mockSearch([folder('a'), dashboard('d1', 'a'), folder('b'), dashboard('d2', 'b')]);
    act(() => result.current.refetch());

    await waitFor(() => expect(result.current.data).toHaveLength(2));
  });

  it('pages through results that span more than one page', async () => {
    // 201 dashboards forces a second page (PAGE_SIZE is 200), exercising the
    // totalRows-driven batched fetch.
    mockSearch([folder('f'), ...Array.from({ length: 201 }, (_, index) => dashboard(`d${index}`, 'f'))]);

    const { result } = renderHook(() => useMigrationData(dashboardKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.data.find((f) => f.uid === 'f')?.resourceCount).toBe(201);
  });

  it('fails loudly instead of truncating when results exceed the page cap', async () => {
    // Report far more rows than the searcher can page through; it should error
    // rather than return a silently truncated list.
    server.use(
      http.get(searchRoute, () =>
        HttpResponse.json({ totalHits: 999999, hits: [{ resource: 'folders', name: 'f', title: 'f', folder: '' }] })
      )
    );

    const { result } = renderHook(() => useMigrationData(dashboardKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.isError).toBe(true);
  });
});

describe('useMigrationData (non-folder kinds)', () => {
  // Discovery asks the server only when there is a user session.
  const originalUser = config.bootData.user;
  beforeEach(() => {
    config.bootData.user = { ...originalUser, isSignedIn: true, orgRole: OrgRole.Viewer };
  });
  afterEach(() => {
    config.bootData.user = originalUser;
  });

  it('groups unmanaged playlists under a synthetic Playlists folder', async () => {
    mockSearch([]);
    mockPlaylists([
      playlist('p1', 'Morning rotation'),
      playlist('p2', 'Ops wall'),
      playlist('p3', 'Git managed', ManagerKind.Repo),
    ]);

    const { result } = renderHook(() => useMigrationData(dashboardAndPlaylistKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    // No dashboards in the search response, so only the synthetic playlists row.
    expect(result.current.data).toHaveLength(1);
    const row = result.current.data[0];
    expect(row.title).toBe('Playlists');
    // p3 is already managed, so only p1 and p2 are migration candidates.
    expect(row.directResources.map((r) => r.uid)).toEqual(['p1', 'p2']);
    expect(row.directResources.every((r) => r.kind.kind === 'Playlist')).toBe(true);
  });

  // A data source is listed through the group its plugin serves, and the row has to keep that
  // group: the collection the registry entry names is not a group a job can address.
  it('keeps the serving group on each member of a collection kind', async () => {
    mockSearch([]);
    const groups = ['prometheus', 'loki'].map((plugin) => `${plugin}.datasource.grafana.app`);
    setAPIDiscoveryForTesting(groups.map((group) => ({ group, versions: ['v0alpha1'], preferredVersion: 'v0alpha1' })));
    server.use(
      http.get('/apis', () =>
        HttpResponse.json({
          items: groups.map((name) => ({
            metadata: { name },
            versions: [
              {
                version: 'v0alpha1',
                resources: [{ resource: 'datasources', responseKind: {}, scope: 'Namespaced', verbs: ['list'] }],
              },
            ],
          })),
        })
      ),
      http.get('/apis/:group/v0alpha1/namespaces/:namespace/datasources', ({ params }) =>
        HttpResponse.json({
          items: [{ metadata: { name: `${String(params.group).split('.')[0]}-uid` }, spec: {} }],
        })
      )
    );

    const available: SupportedResource[] = [{ group: 'datasource.grafana.app', kind: 'DataSource' }];
    const { result } = renderHook(() => useMigrationData(getMigratableKinds(available), available), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    const [row] = result.current.data;
    expect(row.title).toBe('Data sources');
    expect(row.directResources).toEqual([
      expect.objectContaining({ uid: 'prometheus-uid', group: 'prometheus.datasource.grafana.app' }),
      expect.objectContaining({ uid: 'loki-uid', group: 'loki.datasource.grafana.app' }),
    ]);
  });

  it('skips the folder listing entirely when no kind is folder-scoped', async () => {
    // Playlists are the only kind here and aren't folder-scoped, so the hook
    // never lists folders. A search failure must not matter — nothing depends
    // on it — and the synthetic playlist row still renders.
    server.use(http.get(searchRoute, () => HttpResponse.json({ message: 'boom' }, { status: 500 })));
    mockPlaylists([playlist('p1', 'Morning rotation')]);

    const { result } = renderHook(() => useMigrationData([CORE_KINDS.playlist]), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.isError).toBe(false);
    expect(result.current.data.map((f) => f.title)).toEqual(['Playlists']);
    expect(result.current.data[0].directResources.map((r) => r.uid)).toEqual(['p1']);
  });

  it('falls back to the name when a playlist has no title, and drops entries without a name', async () => {
    mockSearch([]);
    // p1 has no title (falls back to its name); the bare entry has no
    // metadata/spec at all (dropped).
    server.use(
      http.get(PLAYLISTS_ROUTE, () =>
        HttpResponse.json({ items: [{ metadata: { name: 'p1' }, spec: { title: '' } }, {}], metadata: {} })
      )
    );

    const { result } = renderHook(() => useMigrationData(dashboardAndPlaylistKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    const row = result.current.data[0];
    expect(row.directResources.map((r) => ({ uid: r.uid, title: r.title }))).toEqual([{ uid: 'p1', title: 'p1' }]);
  });

  it('lists library panels through their apiserver, tolerating an empty response', async () => {
    // Library panels are gated out of the migrate flow by default, but the kind
    // still lists through its apiserver collection. A response
    // without an items array yields an empty list rather than throwing.
    server.use(http.get(LIBRARY_PANELS_ROUTE, () => HttpResponse.json({ metadata: {} })));

    // Library panels list via getBackendSrv and ignore dispatch.
    const result = await listKind(CORE_KINDS.librarypanel, { dispatch: jest.fn() });
    expect(result).toEqual([]);
  });

  it('nests library panels under the folder they are in', async () => {
    mockSearch([folder('a')]);
    server.use(
      http.get(LIBRARY_PANELS_ROUTE, () =>
        HttpResponse.json({
          items: [
            { metadata: { name: 'lp1', annotations: { [AnnoKeyFolder]: 'a' } }, spec: { title: 'In a' } },
            { metadata: { name: 'lp2' }, spec: { title: 'At the root' } },
          ],
          metadata: {},
        })
      )
    );
    const kinds = getMigratableKinds([{ group: 'dashboard.grafana.app', kind: 'LibraryPanel' }]);

    const { result } = renderHook(() => useMigrationData(kinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.data.find((f) => f.uid === 'a')?.directResources.map((r) => r.uid)).toEqual(['lp1']);
    expect(result.current.data.find((f) => f.uid === 'general')?.directResources.map((r) => r.uid)).toEqual(['lp2']);
  });

  it('enumerates folder-scoped and non-folder kinds together', async () => {
    mockSearch([folder('a'), dashboard('d1', 'a')]);
    mockPlaylists([playlist('p1', 'Morning rotation')]);

    const { result } = renderHook(() => useMigrationData(dashboardAndPlaylistKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.data.find((f) => f.uid === 'a')?.directResources.map((d) => d.uid)).toEqual(['d1']);
    expect(result.current.data.find((f) => f.title === 'Playlists')?.directResources.map((r) => r.uid)).toEqual(['p1']);
  });

  it('still renders the kinds that loaded when another kind fails to list', async () => {
    // Dashboards load fine; the playlist apiserver list errors. The table must
    // still show the dashboard rather than blanking the whole list.
    mockSearch([folder('a'), dashboard('d1', 'a')]);
    server.use(http.get(PLAYLISTS_ROUTE, () => HttpResponse.json({ message: 'boom' }, { status: 500 })));

    const { result } = renderHook(() => useMigrationData(dashboardAndPlaylistKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.isError).toBe(false);
    expect(result.current.data.find((f) => f.uid === 'a')?.directResources.map((d) => d.uid)).toEqual(['d1']);
    // The kind that failed is reported so callers can flag an incomplete list.
    expect(result.current.failedKinds.map((k) => k.kind)).toEqual(['Playlist']);
  });

  it('reports an error when every kind fails even if the folder labels load', async () => {
    // Folders (labels only) load, but the dashboard search fails. A folder-only
    // success must not be treated as a successful enumeration.
    server.use(
      http.get(searchRoute, ({ request }) => {
        const types = new URL(request.url).searchParams.getAll('type');
        if (types.includes('dashboard')) {
          return HttpResponse.json({ message: 'boom' }, { status: 500 });
        }
        return HttpResponse.json({ totalHits: 1, hits: [{ resource: 'folders', name: 'a', title: 'a', folder: '' }] });
      })
    );

    const { result } = renderHook(() => useMigrationData(dashboardKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.isError).toBe(true);
    expect(result.current.data).toEqual([]);
  });

  it('reports an error when the folder list fails even if the dashboards load', async () => {
    // Without the folders the rows have no parents and show UIDs as titles.
    server.use(
      http.get(searchRoute, ({ request }) => {
        const types = new URL(request.url).searchParams.getAll('type');
        if (types.includes('folder')) {
          return HttpResponse.json({ message: 'boom' }, { status: 500 });
        }
        return HttpResponse.json({ totalHits: 1, hits: [dashboard('d1', 'a')] });
      })
    );

    const { result } = renderHook(() => useMigrationData(dashboardKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.isError).toBe(true);
    expect(result.current.data).toEqual([]);
  });

  it('reports an error only when nothing could be enumerated at all', async () => {
    server.use(http.get(searchRoute, () => HttpResponse.json({ message: 'boom' }, { status: 500 })));
    server.use(http.get(PLAYLISTS_ROUTE, () => HttpResponse.json({ message: 'boom' }, { status: 500 })));

    const { result } = renderHook(() => useMigrationData(dashboardAndPlaylistKinds), { wrapper });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.isError).toBe(true);
    expect(result.current.data).toEqual([]);
  });
});
