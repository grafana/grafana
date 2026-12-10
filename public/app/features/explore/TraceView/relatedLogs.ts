import ansicolor from 'ansicolor';
import { createContext, useEffect, useMemo, useState } from 'react';
import { catchError, concat, defer, from, last, map, type Observable, of, reduce, switchMap, tap } from 'rxjs';

import {
  CoreApp,
  type DataFrame,
  type DataQuery,
  type DataSourceInstanceSettings,
  LogLevel,
  textUtil,
  type TimeRange,
  toUtc,
} from '@grafana/data';
import { t } from '@grafana/i18n';
import { type TraceToLogsOptionsV2 } from '@grafana/o11y-ds-frontend';
import { getDataSourceInstance, getTemplateSrv } from '@grafana/runtime';
import { getMessageFromError } from 'app/core/utils/errors';
import { parseLogsFrame } from 'app/features/logs/logsFrame';
import { getLogLevel, getLogLevelFromKey } from 'app/features/logs/utils';
import { getNextRequestId } from 'app/features/query/state/PanelQueryRunner';

import { getVariableUsageInfo } from '../utils/links';

import { isErrorSpan } from './components/TraceTimelineViewer/utils';
import { getTraceToLogsSpanQuery, getTraceToLogsScopeKey, TRACE_SPAN_ID_FIELD_VARIANTS } from './components/logsLink';
import { type Trace, type TraceSpan } from './components/types/trace';
import { scopedVarsFromSpan } from './createSpanLink';
import { getTimeRangeFromTimestamps, scopedVarsFromTrace, timeShiftToMs } from './createTraceLink';

const MAX_SCOPES = 20;
const PREVIEW_LIMIT = 50;
const TRACE_ID_FIELDS = TRACE_SPAN_ID_FIELD_VARIANTS.map(({ trace }) => trace);
const SPAN_ID_FIELDS = TRACE_SPAN_ID_FIELD_VARIANTS.map(({ span }) => span);

export interface SpanRelatedLogs {
  count: number;
  errorCount: number;
  partial: boolean;
  refId?: string;
  rows: Array<{ key: string; timeMs: number; level: LogLevel; message: string }>;
}

export interface TraceRelatedLogs {
  status: 'loading' | 'done' | 'error';
  spans: Map<string, SpanRelatedLogs>;
  incomplete: Set<string>;
  unassignedCount: number;
  timeRange: TimeRange;
  error?: string;
  getSpanQuery: (span: TraceSpan, refId?: string) => DataQuery | undefined;
}

interface Scope {
  queries: DataQuery[];
  spanIDs: string[];
}

interface ScopeResult {
  frames: DataFrame[];
  query?: DataQuery;
  truncated?: boolean;
  error?: string;
}

interface Lookup {
  scopes: Scope[];
  maxLines?: number;
  relatedLogs: TraceRelatedLogs;
}

export const RelatedLogsContext = createContext<TraceRelatedLogs | undefined>(undefined);

export function useRelatedLogs(
  enabled: boolean,
  trace: Trace,
  settings?: DataSourceInstanceSettings,
  options?: TraceToLogsOptionsV2
): TraceRelatedLogs | undefined {
  const lookup = useMemo(
    () => (enabled && settings && options ? getLookup(trace, settings, options) : undefined),
    [enabled, trace, settings, options]
  );
  const [state, setState] = useState<{ lookup: Lookup; relatedLogs: TraceRelatedLogs }>();

  useEffect(() => {
    if (!lookup) {
      return;
    }
    const subscription = findRelatedLogs(lookup.scopes, lookup.relatedLogs.timeRange, lookup.maxLines).subscribe(
      (results) => setState({ lookup, relatedLogs: assignRelatedLogs(trace, lookup, results) })
    );
    return () => subscription.unsubscribe();
  }, [lookup, trace]);

  return lookup && state?.lookup === lookup ? state.relatedLogs : lookup?.relatedLogs;
}

export function isErrorLogLevel(level: LogLevel): boolean {
  return level === LogLevel.error || level === LogLevel.critical;
}

