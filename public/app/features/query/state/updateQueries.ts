import {
  type AbstractQuery,
  CoreApp,
  type DataSourceApi,
  getNextRefId,
  hasQueryExportSupport,
  hasQueryImportSupport,
  matchPluginId,
} from '@grafana/data';
import { getTemplateSrv, isExpressionReference } from '@grafana/runtime';
import { type DataQuery } from '@grafana/schema';

export async function updateQueries(
  nextDS: DataSourceApi,
  nextDSUidOrVariableExpression: string,
  queries: DataQuery[],
  currentDS?: DataSourceApi
): Promise<DataQuery[]> {
  let nextQueries = queries;
  const datasource = { ...nextDS.getRef(), uid: nextDSUidOrVariableExpression };
  const DEFAULT_QUERY = { ...nextDS?.getDefaultQuery?.(CoreApp.PanelEditor), datasource, refId: 'A' };

  // we are changing data source type
  if (currentDS?.meta.id !== nextDS.meta.id) {
    // If changing to mixed do nothing
    if (nextDS.meta.mixed) {
      return queries;
    }
    // when both data sources support abstract queries
    else if (hasQueryExportSupport(currentDS) && hasQueryImportSupport(nextDS)) {
      const abstractQueries = await currentDS.exportToAbstractQueries(queries);
      // __name__ carries the metric name of a Prometheus query. Other datasources cannot use it, so drop it
      // when a Prometheus query moves to a non-Prometheus datasource. Leave every other case untouched.
      const shouldDropMetricName =
        matchPluginId('prometheus', currentDS.meta ?? { id: currentDS.type }) &&
        !matchPluginId('prometheus', nextDS.meta ?? { id: nextDS.type });

      const importableAbstractQueries: AbstractQuery[] = [];
      const droppedRefIds = new Set<string>();
      const orderedRefIds: string[] = [];

      for (const query of abstractQueries) {
        orderedRefIds.push(query.refId);
        if (!shouldDropMetricName || !query.labelMatchers?.some((matcher) => matcher.name === '__name__')) {
          importableAbstractQueries.push(query);
          continue;
        }
        const labelMatchers = query.labelMatchers.filter((matcher) => matcher.name !== '__name__');
        if (labelMatchers.length > 0) {
          importableAbstractQueries.push({ ...query, labelMatchers });
        } else {
          // Reserve a default query slot so its refId is preserved without sending empty matchers to the importer.
          droppedRefIds.add(query.refId);
        }
      }

      const imported =
        importableAbstractQueries.length > 0
          ? await nextDS.importFromAbstractQueries(importableAbstractQueries)
          : [];

      if (droppedRefIds.size === 0) {
        nextQueries = imported;
      } else {
        const importedByRefId = new Map(imported.map((query) => [query.refId, query]));
        nextQueries = orderedRefIds.flatMap((refId) => {
          if (droppedRefIds.has(refId)) {
            return [{ ...nextDS?.getDefaultQuery?.(CoreApp.PanelEditor), refId }];
          }
          const importedQuery = importedByRefId.get(refId);
          return importedQuery ? [importedQuery] : [];
        });
      }
    }
    // when datasource supports query import
    else if (currentDS && nextDS.importQueries) {
      nextQueries = await nextDS.importQueries(queries, currentDS);
    }
    // Otherwise clear queries that do not match the next datasource UID
    else {
      if (currentDS) {
        const templateSrv = getTemplateSrv();
        const reducedQueries: DataQuery[] = [];
        let nextUid = nextDS.uid;
        const nextIsTemplate = templateSrv.containsTemplate(nextDSUidOrVariableExpression);
        if (nextIsTemplate) {
          nextUid = templateSrv.replace(nextDS.uid);
        }
        // Queries will only be preserved if the datasource UID of the query matches the UID
        // of the next chosen datasource
        const nextDsQueries = queries.reduce((reduced, currentQuery) => {
          if (currentQuery.datasource) {
            let currUid = currentQuery.datasource.uid;
            const currIsTemplate = templateSrv.containsTemplate(currUid);
            if (currIsTemplate) {
              currUid = templateSrv.replace(currentQuery.datasource.uid);
            }
            if (currUid === nextUid && currIsTemplate === nextIsTemplate) {
              currentQuery.refId = getNextRefId(reduced);
              return reduced.concat([currentQuery]);
            }
          }
          return reduced;
        }, reducedQueries);

        if (nextDsQueries.length > 0) {
          return nextDsQueries;
        }
      }

      return [DEFAULT_QUERY];
    }
  }

  if (nextQueries.length === 0) {
    return [DEFAULT_QUERY];
  }

  // Set data source on all queries except expression queries
  return nextQueries.map((query) => {
    if (!isExpressionReference(query.datasource) && !nextDS.meta.mixed) {
      query.datasource = datasource;
    }
    return query;
  });
}
