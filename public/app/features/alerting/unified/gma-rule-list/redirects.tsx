import { useEffect, useRef } from 'react';
import { Navigate, useLocation } from 'react-router-dom-v5-compat';
import { useAsync } from 'react-use';

import { AppEvents } from '@grafana/data';
import { t } from '@grafana/i18n';
import { getDataSourceInstanceList } from '@grafana/runtime';
import { getLogger } from '@grafana/runtime/unstable';
import { LoadingPlaceholder } from '@grafana/ui';
import { appEvents } from 'app/core/app_events';

import { getSearchFilterFromQuery } from '../search/rulesSearchParser';
import { withTimeout } from '../utils/promise';

import { applyLegacyParams, convertLegacyFilter } from './shared/legacyRuleFilter';
import { type RuleKind } from './shared/ruleKind';

const TARGET_PATH: Record<RuleKind, string> = {
  alert: '/alerting/rules/alert',
  recording: '/alerting/rules/recording',
};

const DATA_SOURCE_TIMEOUT_MS = 5_000;

/** Redirects /alerting/list to the GMA alert or recording rules page, warning once about the filters it drops. */
export function RedirectOldListPage() {
  const { search, hash } = useLocation();
  const { loading, value: dataSourceUids } = useAsync(getDataSourceUidsByName, []);

  if (loading) {
    return <LoadingPlaceholder text={t('alerting.gma-rule-list.redirect.loading', 'Redirecting…')} />;
  }

  const { url, droppedKeys } = buildListRedirectUrl(search, dataSourceUids);
  return (
    <>
      <DroppedFiltersToast droppedKeys={droppedKeys} />
      <Navigate replace to={`${url}${hash}`} />
    </>
  );
}

/** UIDs map to themselves for hand-edited URLs; a name wins over an equal UID. `undefined` when loading fails. */
async function getDataSourceUidsByName(): Promise<Map<string, string> | undefined> {
  try {
    // The old list resolved names against every data source type.
    const dataSources = await withTimeout(
      getDataSourceInstanceList({ all: true }),
      DATA_SOURCE_TIMEOUT_MS,
      () => new Error('Timed out loading data sources for the /alerting/list redirect')
    );
    return new Map([
      ...dataSources.map(({ uid }): [string, string] => [uid, uid]),
      ...dataSources.map(({ name, uid }): [string, string] => [name, uid]),
    ]);
  } catch (error) {
    getLogger('features.alerting').logWarning('Failed to load data sources for /alerting/list redirect', {
      error: String(error),
    });
    return undefined;
  }
}

function DroppedFiltersToast({ droppedKeys }: { droppedKeys: string[] }) {
  const keys = droppedKeys.join(', ');
  // StrictMode runs effects twice in development; the ref survives that.
  const shown = useRef(false);
  useEffect(() => {
    if (!keys || shown.current) {
      return;
    }
    shown.current = true;
    appEvents.publish({
      type: AppEvents.alertWarning.name,
      payload: [
        t(
          'alerting.gma-rule-list.redirect.dropped-filters',
          'The following filters are no longer supported and were removed: {{keys}}',
          { keys }
        ),
      ],
    });
  }, [keys]);
  return null;
}

/** Without `dataSourceUids`, data source values go through unchecked. */
export function buildListRedirectUrl(
  locationSearch: string,
  dataSourceUids: ReadonlyMap<string, string> | undefined
): { url: string; droppedKeys: string[] } {
  const params = new URLSearchParams(locationSearch);
  const filter = applyLegacyParams(getSearchFilterFromQuery(params.get('search') ?? ''), params);

  const { kind, query, droppedKeys } = convertLegacyFilter(
    filter,
    dataSourceUids ?? new Map(filter.dataSourceNames.map((ref) => [ref, ref]))
  );

  const outParams = new URLSearchParams();
  if (query) {
    outParams.set('search', query);
  }
  if (params.get('view') === 'list') {
    outParams.set('view', 'list');
  }
  const qs = outParams.toString();
  return { url: qs ? `${TARGET_PATH[kind]}?${qs}` : TARGET_PATH[kind], droppedKeys };
}

export function RedirectOldRecentlyDeletedPage() {
  return <Navigate replace to="/alerting/rules/alert/deleted" />;
}
