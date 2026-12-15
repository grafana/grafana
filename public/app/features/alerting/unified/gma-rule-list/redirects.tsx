import { useEffect } from 'react';
import { Navigate, useLocation } from 'react-router-dom-v5-compat';
import { useAsync } from 'react-use';

import { AppEvents, type DataSourceInstanceListItem } from '@grafana/data';
import { t } from '@grafana/i18n';
import { getDataSourceInstanceList } from '@grafana/runtime';
import { getLogger } from '@grafana/runtime/unstable';
import { LoadingPlaceholder } from '@grafana/ui';
import { appEvents } from 'app/core/app_events';

import { getSearchFilterFromQuery } from '../search/rulesSearchParser';
import { withTimeout } from '../utils/promise';

import { applyLegacyParams, toPageSearch } from './shared/legacyRuleFilter';
import { type RuleKind } from './shared/ruleKind';

const TARGET_PATH: Record<RuleKind, string> = {
  alert: '/alerting/rules/alert',
  recording: '/alerting/rules/recording',
};

const DATA_SOURCE_RESOLUTION_TIMEOUT_MS = 5_000;

interface DataSourceResolution {
  items: DataSourceInstanceListItem[];
  errored: boolean;
}

/**
 * Redirects /alerting/list to the GMA alert or recording rules page. The old URL is read the way the old list reads
 * it, then converted like the old list's saved searches; filters the page can't apply are dropped with one warning.
 */
export function RedirectOldListPage() {
  const { pathname, search, hash } = useLocation();
  const { value: resolution } = useAsync(resolveDataSources, []);

  if (!resolution) {
    return <RedirectingPage />;
  }

  const nameToUid = new Map<string, string>();
  for (const item of resolution.items) {
    nameToUid.set(item.name, item.uid);
  }
  const { url, droppedKeys } = buildListRedirectUrl(search, nameToUid, {
    preserveUnknownDatasources: resolution.errored,
  });
  return (
    <>
      <DroppedFiltersToast sourceUrl={`${pathname}${search}`} droppedKeys={droppedKeys} />
      <Navigate replace to={`${url}${hash}`} />
    </>
  );
}

function RedirectingPage() {
  return <LoadingPlaceholder text={t('alerting.gma-rule-list.redirect.loading', 'Redirecting…')} />;
}

async function resolveDataSources(): Promise<DataSourceResolution> {
  try {
    // The old list resolved names against every data source, not only the default types.
    const items = await withTimeout(getDataSourceInstanceList({ all: true }), DATA_SOURCE_RESOLUTION_TIMEOUT_MS, () =>
      timedOut()
    );
    return { items, errored: false };
  } catch (error) {
    getLogger('features.alerting').logWarning('Failed to load data sources for /alerting/list redirect', {
      error: String(error),
    });
    return { items: [], errored: true };
  }
}

function timedOut(): Error {
  return new Error('Timed out resolving data sources for the /alerting/list redirect');
}

// Module-scoped so StrictMode's dev-only unmount/remount cycle — which resets any per-instance
// state — still sees the previous publish and skips the duplicate. Keyed by the source URL, so a
// later redirect from a different URL still fires even when it drops the same set of filters.
const toastedForUrl = new Set<string>();

// Exported only for tests, so each test starts with a clean slate.
export function __resetPublishedToastKeysForTests(): void {
  toastedForUrl.clear();
}

function DroppedFiltersToast({ sourceUrl, droppedKeys }: { sourceUrl: string; droppedKeys: string[] }) {
  const keys = droppedKeys.join(', ');
  useEffect(() => {
    if (!keys || toastedForUrl.has(sourceUrl)) {
      return;
    }
    toastedForUrl.add(sourceUrl);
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
  }, [keys, sourceUrl]);
  return null;
}

export function RedirectOldRecentlyDeletedPage() {
  return <Navigate replace to="/alerting/rules/alert/deleted" />;
}

export interface RedirectResult {
  url: string;
  droppedKeys: string[];
}

export interface RedirectOptions {
  /** The data source list failed to load, so names go through unchecked instead of being reported as dropped. */
  preserveUnknownDatasources?: boolean;
}

export function buildListRedirectUrl(
  locationSearch: string,
  dataSourceNameToUid: ReadonlyMap<string, string>,
  options: RedirectOptions = {}
): RedirectResult {
  const params = new URLSearchParams(locationSearch);
  // Older links wrote the Prometheus name for firing.
  if (params.get('alertState') === 'alerting') {
    params.set('alertState', 'firing');
  }
  const filter = applyLegacyParams(getSearchFilterFromQuery(params.get('search') ?? ''), params);

  const dataSourceUids = options.preserveUnknownDatasources
    ? new Map(filter.dataSourceNames.map((ref) => [ref, ref]))
    : withUidPassthrough(dataSourceNameToUid);
  const { kind, query, droppedKeys } = toPageSearch(filter, dataSourceUids);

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

/** Old URLs wrote names, but a hand-edited one may hold a UID. A name that is also another UID stays the name. */
function withUidPassthrough(nameToUid: ReadonlyMap<string, string>): Map<string, string> {
  const uids = [...nameToUid.values()].map((uid): [string, string] => [uid, uid]);
  return new Map([...uids, ...nameToUid]);
}
