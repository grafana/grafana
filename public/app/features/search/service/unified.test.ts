import { configureStore } from '@reduxjs/toolkit';
import { http, HttpResponse } from 'msw';
import { type Store } from 'redux';
import { testWithStarsUser } from 'test/helpers/testWithStarsUser';

import { config, setBackendSrv } from '@grafana/runtime';
import { getCustomSearchHandler, searchRoute, starsRoute } from '@grafana/test-utils/handlers';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { collectionsAPIv1alpha1 } from 'app/api/clients/collections/v1alpha1';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';
import { setStore } from 'app/store/store';

import { type SearchQuery } from './types';
import { toDashboardResults, type SearchHit, type SearchAPIResponse, UnifiedSearcher } from './unified';

testWithStarsUser();

beforeEach(() => {
  jest.clearAllMocks();
});

setBackendSrv(backendSrv);
setupMockServer();

describe('Unified Storage Searcher', () => {
  it('shares a folder lookup between concurrent readers until it is reloaded', async () => {
    let folderTitle = 'Original folder';
    const folderRequest = jest.fn();
    server.use(
      http.get(searchRoute, () => {
        folderRequest();
        return HttpResponse.json({
          totalHits: 1,
          hits: [{ name: 'folder1', title: folderTitle, resource: 'folders' }],
        });
      })
    );

    const searcher = new UnifiedSearcher();
    const locations = await Promise.all([searcher.getLocationInfo(), searcher.getLocationInfo()]);
    expect(locations.map((info) => info.folder1.name)).toEqual(['Original folder', 'Original folder']);
    expect(folderRequest).toHaveBeenCalledTimes(1);

    folderTitle = 'Renamed folder';
    searcher.reloadLocationInfo();
    const refreshed = await Promise.all([searcher.getLocationInfo(), searcher.getLocationInfo()]);
    expect(refreshed.map((info) => info.folder1.name)).toEqual(['Renamed folder', 'Renamed folder']);
    expect(folderRequest).toHaveBeenCalledTimes(2);
  });

  it('records the parent of each folder in the folder paths, leaving root-level folders without one', async () => {
    server.use(
      getCustomSearchHandler([
        { name: 'top', title: 'Top', resource: 'folders' },
        { name: 'general-child', title: 'General child', resource: 'folders', folder: 'general' },
        { name: 'nested', title: 'Nested', resource: 'folders', folder: 'top' },
      ])
    );

    const folderPaths = await new UnifiedSearcher().getFolderPaths();

    expect(folderPaths.top.parentUID).toBeUndefined();
    expect(folderPaths['general-child'].parentUID).toBeUndefined();
    expect(folderPaths.nested.parentUID).toBe('top');
  });

  it('should perform search with basic query', async () => {
    const query: SearchQuery = {
      query: '*',
      limit: 50,
    };

    server.use(
      getCustomSearchHandler([
        { name: 'folder1', title: 'Folder 1', resource: 'folders' },
        { name: 'dashboard1', title: 'Dashboard 1', resource: 'dashboards', folder: 'folder1' },
      ])
    );

    const searcher = new UnifiedSearcher();

    const response = await searcher.search(query);

    expect(response.view.length).toBe(2);
    expect(response.view.get(0).title).toBe('Folder 1');
    expect(response.view.get(1).title).toBe('Dashboard 1');

    const df = response.view.dataFrame;
    const locationInfo = df.meta?.custom?.locationInfo;
    expect(locationInfo).toBeDefined();
    expect(locationInfo?.folder1.name).toBe('Folder 1');
  });

  it('should perform search and sync folders with missing folder', async () => {
    server.use(
      getCustomSearchHandler([
        { name: 'folder2', title: 'Folder 2', resource: 'folders' },
        { name: 'db1', title: 'DB 1', resource: 'dashboards', folder: 'folder1' },
        { name: 'db2', title: 'DB 2', resource: 'dashboards', folder: 'folder2' },
      ])
    );

    const query: SearchQuery = {
      query: '*',
      limit: 50,
    };

    const searcher = new UnifiedSearcher();

    const response = await searcher.search(query);

    expect(response.view.length).toBe(3);
    expect(response.view.get(0).title).toBe('Folder 2');
    expect(response.view.get(1).title).toBe('DB 1');
    expect(response.view.get(1).folder).toBe('sharedwithme');
    expect(response.view.get(2).title).toBe('DB 2');

    const df = response.view.dataFrame;
    const locationInfo = df.meta?.custom?.locationInfo;
    expect(locationInfo).toBeDefined();
    expect(locationInfo?.folder2.name).toBe('Folder 2');
  });

  it('should perform paging even with inconsistent fields', async () => {
    const query: SearchQuery = {
      query: '*',
      limit: 1,
    };

    server.use(
      getCustomSearchHandler([
        { name: 'dashboard1', title: 'Dashboard 1', resource: 'dashboards' },
        { name: 'dashboard2', title: 'Dashboard 2', resource: 'dashboards', description: 'foobar' },
      ])
    );

    const searcher = new UnifiedSearcher();
    const response = await searcher.search(query);

    expect(response.view.length).toBe(1);
    expect(response.isItemLoaded(0)).toBe(true);
    expect(response.isItemLoaded(1)).toBe(false);

    await response.loadMoreItems(1);

    expect(response.view.length).toBe(2);
    expect(response.isItemLoaded(1)).toBe(true);
    expect(response.isItemLoaded(2)).toBe(false);
    // TODO: right now this does not work (see unified.ts#getNextPage() for details) once the frame appending is fixed
    //  properly these expects should work
    // expect(response.view.get(0).description).toBe(null);
    // expect(response.view.get(1).description).toBe('foobar');
  });

  it('fetches later pages with the requested page size, then goes back to the default', async () => {
    const requests: string[] = [];
    server.use(
      http.get(searchRoute, ({ request }) => {
        const params = new URL(request.url).searchParams;
        const offset = Number(params.get('offset') ?? '0');
        const size = Number(params.get('limit'));
        // The searcher also loads folder location info in the background
        if (params.get('type') !== 'folder') {
          requests.push(`${offset}:${size}`);
        }
        return HttpResponse.json({
          totalHits: 6,
          hits: Array.from({ length: Math.min(size, 6 - offset) }, (_, i) => ({
            name: `dashboard${offset + i}`,
            title: `Dashboard ${offset + i}`,
            resource: 'dashboards',
          })),
        });
      })
    );

    const response = await new UnifiedSearcher().search({ query: '*', limit: 1 });
    await response.loadMoreItems(4, 4);
    expect(response.view.length).toBe(5);

    await response.loadMoreItems(5);
    expect(response.view.length).toBe(6);
    expect(requests).toEqual(['0:1', '1:4', '5:1']);
  });

  it('stops fetching and reduces the row count when an upper-bound total outlasts the visible results', async () => {
    const offsets: string[] = [];
    server.use(
      http.get(searchRoute, ({ request }) => {
        const params = new URL(request.url).searchParams;
        if (params.get('query') !== 'dashboard') {
          return HttpResponse.json({ totalHits: 0, hits: [] });
        }
        const offset = params.get('offset') ?? '0';
        offsets.push(offset);
        if (offsets.length > 2) {
          return HttpResponse.json({ message: 'Unexpected page request' }, { status: 400 });
        }
        return HttpResponse.json({
          totalHits: 3,
          hits: offset === '0' ? [{ name: 'dashboard1', title: 'Dashboard 1', resource: 'dashboards' }] : [],
        });
      })
    );

    const response = await new UnifiedSearcher().search({ query: 'dashboard', limit: 1 });
    expect(response.totalRows).toBe(3);

    await response.loadMoreItems(2);
    await response.loadMoreItems(2);

    expect(response.totalRows).toBe(1);
    expect(response.view.get(0).title).toBe('Dashboard 1');
    expect(offsets).toEqual(['0', '1']);
  });

  it('stops fetching when a later page reports the loaded row count as the total', async () => {
    const offsets: string[] = [];
    server.use(
      http.get(searchRoute, ({ request }) => {
        const params = new URL(request.url).searchParams;
        if (params.get('query') !== 'dashboard') {
          return HttpResponse.json({ totalHits: 0, hits: [] });
        }

        const offset = params.get('offset') ?? '0';
        offsets.push(offset);
        switch (offset) {
          case '0':
            return HttpResponse.json({
              totalHits: 3,
              hits: [{ name: 'dashboard1', title: 'Dashboard 1', resource: 'dashboards' }],
            });
          case '1':
            return HttpResponse.json({
              totalHits: 2,
              hits: [{ name: 'dashboard2', title: 'Dashboard 2', resource: 'dashboards' }],
            });
          default:
            return HttpResponse.json({ totalHits: 2, hits: [] });
        }
      })
    );

    const response = await new UnifiedSearcher().search({ query: 'dashboard', limit: 1 });
    expect(response.totalRows).toBe(3);

    await response.loadMoreItems(2);
    await response.loadMoreItems(2);

    expect(response.totalRows).toBe(2);
    expect(response.view.get(1).title).toBe('Dashboard 2');
    expect(offsets).toEqual(['0', '1']);
  });

  it('should filter search results by ownerReference', async () => {
    server.use(
      getCustomSearchHandler([
        {
          name: 'team-owned-dashboard',
          title: 'Team owned dashboard',
          resource: 'dashboards',
          ownerReferences: ['iam.grafana.app/Team/team-a'],
        },
        {
          name: 'other-team-dashboard',
          title: 'Other team dashboard',
          resource: 'dashboards',
          ownerReferences: ['iam.grafana.app/Team/team-b'],
        },
        {
          name: 'unowned-dashboard',
          title: 'Unowned dashboard',
          resource: 'dashboards',
        },
      ])
    );

    const searcher = new UnifiedSearcher();

    const response = await searcher.search({
      query: '*',
      ownerReference: ['iam.grafana.app/Team/team-a', 'iam.grafana.app/Team/test-team'],
    });

    expect(response.view.length).toBe(1);
    expect(response.view.get(0).name).toBe('Team owned dashboard');
    expect(response.view.get(0).uid).toBe('team-owned-dashboard');
  });

  it.each([
    { lifecycle: 'draft' as const, expected: 'draft' },
    { lifecycle: undefined, expected: null },
  ])('sends lifecycle=$expected when the query lifecycle is $lifecycle', async ({ lifecycle, expected }) => {
    const sent: Array<string | null> = [];
    server.use(
      http.get(searchRoute, ({ request }) => {
        const params = new URL(request.url).searchParams;
        // skip the folder lookup the searcher makes on its own
        if (params.get('query') === 'cpu') {
          sent.push(params.get('lifecycle'));
        }
        return HttpResponse.json({ totalHits: 0, hits: [] });
      })
    );

    await new UnifiedSearcher().search({ query: 'cpu', kind: ['dashboard'], lifecycle });

    expect(sent).toEqual([expected]);
  });

  describe('sort request parameters', () => {
    let searchRequests: URL[] = [];

    // The searcher also loads folder location info, so capture every request and
    // pick the one carrying the sort.
    const captureSearchHandler = http.get(searchRoute, ({ request }) => {
      searchRequests.push(new URL(request.url));
      return HttpResponse.json({ totalHits: 0, hits: [] });
    });

    beforeEach(() => {
      searchRequests = [];
    });

    it.each([
      { sort: 'name_sort', expectedSort: 'title', expectedField: 'title' },
      { sort: '-name_sort', expectedSort: '-title', expectedField: 'title' },
      { sort: 'alpha-desc', expectedSort: '-title', expectedField: 'title' },
      { sort: 'viewed-recently-desc', expectedSort: '-views_last_30_days', expectedField: 'views_last_30_days' },
      { sort: 'viewed-desc', expectedSort: '-views_total', expectedField: 'views_total' },
      { sort: 'errors-recently-asc', expectedSort: 'errors_last_30_days', expectedField: 'errors_last_30_days' },
      { sort: '-views_total', expectedSort: '-views_total', expectedField: 'views_total' },
      { sort: 'views_last_30_days', expectedSort: 'views_last_30_days', expectedField: 'views_last_30_days' },
    ])('asks to sort on $expectedSort for sort value $sort', async ({ sort, expectedSort, expectedField }) => {
      server.use(captureSearchHandler);

      const searcher = new UnifiedSearcher();
      await searcher.search({ query: '*', sort });

      const request = searchRequests.find((url) => url.searchParams.has('sort'));
      expect(request?.searchParams.get('sort')).toBe(expectedSort);
      // The sorted field is requested back so the results table can show its value.
      expect(request?.searchParams.get('field')).toBe(expectedField);
    });
  });

  describe('starred', () => {
    const starsHandler = (resources: Array<{ group: string; kind: string; names: string[] }>) =>
      http.get(starsRoute, () =>
        HttpResponse.json({
          kind: 'StarsList',
          apiVersion: 'collections.grafana.app/v1alpha1',
          metadata: { resourceVersion: '1' },
          items: [
            {
              metadata: { name: 'user-u000000001', namespace: 'default', resourceVersion: '1' },
              spec: { resource: resources },
            },
          ],
        })
      );

    const bothStarredResources = [
      { group: 'dashboard.grafana.app', kind: 'Dashboard', names: ['d1'] },
      { group: 'folder.grafana.app', kind: 'Folder', names: ['f1'] },
    ];

    // Root-level hits (no folder) so the searcher's folder-cache staleness check stays quiet.
    const starredHits = [
      { resource: 'dashboards', name: 'd1', title: 'Dashboard 1', field: {} },
      { resource: 'folders', name: 'f1', title: 'Folder 1', field: {} },
    ];

    let searchRequests: URL[] = [];

    // The searcher also hits the search endpoint for location info, so capture
    // every request and let assertions pick out the one carrying name filters.
    const captureSearchHandler = (hits: Array<Record<string, unknown>>) =>
      http.get(searchRoute, ({ request }) => {
        searchRequests.push(new URL(request.url));
        return HttpResponse.json({ totalHits: hits.length, hits });
      });

    const findStarredSearchRequest = () => searchRequests.find((url) => url.searchParams.getAll('name').length > 0);

    beforeEach(() => {
      searchRequests = [];
      // starred() reads stars via an RTK Query dispatch on the global store, so wire one up.
      const store = configureStore({
        reducer: { [collectionsAPIv1alpha1.reducerPath]: collectionsAPIv1alpha1.reducer },
        middleware: (getDefaultMiddleware) => getDefaultMiddleware().concat(collectionsAPIv1alpha1.middleware),
      });
      setStore(store as unknown as Store);
    });

    it('searches for starred folders alongside dashboards', async () => {
      server.use(starsHandler(bothStarredResources), captureSearchHandler(starredHits));

      const searcher = new UnifiedSearcher();
      const response = await searcher.starred({ kind: ['dashboard', 'folder'] });

      expect(findStarredSearchRequest()?.searchParams.getAll('name')).toEqual(['d1', 'f1']);

      expect(response.totalRows).toBe(2);
      const folderHit = response.view.get(1);
      expect(folderHit.kind).toBe('folder');
      expect(folderHit.url).toContain('/dashboards/f/f1');
    });

    it('returns an empty response without searching when nothing is starred', async () => {
      server.use(starsHandler([]), captureSearchHandler([]));

      const searcher = new UnifiedSearcher();
      const response = await searcher.starred({ kind: ['dashboard', 'folder'] });

      expect(response.totalRows).toBe(0);
      expect(findStarredSearchRequest()).toBeUndefined();
    });

    it('returns an empty response without reading stars for a user without a uid', async () => {
      jest.replaceProperty(contextSrv.user, 'uid', '');
      const starsRequest = jest.fn();
      server.use(
        http.get(starsRoute, () => {
          starsRequest();
          return HttpResponse.json({});
        }),
        captureSearchHandler(starredHits)
      );

      const searcher = new UnifiedSearcher();
      const response = await searcher.starred({ kind: ['dashboard', 'folder'] });

      expect(response.totalRows).toBe(0);
      expect(starsRequest).not.toHaveBeenCalled();
      expect(findStarredSearchRequest()).toBeUndefined();
    });
  });
});

