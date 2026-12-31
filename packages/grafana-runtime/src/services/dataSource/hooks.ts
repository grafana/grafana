import { useMemo, useSyncExternalStore } from 'react';
import { useAsync } from 'react-use';

import {
  type DataSourceApi,
  type DataSourceInstanceListItem,
  type DataSourceInstanceSettings,
  type DataSourceRef,
  type ScopedVars,
} from '@grafana/data';

import { type GetDataSourceListFilters } from '../dataSourceSrv';
import { getTemplateSrv } from '../templateSrv';

import { getDataSourceCacheGeneration, subscribeToDataSourceCache } from './cacheGeneration';
import { getDataSourceInstance } from './dataSource';
import { getFirstVariableValue } from './listFilters';
import { getDataSourceInstanceListItem } from './listItem';
import { interpolateRef } from './resolveRef';
import {
  type GetDataSourceInstanceListFilters,
  getDataSourceInstanceSettings,
  getDataSourceInstanceList,
  getDefaultDataSourceInstanceListItem,
  hasDataSourceInstance,
} from './settings';

/**
 * @public
 */
export interface UseDataSourceInstanceSettingsResult {
  isLoading: boolean;
  error?: Error;
  settings?: DataSourceInstanceSettings;
}

/**
 * @public
 */
export interface UseDataSourceInstanceListItemResult {
  isLoading: boolean;
  error?: Error;
  item?: DataSourceInstanceListItem;
}

/**
 * @public
 */
export interface UseDataSourceInstanceListResult {
  isLoading: boolean;
  error?: Error;
  items: DataSourceInstanceListItem[];
}

/**
 * @public
 */
export interface UseDataSourceInstanceResult {
  isLoading: boolean;
  error?: Error;
  dataSource?: DataSourceApi;
}

/**
 * @public
 */
export interface UseDefaultDataSourceInstanceListItemResult {
  isLoading: boolean;
  error?: Error;
  item?: DataSourceInstanceListItem;
}

/**
 * @public
 */
export interface UseHasDataSourceInstanceResult {
  isLoading: boolean;
  error?: Error;
  hasInstance: boolean;
}

function stableKey(value: unknown): string {
  return JSON.stringify(value ?? null);
}

function filtersKey(filters: GetDataSourceInstanceListFilters | GetDataSourceListFilters | undefined): string {
  if (!filters) {
    return stableKey(null);
  }
  const { filter: _, ...rest } = filters;
  return stableKey(rest);
}

/**
 * With `variables`, the list holds a `${name}` entry per data source variable, built from the variable's first
 * value. Neither the filters nor the cache change when that value changes, so the key is part of the fetch deps.
 */
function dataSourceVariablesKey(filters: GetDataSourceInstanceListFilters | undefined): string {
  if (!filters?.variables) {
    return '';
  }
  const variables = getTemplateSrv()?.getVariables() ?? [];
  return stableKey(
    variables
      .filter((variable) => variable.type === 'datasource')
      .map((variable) => [variable.name, getFirstVariableValue(variable)])
  );
}

function useDataSourceCacheGeneration(): number {
  return useSyncExternalStore(subscribeToDataSourceCache, getDataSourceCacheGeneration);
}

/**
 * React hook wrapping {@link getDataSourceInstanceSettings}. Re-fetches when `ref`
 * changes (compared by value, so inline objects are safe) or when the data source cache changes.
 *
 * Template variable strings (e.g. `$ds` or `${ds}`) are not supported — interpolate
 * them before passing the resolved uid or name to this hook.
 *
 * @public
 */
export function useDataSourceInstanceSettings(
  ref?: DataSourceRef | string | null
): UseDataSourceInstanceSettingsResult {
  const refKey = stableKey(ref);
  const cacheGeneration = useDataSourceCacheGeneration();
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const { loading, error, value } = useAsync(() => getDataSourceInstanceSettings(ref), [refKey, cacheGeneration]);
  return { isLoading: loading, error, settings: value };
}

