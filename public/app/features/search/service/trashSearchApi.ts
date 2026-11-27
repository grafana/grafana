import { generatedAPI, type TrashQuery, type TrashResults } from '@grafana/api-clients/rtkq/dashboard/v1beta1';
import { dispatch } from 'app/types/store';

/**
 * Client for `POST .../dashboards/trash`, the per-kind deleted-items endpoint mounted by
 * pkg/services/apiserver/searchroutes. The generated client negotiates the dashboard API
 * version, so the request reaches whichever version the server serves.
 */

const SEARCH_API_VERSION = 'search.grafana.app/v0alpha1';
const TRASH_QUERY_KIND = 'TrashQuery';

/**
 * The fields a trash document carries that this code reads. Anything outside the trash field
 * set is rejected with 422. `deleted_rv` is also always returned, since the server appends it,
 * but nothing here consumes it: restore re-fetches the object rather than submitting a version.
 */
export const TRASH_FIELD_TITLE = 'title';
export const TRASH_FIELD_FOLDER = 'folder';
export const TRASH_FIELD_TAGS = 'tags';
export const TRASH_FIELD_DELETED_BY = 'deleted_by';
export const TRASH_FIELD_DELETION_TIME = 'deletion_time';

/**
 * Fetches one page of deleted dashboards. The envelope's apiVersion and kind are set here, so the
 * caller cannot get them wrong.
 *
 * The server decodes with DisallowUnknownFields, so anything the query type does not declare is a
 * 400. Never spread UI state into the query.
 */
export async function fetchTrashPage(query: TrashQuery): Promise<TrashResults> {
  // Forced, since restoring or deleting makes a cached page stale and nothing subscribes to it;
  // the caller's own cache decides what is reused. Failures are not toasted: the caller renders
  // its own message where the results would have been.
  return dispatch(
    generatedAPI.endpoints.listDashboardTrashV1Beta1.initiate(
      { trashQuery: { ...query, apiVersion: SEARCH_API_VERSION, kind: TRASH_QUERY_KIND } },
      { subscribe: false, forceRefetch: true }
    )
  ).unwrap();
}
