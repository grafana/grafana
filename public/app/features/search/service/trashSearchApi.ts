import {
  generatedAPI as dashboardAPIv2,
  type TrashQuery,
  type TrashResults,
} from '@grafana/api-clients/rtkq/dashboard/v2';
import { dispatch } from 'app/types/store';

/**
 * Client for `POST .../dashboards/trash`, the per-kind deleted-items endpoint mounted by
 * pkg/services/apiserver/searchroutes. The request goes through the generated v2 dashboard client:
 * the endpoint is mounted on every served version of the kind and takes the same envelope at each,
 * so one version lists the deleted dashboards of all of them.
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
  return dispatch(
    dashboardAPIv2.endpoints.listDashboardTrashV2.initiate(
      { trashQuery: { ...query, apiVersion: SEARCH_API_VERSION, kind: TRASH_QUERY_KIND } },
      // Always asks the server: RTK Query would otherwise answer a repeated query from its own
      // cache, with the list from before a delete or restore.
      { subscribe: false, forceRefetch: true }
    )
  ).unwrap();
}
