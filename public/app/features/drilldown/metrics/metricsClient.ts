import { getBackendSrv, isFetchError } from '@grafana/runtime';

/**
 * The Prometheus datasource the Knowledge Graph reads its metrics from. `name` is absent when the stack has
 * not set one. It holds a datasource name, which `config.datasources` maps to a uid.
 */
export type PrometheusSetting =
  | { status: 'ok'; name?: string }
  | { status: 'error'; message: string; httpStatus?: number };

/**
 * Reads `GET api-server/v1/config/datasource/prometheus` through the Knowledge Graph datasource, the setting
 * the Knowledge Graph's own Metrics tab uses. A failed request is reported in the result. An aborted request
 * rethrows, because the caller that aborted it is no longer listening.
 */
export async function fetchPrometheusSetting(
  datasourceUid: string,
  abortSignal?: AbortSignal
): Promise<PrometheusSetting> {
  try {
    const body = await getBackendSrv().get<{ promDatasourceName?: unknown } | null>(
      `/api/datasources/uid/${encodeURIComponent(datasourceUid)}/resources/api-server/v1/config/datasource/prometheus`,
      undefined,
      undefined,
      { showErrorAlert: false, abortSignal }
    );
    const name = body?.promDatasourceName;
    return { status: 'ok', name: typeof name === 'string' && name !== '' ? name : undefined };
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
