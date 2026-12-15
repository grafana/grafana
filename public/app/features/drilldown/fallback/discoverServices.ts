import { getBackendSrv, isFetchError } from '@grafana/runtime';

import { type Signal } from '../datasources/dataSources';
import { type PanelRange } from '../panels/panelClient';
import { fetchPyroscopeLabelValues } from '../telemetry/pyroscopeLabelValues';

export type DiscoveredServices =
  // The values of the label, each once, in alphabetical order. Empty when the data source holds none.
  { status: 'ok'; values: string[] } | { status: 'error'; message: string; httpStatus?: number };

export interface DiscoverServicesOptions {
  signal: Signal;
  datasourceUid: string;
  /** The label that holds the service name in this data source. */
  label: string;
  range: PanelRange;
  abortSignal?: AbortSignal;
}

type Raw = Record<string, unknown>;

export const isRecord = (value: unknown): value is Raw =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

export const seconds = (ms: number) => Math.floor(ms / 1000);

export const proxy = (uid: string, path: string) => `/api/datasources/proxy/uid/${encodeURIComponent(uid)}/${path}`;

const nameOrder = new Intl.Collator();

export function distinct(values: readonly string[]): string[] {
  return [...new Set(values.map((value) => value.trim()).filter((value) => value !== ''))].sort(nameOrder.compare);
}

// Prometheus and Loki answer a label values request with the same envelope. A body without status success is a
// failure even when the HTTP status is 200, as the panel client treats it.
export function envelopeValues(body: unknown): string[] {
  if (!isRecord(body) || body.status !== 'success') {
    throw new Error(isRecord(body) && typeof body.error === 'string' ? body.error : 'Unexpected response');
  }
  return Array.isArray(body.data) ? body.data.filter((value): value is string => typeof value === 'string') : [];
}

// Tempo answers with the values and their types, `{ tagValues: [{ type, value }] }`.
function tempoValues(body: unknown): string[] {
  if (!isRecord(body) || !Array.isArray(body.tagValues)) {
    throw new Error('Unexpected response');
  }
  return body.tagValues.flatMap((entry) => (isRecord(entry) && entry.value !== undefined ? [String(entry.value)] : []));
}

async function load({ signal, datasourceUid, label, range, abortSignal }: DiscoverServicesOptions): Promise<string[]> {
  const options = { showErrorAlert: false, abortSignal };
  const encoded = encodeURIComponent(label);

  switch (signal) {
    case 'metrics':
      return envelopeValues(
        await getBackendSrv().get(
          proxy(datasourceUid, `api/v1/label/${encoded}/values`),
          { start: seconds(range.startMs), end: seconds(range.endMs) },
          undefined,
          options
        )
      );
    case 'logs':
      // Loki takes nanosecond times.
      return envelopeValues(
        await getBackendSrv().get(
          proxy(datasourceUid, `loki/api/v1/label/${encoded}/values`),
          { start: `${seconds(range.startMs)}000000000`, end: `${seconds(range.endMs)}000000000` },
          undefined,
          options
        )
      );
    case 'traces':
      return tempoValues(
        await getBackendSrv().get(
          proxy(datasourceUid, `api/v2/search/tag/${encoded}/values`),
          { start: seconds(range.startMs), end: seconds(range.endMs) },
          undefined,
          options
        )
      );
    case 'profiles': {
      const values = await fetchPyroscopeLabelValues(datasourceUid, label, range.startMs, range.endMs);
      if (values === undefined) {
        throw new Error('Pyroscope did not answer');
      }
      return values;
    }
  }
}

/**
 * Lists the values a label holds in a data source over a time range, which are the services the data source knows
 * under that label. A failed request is returned as a result, so a picker can say why it is empty. An aborted request
 * rethrows, because its caller is no longer listening.
 */
export async function discoverServices(options: DiscoverServicesOptions): Promise<DiscoveredServices> {
  try {
    return { status: 'ok', values: distinct(await load(options)) };
  } catch (error) {
    return toErrorResult(error, options.abortSignal);
  }
}

export interface ErrorResult {
  status: 'error';
  message: string;
  httpStatus?: number;
}

/** A failed request as a result, with the status and the message the data source gave. An aborted one rethrows. */
export function toErrorResult(error: unknown, abortSignal?: AbortSignal): ErrorResult {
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
