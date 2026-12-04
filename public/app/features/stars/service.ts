import { isEqual } from 'lodash';
import { defer, distinctUntilChanged, filter, finalize, from, map, type Observable, of } from 'rxjs';

import { type StarredResourceRef, type StarsSrv } from '@grafana/runtime/unstable';
import { collectionsAPIv1alpha1 } from 'app/api/clients/collections/v1alpha1';
import { CORE_KINDS } from 'app/core/kinds/coreKinds';
import { dispatch, store } from 'app/store/store';
import { type ThunkResult } from 'app/types/store';

import { invalidateStarredSearch, selectUserStars, setStarred } from './api';
import { refetchStarredKindSearch } from './kindSearch';
import { findStarredKind, STARRED_INDEX_KINDS } from './kinds';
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

/**
 * Searches again for the row of an object after a write to it. A write to an object that is not starred changes no
 * row, so the search is spared.
 */
const searchAgain =
  ({ group, kind, name }: StarredResourceRef): ThunkResult<void> =>
  (dispatch, getState) => {
    const starredKind = findStarredKind(group, kind);
    if (!starredKind || !findStarredNames(selectUserStars(getState()), group, kind).includes(name)) {
      return;
    }
    // The dashboard index lists its own kinds; every other kind is searched through its own API
    dispatch(STARRED_INDEX_KINDS.includes(starredKind) ? invalidateStarredSearch() : refetchStarredKindSearch());
  };

/**
 * Searches again after an object was deleted. A folder takes its descendants with it, which may be starred though
 * the folder is not, so its deletion searches every starred dashboard and folder again.
 */
const searchAfterDelete =
  (ref: StarredResourceRef): ThunkResult<void> =>
  (dispatch) => {
    if (findStarredKind(ref.group, ref.kind) === CORE_KINDS.folder) {
      dispatch(invalidateStarredSearch());
      return;
    }
    dispatch(searchAgain(ref));
  };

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
  resourceUpdated: (ref) => dispatch(searchAgain(ref)),
  resourceDeleted: (ref) => dispatch(searchAfterDelete(ref)),
};
