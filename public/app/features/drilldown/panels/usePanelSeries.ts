import { useEffect, useState } from 'react';

import { type TargetFilter } from '../telemetry/mapEntityToFilters';
import { type StepMeta, uniqueFilters } from '../telemetry/stepPlan';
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
import { selectorText } from './selectorText';

export type PanelSignal = 'traces' | 'metrics' | 'logs' | 'profiles';

export type PanelState =
  | { status: 'loading' }
  // No datasource is set up for the signal, or the target gives nothing to select the service by.
  | { status: 'not-configured' }
  // The telemetry configs did not load, so it is unknown whether the signal is set up.
  | { status: 'unknown'; message: string }
  // `selector` is the selector that found the data, or the one that failed. `step` says which step it was.
  | { status: 'data'; series: PanelSeries[]; selector?: string; step?: MatchedStep }
  // `empty` means the datasource answered with no points. `tried` lists the selectors it was asked, in order.
  | { status: 'empty'; tried?: string[] }
  | { status: 'error'; message: string; httpStatus?: number; selector?: string };

/** The step that found the data, and the steps tried up to it, so a panel can say its query was relaxed. */
export interface MatchedStep {
  /** The position in try order, from zero. */
  index: number;
  meta: StepMeta;
  /** The selector the step sent, as text. */
  selector: string;
  /** The steps tried, in order, ending with this one. */
  tried: StepMeta[];
}

export type PanelStates = Record<PanelSignal, PanelState>;

export const FETCHERS = {
  traces: fetchTraceSeries,
  metrics: fetchLatencySeries,
  logs: fetchErrorLogSeries,
  profiles: fetchProfileSeries,
} satisfies Record<PanelSignal, unknown>;

type Target = ServiceTargets['log'] | ServiceTargets['metric'];

/** One way to ask a datasource for a service. `lines` reads the stream behind an error count, for logs. */
export interface Attempt {
  query: string;
  selector: string;
  /** The filters the query was built from, so a reader can compare one attempt with another. */
  filters: TargetFilter[];
  /** What the step changes from the full label set. */
  meta: StepMeta;
  lines?: string;
}

export type Input =
  | { status: 'query'; datasourceUid: string; attempts: Attempt[] }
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
  const alternatives = 'alternatives' in target ? (target.alternatives ?? []) : [];
  const attempts: Attempt[] = [];
  [target.filters, ...alternatives].forEach((all, index) => {
    // A filter chosen on the page that repeats one the config holds is sent once.
    const filters = uniqueFilters(all);
    const query = buildQuery(filters);
    // A selector the config and an alternative share is asked once.
    if (query !== undefined && !attempts.some((attempt) => attempt.query === query)) {
      attempts.push({
        query,
        selector: selectorText(filters),
        filters,
        meta: target.steps?.[index] ?? { kind: 'full', dropped: [] },
        lines: buildLines?.(filters),
      });
    }
  });
  return attempts.length > 0
    ? { status: 'query', datasourceUid: target.datasourceUid, attempts }
    : { status: 'not-configured' };
}

/**
 * Asks the datasource one way. For logs, a stream with lines and no errors counts as data, with a count of zero.
 * `empty` means the datasource answered with no points, and an error is returned as a result, not thrown.
 */
export async function runAttempt(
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

/**
 * Asks for the selectors in order and stops at the first that has data. A selector with no data goes on to the next.
 * An error stops the sequence, because a failing datasource would fail the next selector too.
 */
async function settle(
  signal: PanelSignal,
  datasourceUid: string,
  attempts: Attempt[],
  range: PanelRange,
  abortSignal: AbortSignal
): Promise<PanelState> {
  const tried: string[] = [];
  for (const [index, attempt] of attempts.entries()) {
    const result = await runAttempt(signal, datasourceUid, attempt, range, abortSignal);
    if (result.status === 'data') {
      const step = {
        index,
        meta: attempt.meta,
        selector: attempt.selector,
        tried: attempts.slice(0, index + 1).map((one) => one.meta),
      };
      return { ...result, selector: attempt.selector, step };
    }
    if (result.status === 'error') {
      return { ...result, selector: attempt.selector };
    }
    tried.push(attempt.selector);
  }
  return { status: 'empty', tried };
}

// One panel. The key names everything its queries depend on, so a result that belongs to an earlier key is never
// shown for the current one, and the requests for an earlier key are aborted.
function usePanelQuery(signal: PanelSignal, source: Input, range: PanelRange): PanelState {
  const datasourceUid = source.status === 'query' ? source.datasourceUid : undefined;
  const attemptsJson = source.status === 'query' ? JSON.stringify(source.attempts) : undefined;
  const { startMs, endMs } = range;
  const key = JSON.stringify([signal, datasourceUid, attemptsJson, startMs, endMs]);
  const [settled, setSettled] = useState<{ key: string; state: PanelState }>();

  useEffect(() => {
    if (datasourceUid === undefined || attemptsJson === undefined) {
      return;
    }
    const controller = new AbortController();
    const attempts: Attempt[] = JSON.parse(attemptsJson);
    settle(signal, datasourceUid, attempts, { startMs, endMs }, controller.signal).then(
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
  }, [signal, datasourceUid, attemptsJson, startMs, endMs, key]);

  if (source.status !== 'query') {
    return source;
  }
  return settled?.key === key ? settled.state : { status: 'loading' };
}

/** The attempts behind each of a service's four panels, in the order the panels try them. */
export function panelInputs(targets: ServiceTargets): Record<PanelSignal, Input> {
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
