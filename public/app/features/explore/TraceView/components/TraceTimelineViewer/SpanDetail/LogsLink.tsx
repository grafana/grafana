import { css } from '@emotion/css';
import { useEffect, useMemo, useState } from 'react';
import {
  catchError,
  concatMap,
  defaultIfEmpty,
  filter,
  from,
  map,
  type Observable,
  of,
  switchMap,
  take,
  tap,
} from 'rxjs';

import {
  CoreApp,
  type DataFrame,
  type DataQuery,
  type DataSourceApi,
  type DataSourceInstanceListItem,
  type DataSourceInstanceSettings,
  type DataSourceJsonData,
  getDefaultTimeRange,
  getTimeZone,
  type GrafanaTheme2,
  type LinkModel,
  locationUtil,
  PluginExtensionPoints,
  serializeStateToUrlParam,
  store,
  type TimeRange,
  toURLRange,
} from '@grafana/data';
import { t } from '@grafana/i18n';
import { getTraceToLogsOptions, type TraceToLogsOptionsV2 } from '@grafana/o11y-ds-frontend';
import {
  reportInteraction,
  usePluginLinks,
  getDataSourceInstance,
  useDataSourceInstanceList,
  useDataSourceInstanceSettings,
} from '@grafana/runtime';
import { FlagKeys, getFeatureFlagClient, useFlagGrafanaDynamicTraceToLogs } from '@grafana/runtime/internal';
import { usePanelContext, useStyles2, DataLinkButton, Menu } from '@grafana/ui';
import { LOGS_DRILLDOWN_APP_ID } from 'app/core/appPluginIds';
import { getNextRequestId } from 'app/features/query/state/PanelQueryRunner';

/** Persists which Loki query variation found logs for a given trace + logs datasource pair. */
const LOKI_QUERY_MATCH_STORAGE_KEY_PREFIX = 'grafana.explore.traceToLogs.lokiQueryMatch';

/** Persists which Loki datasource last returned related logs for a given trace datasource. */
export const LOKI_DATASOURCE_MATCH_STORAGE_KEY_PREFIX = 'grafana.explore.traceToLogs.lokiDatasourceMatch';

export function lokiQueryMatchStorageKey(traceDatasourceUid: string, logsDatasourceUid: string): string {
  return `${LOKI_QUERY_MATCH_STORAGE_KEY_PREFIX}.${traceDatasourceUid}.${logsDatasourceUid}`;
}

function lokiDatasourceMatchStorageKey(traceDatasourceUid: string): string {
  return `${LOKI_DATASOURCE_MATCH_STORAGE_KEY_PREFIX}.${traceDatasourceUid}`;
}

const MAX_FALLBACK_LOKI_DATASOURCES = 2;

interface Props {
  linkModel: LinkModel;
  traceDatasourceUid?: string;
  /** When true, tooltip copy refers to the whole trace rather than a span. */
  forTrace?: boolean;
  /** Options of the logs destination the link was built from. Defaults to the first configured destination. */
  traceToLogsOptions?: TraceToLogsOptionsV2;
  /**
   * When true, logs are only looked up in the link's own data source. Used when several logs destinations are
   * configured, so a destination never silently turns into a link to another one.
   */
  disableDatasourceFallback?: boolean;
}

export const LogsLinkButton = ({
  linkModel,
  traceDatasourceUid,
  forTrace,
  traceToLogsOptions,
  disableDatasourceFallback = false,
}: Props) => {
  const styles = useStyles2(getStyles);
  const { presence, resolvedLinkModel } = useHasLogs(linkModel, traceDatasourceUid, disableDatasourceFallback);

  const { settings } = useDataSourceInstanceSettings(traceDatasourceUid);

  const tooltip = useMemo(
    () => getLogsButtonTooltip(settings, presence, forTrace ? 'trace' : 'span', traceToLogsOptions),
    [forTrace, presence, settings, traceToLogsOptions]
  );

  const isLoading = presence === 'loading';

  return (
    // Below the small breakpoint the button text is hidden. Several destinations keep it, or their buttons would look
    // the same.
    <span className={forTrace || !disableDatasourceFallback ? styles : undefined}>
      <DataLinkButton
        link={resolvedLinkModel}
        buttonProps={{
          icon: isLoading ? 'spinner' : 'gf-logs',
          // Only enable once a probe has resolved a working query (or when checks are skipped).
          disabled: presence !== 'present',
          variant: presence === 'absent' ? 'secondary' : 'primary',
          fill: forTrace ? 'outline' : undefined,
          tooltip,
        }}
      ></DataLinkButton>
    </span>
  );
};