describe('toDashboardResults', () => {
  it('can create dashboard search results and set meta sortBy so column is added for sprinkles sort field', () => {
    const mockHits: SearchHit[] = [
      {
        resource: 'dashboards',
        name: 'Main Dashboard',
        title: 'Main Dashboard Title',
        folder: 'General',
        tags: ['monitoring', 'performance'],
        field: { errors_today: 1 },
        url: '/dashboards/1/main-dashboard-title',
      },
      {
        resource: 'dashboards',
        name: 'Main Dashboard',
        title: 'Main Dashboard Title',
        folder: 'General',
        tags: ['monitoring', 'performance'],
        field: { errors_today: 2 },
        url: '/dashboards/1/main-dashboard-title',
      },
    ];

    const mockResponse: SearchAPIResponse = {
      totalHits: 2,
      hits: mockHits,
      facets: {},
    };
    const results = toDashboardResults(mockResponse, 'errors_today');

    expect(results.length).toBe(2);
    const sprinklesField = results.fields.find((f) => f.name === 'errors_today');
    expect(sprinklesField).toBeDefined();
    expect(sprinklesField!.name).toBe('errors_today');
    expect(sprinklesField!.values).toEqual([1, 2]); // this also tests the hits original order is preserved
    expect(results.meta?.custom?.sortBy).toBe('errors_today');
  });

  it('will trim "-" from the sort field name', () => {
    const mockHits: SearchHit[] = [
      {
        resource: 'dashboards',
        name: 'Main Dashboard',
        title: 'Main Dashboard Title',
        folder: 'General',
        tags: ['monitoring', 'performance'],
        field: { errors_today: 1 },
        url: '/dashboards/1/main-dashboard-title',
      },
    ];

    const mockResponse: SearchAPIResponse = {
      totalHits: 0,
      hits: mockHits,
      facets: {},
    };
    const results = toDashboardResults(mockResponse, '-errors_today');

    expect(results.meta?.custom?.sortBy).toBe('errors_today');
  });

  it('always includes a description field even when the first hit has no description', () => {
    const mockHits: SearchHit[] = [
      {
        resource: 'dashboards',
        name: 'no-description',
        title: 'No description',
        folder: 'General',
        tags: [],
        field: {},
        url: '/d/no-description',
      },
      {
        resource: 'dashboards',
        name: 'has-description',
        title: 'Has description',
        description: 'A helpful description',
        folder: 'General',
        tags: [],
        field: {},
        url: '/d/has-description',
      },
    ];

    const mockResponse: SearchAPIResponse = {
      totalHits: 2,
      hits: mockHits,
      facets: {},
    };
    const results = toDashboardResults(mockResponse, '');

    const descriptionField = results.fields.find((f) => f.name === 'description');
    expect(descriptionField).toBeDefined();
    expect(descriptionField!.values).toEqual(['', 'A helpful description']);
  });

  describe('respects appSubUrl in search result URLs', () => {
    const originalAppSubUrl = config.appSubUrl;

    afterEach(() => {
      config.appSubUrl = originalAppSubUrl;
    });

    it('should prepend appSubUrl to folder and dashboard URLs in locationInfo', async () => {
      config.appSubUrl = '/grafana';

      server.use(
        getCustomSearchHandler([
          { name: 'folder1', title: 'Folder 1', resource: 'folders' },
          { name: 'dashboard1', title: 'Dashboard 1', resource: 'dashboards', folder: 'folder1' },
        ])
      );

      const searcher = new UnifiedSearcher();
      const response = await searcher.search({ query: 'test', limit: 50 });

      const locationInfo = response.view.dataFrame.meta?.custom?.locationInfo;
      expect(locationInfo?.general.url).toBe('/grafana/dashboards');
      expect(locationInfo?.folder1.url).toBe('/grafana/dashboards/f/folder1');
    });

    it('should work with empty appSubUrl', async () => {
      config.appSubUrl = '';

      server.use(
        getCustomSearchHandler([
          { name: 'folder1', title: 'Folder 1', resource: 'folders' },
          { name: 'dashboard1', title: 'Dashboard 1', resource: 'dashboards', folder: 'folder1' },
        ])
      );

      const searcher = new UnifiedSearcher();
      const response = await searcher.search({ query: 'test', limit: 50 });

      const locationInfo = response.view.dataFrame.meta?.custom?.locationInfo;
      expect(locationInfo?.general.url).toBe('/dashboards');
      expect(locationInfo?.folder1.url).toBe('/dashboards/f/folder1');
    });
  });
});
