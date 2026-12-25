import { http, HttpResponse } from 'msw';
import { sendWindowFocus } from 'test/helpers/sendWindowFocus';
import { serveAppKindGroups, testWithAppKind } from 'test/helpers/testWithAppKind';
import { NOTEBOOK_KIND, testWithNotebooks } from 'test/helpers/testWithNotebooks';
import { testWithStarsUser } from 'test/helpers/testWithStarsUser';
import { act, getWrapper, renderHook, waitFor } from 'test/test-utils';

import { type DashboardHit } from '@grafana/api-clients/rtkq/dashboard/v0alpha1';
import { setBackendSrv } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import {
  getCustomSearchHandler,
  getKindSearchHandler,
  kindSearchRoute,
  type MockAppKindObject,
  searchRoute,
} from '@grafana/test-utils/handlers';
import server, { setupMockServer } from '@grafana/test-utils/server';
import {
  MOCK_APP_KIND,
  setMockStarred,
  setMockStarredDashboards,
  setMockStarredFolders,
  setTestFlags,
} from '@grafana/test-utils/unstable';
import { addKinds } from 'app/core/kinds/coreKinds';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';

import { useStarredSearch } from './hooks';
import { starsSrv } from './service';

const { group: GROUP, kind: KIND, resource: RESOURCE } = MOCK_APP_KIND;
const DASHBOARD: DashboardHit = { resource: 'dashboards', name: 'dash-1', title: 'Bravo dashboard', field: {} };
const FOLDER: DashboardHit = { resource: 'folders', name: 'folder-1', title: 'Delta folder', field: {} };
const NOTEBOOK = { group: NOTEBOOK_KIND.group, kind: NOTEBOOK_KIND.kind, name: 'nb-1' };

/** One starred object of each search, with a way to serve it under a title. */
const STARRED_OBJECTS = [
  {
    desc: 'a dashboard',
    ref: { group: 'dashboard.grafana.app', kind: 'Dashboard', name: DASHBOARD.name },
    serve: (title: string) => server.use(getCustomSearchHandler([{ ...DASHBOARD, title }])),
  },
  {
    desc: 'an app object',
    ref: { group: GROUP, kind: KIND, name: 't1' },
    serve: (title: string) => server.use(getKindSearchHandler(MOCK_APP_KIND, [{ name: 't1', title }])),
  },
];

setBackendSrv(backendSrv);
setupMockServer();
testWithStarsUser();
testWithAppKind();
testWithNotebooks();

/** The starred search, and the names of its rows. */
function renderStarredSearch() {
  const { result } = renderHook(() => useStarredSearch(), { wrapper: getWrapper({}) });
  return { result, rowNames: () => result.current.rows?.map((row) => row.name) };
}

/** Serves the test app kind, holding its search open until `answer` is called; it then finds these objects. */
function holdThingSearch(things: MockAppKindObject[]) {
  let answer = () => {};
  const held = new Promise<void>((resolve) => {
    answer = resolve;
  });
  const asked = jest.fn(async () => {
    await held;
    return HttpResponse.json({
      metadata: { totalHits: things.length, totalHitsRelation: 'eq' },
      items: things.map(({ name, title }) => ({
        resource: { group: GROUP, resource: RESOURCE, kind: KIND, name },
        fields: { title },
      })),
    });
  });
  server.use(http.post(kindSearchRoute(MOCK_APP_KIND), asked));
  return { asked, answer };
}