export function getRelatedLogsLabel({ count, errorCount, partial }: SpanRelatedLogs): string {
  const logs = t('explore.related-logs.count', '', {
    count,
    value: partial ? `${count}+` : count,
    defaultValue_one: '{{value}} related log',
    defaultValue_other: '{{value}} related logs',
  });
  return errorCount > 0
    ? `${logs}, ${t('explore.related-logs.error-count', '{{errorCount}} with error severity', { errorCount })}`
    : logs;
}

export function getRelatedLogsSummary(trace: Trace, relatedLogs: TraceRelatedLogs): string {
  if (relatedLogs.status !== 'done') {
    return relatedLogs.status === 'loading'
      ? t('explore.related-logs.loading', 'Loading related logs...')
      : t('explore.related-logs.summary.error', 'Could not load related logs: {{error}}', {
          error: relatedLogs.error,
          interpolation: { escapeValue: false },
        });
  }
  const { spans, unassignedCount, incomplete } = relatedLogs;
  const errorSpans = trace.spans.filter((span) => spans.get(span.spanID)?.errorCount);
  const notMarked = errorSpans.filter((span) => !isErrorSpan(span)).length;
  const sentences = [];

  if (errorSpans.length > 0) {
    const errors = t('explore.related-logs.summary.error-spans', '', {
      count: errorSpans.length,
      defaultValue_one: '{{count}} span has error logs',
      defaultValue_other: '{{count}} spans have error logs',
    });
    const unmarked = t('explore.related-logs.summary.not-marked', '', {
      count: notMarked,
      defaultValue_one: '{{count}} is not marked as an error',
      defaultValue_other: '{{count}} are not marked as errors',
    });
    sentences.push(notMarked > 0 ? `${errors}; ${unmarked}.` : `${errors}.`);
  } else if (spans.size > 0) {
    sentences.push(
      t('explore.related-logs.summary.spans-with-logs', '', {
        count: spans.size,
        defaultValue_one: '{{count}} span has related logs, none with error severity.',
        defaultValue_other: '{{count}} spans have related logs, none with error severity.',
      })
    );
  } else if (unassignedCount === 0) {
    sentences.push(t('explore.related-logs.summary.empty', 'No related logs found for this trace.'));
  }
  if (unassignedCount > 0) {
    sentences.push(
      t('explore.related-logs.summary.unassigned', '', {
        count: unassignedCount,
        defaultValue_one: '{{count}} related log has no matching span ID.',
        defaultValue_other: '{{count}} related logs have no matching span ID.',
      })
    );
  }
  if (incomplete.size > 0 || [...spans.values()].some((entry) => entry.partial)) {
    sentences.push(t('explore.related-logs.summary.partial', 'Some spans may have more related logs than shown.'));
  }
  return sentences.join(' ');
}

function getLookup(
  trace: Trace,
  settings: DataSourceInstanceSettings,
  options: TraceToLogsOptionsV2
): Lookup | undefined {
  const getQueries = (span: TraceSpan, forSpan: boolean): DataQuery[] | undefined => {
    const { query, tags } = getTraceToLogsSpanQuery(span, settings, options, {
      filterBySpanId: forSpan,
      combineIdFields: !forSpan,
    });
    const datasource = { type: settings.type, uid: settings.uid };
    const queries = (Array.isArray(query) ? query : query ? [query] : []).map((item) => ({ ...item, datasource }));
    const scopedVars = {
      ...scopedVarsFromTrace(trace.duration, trace.traceName, trace.traceID),
      ...(forSpan ? scopedVarsFromSpan(span) : {}),
      __tags: { text: t('explore.legacy-create-span-link-factory.text.tags', 'Tags'), value: tags },
    };
    if (!queries.length || !queries.every((item) => getVariableUsageInfo(item, scopedVars).allVariablesDefined)) {
      return undefined;
    }
    const escape = (value: unknown) => JSON.stringify(String(value)).slice(1, -1);
    return queries.map((item) => JSON.parse(getTemplateSrv().replace(JSON.stringify(item), scopedVars, escape)));
  };

  const groups = new Map<string, { span: TraceSpan; spanIDs: string[] }>();
  for (const span of trace.spans) {
    const key = getTraceToLogsScopeKey(span, options);
    const group = groups.get(key) ?? { span, spanIDs: [] };
    group.spanIDs.push(span.spanID);
    groups.set(key, group);
  }
  const scopes = [...groups.values()].slice(0, MAX_SCOPES).flatMap(({ span, spanIDs }) => {
    const queries = getQueries(span, false);
    return queries ? [{ queries, spanIDs }] : [];
  });
  if (!scopes.length) {
    return undefined;
  }

  const shift = { startMs: timeShiftToMs(options.spanStartTimeShift), endMs: timeShiftToMs(options.spanEndTimeShift) };
  const isSplunk = settings.type === 'grafana-splunk-datasource';
  return {
    scopes,
    maxLines: settings.type === 'loki' ? Math.min(1000, Math.max(100, Math.floor(2000 / scopes.length))) : undefined,
    relatedLogs: {
      status: 'loading',
      spans: new Map(),
      incomplete: new Set(),
      unassignedCount: 0,
      timeRange: getTimeRangeFromTimestamps(trace.startTime, trace.duration, shift, isSplunk),
      getSpanQuery: (span, refId) => {
        const queries = getQueries(span, true);
        return queries?.find((query) => query.refId === refId) ?? (queries?.length === 1 ? queries[0] : undefined);
      },
    },
  };
}

