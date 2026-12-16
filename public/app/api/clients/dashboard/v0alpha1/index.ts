import {
  type DashboardSearchResults,
  generatedAPI,
  type SearchDashboardsAndFoldersApiArg,
  type SearchDashboardsAndFoldersApiResponse,
} from '@grafana/api-clients/rtkq/dashboard/v0alpha1';

import { PAGE_SIZE } from 'app/features/browse-dashboards/api/constants';

export interface FolderChildrenArgs {
  folder: string;
  permission: SearchDashboardsAndFoldersApiArg['permission'];
  include?: 'pathToCreatable';
}

// TODO: Remove once the generated client has the search `include` param
export const dashboardAPIv0alpha1 = generatedAPI.enhanceEndpoints({}).injectEndpoints({
  overrideExisting: true,
  endpoints: (build) => ({
    searchDashboardsAndFolders: build.query<
      SearchDashboardsAndFoldersApiResponse,
      SearchDashboardsAndFoldersApiArg & { include?: 'pathToCreatable' }
    >({
      query: (queryArg) => ({ url: '/search', params: queryArg }),
      providesTags: ['Search'],
    }),

    /**
     * One cache entry per parent folder, holding every page loaded so far. Only the offset varies between pages,
     * so the fixed filters stay out of the cache key.
     */
    searchFolderChildren: build.infiniteQuery<DashboardSearchResults, FolderChildrenArgs, number>({
      infiniteQueryOptions: {
        initialPageParam: 0,
        getNextPageParam: (lastPage, _allPages, lastOffset) => {
          const nextOffset = lastOffset + lastPage.hits.length;
          // Post-rank authorization can fill a page only partially and still have rows to give, so a short page is
          // not the end. totalHits is exact or an overcount, so reaching it is.
          return lastPage.hits.length === 0 || nextOffset >= lastPage.totalHits ? undefined : nextOffset;
        },
      },
      query: ({ queryArg, pageParam }) => ({
        url: '/search',
        params: { ...queryArg, type: 'folder', sort: 'title', limit: PAGE_SIZE, offset: pageParam },
      }),
      providesTags: ['Search'],
    }),
  }),
});

export const { useSearchDashboardsAndFoldersQuery, useLazySearchDashboardsAndFoldersQuery } = dashboardAPIv0alpha1;
