import { http, HttpResponse } from 'msw';
import { serveAppKindGroups, testWithAppKind } from 'test/helpers/testWithAppKind';
import { NOTEBOOK_KIND, testWithNotebooks } from 'test/helpers/testWithNotebooks';
import { act, getWrapper, renderHook, waitFor } from 'test/test-utils';

import { type SearchQuery } from '@grafana/api-clients/rtkq/dashboard/v0alpha1';
import { AppEvents, OrgRole } from '@grafana/data';
import { config, invalidateAPIDiscovery, setBackendSrv } from '@grafana/runtime';
import { setAPIDiscoveryForTesting } from '@grafana/runtime/internal';
import { getAPIDiscoveryHandlers, getKindSearchHandler, kindSearchRoute } from '@grafana/test-utils/handlers';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { MOCK_APP_KIND } from '@grafana/test-utils/unstable';
import { appEvents } from 'app/core/app_events';
import { addKinds } from 'app/core/kinds/coreKinds';
import { backendSrv } from 'app/core/services/backend_srv';

import { useSearchStarredEndpointKindsQuery } from './kindSearch';

const { group: GROUP, kind: KIND, version: VERSION, resource: RESOURCE } = MOCK_APP_KIND;
const THING = 't1';
const OTHER_THING = 't2';
// A version the kind is no longer searched at, for a group that still prefers it
const RETIRED_VERSION = 'v0alpha0';

setBackendSrv(backendSrv);
setupMockServer();
testWithAppKind();

/** Searches for the starred objects of the test app kind that have these names. */
const searchStarred = (names: string[]) =>
  renderHook(() => useSearchStarredEndpointKindsQuery([{ kind: 'things.ext.grafana.app/Thing', names }]), {
    wrapper: getWrapper({}),
  });

/** Gives the test a user session, without which API discovery asks the server nothing. */
const withUserSession = () =>
  jest.replaceProperty(config.bootData, 'user', { ...config.bootData.user, orgRole: OrgRole.Viewer });

/** A hit, as the search of the kind answers with. */
const hit = (name: string, title: string) => ({
  resource: { group: GROUP, resource: RESOURCE, kind: KIND, name },
  fields: { title },
});

