import { useMemo } from 'react';

import { type DataSourceInstanceListItem, type DataSourceRef, type ScopedVars } from '@grafana/data';
import { getTemplateSrv, useDataSourceInstanceListItem } from '@grafana/runtime';

import { dataSourceLabel, findDataSource } from './utils';

type CurrentRef = DataSourceInstanceListItem | string | DataSourceRef | null | undefined;

interface UseDataSourcePickerValueOptions {
  current: CurrentRef;
  scopedVars?: ScopedVars;
  noDefault: boolean;
  /** The picker list, to show a new ref at once while its lookup runs */
  dataSources: DataSourceInstanceListItem[];
}

export interface DataSourcePickerValue {
  /** The data source the input shows */
  value?: DataSourceInstanceListItem;
  /** The text the input shows, if there is a current data source */
  label?: string;
  /** True only for the first lookup: the hook keeps the previous item while it re-fetches */
  isLoading: boolean;
  /**
   * True while `value` is not the data source `current` names: the lookup has not resolved, has failed, or still holds
   * the item of the previous ref. Selection checks must then use `current` itself.
   */
  isPending: boolean;
}

/**
 * Resolves the picker's `current` prop with the async data source API.
 */
export function useDataSourcePickerValue({
  current,
  scopedVars,
  noDefault,
  dataSources,
}: UseDataSourcePickerValueOptions): DataSourcePickerValue {
  const { item: resolvedItem, isLoading, error } = useDataSourceInstanceListItem(current, scopedVars);
  const item = useMemo(
    () => withTemplatedIdentity(current, resolvedItem, scopedVars),
    [current, resolvedItem, scopedVars]
  );

  const showsNoValue = !current && noDefault;
  const isUnresolved = !showsNoValue && !item && (isLoading || Boolean(error));
  const isStale = !showsNoValue && isLoading && item !== undefined && !matchesRef(item, current);
  // The lookup still holds the previous ref's item. Show the new ref's list entry instead, like the sync lookup did.
  const value = showsNoValue ? undefined : isStale ? (findDataSource(dataSources, current) ?? item) : item;

  // A failed lookup still shows which data source the ref points to
  const label = dataSourceLabel(value) || (isUnresolved && error ? getNameOrUid(current) : undefined);

  return { value, label, isLoading: isUnresolved && isLoading, isPending: isUnresolved || isStale };
}

/** Refs without a uid or name, such as the default data source, cannot be compared and count as a match */
function matchesRef(item: DataSourceInstanceListItem, current: CurrentRef): boolean {
  const nameOrUid = getNameOrUid(current);
  if (!nameOrUid || nameOrUid === 'default') {
    return true;
  }
  return item.uid === nameOrUid || item.name === nameOrUid;
}

function getNameOrUid(current: CurrentRef): string | undefined {
  return (typeof current === 'string' ? current : current?.uid) ?? undefined;
}

/**
 * The legacy `getInstanceSettings` returns a template variable ref with the variable as its uid and name. Keep that,
 * so the picker shows `${ds}` and not the data source it resolves to, and matches the variable entry in the list.
 * Only a ref that interpolation changes is a variable, and an exact name or uid match is not one: a data source name
 * can also contain `$`.
 */
function withTemplatedIdentity(
  current: CurrentRef,
  item: DataSourceInstanceListItem | undefined,
  scopedVars: ScopedVars | undefined
): DataSourceInstanceListItem | undefined {
  const nameOrUid = getNameOrUid(current);
  if (
    !item ||
    !nameOrUid?.includes('$') ||
    item.uid === nameOrUid ||
    item.name === nameOrUid ||
    getTemplateSrv().replace(nameOrUid, scopedVars) === nameOrUid
  ) {
    return item;
  }
  return { ...item, uid: nameOrUid, name: nameOrUid };
}
