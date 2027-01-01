import {
  type DashboardSearchResults,
  generatedAPI,
  type SearchDashboardsAndFoldersApiArg,
} from '@grafana/api-clients/rtkq/dashboard/v0alpha1';
import { PAGE_SIZE } from 'app/features/browse-dashboards/api/constants';

export interface FolderChildrenArgs {
  folder: string;
  permission?: SearchDashboardsAndFoldersApiArg['permission'];
  include?: 'pathToCreatable';
}

export const dashboardAPIv0alpha1 = generatedAPI.injectEndpoints({
  endpoints: (build) => ({
    /**
     * One cache entry per parent folder and permission filter, holding every page loaded so far. Every request is
     * for folders, sorted by title, one page at a time, so those stay out of the args.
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