function getStyles(theme: GrafanaTheme2) {
  return css({
    [theme.breakpoints.down('sm')]: {
      span: { display: 'none' },
    },
  });
}

export const LogsLinkMenuItem = ({
  linkModel,
  traceDatasourceUid,
  traceToLogsOptions,
  disableDatasourceFallback = false,
}: Props) => {
  const { presence, resolvedLinkModel } = useHasLogs(linkModel, traceDatasourceUid, disableDatasourceFallback);

  const { settings } = useDataSourceInstanceSettings(traceDatasourceUid);

  const tooltip = useMemo(
    () => getLogsButtonTooltip(settings, presence, 'span', traceToLogsOptions),
    [presence, settings, traceToLogsOptions]
  );

  const isLoading = presence === 'loading';

  return (
    <Menu.Item
      label={resolvedLinkModel.title}
      icon={isLoading ? 'spinner' : 'gf-logs'}
      // With several destinations the tooltip is the same for each, so the label tells them apart.
      ariaLabel={disableDatasourceFallback ? `${resolvedLinkModel.title}: ${tooltip}` : tooltip}
      disabled={presence !== 'present'}
      onClick={(event: React.MouseEvent) => resolvedLinkModel.onClick?.(event)}
    />
  );
};

type LogsPresence = 'loading' | 'present' | 'absent';

type LogsCheckMatch = {
  datasourceUid: string;
  query: DataQuery;
  refId?: string;
};

type LogsCheckResult = {
  hasLogs: boolean;
  match?: LogsCheckMatch;
};

/**
 * Assume Drilldown when the app is unknown (Traces Drilldown and other plugins).
 * For other contexts, app will be defined (CoreApp value) or undefined (Explore).
 */
export function isDrilldownContext(app?: CoreApp | string): boolean {
  return app === CoreApp.Unknown;
}

/**
 * Runs the link's query against its datasource to determine whether
 * any logs exist for the span, so the button can be disabled when there is nothing to link to.
 *
 * For Loki, the link may carry an array of query variations. We probe each until one
 * returns logs and persist that match (by refId) so later spans can skip the full probe.
 * If the configured datasource has no logs, we try other Loki datasources, unless disableDatasourceFallback is set.
 * The Explore link is only enabled after a probe resolves a working query.
 */
