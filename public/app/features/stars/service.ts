import { isEqual } from 'lodash';
import { defer, distinctUntilChanged, filter, finalize, from, map, type Observable, of } from 'rxjs';

import { type StarsSrv } from '@grafana/runtime/unstable';
import { collectionsAPIv1alpha1 } from 'app/api/clients/collections/v1alpha1';
import { dispatch, store } from 'app/store/store';

import { searchStarredAfterDelete, searchStarredAfterUpdate, setStarred } from './api';
import { findStarredKind } from './kinds';
import { canUseStars, findStarredNames, STAR_SET_SUBSCRIPTION, userStarsFieldSelector } from './utils';

function starred(group: string, kind: string): Observable<readonly string[]> {
  // A user without a stars resource has nothing starred, so the set is empty and never changes
  if (!canUseStars()) {
    return of([]);
  }

  return defer(() => {
    const args = { fieldSelector: userStarsFieldSelector() };
    // Keeps the listStars cache entry alive, and refetching on tag invalidation and window focus, while subscribed.
    const query = dispatch(
      collectionsAPIv1alpha1.endpoints.listStars.initiate(args, { subscriptionOptions: STAR_SET_SUBSCRIPTION })
    );
    const select = collectionsAPIv1alpha1.endpoints.listStars.select(args);

    return from(store).pipe(
      map((state) => select(state)),
      // Hold the first emission until the read settles, so subscribers never see a spurious empty set.
      // A first read that fails is an empty set, not an error: an error would end the stream before a later read
      // succeeds. A later read that fails leaves `data` as the last read left it, so the set stays as it was.
      filter(({ data, isError }) => data !== undefined || isError),
      map(({ data }) => findStarredNames(data, group, kind)),
      distinctUntilChanged(isEqual),
      finalize(() => query.unsubscribe())
    );
  });
}

// What analytics names as the origin of a star a plugin makes through the service
const SERVICE_ORIGIN = 'StarsSrv';

/**
 * The stars service that app plugins get through `getStarsSrv()`. Every starred view reads the star set and its
 * search rows from RTK cache. A star change shows through the `Stars` tag the mutations invalidate, and a write to
 * a starred object through a new search of its row.
 */
export const starsSrv: StarsSrv = {
  canStar: canUseStars,
  canShowStarsOf: (group, kind) => findStarredKind(group, kind) !== undefined,
  star: (ref) => dispatch(setStarred(ref, true, SERVICE_ORIGIN)),
  unstar: (ref) => dispatch(setStarred(ref, false, SERVICE_ORIGIN)),
  starred,
  resourceUpdated: (ref) => dispatch(searchStarredAfterUpdate(ref)),
  resourceDeleted: (ref) => dispatch(searchStarredAfterDelete(ref)),
};