function findRelatedLogs(scopes: Scope[], range: TimeRange, maxLines?: number): Observable<ScopeResult[]> {
  const results: ScopeResult[] = scopes.map(() => ({ frames: [] }));
  const search = (variants: (queries: DataQuery[]) => DataQuery[]) =>
    defer(() => {
      const pending = scopes.flatMap(({ queries }, scope) =>
        results[scope].query ? [] : variants(queries).map((query) => ({ scope, query, key: JSON.stringify(query) }))
      );
      const keys = [...new Set(pending.map(({ key }) => key))];
      if (!keys.length) {
        return of();
      }
      const targets = keys.map((key, index): DataQuery => ({ ...JSON.parse(key), refId: String(index), maxLines }));
      return runQueries(targets, range).pipe(
        tap(({ frames, errors }) => {
          for (const { scope, query, key } of pending) {
            const refId = String(keys.indexOf(key));
            const found = frames.filter((frame) => frame.refId === refId);
            const rows = found.reduce((count, frame) => count + frame.length, 0);
            const limit = maxLines ?? found[0]?.meta?.limit;
            const error = errors[refId] ?? errors[''];
            if (results[scope].query) {
              continue;
            }
            if (error !== undefined) {
              results[scope].error = error;
            } else if (rows > 0) {
              const matched = { ...query, refId: getMatchedRefId(query.refId, found) };
              results[scope] = { frames: found, query: matched, truncated: limit !== undefined && rows >= limit };
            }
          }
        })
      );
    });

  return concat(
    search((queries) => queries.slice(0, 1)),
    search((queries) => queries.slice(1))
  ).pipe(reduce(() => results, results));
}

function runQueries(
  targets: DataQuery[],
  range: TimeRange
): Observable<{ frames: DataFrame[]; errors: Record<string, string> }> {
  return from(getDataSourceInstance(targets[0].datasource)).pipe(
    switchMap((datasource) =>
      from(
        datasource.query({
          requestId: getNextRequestId(),
          app: CoreApp.Unknown,
          targets,
          range,
          timezone: 'browser',
          interval: '1s',
          intervalMs: 1000,
          scopedVars: {},
          startTime: Date.now(),
          hideFromInspector: true,
        })
      )
    ),
    last(),
    map(({ data, error, errors = error ? [error] : [] }) => ({
      frames: data,
      errors: Object.fromEntries(errors.map((item) => [item.refId ?? '', item.message ?? ''])),
    })),
    catchError((error) => of({ frames: [], errors: { '': getMessageFromError(error) } }))
  );
}

