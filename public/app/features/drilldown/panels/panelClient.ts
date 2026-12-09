import { getBackendSrv, isFetchError } from '@grafana/runtime';

import { PANEL_STEP_SECONDS } from './panelQueries';

/** Pyroscope's name for CPU time: name, type, unit, period type and period unit. */
export const CPU_PROFILE_TYPE = 'process_cpu:cpu:nanoseconds:cpu:nanoseconds';

const NANOSECONDS_PER_SECOND = 1e9;

export interface PanelRange {
  startMs: number;
  endMs: number;
}

export interface PanelSeries {
  name: string;
  /** Epoch milliseconds. */
  times: number[];
  values: number[];
}

/** `empty` means the datasource answered with no points, which is different from a request that failed. */
export type PanelResult =
  | { status: 'data'; series: PanelSeries[] }
  | { status: 'empty' }
  | { status: 'error'; message: string; httpStatus?: number };

type Raw = Record<string, unknown>;

const isRecord = (value: unknown): value is Raw => typeof value === 'object' && value !== null && !Array.isArray(value);

const seconds = (ms: number) => Math.floor(ms / 1000);

const proxy = (uid: string, path: string) => `/api/datasources/proxy/uid/${encodeURIComponent(uid)}/${path}`;

function finishSeries(series: PanelSeries[]): PanelResult {
  const withPoints = series.filter((one) => one.values.length > 0);
  return withPoints.length > 0 ? { status: 'data', series: withPoints } : { status: 'empty' };
}

// Points whose value is not a finite number are dropped, so a gap never reaches the chart as NaN.
function toSeries(name: string, points: Array<[timeMs: number, value: number]>): PanelSeries {
  const finite = points.filter(([, value]) => Number.isFinite(value));
  return { name, times: finite.map(([time]) => time), values: finite.map(([, value]) => value) };
}

async function run(abortSignal: AbortSignal | undefined, load: () => Promise<PanelResult>): Promise<PanelResult> {
  try {
    return await load();
  } catch (error) {
    if (abortSignal?.aborted) {
      throw error;
    }
    if (isFetchError(error)) {
      const detail = isRecord(error.data) ? (error.data.message ?? error.data.error) : undefined;
      return {
        status: 'error',
        httpStatus: error.status,
        message: typeof detail === 'string' ? detail : (error.statusText ?? `HTTP ${error.status}`),
      };
    }
    return { status: 'error', message: error instanceof Error ? error.message : String(error) };
  }
}

// Prometheus and Loki answer a range query with the same envelope. A body without status success is a failure even
// when the HTTP status is 200, as the Knowledge Graph's own Prometheus calls treat it.
function resultOf(body: unknown): unknown[] {
  if (!isRecord(body) || body.status !== 'success') {
    throw new Error(isRecord(body) && typeof body.error === 'string' ? body.error : 'Unexpected response');
  }
  return isRecord(body.data) && Array.isArray(body.data.result) ? body.data.result : [];
}

function matrixSeries(body: unknown, name: string): PanelResult {
  return finishSeries(
    resultOf(body).flatMap((row): PanelSeries[] =>
      isRecord(row) && Array.isArray(row.values)
        ? [
            toSeries(
              name,
              row.values.flatMap((point): Array<[number, number]> =>
                Array.isArray(point) ? [[Number(point[0]) * 1000, Number(point[1])]] : []
              )
            ),
          ]
        : []
    )
  );
}

/** The recorded p95 in seconds, one series. */
export function fetchLatencySeries(
  datasourceUid: string,
  query: string,
  range: PanelRange,
  abortSignal?: AbortSignal
): Promise<PanelResult> {
  return run(abortSignal, async () =>
    matrixSeries(
      await getBackendSrv().get(
        proxy(datasourceUid, 'api/v1/query_range'),
        { query, start: seconds(range.startMs), end: seconds(range.endMs), step: PANEL_STEP_SECONDS },
        undefined,
        { showErrorAlert: false, abortSignal }
      ),
      'p95'
    )
  );
}

/** Error-level lines per step, one series. Loki takes nanosecond times. */
export function fetchErrorLogSeries(
  datasourceUid: string,
  query: string,
  range: PanelRange,
  abortSignal?: AbortSignal
): Promise<PanelResult> {
  return run(abortSignal, async () =>
    matrixSeries(
      await getBackendSrv().get(
        proxy(datasourceUid, 'loki/api/v1/query_range'),
        {
          query,
          start: `${seconds(range.startMs)}000000000`,
          end: `${seconds(range.endMs)}000000000`,
          step: PANEL_STEP_SECONDS,
        },
        undefined,
        { showErrorAlert: false, abortSignal }
      ),
      'errors'
    )
  );
}

