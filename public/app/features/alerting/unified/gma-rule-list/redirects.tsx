import { Navigate, useLocation } from 'react-router-dom-v5-compat';

import { getDataSourceByName } from '../utils/datasource';
import { parsePromQLStyleMatcherLooseSafe } from '../utils/matchers';

/**
 * Builds the GMA target URL from the legacy /alerting/list query params.
 * Exported for testing; not intended for use outside this module.
 *
 * Legacy params migrated:
 *   dataSource={name}   → datasource:{uid} token in search (name resolved to UID synchronously)
 *   alertState={state}  → state:{state} token in search
 *   queryString={expr}  → label:{key}={value} tokens in search
 *   ruleType=recording  → target becomes /alerting/rules/recording
 *
 * Params dropped: view (old state/groups display modes have no equivalent).
 * The existing `search` param is forwarded as-is.
 */
export function buildListRedirectUrl(locationSearch: string): string {
  const params = new URLSearchParams(locationSearch);

  const isRecording = params.get('ruleType') === 'recording';
  const target = isRecording ? '/alerting/rules/recording' : '/alerting/rules/alert';

  const tokens: string[] = [];

  const existingSearch = params.get('search') ?? '';

  const dataSourceName = params.get('dataSource');
  if (dataSourceName) {
    const uid = getDataSourceByName(dataSourceName)?.uid;
    if (uid) {
      tokens.push(`datasource:${uid}`);
    }
  }

  const alertState = params.get('alertState');
  if (alertState) {
    tokens.push(`state:${alertState}`);
  }

  const queryString = params.get('queryString');
  if (queryString) {
    for (const { name, value, isEqual, isRegex } of parsePromQLStyleMatcherLooseSafe(queryString)) {
      let op: string;
      if (isEqual) {
        op = isRegex ? '=~' : '=';
      } else {
        op = isRegex ? '!~' : '!=';
      }
      tokens.push(`label:${name}${op}${value}`);
    }
  }

  const newSearch = [existingSearch, ...tokens].filter(Boolean).join(' ');
  if (!newSearch) {
    return target;
  }

  const newParams = new URLSearchParams({ search: newSearch });
  return `${target}?${newParams.toString()}`;
}

/**
 * Redirect /alerting/list to the GMA alert or recording rules page, migrating legacy URL params.
 */
export function RedirectOldListPage() {
  const { search } = useLocation();
  return <Navigate replace to={buildListRedirectUrl(search)} />;
}

/**
 * Redirect /alerting/recently-deleted to the GMA alert rules recently-deleted page.
 */
export function RedirectOldRecentlyDeletedPage() {
  return <Navigate replace to="/alerting/rules/alert/deleted" />;
}