function assignRelatedLogs(trace: Trace, { scopes, relatedLogs }: Lookup, results: ScopeResult[]): TraceRelatedLogs {
  const traceID = normalizeId(trace.traceID);
  const spanIDs = new Map(trace.spans.map((span) => [normalizeId(span.spanID), span.spanID]));
  const spans = new Map<string, SpanRelatedLogs>();
  const parsed = new Map<DataFrame, ReturnType<typeof parseRows>>();
  const seen = new Set<string>();
  const complete = new Set<string>();
  let unassignedCount = 0;

  results.forEach(({ frames, query, truncated, error }, scope) => {
    const queryHasTraceID = JSON.stringify(query ?? {}).includes(trace.traceID);
    let unlinked = false;
    for (const frame of frames) {
      const rows = parsed.get(frame) ?? parseRows(frame);
      parsed.set(frame, rows);
      for (const row of rows) {
        if (row.traceID ? normalizeId(row.traceID) !== traceID : !queryHasTraceID) {
          continue;
        }
        const spanID = row.spanID ? spanIDs.get(normalizeId(row.spanID)) : undefined;
        unlinked ||= !spanID;
        if (seen.has(row.log.key)) {
          continue;
        }
        seen.add(row.log.key);
        if (!spanID) {
          unassignedCount++;
          continue;
        }
        const entry = spans.get(spanID) ?? { count: 0, errorCount: 0, partial: false, refId: query?.refId, rows: [] };
        spans.set(spanID, entry);
        entry.count++;
        entry.errorCount += isErrorLogLevel(row.log.level) ? 1 : 0;
        entry.partial ||= Boolean(truncated);
        entry.rows.push(row.log);
      }
    }
    if (error === undefined && !truncated && !unlinked) {
      scopes[scope].spanIDs.forEach((spanID) => complete.add(spanID));
    }
  });

  for (const entry of spans.values()) {
    const preview = entry.rows
      .sort((a, b) => Number(isErrorLogLevel(b.level)) - Number(isErrorLogLevel(a.level)) || a.timeMs - b.timeMs)
      .slice(0, PREVIEW_LIMIT);
    entry.rows = preview.sort((a, b) => a.timeMs - b.timeMs);
  }

  const failed = results.every((result) => result.error !== undefined);
  return {
    ...relatedLogs,
    status: failed ? 'error' : 'done',
    error: failed ? results[0]?.error : undefined,
    spans,
    incomplete: new Set(trace.spans.map((span) => span.spanID).filter((spanID) => !complete.has(spanID))),
    unassignedCount,
  };
}

function parseRows(frame: DataFrame) {
  const logsFrame = parseLogsFrame(frame);
  if (!logsFrame) {
    return [];
  }
  const labels = logsFrame.getLogFrameLabelsAsLabels();
  const fields = new Map(frame.fields.map((field) => [field.name, field]));
  const getID = (index: number, names: string[]) => {
    const value = names.map((name) => labels?.[index]?.[name] || fields.get(name)?.values[index]).find(Boolean);
    return value === undefined ? undefined : String(value);
  };

  return Array.from({ length: frame.length }, (_, index) => {
    const body: unknown = logsFrame.bodyField.values[index] ?? '';
    const raw = typeof body === 'string' ? body : JSON.stringify(body);
    const message = textUtil.hasAnsiCodes(raw) ? ansicolor.strip(raw) : raw;
    const levelKey =
      logsFrame.severityField?.values[index] || (labels?.[index]?.detected_level ?? labels?.[index]?.level);
    const time = logsFrame.timeField.values[index];
    const nanos = logsFrame.timeNanosecondField?.values[index] ?? logsFrame.timeField.nanos?.[index] ?? '';
    const spanID = getID(index, SPAN_ID_FIELDS);
    return {
      traceID: getID(index, TRACE_ID_FIELDS),
      spanID,
      log: {
        key: `${time}:${nanos}\u0000${message}\u0000${spanID ?? ''}`,
        timeMs: typeof time === 'number' ? time : toUtc(time).valueOf(),
        level:
          typeof levelKey === 'string' || typeof levelKey === 'number'
            ? getLogLevelFromKey(levelKey)
            : getLogLevel(message),
        message,
      },
    };
  });
}

function getMatchedRefId(refId: string, frames: DataFrame[]): string {
  const labels = frames.flatMap((frame) => parseLogsFrame(frame)?.getLogFrameLabelsAsLabels() ?? []);
  const field = TRACE_ID_FIELDS.find((name) => labels.some((rowLabels) => rowLabels[name]));
  return field && (refId === 't2l:default' || refId === 't2l:job') ? `${refId}:${field}` : refId;
}

function normalizeId(id: string): string {
  return id.trim().toLowerCase().replace(/^0+/, '');
}
