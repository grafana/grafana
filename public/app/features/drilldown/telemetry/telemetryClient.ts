import { getBackendSrv, isFetchError } from '@grafana/runtime';

import {
  type AllSignalConfigs,
  type ConfigMatcher,
  type SignalConfigs,
  type TelemetryConfig,
  TELEMETRY_SIGNALS,
  type TelemetrySignal,
} from './telemetryTypes';

// The server wraps the list in a key named for the signal.
const RESPONSE_KEY: Record<TelemetrySignal, string> = {
  log: 'logDrilldownConfigs',
  trace: 'traceDrilldownConfigs',
  profile: 'profileDrilldownConfigs',
  metric: 'metricDrilldownConfigs',
};

const LABEL_MAPPING_KEY: Record<TelemetrySignal, string> = {
  log: 'entityPropertyToLogLabelMapping',
  trace: 'entityPropertyToTraceLabelMapping',
  profile: 'entityPropertyToProfileLabelMapping',
  metric: 'entityPropertyToMetricLabelMapping',
};

type Raw = Record<string, unknown>;

function isRecord(value: unknown): value is Raw {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function toStringMap(value: unknown): Record<string, string> {
  const map: Record<string, string> = {};
  if (isRecord(value)) {
    for (const [key, mapped] of Object.entries(value)) {
      if (typeof mapped === 'string') {
        map[key] = mapped;
      }
    }
  }
  return map;
}

function toMatcher(value: unknown): ConfigMatcher | undefined {
  if (!isRecord(value) || typeof value.property !== 'string' || typeof value.op !== 'string') {
    return undefined;
  }
  const values = Array.isArray(value.values) ? value.values.map(String) : undefined;
  return { property: value.property, op: value.op, values };
}

// A config without a name or a datasource cannot be applied, so it is skipped rather than breaking the page.
// One whose matcher cannot be read is skipped too: dropping only the matcher would make it match everything.
function toConfig(signal: TelemetrySignal, raw: unknown): TelemetryConfig | undefined {
  if (!isRecord(raw) || typeof raw.name !== 'string' || typeof raw.dataSourceUid !== 'string' || !raw.dataSourceUid) {
    return undefined;
  }
  const matchers = Array.isArray(raw.match) ? raw.match.map(toMatcher) : [];
  const match = matchers.flatMap((matcher) => (matcher ? [matcher] : []));
  if (match.length !== matchers.length) {
    return undefined;
  }
  return {
    name: raw.name,
    match,
    defaultConfig: raw.defaultConfig === true,
    dataSourceUid: raw.dataSourceUid,
    // A config with no usable priority ranks after every config that has one.
    priority: typeof raw.priority === 'number' ? raw.priority : Number.MAX_SAFE_INTEGER,
    labelMapping: toStringMap(raw[LABEL_MAPPING_KEY[signal]]),
    fieldMapping: signal === 'log' ? toStringMap(raw.entityPropertyToLogFieldMapping) : {},
  };
}

async function fetchSignalConfigs(
  datasourceUid: string,
  signal: TelemetrySignal,
  abortSignal?: AbortSignal
): Promise<SignalConfigs> {
  try {
    const body = await getBackendSrv().get<Raw | null>(
      `/api/datasources/uid/${encodeURIComponent(datasourceUid)}/resources/api-server/v2/config/${signal}`,
      undefined,
      undefined,
      { showErrorAlert: false, abortSignal }
    );
    const list = body?.[RESPONSE_KEY[signal]];
    const configs = Array.isArray(list) ? list.flatMap((raw) => toConfig(signal, raw) ?? []) : [];
    return { status: 'ok', configs };
  } catch (error) {
    if (abortSignal?.aborted) {
      throw error;
    }
    if (isFetchError(error)) {
      return {
        status: 'error',
        httpStatus: error.status,
        message: error.data?.message ?? error.statusText ?? `HTTP ${error.status}`,
      };
    }
    return { status: 'error', message: error instanceof Error ? error.message : String(error) };
  }
}

/**
 * Loads the Telemetry Mapping configs for logs, traces, profiles and metrics. Each signal reports its own
 * result, so a signal that failed to load reads as "not measured" and the others still resolve. An aborted
 * request rethrows, because the caller that aborted it is no longer listening.
 */
export async function fetchTelemetryConfigs(
  datasourceUid: string,
  abortSignal?: AbortSignal
): Promise<AllSignalConfigs> {
  const results = await Promise.all(
    TELEMETRY_SIGNALS.map((signal) => fetchSignalConfigs(datasourceUid, signal, abortSignal))
  );
  const [log, trace, profile, metric] = results;
  return { log, trace, profile, metric };
}