/**
 * React hook wrapping {@link getDataSourceInstanceListItem}. Re-fetches when `ref`
 * changes (compared by value, so inline objects are safe) or when the data source cache changes.
 *
 * Prefer this over {@link useDataSourceInstanceSettings} when identity and plugin metadata are enough:
 * it avoids depending on per-instance settings that will later be fetched on demand.
 *
 * Resolves refs like {@link getDataSourceInstanceListItem}: a uid, name or numeric id, `'default'`,
 * `undefined` (the default data source) or a type-only ref. Template variable strings (e.g. `$ds`
 * or `${ds}`) are interpolated with `scopedVars` on top of the global variables. The hook re-fetches
 * when the interpolated value changes, so inline `scopedVars` objects are safe.
 *
 * @public
 */
export function useDataSourceInstanceListItem(
  ref?: DataSourceRef | string | null,
  scopedVars?: ScopedVars
): UseDataSourceInstanceListItemResult {
  const refKey = stableKey(ref);
  // Keyed on the interpolated ref, not on scopedVars: scene objects in scopedVars do not serialize by
  // value, and a variable's value can change while the ref and scopedVars stay the same.
  const interpolatedKey = interpolateRef(ref, scopedVars);
  const cacheGeneration = useDataSourceCacheGeneration();
  const { loading, error, value } = useAsync(
    () => getDataSourceInstanceListItem(ref, scopedVars),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [refKey, interpolatedKey, cacheGeneration]
  );
  return { isLoading: loading, error, item: value };
}

/**
 * React hook wrapping {@link getDataSourceInstanceList}. Re-fetches when
 * `filters` changes (compared by value, so inline objects are safe) or when the data source cache changes.
 * With `filters.variables`, it also re-fetches when the value of a data source variable changes.
 * When `filters.filter` (a callback) is set, the hook re-fetches when the
 * function reference changes. Wrap inline filter callbacks in `useCallback`
 * to avoid unnecessary re-fetches.
 *
 * `items` keeps the same reference across renders until the result changes. While loading and after
 * an error it is an empty array that belongs to this hook instance and is not shared with other callers.
 *
 * @public
 */
export function useDataSourceInstanceList(filters?: GetDataSourceInstanceListFilters): UseDataSourceInstanceListResult {
  const filterValuesKey = filtersKey(filters);
  const filterFunc = filters?.filter;
  const variablesKey = dataSourceVariablesKey(filters);
  const cacheGeneration = useDataSourceCacheGeneration();
  const emptyItems = useMemo<DataSourceInstanceListItem[]>(() => [], []);

  const { loading, error, value } = useAsync(
    () => getDataSourceInstanceList(filters),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [filterValuesKey, filterFunc, variablesKey, cacheGeneration]
  );

  return { isLoading: loading, error, items: value ?? emptyItems };
}

/**
 * React hook wrapping {@link getDataSourceInstance}. Re-fetches when `ref`
 * changes (compared by value, so inline objects are safe) or when the data source cache changes.
 *
 * Template variable strings (e.g. `$ds` or `${ds}`) are not supported — interpolate
 * them before passing the resolved uid or name to this hook.
 *
 * @public
 */
export function useDataSourceInstance(ref?: DataSourceRef | string | null): UseDataSourceInstanceResult {
  const refKey = stableKey(ref);
  const cacheGeneration = useDataSourceCacheGeneration();
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const { loading, error, value } = useAsync(() => getDataSourceInstance(ref), [refKey, cacheGeneration]);
  return { isLoading: loading, error, dataSource: value };
}

/**
 * React hook wrapping {@link getDefaultDataSourceInstanceListItem}. Re-resolves when the item uids
 * (compared by value, so inline arrays are safe) or the data source cache change.
 *
 * @public
 */
export function useDefaultDataSourceInstanceListItem(
  items: DataSourceInstanceListItem[]
): UseDefaultDataSourceInstanceListItemResult {
  const itemsKey = stableKey(items.map((item) => item.uid));
  const cacheGeneration = useDataSourceCacheGeneration();
  const { loading, error, value } = useAsync(
    () => getDefaultDataSourceInstanceListItem(items),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [itemsKey, cacheGeneration]
  );
  return { isLoading: loading, error, item: value };
}

/**
 * React hook wrapping {@link hasDataSourceInstance}. Re-fetches when `type` or the data source cache changes.
 *
 * @public
 */
export function useHasDataSourceInstance(type: string): UseHasDataSourceInstanceResult {
  const cacheGeneration = useDataSourceCacheGeneration();
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const { loading, error, value } = useAsync(() => hasDataSourceInstance(type), [type, cacheGeneration]);
  return { isLoading: loading, error, hasInstance: value ?? false };
}