/**
 * A stream that has lines and no error lines. Loki returns no series for a count of nothing, so an error count of a
 * healthy service looks the same as a stream that does not exist. This asks for one line of the stream and, when
 * there is one, answers with a count of zero at every step. A stream with no line is empty.
 */
export function fetchQuietLogSeries(
  datasourceUid: string,
  query: string,
  range: PanelRange,
  abortSignal?: AbortSignal
): Promise<PanelResult> {
  return run(abortSignal, async () => {
    const streams = resultOf(
      await getBackendSrv().get(
        proxy(datasourceUid, 'loki/api/v1/query_range'),
        {
          query,
          start: `${seconds(range.startMs)}000000000`,
          end: `${seconds(range.endMs)}000000000`,
          limit: 1,
          direction: 'backward',
        },
        undefined,
        { showErrorAlert: false, abortSignal }
      )
    );
    if (streams.length === 0) {
      return { status: 'empty' };
    }
    const stepMs = PANEL_STEP_SECONDS * 1000;
    const times: number[] = [];
    for (let time = seconds(range.startMs) * 1000; time <= range.endMs; time += stepMs) {
      times.push(time);
    }
    return { status: 'data', series: [{ name: 'errors', times, values: times.map(() => 0) }] };
  });
}

function tempoLabelText(label: unknown): string {
  const value = isRecord(label) && isRecord(label.value) ? label.value : {};
  return String(value.stringValue ?? value.intValue ?? value.doubleValue ?? value.boolValue ?? '');
}

// A span with no status set did not fail, so it is counted with the spans that say they did not.
const TEMPO_STATUS_NAMES: Record<string, string> = { unset: 'ok' };

/** Spans per step by status. Series with the same status name add up, point by point. */
export function fetchTraceSeries(
  datasourceUid: string,
  query: string,
  range: PanelRange,
  abortSignal?: AbortSignal
): Promise<PanelResult> {
  return run(abortSignal, async () => {
    const body: unknown = await getBackendSrv().get(
      proxy(datasourceUid, 'api/metrics/query_range'),
      { q: query, start: seconds(range.startMs), end: seconds(range.endMs), step: `${PANEL_STEP_SECONDS}s` },
      undefined,
      { showErrorAlert: false, abortSignal }
    );

    const byStatus = new Map<string, Map<number, number>>();
    for (const series of isRecord(body) && Array.isArray(body.series) ? body.series : []) {
      if (!isRecord(series)) {
        continue;
      }
      const statusLabel = (Array.isArray(series.labels) ? series.labels : []).find(
        (label) => isRecord(label) && label.key === 'status'
      );
      const raw = statusLabel ? tempoLabelText(statusLabel) : 'spans';
      const name = TEMPO_STATUS_NAMES[raw] ?? raw;
      const points = byStatus.get(name) ?? new Map<number, number>();
      for (const sample of Array.isArray(series.samples) ? series.samples : []) {
        if (isRecord(sample)) {
          // Tempo sends an int64 as a string and leaves out a zero, so a sample with no value counts as 0.
          const time = Number(sample.timestampMs);
          points.set(time, (points.get(time) ?? 0) + (typeof sample.value === 'number' ? sample.value : 0));
        }
      }
      byStatus.set(name, points);
    }

    return finishSeries(
      [...byStatus].map(([name, points]) =>
        toSeries(
          name,
          [...points].sort(([a], [b]) => a - b)
        )
      )
    );
  });
}

/** CPU cores in use per step, one series. Pyroscope sums CPU nanoseconds, so a step of N seconds holds N times the cores. */
export function fetchProfileSeries(
  datasourceUid: string,
  selector: string,
  range: PanelRange,
  abortSignal?: AbortSignal
): Promise<PanelResult> {
  return run(abortSignal, async () => {
    const body: unknown = await getBackendSrv().post(
      proxy(datasourceUid, 'querier.v1.QuerierService/SelectSeries'),
      {
        profileTypeID: CPU_PROFILE_TYPE,
        labelSelector: selector,
        start: range.startMs,
        end: range.endMs,
        step: PANEL_STEP_SECONDS,
        groupBy: [],
      },
      { showErrorAlert: false, abortSignal }
    );

    const rows = isRecord(body) && Array.isArray(body.series) ? body.series : [];
    return finishSeries(
      rows.flatMap((row): PanelSeries[] =>
        isRecord(row) && Array.isArray(row.points)
          ? [
              toSeries(
                'cpu',
                row.points.flatMap((point): Array<[number, number]> =>
                  isRecord(point)
                    ? [
                        [
                          Number(point.timestamp),
                          (typeof point.value === 'number' ? point.value : 0) /
                            (PANEL_STEP_SECONDS * NANOSECONDS_PER_SECOND),
                        ],
                      ]
                    : []
                )
              ),
            ]
          : []
      )
    );
  });
}