function useHasLogs(
  linkModel: LinkModel,
  traceDatasourceUid: string | undefined,
  disableDatasourceFallback: boolean
): { presence: LogsPresence; resolvedLinkModel: LinkModel } {
  const dynamicTraceToLogsEnabled = useFlagGrafanaDynamicTraceToLogs();
  const { app } = usePanelContext();
  const inDrilldown = isDrilldownContext(app);
  const [presence, setPresence] = useState<LogsPresence>('loading');
  const [match, setMatch] = useState<LogsCheckMatch | undefined>();

  const { query, alternativeQueries, timeRange } = linkModel.interpolatedParams ?? {};

  const queryKey = alternativeQueries || query ? JSON.stringify(alternativeQueries || query) : undefined;
  const timeRangeKey = timeRange ? `${timeRange.from.valueOf()}-${timeRange.to.valueOf()}` : undefined;
  const { isLoading: isLoadingDsList, items: dsList } = useDataSourceInstanceList({ type: 'loki' });

  useEffect(() => {
    if (!query || !queryKey || !dynamicTraceToLogsEnabled) {
      setPresence('present');
      return;
    }

    // Wait for the Loki datasource list before probing fallbacks.
    if (isLoadingDsList) {
      return;
    }

    const effectiveTimeRange = timeRange ?? getDefaultTimeRange();
    const queries = Array.isArray(alternativeQueries) ? alternativeQueries : [query];

    setPresence('loading');
    setMatch(undefined);
    const subscription = checkForLogsInQueries(
      queries,
      effectiveTimeRange,
      dsList,
      traceDatasourceUid,
      disableDatasourceFallback
    ).subscribe({
      next: (result) => {
        if (result.hasLogs && result.match) {
          setMatch(result.match);
          setPresence('present');
          reportPresence('present', result.match.refId);
          return;
        }
        setPresence('absent');
      },
      // No resolved match — keep the link disabled
      error: () => setPresence('absent'),
    });

    return () => {
      subscription.unsubscribe();
    };
    // The trace view re-renders a lot on every event, including mouse over.
    // `query`/`timeRange` are intentionally omitted; their content is captured by the serialized keys.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    queryKey,
    timeRangeKey,
    isLoadingDsList,
    dsList,
    traceDatasourceUid,
    dynamicTraceToLogsEnabled,
    disableDatasourceFallback,
  ]);

  useEffect(() => {
    if (presence !== 'absent' || !dynamicTraceToLogsEnabled) {
      return;
    }
    reportPresence('absent');
  }, [dynamicTraceToLogsEnabled, presence]);

  const extensionContext = useMemo(() => {
    if (!inDrilldown || !match) {
      return undefined;
    }
    return {
      targets: remapQueriesToDatasource([match.query], match.datasourceUid),
      timeRange: (timeRange ?? getDefaultTimeRange()).raw,
      timeZone: getTimeZone(),
    };
  }, [inDrilldown, match, timeRange]);

  const { links: pluginLinks } = usePluginLinks({
    extensionPointId: PluginExtensionPoints.ExploreToolbarAction,
    context: extensionContext,
    limitPerPlugin: 1,
  });

  const resolvedLinkModel = useMemo(() => {
    if (!match) {
      return linkModel;
    }
    const drilldownPath =
      inDrilldown && dynamicTraceToLogsEnabled
        ? pluginLinks.find((link) => link.pluginId === LOGS_DRILLDOWN_APP_ID)?.path
        : undefined;
    return rewriteLinkForMatch(linkModel, match, drilldownPath);
  }, [dynamicTraceToLogsEnabled, inDrilldown, linkModel, match, pluginLinks]);

  return { presence, resolvedLinkModel };
}

function reportPresence(presence: LogsPresence, refId?: string) {
  reportInteraction('grafana_traces_trace_view_span_logs_checked', {
    logs: presence === 'present',
    refId,
  });
}

function getStoredLokiQueryMatch(
  traceDatasourceUid: string | undefined,
  logsDatasourceUid: string
): string | undefined {
  if (!traceDatasourceUid) {
    return undefined;
  }
  return store.get(lokiQueryMatchStorageKey(traceDatasourceUid, logsDatasourceUid)) ?? undefined;
}

function setStoredLokiQueryMatch(
  traceDatasourceUid: string | undefined,
  logsDatasourceUid: string,
  refId: string
): void {
  if (!traceDatasourceUid) {
    return;
  }
  store.set(lokiQueryMatchStorageKey(traceDatasourceUid, logsDatasourceUid), refId);
}

function getStoredLokiDatasourceMatch(traceDatasourceUid: string | undefined): string | undefined {
  if (!traceDatasourceUid) {
    return undefined;
  }
  return store.get(lokiDatasourceMatchStorageKey(traceDatasourceUid)) ?? undefined;
}

function setStoredLokiDatasourceMatch(traceDatasourceUid: string | undefined, logsDatasourceUid: string): void {
  if (!traceDatasourceUid) {
    return;
  }
  store.set(lokiDatasourceMatchStorageKey(traceDatasourceUid), logsDatasourceUid);
}

function remapQueriesToDatasource(queries: DataQuery[], datasourceUid: string, datasourceType?: string): DataQuery[] {
  return queries.map((q) => ({
    ...q,
    datasource: {
      ...(typeof q.datasource === 'object' ? q.datasource : {}),
      uid: datasourceUid,
      ...(datasourceType ? { type: datasourceType } : {}),
    },
  }));
}

