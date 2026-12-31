import { identity, isEqual } from 'lodash';
import { type MutableRefObject } from 'react';

import { EventBusSrv, type UrlQueryMap } from '@grafana/data';
import { type LocationService, getDataSourceInstance } from '@grafana/runtime';
import { type DataQuery } from '@grafana/schema';
import { initializeExplore } from 'app/features/explore/state/explorePane';
import { clearPanes, syncTimesAction } from 'app/features/explore/state/main';
import { fromURLRange } from 'app/features/explore/state/utils';
import { deserializeVariables } from 'app/features/explore/state/variablesSerialization';
import { withUniqueRefIds } from 'app/features/explore/utils/queries';
import { type ThunkDispatch } from 'app/types/store';

import { getUrlStateFromPaneState } from '../external.utils';
import {
  getDefaultQuery,
  getPaneDatasource,
  getQueryFilter,
  type InitState,
  isMixedDatasource,
  removeQueriesWithInvalidDatasource,
} from '../internal.utils';
import { type ExploreURLV1 } from '../migrators/v1';

export function initializeFromURL(
  urlState: ExploreURLV1,
  initState: MutableRefObject<InitState>,
  prevParams: MutableRefObject<UrlQueryMap>,
  orgId: number,
  dispatch: ThunkDispatch,
  location: LocationService
) {
  // Clear all the panes in the store first to avoid stale data.
  dispatch(clearPanes());

  // Seeded onto the first pane only so the "Adding a new saved query" banner shows; split-view URLs are unaffected.
  const addingSavedQuery = location.getSearch().get('createSavedQuery') === 'true';

  // Seeding it at init (rather than a post-navigation dispatch) is what lets the "Editing from saved queries" banner render
  // on the first, cold Explore mount. First pane only, mirroring addingSavedQuery.
  const editSavedQueryRef = location.getSearch().get('editSavedQueryRef') ?? undefined;

  Promise.all(
    Object.entries(urlState.panes).map(
      ([exploreId, { datasource, queries, range, panelsState, compact, variables }]) => {
        return getPaneDatasource(datasource, queries, orgId).then((paneDatasource) => {
          return Promise.resolve(
            // Given the Grafana datasource will always be present, this should always be defined.
            paneDatasource
              ? queries.length
                ? // if we have queries in the URL, we use them
                  withUniqueRefIds(queries)
                    // but filter out the ones that are not compatible with the pane datasource
                    .filter(getQueryFilter(paneDatasource))
                    .map(
                      isMixedDatasource(paneDatasource)
                        ? identity<DataQuery>
                        : (query) => ({ ...query, datasource: paneDatasource.getRef() })
                    )
                : // otherwise we get a default query from the pane datasource or from the default datasource if the pane datasource is mixed
                  getDataSourceInstance(isMixedDatasource(paneDatasource) ? undefined : paneDatasource.getRef()).then(
                    (ds) => [getDefaultQuery(ds)]
                  )
              : []
          ).then(async (queries) => {
            // we remove queries that have an invalid datasources
            let validQueries = await removeQueriesWithInvalidDatasource(queries);

            if (!validQueries.length && paneDatasource) {
              // and in case there's no query left we add a default one.
              validQueries = [
                getDefaultQuery(isMixedDatasource(paneDatasource) ? await getDataSourceInstance() : paneDatasource),
              ];
            }

            return {
              exploreId,
              compact,
              range,
              panelsState,
              queries: validQueries,
              datasource: paneDatasource,
              variables,
            };
          });
        });
      }
    )
  ).then(async (panes) => {
    const initializedPanes = await Promise.all(
      panes.map(({ exploreId, range, panelsState, queries, datasource, compact, variables }, index) => {
        return dispatch(
          initializeExplore({
            exploreId,
            datasource,
            queries,
            range: fromURLRange(range),
            panelsState,
            eventBridge: new EventBusSrv(),
            compact: !!compact,
            addingSavedQuery: index === 0 ? addingSavedQuery : undefined,
            editSavedQueryRef: index === 0 ? editSavedQueryRef : undefined,
            variables: variables?.length ? deserializeVariables(variables) : undefined,
          })
        ).unwrap();
      })
    );

    if (initializedPanes.length > 1) {
      const paneTimesUnequal = initializedPanes.some(
        ({ state }, _, [{ state: firstState }]) => !isEqual(state.range.raw, firstState.range.raw)
      );
      dispatch(syncTimesAction({ syncedTimes: !paneTimesUnequal })); // if all time ranges are equal, keep them synced
    }

    const panesObj = initializedPanes.reduce((acc, { exploreId, state }) => {
      return {
        ...acc,
        [exploreId]: getUrlStateFromPaneState(state),
      };
    }, {});

    // we need to use partial here beacuse replace doesn't encode the query params.
    const oldQuery = location.getSearchObject();

    // we create the default query params from the current URL, omitting all the properties we know should be in the final url.
    // This includes params from previous schema versions and 'schemaVersion', 'panes' as we want to replace those.
    let defaults: Record<string, unknown> = {};
    for (const [key, value] of Object.entries(oldQuery).filter(
      ([key]) => !['schemaVersion', 'panes', 'left', 'right', 'editSavedQueryRef', 'createSavedQuery'].includes(key)
    )) {
      defaults[key] = value;
    }

    const panesJson = JSON.stringify(panesObj);
    const searchParams = new URLSearchParams({
      // we set the schemaVersion as the first parameter so that when URLs are truncated the schemaVersion is more likely to be present.
      schemaVersion: `${urlState.schemaVersion}`,
      panes: panesJson,
      ...defaults,
    });

    // Record the URL we are writing so the resulting re-render does not trigger syncFromURL.
    prevParams.current = {
      ...prevParams.current,
      panes: panesJson,
    };

    location.replace({
      pathname: location.getLocation().pathname,
      search: searchParams.toString(),
    });
    initState.current = 'done';
  });
}
