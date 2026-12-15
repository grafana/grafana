import { useEffect, useState } from 'react';

import { type TargetFilter, uniqueFilters } from '../telemetry/mapEntityToFilters';
import { type ServiceTargets } from '../telemetry/useSignalTargets';

import {
  fetchErrorLogSeries,
  fetchLatencySeries,
  fetchProfileSeries,
  fetchQuietLogSeries,
  fetchTraceSeries,
  type PanelRange,
  type PanelResult,
  type PanelSeries,
} from './panelClient';
import { errorLogCountQuery, latencyP95Query, logLinesQuery, profileSelector, traceCountQuery } from './panelQueries';

type PanelSignal = 'traces' | 'metrics' | 'logs' | 'profiles';

export type PanelState =
  | { status: 'loading' }
  // No datasource is set up for the signal, or the target gives nothing to select the service by.
  | { status: 'not-configured' }
  // The telemetry configs did not load, so it is unknown whether the signal is set up.
  | { status: 'unknown'; message: string }
  | { status: 'data'; series: PanelSeries[] }
  // `empty` means the datasource answered with no points.
  | { status: 'empty' }
  | { status: 'error'; message: string; httpStatus?: number };

export type PanelStates = Record<PanelSignal, PanelState>;

const FETCHERS = {
  traces: fetchTraceSeries,
  metrics: fetchLatencySeries,
  logs: fetchErrorLogSeries,
  profiles: fetchProfileSeries,
} satisfies Record<PanelSignal, unknown>;

type Target = ServiceTargets['log'] | ServiceTargets['metric'];

/** What one signal asks its datasource. `lines` reads the stream behind an error count, for logs. */
interface Attempt {
  query: string;
  lines?: string;
}

type Input =
  | { status: 'query'; datasourceUid: string; attempt: Attempt }
  | { status: 'not-configured' }
  | { status: 'unknown'; message: string };

function input(
  target: Target,
  buildQuery: (filters: readonly TargetFilter[]) => string | undefined,
  buildLines?: (filters: readonly TargetFilter[]) => string | undefined
): Input {
  if (target.status === 'unknown') {
    return { status: 'unknown', message: target.message };
  }
  if (target.status !== 'resolved') {
    return { status: 'not-configured' };
  }
  // A filter chosen on the page that repeats one the config holds is sent once.
  const filters = uniqueFilters(target.filters);
  const query = buildQuery(filters);
  return query === undefined
    ? { status: 'not-configured' }
    : { status: 'query', datasourceUid: target.datasourceUid, attempt: { query, lines: buildLines?.(filters) } };
}

/**
 * Asks the datasource one way. For logs, a stream with lines and no errors counts as data, with a count of zero.
 * `empty` means the datasource answered with no points, and an error is returned as a result, not thrown.
 */
async function runAttempt(
  signal: PanelSignal,
  datasourceUid: string,
  { query, lines }: Attempt,
  range: PanelRange,
  abortSignal: AbortSignal
): Promise<PanelResult> {
  const result = await FETCHERS[signal](datasourceUid, query, range, abortSignal);
  if (result.status !== 'empty' || lines === undefined) {
    return result;
  }
  const quiet = await fetchQuietLogSeries(datasourceUid, lines, range, abortSignal);
  return quiet.status === 'empty' ? result : quiet;
}

// One panel. The key names everything its queries depend on, so a result that belongs to an earlier key is never
// shown for the current one, and the requests for an earlier key are aborted.
function usePanelQuery(signal: PanelSignal, source: Input, range: PanelRange): PanelState {
  const datasourceUid = source.status === 'query' ? source.datasourceUid : undefined;
  const attemptJson = source.status === 'query' ? JSON.stringify(source.attempt) : undefined;
  const { startMs, endMs } = range;
  const key = JSON.stringify([signal, datasourceUid, attemptJson, startMs, endMs]);
  const [settled, setSettled] = useState<{ key: string; state: PanelState }>();

  useEffect(() => {
    if (datasourceUid === undefined || attemptJson === undefined) {
      return;
    }
    const controller = new AbortController();
    const attempt: Attempt = JSON.parse(attemptJson);
    runAttempt(signal, datasourceUid, attempt, { startMs, endMs }, controller.signal).then(
      (state) => {
        if (!controller.signal.aborted) {
          setSettled({ key, state });
        }
      },
      (error) => {
        if (!controller.signal.aborted) {
          setSettled({
            key,
            state: { status: 'error', message: error instanceof Error ? error.message : String(error) },
          });
        }
      }
    );
    return () => controller.abort();
  }, [signal, datasourceUid, attemptJson, startMs, endMs, key]);

  if (source.status !== 'query') {
    return source;
  }
  return settled?.key === key ? settled.state : { status: 'loading' };
}

/** The query behind each of a service's four panels. */
function panelInputs(targets: ServiceTargets): Record<PanelSignal, Input> {
  return {
    traces: input(targets.trace, traceCountQuery),
    metrics: input(targets.metric, latencyP95Query),
    logs: input(targets.log, errorLogCountQuery, logLinesQuery),
    profiles: input(targets.profile, profileSelector),
  };
}

/**
 * Loads the four panel series of one service. Each panel answers on its own, so a datasource that fails or is
 * not set up leaves the other three working. A change to a signal's datasource or queries, such as the profiles
 * service name arriving, loads that panel again and shows it as loading until the new answer is in.
 */
export function usePanelSeries(targets: ServiceTargets, range: PanelRange): PanelStates {
  const inputs = panelInputs(targets);
  return {
    traces: usePanelQuery('traces', inputs.traces, range),
    metrics: usePanelQuery('metrics', inputs.metrics, range),
    logs: usePanelQuery('logs', inputs.logs, range),
    profiles: usePanelQuery('profiles', inputs.profiles, range),
  };
}