/**
 * Datasources to probe for Loki multi-query links:
 * 1. previously successful Loki datasource alone (discovery already ran — do not rediscover)
 * 2. otherwise the link's configured datasource, then up to MAX_FALLBACK_LOKI_DATASOURCES others
 * With datasource fallback disabled, only the link's configured datasource is probed.
 */
function getLokiDatasourcesToTry(
  primaryUid: string | undefined,
  dsList: DataSourceInstanceListItem[],
  traceDatasourceUid: string | undefined,
  disableDatasourceFallback: boolean
): string[] {
  if (disableDatasourceFallback) {
    return primaryUid ? [primaryUid] : [];
  }

  const otherUids = dsList
    .filter((ds) => ds.type === 'loki')
    .map((ds) => ds.uid)
    .filter((uid) => uid !== primaryUid)
    .slice(0, MAX_FALLBACK_LOKI_DATASOURCES);

  const storedUid = getStoredLokiDatasourceMatch(traceDatasourceUid);
  // A stored datasource means discovery already found a working Loki; only re-check that one.
  if (storedUid && (storedUid === primaryUid || otherUids.includes(storedUid))) {
    return [storedUid];
  }

  const uids: string[] = [];
  if (primaryUid) {
    uids.push(primaryUid);
  }
  for (const uid of otherUids) {
    if (!uids.includes(uid)) {
      uids.push(uid);
    }
  }

  return uids;
}

/**
 * Checks whether logs exist for any of the given queries.
 * When a prior successful Loki datasource is stored, only that datasource is re-checked —
 * discovery already ran, so empty results mean logs are absent rather than that we should probe
 * other datasources again. Within that datasource, a prior successful query variation is tried
 * first but falls through to the other naming conventions (see probeForMatchingQuery), since
 * different services behind the same datasource pair can log under different field names.
 * The first match (of either a fresh probe or a fallback) is stored for future checks.
 */
function checkForLogsInQueries(
  queries: DataQuery[],
  timeRange: TimeRange,
  dsList: DataSourceInstanceListItem[],
  traceDatasourceUid: string | undefined,
  disableDatasourceFallback: boolean
): Observable<LogsCheckResult> {
  if (queries.length === 0) {
    return of({ hasLogs: false });
  }

  // Single-query links (non-Loki variants / custom) keep the original single-datasource check.
  if (queries.length === 1) {
    const query = queries[0];
    return checkForLogs(query, timeRange).pipe(
      map((hasLogs) => {
        if (!hasLogs || !query.datasource?.uid) {
          return { hasLogs: false };
        }
        return {
          hasLogs: true,
          match: { datasourceUid: query.datasource.uid, query },
        };
      })
    );
  }

  const primaryUid = queries.find((q) => q.datasource?.uid)?.datasource?.uid;
  const datasourcesToTry = getLokiDatasourcesToTry(primaryUid, dsList, traceDatasourceUid, disableDatasourceFallback);

  return from(datasourcesToTry).pipe(
    concatMap((datasourceUid) => {
      const dsQueries = remapQueriesToDatasource(queries, datasourceUid, 'loki');
      return probeForMatchingQuery(dsQueries, timeRange, datasourceUid, traceDatasourceUid).pipe(
        map((match) => (match ? { datasourceUid, query: match, refId: match.refId } : undefined)),
        catchError(() => of(undefined))
      );
    }),
    filter((match) => match != null),
    take(1),
    tap((match) => {
      if (match.query.refId) {
        setStoredLokiQueryMatch(traceDatasourceUid, match.datasourceUid, match.query.refId);
      }
      // The stored datasource drives fallback discovery, so a destination bound to its own datasource must not set it.
      if (!disableDatasourceFallback) {
        setStoredLokiDatasourceMatch(traceDatasourceUid, match.datasourceUid);
      }
    }),
    map((match) => ({ hasLogs: true, match })),
    defaultIfEmpty({ hasLogs: false })
  );
}

/**
 * Probes query variations against a single datasource.
 * When a stored refId exists for that datasource, that variation (plus its no-span-id fallback)
 * is tried first — but different services behind the same datasource pair can log under a
 * different field-naming convention, so an empty result falls through to the remaining variations
 * rather than being taken as proof that this span/trace has no logs.
 */