describe('useStarredSearch', () => {
  beforeEach(() => {
    setMockStarredDashboards([]);
    setMockStarredFolders([]);
    server.use(getCustomSearchHandler([DASHBOARD, FOLDER]));
  });

  it('asks nothing of the API of an app kind while the stars hold none of its objects', async () => {
    setMockStarredDashboards([DASHBOARD.name]);
    const search = jest.fn(() => new HttpResponse(null, { status: 404 }));
    server.use(http.post(kindSearchRoute(MOCK_APP_KIND), search));

    const starred = renderStarredSearch();

    await waitFor(() => {
      expect(starred.rowNames()).toEqual(['Bravo dashboard']);
    });
    expect(search).not.toHaveBeenCalled();
  });

  it('lists the starred objects of an app kind with the dashboards and folders, in title order', async () => {
    setMockStarredDashboards([DASHBOARD.name]);
    setMockStarredFolders([FOLDER.name]);
    setMockStarred(GROUP, KIND, ['t1', 't2']);
    server.use(
      getKindSearchHandler(MOCK_APP_KIND, [
        { name: 't1', title: 'Echo thing' },
        { name: 't2', title: 'Charlie thing' },
      ])
    );

    const starred = renderStarredSearch();

    await waitFor(() => {
      expect(starred.rowNames()).toEqual(['Bravo dashboard', 'Charlie thing', 'Delta folder', 'Echo thing']);
    });
    expect(starred.result.current.loading).toBe(false);
    expect(starred.result.current.error).toBe(false);
  });

  it.each([
    { desc: 'notebooks are off', become: () => setTestFlags({ [FlagKeys.DashboardNotebooks]: false }) },
    {
      desc: 'the user may not read notebooks',
      become: () => {
        contextSrv.user.permissions = {};
      },
    },
  ])('leaves out a starred notebook, without searching for it, while $desc', async ({ become }) => {
    become();
    setMockStarredDashboards([DASHBOARD.name]);
    setMockStarred(NOTEBOOK.group, NOTEBOOK.kind, [NOTEBOOK.name]);
    const asked = jest.fn(() => new HttpResponse(null, { status: 403 }));
    server.use(http.post(kindSearchRoute(NOTEBOOK_KIND), asked));

    const starred = renderStarredSearch();

    await waitFor(() => {
      expect(starred.rowNames()).toEqual(['Bravo dashboard']);
    });
    // The server refuses such a search, so it is not made
    expect(asked).not.toHaveBeenCalled();
  });

  it('leaves out the stars of a kind that is not in the kind registry', async () => {
    const other = { group: 'others.ext.grafana.app', version: 'v1', kind: 'Other', resource: 'others' };
    setMockStarredDashboards([DASHBOARD.name]);
    setMockStarred(other.group, other.kind, ['o1']);
    serveAppKindGroups(MOCK_APP_KIND, other);
    const search = jest.fn(() => new HttpResponse(null, { status: 404 }));
    server.use(http.post(kindSearchRoute(other), search));

    const starred = renderStarredSearch();

    await waitFor(() => {
      expect(starred.rowNames()).toEqual(['Bravo dashboard']);
    });
    // Nothing says where the page of such an object is, so its kind is not even searched
    expect(search).not.toHaveBeenCalled();
  });

  it('leaves out the stars of an app kind that has no page', async () => {
    const note = { group: 'notes.ext.grafana.app', version: 'v1', kind: 'Note', resource: 'notes' };
    addKinds([
      {
        group: note.group,
        kind: note.kind,
        resource: note.resource,
        folderScoped: false,
        getLabel: () => 'Note',
        getPluralLabel: () => 'Notes',
        icon: 'tag-alt',
      },
    ]);
    setMockStarredDashboards([DASHBOARD.name]);
    setMockStarred(note.group, note.kind, ['n1']);
    serveAppKindGroups(MOCK_APP_KIND, note);
    const search = jest.fn(() => new HttpResponse(null, { status: 404 }));
    server.use(http.post(kindSearchRoute(note), search));

    const starred = renderStarredSearch();

    await waitFor(() => {
      expect(starred.rowNames()).toEqual(['Bravo dashboard']);
    });
    // A row has nowhere to link to, so the kind is not even searched
    expect(search).not.toHaveBeenCalled();
  });

  it('shows the stars of an app kind its plugin adds after the first search', async () => {
    const late = { group: 'late.ext.grafana.app', version: 'v1', kind: 'Late', resource: 'lates' };
    setMockStarred(late.group, late.kind, ['l1']);
    serveAppKindGroups(MOCK_APP_KIND, late);
    server.use(getKindSearchHandler(late, [{ name: 'l1', title: 'Late object' }]));
    const starred = renderStarredSearch();
    await waitFor(() => {
      expect(starred.result.current.loading).toBe(false);
    });
    expect(starred.rowNames()).toEqual([]);

    // A plugin adds its kinds when its module loads, which may be after a view first rendered
    act(() => {
      addKinds([
        {
          group: late.group,
          kind: late.kind,
          resource: late.resource,
          folderScoped: false,
          getLabel: () => 'Late',
          getPluralLabel: () => 'Lates',
          icon: 'cube',
          getRoute: (name) => `/a/late-app/lates/${name}`,
        },
      ]);
    });

    await waitFor(() => {
      expect(starred.rowNames()).toEqual(['Late object']);
    });
  });

  it('lists the dashboards, no longer loading, while the search of an app kind is still out', async () => {
    setMockStarredDashboards([DASHBOARD.name]);
    setMockStarred(GROUP, KIND, ['t1']);
    const thingSearch = holdThingSearch([{ name: 't1', title: 'Alpha thing' }]);

    const starred = renderStarredSearch();

    await waitFor(() => {
      expect(starred.rowNames()).toEqual(['Bravo dashboard']);
    });
    // There are rows to show, so the API of a plugin does not hold the list up
    expect(starred.result.current.loading).toBe(false);

    thingSearch.answer();
    await waitFor(() => {
      expect(starred.rowNames()).toEqual(['Alpha thing', 'Bravo dashboard']);
    });
  });

  it('stays loading until the search of an app kind answers, when its objects are the only stars', async () => {
    setMockStarred(GROUP, KIND, ['t1']);
    const thingSearch = holdThingSearch([{ name: 't1', title: 'Alpha thing' }]);

    const starred = renderStarredSearch();

    await waitFor(() => {
      expect(thingSearch.asked).toHaveBeenCalledTimes(1);
    });
    // Not an empty list yet: the only starred objects are still on their way
    expect(starred.result.current.loading).toBe(true);

    thingSearch.answer();
    await waitFor(() => {
      expect(starred.rowNames()).toEqual(['Alpha thing']);
    });
    expect(starred.result.current.loading).toBe(false);
  });

  it('lists a folder starred while the search of an app kind is still out', async () => {
    setMockStarred(GROUP, KIND, ['t1']);
    const thingSearch = holdThingSearch([{ name: 't1', title: 'Alpha thing' }]);
    const starred = renderStarredSearch();
    await waitFor(() => {
      expect(thingSearch.asked).toHaveBeenCalledTimes(1);
    });

    await act(async () => {
      await starsSrv.star({ group: 'folder.grafana.app', kind: 'Folder', name: FOLDER.name });
    });

    // The API of a plugin that has yet to answer does not hold up a star made meanwhile
    await waitFor(() => {
      expect(starred.rowNames()).toEqual(['Delta folder']);
    });

    thingSearch.answer();
    await waitFor(() => {
      expect(starred.rowNames()).toEqual(['Alpha thing', 'Delta folder']);
    });
  });

  it('lists the app objects, with the error, when the search of dashboards and folders fails', async () => {
    setMockStarredDashboards([DASHBOARD.name]);
    setMockStarred(GROUP, KIND, ['t1']);
    server.use(getKindSearchHandler(MOCK_APP_KIND, [{ name: 't1', title: 'Alpha thing' }]));
    server.use(http.get(searchRoute, () => HttpResponse.json({}, { status: 500 })));

    const starred = renderStarredSearch();

    // The rows that loaded show, and the error tells a view that they are not all of them
    await waitFor(() => {
      expect(starred.result.current.error).toBe(true);
    });
    await waitFor(() => {
      expect(starred.rowNames()).toEqual(['Alpha thing']);
    });
    expect(starred.result.current.loading).toBe(false);
  });

  it('searches the app kinds again on refetch', async () => {
    setMockStarred(GROUP, KIND, ['t1']);
    server.use(getKindSearchHandler(MOCK_APP_KIND, [{ name: 't1', title: 'Old title' }]));
    const starred = renderStarredSearch();
    await waitFor(() => {
      expect(starred.rowNames()).toEqual(['Old title']);
    });

    server.use(getKindSearchHandler(MOCK_APP_KIND, [{ name: 't1', title: 'New title' }]));
    act(() => {
      starred.result.current.refetch();
    });

    await waitFor(() => {
      expect(starred.rowNames()).toEqual(['New title']);
    });
  });

  it('does not bring back an unstarred app object while a newly starred one is searched for', async () => {
    setMockStarred(GROUP, KIND, ['t1']);
    server.use(getKindSearchHandler(MOCK_APP_KIND, [{ name: 't1', title: 'First thing' }]));
    const starred = renderStarredSearch();
    await waitFor(() => {
      expect(starred.rowNames()).toEqual(['First thing']);
    });

    await act(async () => {
      await starsSrv.unstar({ group: GROUP, kind: KIND, name: 't1' });
    });
    await waitFor(() => {
      expect(starred.rowNames()).toEqual([]);
    });

    const thingSearch = holdThingSearch([{ name: 't2', title: 'Second thing' }]);
    await act(async () => {
      await starsSrv.star({ group: GROUP, kind: KIND, name: 't2' });
    });
    await waitFor(() => {
      expect(thingSearch.asked).toHaveBeenCalledTimes(1);
    });

    // The rows of the star set before this one hold no app object either
    expect(starred.rowNames()).toEqual([]);

    thingSearch.answer();
    await waitFor(() => {
      expect(starred.rowNames()).toEqual(['Second thing']);
    });
  });

  it.each(STARRED_OBJECTS)(
    'searches again for $desc that is starred again, as it may have changed meanwhile',
    async ({ ref, serve }) => {
      setMockStarred(ref.group, ref.kind, [ref.name]);
      serve('Old title');
      const starred = renderStarredSearch();
      await waitFor(() => {
        expect(starred.rowNames()).toEqual(['Old title']);
      });

      await act(async () => {
        await starsSrv.unstar(ref);
      });
      await waitFor(() => {
        expect(starred.rowNames()).toEqual([]);
      });

      // Renamed while no star set held it, so no starred row called for a new search
      serve('New title');
      await act(async () => {
        await starsSrv.star(ref);
      });

      await waitFor(() => {
        expect(starred.rowNames()).toEqual(['New title']);
      });
    }
  );

  it.each(STARRED_OBJECTS)(
    'searches again for $desc when the window regains focus, as it may have changed elsewhere',
    async ({ ref, serve }) => {
      setMockStarred(ref.group, ref.kind, [ref.name]);
      serve('Old title');
      const starred = renderStarredSearch();
      await waitFor(() => {
        expect(starred.rowNames()).toEqual(['Old title']);
      });

      // Renamed in another tab or by someone else, which nothing reports to this window
      serve('New title');
      act(() => sendWindowFocus());

      await waitFor(() => {
        expect(starred.rowNames()).toEqual(['New title']);
      });
    }
  );

  it('lists a star set changed elsewhere once the window regains focus', async () => {
    setMockStarredDashboards([DASHBOARD.name]);
    const starred = renderStarredSearch();
    await waitFor(() => {
      expect(starred.rowNames()).toEqual(['Bravo dashboard']);
    });

    // Unstarred and starred in another tab, which nothing reports to this window
    setMockStarredDashboards([]);
    setMockStarredFolders([FOLDER.name]);
    act(() => sendWindowFocus());

    await waitFor(() => {
      expect(starred.rowNames()).toEqual(['Delta folder']);
    });
  });
});
