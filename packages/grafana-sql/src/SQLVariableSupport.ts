import { type Observable } from 'rxjs';
import { map } from 'rxjs/operators';

import {
  CustomVariableSupport,
  type DataQueryRequest,
  type DataQueryResponse,
  type DataFrame,
  getSearchFilterScopedVar,
  type ScopedVars,
} from '@grafana/data';
import { EditorMode } from '@grafana/plugin-ui';

import { SQLVariablesQueryEditor } from './SQLVariableEditor';
import { migrateVariableQuery, updateFrame, refId } from './SQLVariableUtils';
import { type SqlDatasource } from './datasource/SqlDatasource';
import { applyQueryDefaults } from './defaults';
import { QueryFormat, type SQLQuery } from './types';

export class SQLVariableSupport extends CustomVariableSupport<SqlDatasource, SQLQuery> {
  constructor(readonly datasource: SqlDatasource) {
    super();
  }
  editor = SQLVariablesQueryEditor;
  query(request: DataQueryRequest<SQLQuery>): Observable<DataQueryResponse> {
    if (request.targets.length < 1) {
      throw new Error('no variable query found');
    }
    const updatedQuery = migrateVariableQuery(request.targets[0]);
    const scopedVars = withSearchFilterScopedVar(updatedQuery.rawSql || updatedQuery.query || '', request.scopedVars);
    return this.datasource.query({ ...request, targets: [updatedQuery], scopedVars }).pipe(
      map((d: DataQueryResponse) => {
        return {
          ...d,
          data: (d.data || []).map((frame: DataFrame) => updateFrame(frame, updatedQuery.meta)),
        };
      })
    );
  }
  getDefaultQuery(): Partial<SQLQuery> {
    return applyQueryDefaults({ refId, editorMode: EditorMode.Builder, format: QueryFormat.Table });
  }
}

// Query variable requests carry the typed filter as `__searchFilter` (Scenes) or
// `searchFilter` (legacy dashboard runner). Neither path appends the SQL wildcard.
function withSearchFilterScopedVar(query: string, scopedVars?: ScopedVars): ScopedVars {
  const searchFilterValue = scopedVars?.__searchFilter?.value ?? scopedVars?.searchFilter?.value;
  const searchFilter = searchFilterValue == null ? undefined : String(searchFilterValue);

  return {
    ...scopedVars,
    ...getSearchFilterScopedVar({ query, wildcardChar: '%', options: { searchFilter } }),
  };
}
