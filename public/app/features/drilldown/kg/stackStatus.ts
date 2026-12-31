import { getBackendSrv, isFetchError } from '@grafana/runtime';

/** The body of `GET api-server/v1/stack/status`. Only the fields the home page reads are typed. */
interface StackStatusResponse {
  status?: string;
  enabled?: boolean;
  blockedOnManualIntervention?: boolean;
}

export type StackReadiness =
  | { state: 'ready' }
  // The graph exists but is not serving yet: not initialized, building, disabled or held for manual approval.
  | { state: 'unavailable' }
  | { state: 'error'; message: string };

/**
 * Reports whether the Knowledge Graph can answer searches. The datasource treats a graph as active only
 * when its status is `complete` and it is enabled, and the Knowledge Graph home checks the same fields
 * before it searches, so this gate matches both. A 401 or 403 means this user cannot read the graph,
 * which reads as unavailable. Other failures come back as `state: 'error'`. An aborted request rethrows,
 * because the caller that aborted it is no longer listening.
 */
export async function fetchStackReadiness(datasourceUid: string, signal?: AbortSignal): Promise<StackReadiness> {
  try {
    const body = await getBackendSrv().get<StackStatusResponse>(
      `/api/datasources/uid/${encodeURIComponent(datasourceUid)}/resources/api-server/v1/stack/status`,
      undefined,
      undefined,
      { showErrorAlert: false, abortSignal: signal }
    );

    const active = body?.status === 'complete' && body.enabled === true && body.blockedOnManualIntervention !== true;
    return active ? { state: 'ready' } : { state: 'unavailable' };
  } catch (error) {
    if (signal?.aborted) {
      throw error;
    }
    if (isFetchError(error)) {
      if (error.status === 401 || error.status === 403) {
        return { state: 'unavailable' };
      }
      return { state: 'error', message: error.data?.message ?? error.statusText ?? `HTTP ${error.status}` };
    }
    return { state: 'error', message: error instanceof Error ? error.message : String(error) };
  }
}
