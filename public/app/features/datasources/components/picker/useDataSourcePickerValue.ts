import { useMemo } from 'react';

import { type DataSourceInstanceListItem, type DataSourceRef, type ScopedVars } from '@grafana/data';
import { getTemplateSrv, useDataSourceInstanceListItem } from '@grafana/runtime';

import { dataSourceLabel } from './utils';

type CurrentRef = DataSourceInstanceListItem | string | DataSourceRef | null | undefined;

interface UseDataSourcePickerValueOptions {
  current: CurrentRef;
  scopedVars?: ScopedVars;
  noDefault: boolean;
}

export interface DataSourcePickerValue {
  /** The data source the input shows */
  value?: DataSourceInstanceListItem;
  /** The text the input shows, if there is a current data source */
  label?: string;
  /** True only for the first lookup: the hook keeps the previous item while it re-fetches */
  isLoading: boolean;
  /** Set when the lookup failed and there is nothing to show */
  error?: Error;
}

/**
 * Resolves the picker's `current` prop with the async data source API.
 */
export function useDataSourcePickerValue({
  current,
  scopedVars,
  noDefault,
}: UseDataSourcePickerValueOptions): DataSourcePickerValue {
  const { item: resolvedItem, isLoading, error } = useDataSourceInstanceListItem(current, scopedVars);
  const item = useMemo(
    () => withTemplatedIdentity(current, resolvedItem, scopedVars),
    [current, resolvedItem, scopedVars]
  );

  const showsNoValue = !current && noDefault;
  const value = showsNoValue ? undefined : item;
  const isUnresolved = !showsNoValue && !item && (isLoading || Boolean(error));
  const unresolvedError = isUnresolved ? error : undefined;

  // A failed lookup still shows which data source the ref points to
  const label = dataSourceLabel(value) || (unresolvedError ? getNameOrUid(current) : undefined);

  return { value, label, isLoading: isUnresolved && isLoading, error: unresolvedError };
}

function getNameOrUid(current: CurrentRef): string | undefined {
  return (typeof current === 'string' ? current : current?.uid) ?? undefined;
}

/**
 * The legacy `getInstanceSettings` returns a template variable ref with the variable as its uid and name. Keep that,
 * so the picker shows `${ds}` and not the data source it resolves to, and matches the variable entry in the list.
 * Only a ref that interpolation changes is a variable: a data source name can also contain `$`.
 */
function withTemplatedIdentity(
  current: CurrentRef,
  item: DataSourceInstanceListItem | undefined,
  scopedVars: ScopedVars | undefined
): DataSourceInstanceListItem | undefined {
  const nameOrUid = getNameOrUid(current);
  if (!item || !nameOrUid?.includes('$') || getTemplateSrv().replace(nameOrUid, scopedVars) === nameOrUid) {
    return item;
  }
  return { ...item, uid: nameOrUid, name: nameOrUid };
}
