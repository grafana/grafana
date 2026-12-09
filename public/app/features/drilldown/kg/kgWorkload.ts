import { getBackendSrv } from '@grafana/runtime';

import { type KgEntity } from './kgTypes';

/** The Kubernetes workload an instrumented service runs on, which is where its logs and profiles are labelled. */
export interface KgWorkload {
  /** The workload entity's name, such as `router`. */
  name: string;
  namespace?: string;
  cluster?: string;
  container?: string;
}

interface Edge {
  type?: string;
  source?: number;
  destination?: number;
}

interface WorkloadEntity {
  id: number;
  name?: string;
  scope?: Record<string, string>;
  properties?: Record<string, unknown>;
}

interface RunsOnResponse {
  data?: { entities?: WorkloadEntity[]; edges?: Edge[] };
}

// The search definition the Knowledge Graph entity page uses to list what an entity is connected to.
const RELATED_ENTITIES_DEFINITION_ID = 4;

const text = (value: unknown): string | undefined =>
  typeof value === 'string' && value.trim() !== '' ? value.trim() : undefined;

export interface FetchRunsOnWorkloadOptions {
  datasourceUid: string;
  entity: Pick<KgEntity, 'id' | 'env'>;
  startMs: number;
  endMs: number;
  signal?: AbortSignal;
}

/**
 * The workload a service runs on, from its RUNS_ON edge. An instrumented service has none of the Kubernetes labels
 * its logs and profiles carry, so the Knowledge Graph reads them from this entity. Without the edge, or when the
 * request fails, there is no workload. An aborted request rethrows, because its caller is no longer listening.
 */
export async function fetchRunsOnWorkload({
  datasourceUid,
  entity,
  startMs,
  endMs,
  signal,
}: FetchRunsOnWorkloadOptions): Promise<KgWorkload | undefined> {
  try {
    const response = await getBackendSrv().post<RunsOnResponse>(
      `/api/datasources/uid/${encodeURIComponent(datasourceUid)}/resources/api-server/v1/search`,
      {
        definitionId: RELATED_ENTITIES_DEFINITION_ID,
        bindings: { id: entity.id, entityType: 'Service' },
        timeCriteria: { start: startMs, end: endMs },
        ...(entity.env !== undefined && { scopeCriteria: { nameAndValues: { env: [entity.env] } } }),
      },
      { showErrorAlert: false, abortSignal: signal }
    );

    const edge = (response.data?.edges ?? []).find((one) => one.type === 'RUNS_ON' && one.source === entity.id);
    const workload = (response.data?.entities ?? []).find((one) => one.id === edge?.destination);
    const name = text(workload?.name);
    if (!workload || name === undefined) {
      return undefined;
    }
    return {
      name,
      namespace: text(workload.scope?.namespace),
      cluster: text(workload.properties?.cluster),
      container: text(workload.properties?.container),
    };
  } catch (error) {
    if (signal?.aborted) {
      throw error;
    }
    return undefined;
  }
}
