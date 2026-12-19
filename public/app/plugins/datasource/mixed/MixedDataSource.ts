import { cloneDeep, groupBy } from 'lodash';
import { concat, defer, EMPTY, from, merge, type Observable, of } from 'rxjs';
import { catchError, map, mergeMap, tap } from 'rxjs/operators';

import {
  type DataQuery,
  type DataQueryRequest,
  type DataQueryResponse,
  type TestDataSourceResponse,
  DataSourceApi,
  type DataSourceInstanceSettings,
  LoadingState,
  type ScopedVars,
} from '@grafana/data';
import { getDataSourceInstance, getTemplateSrv, toDataQueryError } from '@grafana/runtime';
import { type CustomFormatterVariable } from '@grafana/scenes';

import { SHARED_DASHBOARD_QUERY } from '../dashboard/constants';

export const MIXED_DATASOURCE_NAME = '-- Mixed --';
export const MIXED_REQUEST_PREFIX = 'mixed-';

export const mixedRequestId = (queryIdx: number, requestId?: string) =>
  `${MIXED_REQUEST_PREFIX}${queryIdx}-${requestId || ''}`;

export interface BatchedQueries {
  datasource: Promise<DataSourceApi>;
  queries: DataQuery[];
  scopedVars: ScopedVars;
  /** The data source uid, used to name the data source in the error when it cannot be loaded. */
  uid?: string;
}

export class MixedDatasource extends DataSourceApi<DataQuery> {
  constructor(instanceSettings: DataSourceInstanceSettings) {
    super(instanceSettings);
  }

  query(request: DataQueryRequest<DataQuery>): Observable<DataQueryResponse> {
    // Remove any invalid queries
    const queries = request.targets.filter((t) => {
      return t.datasource?.uid !== MIXED_DATASOURCE_NAME && t.datasource?.type !== 'mixed';
    });

    if (!queries.length) {
      return of({ data: [] }); // nothing
    }

    // Build groups of queries to run in parallel
    const sets: { [key: string]: DataQuery[] } = groupBy(queries, (query) =>
      query.datasource?.uid ? `uid:${query.datasource.uid}` : `type:${query.datasource?.type}`
    );
    const batches: BatchedQueries[] = [];

    for (const key in sets) {
      // dashboard ds expects to have only 1 query with const query = options.targets[0]; therefore
      //   we should not batch them together
      if (sets[key][0].datasource?.uid === SHARED_DASHBOARD_QUERY) {
        sets[key].forEach((a) => {
          batches.push(...this.getBatchesForQueries([a], request));
        });
      } else {
        batches.push(...this.getBatchesForQueries(sets[key], request));
      }
    }

    // Missing UIDs?
    if (!batches.length) {
      return of({ data: [] }); // nothing
    }

    return this.batchQueries(batches, request);
  }

  /**
   * Almost always returns a single batch for each set of queries.
   * Unless the query is using a multi value variable.
   */
  private getBatchesForQueries(queries: DataQuery[], request: DataQueryRequest<DataQuery>) {
    const dsRef = queries[0].datasource;
    const batches: BatchedQueries[] = [];

    // Using the templateSrv.replace function here with a custom formatter as that is the cleanest way
    // to access the raw value or value array of a variable.
    const datasourceUid = getTemplateSrv().replace(
      dsRef?.uid,
      request.scopedVars,
      (value: string | string[], variable: CustomFormatterVariable) => {
        // If it's not a data source variable, or single value
        if (!Array.isArray(value)) {
          return value;
        }

        for (const uid of value) {
          if (uid === 'default') {
            continue;
          }

          const scopedVars: ScopedVars = {
            ...request.scopedVars,
            [variable.name]: { value: uid, text: undefined },
          };

          batches.push({
            // Keep batch construction sync. Set the display name before the query runs.
            datasource: getDataSourceInstance(uid).then((api) => {
              scopedVars[variable.name] = { value: uid, text: api.name };
              return api;
            }),
            queries: cloneDeep(queries),
            scopedVars,
            uid,
          });
        }

        return '';
      }
    );

    // V2 exports can identify a datasource by type without an instance UID.
    if (datasourceUid !== '' || (!dsRef?.uid && dsRef?.type)) {
      batches.push({
        datasource: getDataSourceInstance(datasourceUid || dsRef, request.scopedVars),
        queries: cloneDeep(queries),
        scopedVars: {
          ...request.scopedVars,
        },
        uid: datasourceUid || dsRef?.type,
      });
    }

    return batches;
  }

  batchQueries(mixed: BatchedQueries[], request: DataQueryRequest<DataQuery>): Observable<DataQueryResponse> {
    const batches = mixed.filter(this.isQueryable);

    // Each subscription needs its own terminal response.
    return defer(() => {
      const runningQueries = batches.map((query, i) =>
        from(query.datasource).pipe(
          mergeMap((api: DataSourceApi) => {
            const dsRequest = cloneDeep(request);
            dsRequest.requestId = mixedRequestId(i, dsRequest.requestId);
            dsRequest.targets = query.queries;
            dsRequest.scopedVars = query.scopedVars;

            return from(api.query(dsRequest)).pipe(
              map((response) => ({
                ...response,
                data: response.data || [],
                // runRequest uses the latest packet's state for the whole panel. A finite
                // result is renderable even when another source has yet to respond.
                state:
                  response.state === LoadingState.Error || response.state === LoadingState.Loading
                    ? response.state
                    : LoadingState.Streaming,
                key: mixedRequestId(i, response.key),
              })),
              catchError((err) =>
                of<DataQueryResponse>(toErrorResponse(err, api.name, mixedRequestId(i, dsRequest.requestId)))
              )
            );
          }),
          // A data source that fails to load fails only its own batch, so the other queries still render.
          catchError((err) =>
            of<DataQueryResponse>(
              toErrorResponse(err, query.uid ?? 'Data source', mixedRequestId(i, request.requestId))
            )
          )
        )
      );

      let lastResponse: DataQueryResponse | undefined;
      let firstError: DataQueryResponse | undefined;
      return concat(
        merge(...runningQueries).pipe(
          tap((response) => {
            lastResponse = response;
            if (response.state === LoadingState.Error) {
              firstError ??= response;
            }
          })
        ),
        // Reuse the last key so runRequest replaces that packet instead of adding duplicate frames.
        defer(() => {
          if (firstError) {
            return of(firstError);
          }
          return lastResponse ? of({ ...lastResponse, state: LoadingState.Done }) : EMPTY;
        })
      );
    });
  }

  testDatasource(): Promise<TestDataSourceResponse> {
    return Promise.resolve({ message: '', status: '' });
  }

  private isQueryable(query: BatchedQueries): boolean {
    return query && Array.isArray(query.queries) && query.queries.length > 0;
  }
}

function toErrorResponse(err: unknown, dataSourceName: string, key: string): DataQueryResponse {
  const error = toDataQueryError(err);
  error.message = `${dataSourceName}: ${error.message}`;

  return { data: [], state: LoadingState.Error, error, key };
}
