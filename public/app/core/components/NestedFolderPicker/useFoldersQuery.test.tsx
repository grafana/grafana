import { http, HttpResponse } from 'msw';
import { act, getWrapper, renderHook, waitFor } from 'test/test-utils';

import { setBackendSrv } from '@grafana/runtime';
import { getCustomSearchHandler, searchRoute } from '@grafana/test-utils/handlers';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { getFolderFixtures } from '@grafana/test-utils/unstable';
import { backendSrv } from 'app/core/services/backend_srv';
import { ManagerKind } from 'app/features/apiserver/types';
import { type DashboardsTreeItem } from 'app/features/browse-dashboards/types';
import { configureStore } from 'app/store/configureStore';

import { useFoldersQuery, type UseFoldersQueryProps } from './useFoldersQuery';
import { getCustomRootFolderItem, getRootFolderItem } from './utils';

const [, { folderA, folderB, folderC, folderD, folderA_folderA, folderA_folderB, folderA_folderC }] =
  getFolderFixtures();

setBackendSrv(backendSrv);
setupMockServer();

// The search API sorts siblings by title and the hook keeps its order, so expectations follow the order the mock
// server returns the fixtures in.
function uids(items: DashboardsTreeItem[]) {
  return items.map((treeItem) => treeItem.item.uid);
}

function folderUids(items: DashboardsTreeItem[]) {
  return items.flatMap(({ item }) => (item.kind === 'folder' ? [item.uid] : []));
}

function placeholdersUnder(items: DashboardsTreeItem[], parent: string) {
  return items.filter(({ item, parentUID }) => item.kind === 'ui' && parentUID === parent);
}

/** Sibling folders under `parent`, with titles that a sort on the client would put in another order */
function folderHits(count: number, parent: string) {
  return Array.from({ length: count }, (_, index) => ({
    name: `folder-${index}`,
    title: `Folder ${index}`,
    folder: parent,
    resource: 'folders',
  }));
}

/** Query params of every search request made from now on, in request order */
function recordSearchRequests() {
  const requests: Array<Record<string, string>> = [];
  server.use(
    // Returns no response, which hands the request on to the handler that answers it
    http.get(searchRoute, ({ request }) => {
      requests.push(Object.fromEntries(new URL(request.url).searchParams));
    })
  );
  return requests;
}

/** Hooks that get the same store share what they have loaded */
function renderFoldersQuery(props: Partial<UseFoldersQueryProps> = {}, store = configureStore()) {
  return renderHook(
    (current: Partial<UseFoldersQueryProps>) => useFoldersQuery({ isBrowsing: true, openFolders: {}, ...current }),
    { initialProps: props, wrapper: getWrapper({ store }) }
  );
}