describe('useSearchStarredEndpointKindsQuery', () => {
  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('asks the search of the kind for the starred names alone', async () => {
    const queries: unknown[] = [];
    server.use(
      http.post(kindSearchRoute(MOCK_APP_KIND), async ({ request }) => {
        queries.push(await request.json());
        return HttpResponse.json({ metadata: { totalHits: 0, totalHitsRelation: 'eq' }, items: [] });
      })
    );

    const { result } = searchStarred([THING]);

    await waitFor(() => {
      expect(result.current.isSuccess).toBe(true);
    });
    // The server decodes strictly, so the whole body is the contract
    expect(queries).toEqual([
      {
        apiVersion: 'search.grafana.app/v0alpha1',
        kind: 'SearchQuery',
        where: { filter: { field: 'name', operator: 'In', values: [THING] } },
        fields: ['title', 'folder', 'description'],
        limit: 1,
      },
    ]);
  });

  it('answers with a row for the object, which links to the page of the object', async () => {
    server.use(
      getKindSearchHandler(MOCK_APP_KIND, [
        { name: THING, title: 'My Thing', folder: 'folder-a', description: 'About the thing' },
      ])
    );

    const { result } = searchStarred([THING]);

    await waitFor(() => {
      expect(result.current.data).toEqual([
        {
          kind: 'things.ext.grafana.app/Thing',
          uid: 't1',
          name: 'My Thing',
          url: '/a/test-things-app/things/t1',
          description: 'About the thing',
          location: 'folder-a',
        },
      ]);
    });
  });

  it('names a row after the object when it has no title', async () => {
    server.use(getKindSearchHandler(MOCK_APP_KIND, [{ name: THING, title: '' }]));

    const { result } = searchStarred([THING]);

    await waitFor(() => {
      expect(result.current.data?.map((row) => row.name)).toEqual(['t1']);
    });
  });

  it('hands the title of the object to the route, for a kind whose links carry it', async () => {
    const titled = { group: 'titled.ext.grafana.app', version: 'v1', kind: 'Titled', resource: 'titleds' };
    addKinds([
      {
        group: titled.group,
        kind: titled.kind,
        resource: titled.resource,
        folderScoped: false,
        getLabel: () => 'Titled object',
        getPluralLabel: () => 'Titled objects',
        icon: 'cube',
        getRoute: (name, title) => `/a/titled-app/${name}/${title}`,
      },
    ]);
    serveAppKindGroups(titled);
    server.use(getKindSearchHandler(titled, [{ name: 'x1', title: 'report' }]));

    const { result } = renderHook(
      () => useSearchStarredEndpointKindsQuery([{ kind: 'titled.ext.grafana.app/Titled', names: ['x1'] }]),
      { wrapper: getWrapper({}) }
    );

    await waitFor(() => {
      expect(result.current.data?.map((row) => row.url)).toEqual(['/a/titled-app/x1/report']);
    });
  });

  it('finds every object of a star set larger than one page of the search', async () => {
    const names = Array.from({ length: 501 }, (_, index) => `t${index}`);
    server.use(
      getKindSearchHandler(
        MOCK_APP_KIND,
        names.map((name) => ({ name, title: name }))
      )
    );

    const { result } = searchStarred(names);

    await waitFor(() => {
      expect(result.current.data).toHaveLength(501);
    });
    expect(new Set(result.current.data?.map((row) => row.uid))).toEqual(new Set(names));
  });

  it('asks again when a page stops short of the starred names', async () => {
    const tokens: Array<string | undefined> = [];
    server.use(
      http.post<{ namespace: string }, SearchQuery>(kindSearchRoute(MOCK_APP_KIND), async ({ request }) => {
        const query = await request.json();
        tokens.push(query.continue);
        // The server may cut a page short; it then hands out a token for the rest
        return HttpResponse.json(
          query.continue
            ? { metadata: { totalHits: 2, totalHitsRelation: 'lte' }, items: [hit(OTHER_THING, 'Second page')] }
            : {
                metadata: { totalHits: 2, totalHitsRelation: 'lte', continue: 'rest' },
                items: [hit(THING, 'First page')],
              }
        );
      })
    );

    const { result } = searchStarred([THING, OTHER_THING]);

    await waitFor(() => {
      expect(result.current.data?.map((row) => row.name)).toEqual(['First page', 'Second page']);
    });
    expect(tokens).toEqual([undefined, 'rest']);
  });

  it('asks once when a page holds every starred name, though it comes with a token', async () => {
    // The server hands out a token with a full page, as it cannot tell whether more would follow
    const asked = jest.fn(() =>
      HttpResponse.json({
        metadata: { totalHits: 2, totalHitsRelation: 'lte', continue: 'more' },
        items: [hit(THING, 'First'), hit(OTHER_THING, 'Second')],
      })
    );
    server.use(http.post(kindSearchRoute(MOCK_APP_KIND), asked));

    const { result } = searchStarred([THING, OTHER_THING]);

    await waitFor(() => {
      expect(result.current.data).toHaveLength(2);
    });
    expect(asked).toHaveBeenCalledTimes(1);
  });

  it('stops asking a search that hands out a token with every page', async () => {
    const asked = jest.fn(() =>
      HttpResponse.json({ metadata: { totalHits: 1, totalHitsRelation: 'lte', continue: 'more' }, items: [] })
    );
    server.use(http.post(kindSearchRoute(MOCK_APP_KIND), asked));

    const { result } = searchStarred([THING]);

    await waitFor(() => {
      expect(result.current.isSuccess).toBe(true);
    });
    // A page accounts for one name at least, so one starred name is one page at most
    expect(asked).toHaveBeenCalledTimes(1);
  });

  it('searches the kind at the version its API group prefers', async () => {
    setAPIDiscoveryForTesting([{ group: GROUP, versions: [RETIRED_VERSION, VERSION], preferredVersion: VERSION }]);
    const retired = jest.fn(() => new HttpResponse(null, { status: 404 }));
    server.use(
      http.post(kindSearchRoute({ ...MOCK_APP_KIND, version: RETIRED_VERSION }), retired),
      getKindSearchHandler(MOCK_APP_KIND, [{ name: THING, title: 'My Thing' }])
    );

    const { result } = searchStarred([THING]);

    await waitFor(() => {
      expect(result.current.data?.map((row) => row.name)).toEqual(['My Thing']);
    });
    expect(retired).not.toHaveBeenCalled();
  });

  it('finds the object on the next search, when API discovery first cannot answer', async () => {
    const asked = jest.fn(() =>
      HttpResponse.json({ metadata: { totalHits: 1, totalHitsRelation: 'eq' }, items: [hit(THING, 'My Thing')] })
    );
    withUserSession();
    invalidateAPIDiscovery();
    server.use(
      http.get('/apis', () => new HttpResponse(null, { status: 503 })),
      http.get(`/apis/${GROUP}/`, () => new HttpResponse(null, { status: 503 })),
      http.post(kindSearchRoute(MOCK_APP_KIND), asked)
    );

    const { result } = searchStarred([THING]);
    await waitFor(() => {
      expect(result.current.data).toEqual([]);
    });
    // There is no version to search at, so the kind's stars are not shown
    expect(asked).not.toHaveBeenCalled();

    // An unknown answer is not kept, so the next search asks API discovery again
    server.use(...getAPIDiscoveryHandlers({ served: { [GROUP]: [VERSION] } }));
    act(() => {
      result.current.refetch();
    });

    await waitFor(() => {
      expect(result.current.data?.map((row) => row.name)).toEqual(['My Thing']);
    });
  });

  it('keeps searching at the version it resolved, until API discovery is invalidated as a plugin change does', async () => {
    withUserSession();
    setAPIDiscoveryForTesting([{ group: GROUP, versions: [RETIRED_VERSION], preferredVersion: RETIRED_VERSION }]);
    const retired = jest.fn(() => new HttpResponse(null, { status: 404 }));
    server.use(
      http.post(kindSearchRoute({ ...MOCK_APP_KIND, version: RETIRED_VERSION }), retired),
      getKindSearchHandler(MOCK_APP_KIND, [{ name: THING, title: 'My Thing' }]),
      // The plugin is updated on the server, so its group now prefers the current version
      ...getAPIDiscoveryHandlers({ served: { [GROUP]: [VERSION] } })
    );
    // A search at a version no longer served is logged
    jest.spyOn(console, 'error').mockImplementation(() => {});

    const { result } = searchStarred([THING]);
    await waitFor(() => {
      expect(retired).toHaveBeenCalledTimes(1);
    });

    act(() => {
      result.current.refetch();
    });
    await waitFor(() => {
      expect(retired).toHaveBeenCalledTimes(2);
    });
    expect(result.current.data).toEqual([]);

    invalidateAPIDiscovery();
    act(() => {
      result.current.refetch();
    });

    await waitFor(() => {
      expect(result.current.data?.map((row) => row.name)).toEqual(['My Thing']);
    });
  });

  it.each([405, 404, 503])('leaves the kind out, without an error, when its search answers %s', async (status) => {
    const asked = jest.fn(() => new HttpResponse(null, { status }));
    server.use(http.post(kindSearchRoute(MOCK_APP_KIND), asked));
    // The failed search is logged
    jest.spyOn(console, 'warn').mockImplementation(() => {});
    jest.spyOn(console, 'error').mockImplementation(() => {});

    const { result } = searchStarred([THING]);

    // A kind's API is served by its plugin and may be absent: not an error, its objects are simply not shown
    await waitFor(() => {
      expect(result.current.isSuccess).toBe(true);
    });
    expect(asked).toHaveBeenCalledTimes(1);
    expect(result.current.data).toEqual([]);
  });

  it('asks no search of a kind whose API group the instance does not serve', async () => {
    // As when the plugin that serves the kind is not installed
    setAPIDiscoveryForTesting([]);
    const asked = jest.fn(() => new HttpResponse(null, { status: 404 }));
    server.use(http.post(kindSearchRoute(MOCK_APP_KIND), asked));

    const { result } = searchStarred([THING]);

    await waitFor(() => {
      expect(result.current.isSuccess).toBe(true);
    });
    expect(result.current.data).toEqual([]);
    expect(asked).not.toHaveBeenCalled();
  });

  describe('for a notebook', () => {
    testWithNotebooks();

    it('searches at the version its search is served at, not at the one its API group prefers', async () => {
      const preferred = 'v1';
      setAPIDiscoveryForTesting([
        { group: NOTEBOOK_KIND.group, versions: [preferred, NOTEBOOK_KIND.version], preferredVersion: preferred },
      ]);
      const askedPreferred = jest.fn(() => new HttpResponse(null, { status: 404 }));
      server.use(
        http.post(kindSearchRoute({ ...NOTEBOOK_KIND, version: preferred }), askedPreferred),
        getKindSearchHandler(NOTEBOOK_KIND, [{ name: 'nb-1', title: 'Checkout latency' }])
      );

      const { result } = renderHook(() => useSearchStarredEndpointKindsQuery([{ kind: 'notebook', names: ['nb-1'] }]), {
        wrapper: getWrapper({}),
      });

      await waitFor(() => {
        expect(result.current.data).toEqual([
          {
            kind: 'notebook',
            uid: 'nb-1',
            name: 'Checkout latency',
            url: '/notebooks/nb-1',
            description: '',
            location: '',
          },
        ]);
      });
      expect(askedPreferred).not.toHaveBeenCalled();
    });
  });

  it('raises no toast when the search fails', async () => {
    server.use(http.post(kindSearchRoute(MOCK_APP_KIND), () => new HttpResponse(null, { status: 503 })));
    // The failed search is logged
    jest.spyOn(console, 'error').mockImplementation(() => {});
    const alertDecided = jest.spyOn(backendSrv, 'showErrorAlert');
    const emit = jest.spyOn(appEvents, 'emit');

    searchStarred([THING]);

    // The backend service decides on an alert a moment after a request fails
    await waitFor(() => {
      expect(alertDecided).toHaveBeenCalledWith(
        expect.objectContaining({ url: expect.stringContaining('things/search') }),
        expect.anything()
      );
    });
    expect(emit).not.toHaveBeenCalledWith(AppEvents.alertError, expect.anything());
  });
});