function probeForMatchingQuery(
  queries: DataQuery[],
  timeRange: TimeRange,
  logsDatasourceUid: string,
  traceDatasourceUid?: string
): Observable<DataQuery | undefined> {
  const storedRefId = getStoredLokiQueryMatch(traceDatasourceUid, logsDatasourceUid);
  const storedQuery = storedRefId ? queries.find((q) => q.refId === storedRefId) : undefined;

  const queriesToProbe = storedQuery
    ? [...addNoSpanIdFallback(storedQuery), ...queries.filter((q) => q !== storedQuery)]
    : queries;

  return from(queriesToProbe).pipe(
    concatMap((query) =>
      checkForLogs(query, timeRange).pipe(
        map((hasLogs) => (hasLogs ? query : undefined)),
        // Skip variants that error so later naming conventions can still be tried (discovery only).
        catchError(() => of(undefined))
      )
    ),
    filter((match): match is DataQuery => match != null),
    take(1),
    defaultIfEmpty(undefined)
  );
}

function rewriteLinkForMatch(linkModel: LinkModel, match: LogsCheckMatch, drilldownPath?: string): LinkModel {
  // Narrow the destination to the successful query variation (and datasource, when it differs from config).
  const matchedQueries = remapQueriesToDatasource([match.query], match.datasourceUid);
  const href = drilldownPath
    ? locationUtil.assureBaseUrl(drilldownPath)
    : rebuildExploreHref(linkModel, matchedQueries, match.datasourceUid);

  // Mutate the original interpolatedParams object so Explore split onClick
  // (closed over that reference) uses the matched query and datasource.
  if (linkModel.interpolatedParams) {
    linkModel.interpolatedParams.query = matchedQueries[0];
    linkModel.href = href;
  }

  return {
    ...linkModel,
    href,
    target: '_blank',
  };
}

function rebuildExploreHref(linkModel: LinkModel, queries: DataQuery[], datasourceUid: string): string {
  const timeRange = linkModel.interpolatedParams?.timeRange;
  try {
    return locationUtil.assureBaseUrl(
      `/explore?left=${encodeURIComponent(
        serializeStateToUrlParam({
          ...(timeRange?.raw ? { range: toURLRange(timeRange.raw) } : {}),
          datasource: datasourceUid,
          queries,
        })
      )}`
    );
  } catch {
    return linkModel.href;
  }
}

/**
 * Adds a fallback query for environments where there is a trace_id filter but no span_id filter.
 *
 * getQueryForLoki produces two shapes that can carry a span_id constraint:
 * - line-contains: two line filters, `|= "<traceId>" |= "<spanId>"` — the span_id one is always last.
 * - structured (default/job): a single field filter, `| <field>="<spanId>"`.
 */
export function addNoSpanIdFallback(query: DataQuery) {
  if ('expr' in query === false || typeof query.expr !== 'string') {
    return [query];
  }
  const lineFilterCount = query.expr.match(/\|=/g)?.length ?? 0;
  if (lineFilterCount < 2 && !query.expr.toLowerCase().includes('span')) {
    return [query];
  }
  const spanIdFilter = /\s*\|\s*(?:span_?id|otel_span_id)\b\s*=\s*"(?:\\.|[^"\\])*"/gi;

  const fallbackExpr =
    lineFilterCount >= 2
      ? query.expr.slice(0, query.expr.lastIndexOf('|=')).trimEnd()
      : query.expr.replace(spanIdFilter, '');

  return [query, { ...query, expr: fallbackExpr }];
}

function checkForLogs(query: DataQuery, timeRange: TimeRange): Observable<boolean> {
  if (!query.datasource) {
    return of(false);
  }

  // Resolving the datasource is async, and `query` can return either an Observable
  // or a Promise, so normalize both with `from`. Returning an Observable lets the
  // caller unsubscribe to cancel the request while it's still in flight.
  return from(getDataSourceInstance(query.datasource)).pipe(
    switchMap((datasource) => from(datasource.query(getRequest(query, timeRange, datasource)))),
    map((response) => {
      const series: DataFrame[] = response.data ?? [];
      return series.some((frame) => frame.length > 0);
    })
  );
}