describe('useFoldersQuery', () => {
  it('loads the top-level folders under the root and the virtual "Shared with me" folder', async () => {
    const { result } = renderFoldersQuery();

    expect(result.current.items[0]).toEqual(getRootFolderItem());
    expect(result.current.isLoading).toBe(false);

    act(() => result.current.requestNextPage(undefined));
    expect(result.current.isLoading).toBe(true);
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    const [root, sharedWithMe, ...folders] = result.current.items;
    expect(root).toEqual(getRootFolderItem());
    expect(sharedWithMe).toMatchObject({
      level: 1,
      disabled: true,
      item: { kind: 'folder', uid: 'sharedwithme', title: 'Shared with me', parentUID: undefined },
    });
    expect(uids(folders)).toEqual(uids([folderA, folderB, folderC, folderD]));
    expect(folders).toEqual(
      folders.map(() => expect.objectContaining({ level: 1, item: expect.objectContaining({ parentUID: undefined }) }))
    );
  });

  it('only lists folders the user can edit when permission is "edit"', async () => {
    const { result } = renderFoldersQuery({ permission: 'edit' });

    act(() => result.current.requestNextPage(undefined));
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    const [, , ...folders] = result.current.items;
    expect(uids(folders)).toEqual(uids([folderA, folderC, folderD]));
  });

  it('nests loaded children under their open parent and tracks parents that turn out empty', async () => {
    const { result } = renderFoldersQuery({ openFolders: { [folderA.item.uid]: true, [folderB.item.uid]: true } });

    act(() => result.current.requestNextPage(undefined));
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    // Children are only fetched on request, so an open folder lists the placeholders that ask for them until then
    expect(placeholdersUnder(result.current.items, folderA.item.uid)).toHaveLength(50);
    expect(uids(result.current.items)).not.toContain(folderA_folderA.item.uid);
    expect(result.current.emptyFolders.size).toBe(0);

    act(() => {
      result.current.requestNextPage(folderA.item.uid);
      result.current.requestNextPage(folderB.item.uid);
    });
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    const items = result.current.items;
    const indexOfA = uids(items).indexOf(folderA.item.uid);
    const childrenOfA = items.slice(indexOfA + 1, indexOfA + 4);
    expect(uids(childrenOfA)).toEqual(uids([folderA_folderA, folderA_folderB, folderA_folderC]));
    expect(childrenOfA).toEqual(
      childrenOfA.map(() =>
        expect.objectContaining({ level: 2, item: expect.objectContaining({ parentUID: folderA.item.uid }) })
      )
    );
    expect(result.current.emptyFolders).toEqual(new Set([folderB.item.uid]));
    expect(childrenOfA.map((child) => child.parentManager)).toEqual(childrenOfA.map(() => items[indexOfA].item));
    expect(items[indexOfA].parentManager).toBeUndefined();
  });

  it('treats the "general" parent sentinel as the root', async () => {
    server.use(
      getCustomSearchHandler([{ name: 'repo-root', title: 'Repo root', folder: 'general', resource: 'folders' }])
    );
    const { result } = renderFoldersQuery();

    act(() => result.current.requestNextPage(undefined));
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    const repositoryRoot = result.current.items.find((treeItem) => treeItem.item.uid === 'repo-root');
    expect(repositoryRoot).toMatchObject({ level: 1, item: { parentUID: undefined } });
  });

  it('browses from rootFolderUID with the given root item and without the virtual folder', async () => {
    const rootFolderItem = getCustomRootFolderItem({
      title: 'Test Repo',
      managedBy: ManagerKind.Repo,
      uid: folderA.item.uid,
    });
    const { result } = renderFoldersQuery({ rootFolderUID: folderA.item.uid, rootFolderItem });

    expect(result.current.items[0]).toEqual(rootFolderItem);

    act(() => result.current.requestNextPage(folderA.item.uid));
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    const [root, ...children] = result.current.items;
    expect(root).toEqual(rootFolderItem);
    expect(uids(children)).toEqual(uids([folderA_folderA, folderA_folderB, folderA_folderC]));
    expect(children.map((child) => child.parentManager)).toEqual(children.map(() => rootFolderItem.item));
  });

  it('does not list the root among the empty folders when it has no subfolders', async () => {
    server.use(getCustomSearchHandler([]));
    const rootFolderItem = getCustomRootFolderItem({
      title: 'Empty repo',
      managedBy: ManagerKind.Repo,
      uid: 'empty-repo',
    });
    const { result } = renderFoldersQuery({ rootFolderUID: 'empty-repo', rootFolderItem });

    act(() => result.current.requestNextPage('empty-repo'));
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    // Everything under the root has loaded, which leaves no placeholders
    expect(result.current.items).toEqual([rootFolderItem]);
    expect(result.current.emptyFolders).toEqual(new Set());
  });

  it('sends permission create without asking for the path to creatable folders by default', async () => {
    let searchParams: URLSearchParams | undefined;
    server.use(
      http.get(searchRoute, ({ request }) => {
        searchParams = new URL(request.url).searchParams;
        return HttpResponse.json({
          totalHits: 1,
          hits: [{ resource: 'folders', name: 'a', title: 'A', field: { canCreate: false } }],
        });
      })
    );
    const { result } = renderFoldersQuery({ permission: 'create' });

    act(() => result.current.requestNextPage(undefined));
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(searchParams?.get('permission')).toBe('create');
    expect(searchParams?.has('include')).toBe(false);
    expect(result.current.items.find((treeItem) => treeItem.item.uid === 'a')).toMatchObject({ readOnly: false });
  });

  it('asks for the path to creatable folders and marks the ones the user cannot create in as read only', async () => {
    let searchParams: URLSearchParams | undefined;
    server.use(
      http.get(searchRoute, ({ request }) => {
        searchParams = new URL(request.url).searchParams;
        return HttpResponse.json({
          totalHits: 3,
          hits: [
            { resource: 'folders', name: 'creatable', title: 'Creatable', field: { canCreate: true } },
            { resource: 'folders', name: 'on-the-way', title: 'On the way', field: { canCreate: false } },
            { resource: 'folders', name: 'unmarked', title: 'Unmarked' },
          ],
        });
      })
    );
    const { result } = renderFoldersQuery({ permission: 'create', includePathToCreatable: true });

    act(() => result.current.requestNextPage(undefined));
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(searchParams?.get('permission')).toBe('create');
    expect(searchParams?.get('include')).toBe('pathToCreatable');
    const byUid = (uid: string) => result.current.items.find((treeItem) => treeItem.item.uid === uid);
    expect(byUid('on-the-way')).toMatchObject({ readOnly: true, disabled: true });
    expect(byUid('creatable')).toMatchObject({ readOnly: false, disabled: false });
    expect(byUid('unmarked')).toMatchObject({ readOnly: false, disabled: false });
  });

  it('surfaces a failed search as an error', async () => {
    server.use(http.get(searchRoute, () => HttpResponse.json({ message: 'search unavailable' }, { status: 500 })));
    const { result } = renderFoldersQuery();

    act(() => result.current.requestNextPage(undefined));
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.error).toEqual(new Error('search unavailable'));
  });

  it('reloads the tree under the new permission when it changes', async () => {
    const requests = recordSearchRequests();
    const { result, rerender } = renderFoldersQuery({ permission: 'view' });

    act(() => result.current.requestNextPage(undefined));
    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(uids(result.current.items)).toContain(folderB.item.uid);

    // The loaded tree belongs to the old permission, so it is dropped and the placeholders ask for it again
    rerender({ permission: 'edit' });
    await waitFor(() => expect(placeholdersUnder(result.current.items, 'general')).toHaveLength(50));

    act(() => result.current.requestNextPage(undefined));
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    const [, , ...folders] = result.current.items;
    expect(uids(folders)).toEqual(uids([folderA, folderC, folderD]));
    expect(requests.map((request) => request.permission)).toEqual(['view', 'edit']);
  });

  describe('pagination', () => {
    // A custom root has no virtual "Shared with me" folder, so the folders after the root item are the loaded ones
    function renderPagedRoot() {
      const { result } = renderFoldersQuery({ rootFolderUID: 'general', permission: 'edit' });
      return {
        result,
        loadPage: () => act(() => result.current.requestNextPage('general')),
        loadedUids: () => folderUids(result.current.items).slice(1),
        placeholders: () => placeholdersUnder(result.current.items, 'general'),
      };
    }

    it('loads the folders past the first page in server order, one page per request', async () => {
      const hits = folderHits(103, 'general');
      server.use(getCustomSearchHandler(hits));
      const requests = recordSearchRequests();
      const { loadPage, loadedUids, placeholders } = renderPagedRoot();

      loadPage();
      await waitFor(() => expect(loadedUids()).toEqual(hits.slice(0, 50).map((hit) => hit.name)));
      // The placeholders after the loaded folders ask for the next page when they come into view
      expect(placeholders()).toHaveLength(50);

      loadPage();
      await waitFor(() => expect(loadedUids()).toHaveLength(100));

      loadPage();
      await waitFor(() => expect(loadedUids()).toEqual(hits.map((hit) => hit.name)));
      expect(placeholders()).toHaveLength(0);
      expect(requests).toEqual(
        ['0', '50', '100'].map((offset) => ({
          folder: 'general',
          permission: 'edit',
          type: 'folder',
          sort: 'title',
          limit: '50',
          offset,
        }))
      );
    });

    it('keeps paging after a short page while the server reports more folders', async () => {
      // Post-rank authorization can return fewer folders than asked for, and report a total that counts folders the
      // user cannot see
      const hits = folderHits(70, 'general');
      server.use(
        http.get(searchRoute, ({ request }) => {
          const offset = Number(new URL(request.url).searchParams.get('offset'));
          return HttpResponse.json({ hits: hits.slice(offset, offset + 30), totalHits: 200 });
        })
      );
      const requests = recordSearchRequests();
      const { loadPage, loadedUids, placeholders } = renderPagedRoot();

      loadPage();
      await waitFor(() => expect(loadedUids()).toHaveLength(30));
      loadPage();
      await waitFor(() => expect(loadedUids()).toHaveLength(60));
      loadPage();
      await waitFor(() => expect(loadedUids()).toHaveLength(70));
      expect(placeholders()).toHaveLength(50);

      // The total is an overcount, so only an empty page ends paging
      loadPage();
      await waitFor(() => expect(placeholders()).toHaveLength(0));
      expect(loadedUids()).toEqual(hits.map((hit) => hit.name));
      expect(requests.map((request) => request.offset)).toEqual(['0', '30', '60', '70']);
    });

    it('keeps the loaded folders when a page fails, and leaves no placeholders to ask for it again', async () => {
      const hits = folderHits(60, 'general');
      server.use(
        http.get(searchRoute, ({ request }) =>
          new URL(request.url).searchParams.get('offset') === '0'
            ? HttpResponse.json({ hits: hits.slice(0, 50), totalHits: hits.length })
            : HttpResponse.json({ message: 'Search unavailable' }, { status: 500 })
        )
      );
      const { result, loadPage, loadedUids, placeholders } = renderPagedRoot();

      loadPage();
      await waitFor(() => expect(loadedUids()).toHaveLength(50));
      loadPage();
      await waitFor(() => expect(result.current.error).toEqual(new Error('Search unavailable')));

      expect(loadedUids()).toEqual(hits.slice(0, 50).map((hit) => hit.name));
      // Placeholders would ask for the failed page again and again, for as long as the search is down
      expect(placeholders()).toHaveLength(0);
    });

    it('shows the pages another picker has loaded without asking for the page after them', async () => {
      server.use(getCustomSearchHandler(folderHits(120, 'general')));
      const store = configureStore();
      const first = renderFoldersQuery({}, store);
      act(() => first.result.current.requestNextPage(undefined));
      await waitFor(() => expect(folderUids(first.result.current.items)).toContain('folder-49'));

      // A list asks more than once before its rows show what the cache holds
      const second = renderFoldersQuery({}, store);
      act(() => {
        second.result.current.requestNextPage(undefined);
        second.result.current.requestNextPage(undefined);
      });

      expect(folderUids(second.result.current.items)).toContain('folder-49');
      expect(second.result.current.isLoading).toBe(false);
    });
  });
});