export function getLogsButtonCTA(
  settings: DataSourceInstanceSettings<DataSourceJsonData> | undefined,
  type: 'trace' | 'span'
) {
  const defaultCTA = t('explore.span-detail-link-buttons.related-logs', 'Related logs');
  if (!settings) {
    return defaultCTA;
  }

  if (getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaDynamicTraceToLogs, false)) {
    return type === 'trace'
      ? t('explore.span-detail-link-buttons.logs-for-this-trace.button', 'Logs for this trace')
      : t('explore.span-detail-link-buttons.logs-for-this-span.button', 'Logs for this span');
  }

  const options = getTraceToLogsOptions(settings.jsonData);
  if (options?.filterBySpanID && type === 'span') {
    return t('explore.span-detail-link-buttons.logs-for-this-span.button', 'Logs for this span');
  }
  if (options?.filterByTraceID) {
    return t('explore.span-detail-link-buttons.logs-for-this-trace.button', 'Logs for this trace');
  }

  return defaultCTA;
}

export function getLogsButtonTooltip(
  settings: DataSourceInstanceSettings<DataSourceJsonData> | undefined,
  presence: LogsPresence,
  type: 'span' | 'trace' = 'span',
  traceToLogsOptions?: TraceToLogsOptionsV2
) {
  const defaultCTA = t(
    'explore.span-detail-link-buttons.related-logs-tooltip',
    'View related logs using the trace data source configuration.'
  );
  if (!settings) {
    return defaultCTA;
  }

  if (getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaDynamicTraceToLogs, false)) {
    if (presence !== 'absent') {
      return t('explore.span-detail-link-buttons.logs-for-this-trace.logs-found-tooltip', 'See related logs');
    }
    return type === 'trace'
      ? t(
          'explore.span-detail-link-buttons.logs-for-this-trace.no-logs-found-tooltip',
          'No matching logs found for this trace'
        )
      : t(
          'explore.span-detail-link-buttons.logs-for-this-span.no-logs-found-tooltip',
          'No matching logs found for this span'
        );
  }

  const options = traceToLogsOptions ?? getTraceToLogsOptions(settings.jsonData);

  if (presence === 'absent') {
    if (type === 'trace') {
      return t(
        'explore.span-detail-link-buttons.logs-for-this-trace.no-logs-tooltip',
        'No logs found for this trace using the trace data source configuration.'
      );
    }
    if (options?.filterBySpanID) {
      return t(
        'explore.span-detail-link-buttons.logs-for-this-span.no-logs-tooltip',
        'No logs found for this span using the trace data source configuration.'
      );
    }
    if (options?.filterByTraceID) {
      return t(
        'explore.span-detail-link-buttons.logs-for-this-trace.no-logs-tooltip',
        'No logs found for this trace using the trace data source configuration.'
      );
    }
    return t(
      'explore.span-detail-link-buttons.related-logs-no-logs-tooltip',
      'No related logs found using the trace data source configuration.'
    );
  }

  if (type === 'trace') {
    return t(
      'explore.span-detail-link-buttons.logs-for-this-trace.tooltip',
      'See logs related to this trace using the trace data source configuration.'
    );
  }
  if (options?.filterBySpanID) {
    return t(
      'explore.span-detail-link-buttons.logs-for-this-span.tooltip',
      'See logs related to this span using the trace data source configuration.'
    );
  }
  if (options?.filterByTraceID) {
    return t(
      'explore.span-detail-link-buttons.logs-for-this-trace.tooltip',
      'See logs related to this trace using the trace data source configuration.'
    );
  }

  return defaultCTA;
}

function getRequest(query: DataQuery, timeRange: TimeRange, datasource: DataSourceApi) {
  const request = {
    requestId: getNextRequestId(),
    app: CoreApp.Explore,
    targets: [query],
    range: timeRange,
    timezone: 'browser',
    interval: '1m',
    intervalMs: 60000,
    maxDataPoints: 1,
    scopedVars: {},
    startTime: Date.now(),
  };

  if (datasource.type === 'loki') {
    const target = { ...query, maxLines: 1 };
    request.targets = [target];
  }

  return request;
}
