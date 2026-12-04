import { type DataSourceInstanceListItem } from '@grafana/data';

import { listProbeCandidates, PROBE_TIMEOUT_MS, resolveBackendInstance, withDeadline } from './probeUtils';

const KNOWLEDGE_GRAPH_DATASOURCE_TYPE = 'grafana-knowledgegraph-datasource';

// The uid Grafana Cloud gives the Knowledge Graph datasource it provisions on a stack.
const CLOUD_KNOWLEDGE_GRAPH_DATASOURCE_UID = 'grafanacloud-knowledgegraph';

// Graph reads require a time window and have no default; the last hour is what Knowledge Graph tooling defaults to.
export const GRAPH_WINDOW_MS = 60 * 60 * 1000;

/**
 * The Knowledge Graph datasource that reads this stack's graph; null when the stack has none. An
 * added instance can read another stack's graph, so among several only the provisioned one counts.
 */
export async function knowledgeGraphDatasource(): Promise<DataSourceInstanceListItem | null> {
  const candidates = await listProbeCandidates(KNOWLEDGE_GRAPH_DATASOURCE_TYPE);
  if (candidates.length === 1) {
    return candidates[0];
  }
  return candidates.find((candidate) => candidate.uid === CLOUD_KNOWLEDGE_GRAPH_DATASOURCE_UID) ?? null;
}

/** POST to the Knowledge Graph API behind `datasource`. Never toasts. */
export async function postToKnowledgeGraph<T>(
  datasource: Pick<DataSourceInstanceListItem, 'uid'>,
  path: string,
  body: object,
  signal: AbortSignal
): Promise<T> {
  const instance = await resolveBackendInstance(datasource.uid);
  if (!instance) {
    throw new Error('The Knowledge Graph datasource has no backend');
  }
  // The instance lookup is an ordinary promise, so an abort during it must not issue the request afterwards.
  if (signal.aborted) {
    throw new DOMException('Request aborted', 'AbortError');
  }
  // The datasource's resource router, not /api/ds/query: it takes none of BackendSrv's data-request slots.
  // The instance sends to whichever resource route the stack serves.
  return instance.postResource<T>(`api-server${path}`, body, { showErrorAlert: false, abortSignal: signal });
}

/** Entities of one type the graph holds, and how many of them had a problem insight within the window. */
export interface EntityCount {
  total: number;
  withInsights: number;
}

/** One type's count across the stack and, for a type split by a property, per value of that property. */
export interface EntityCounts extends EntityCount {
  byGroup: Map<string, EntityCount>;
}

// Insights raised on the entity itself that report a problem. The other categories report a
// deviation ('anomaly') or a change ('amend').
const PROBLEM_INSIGHTS = { insightSource: 'SELF', alertCategories: ['failure', 'error', 'saturation'] };

interface CountedEntities {
  total?: unknown;
  withInsights?: unknown;
}

interface CountedGroup extends CountedEntities {
  groupedBy?: Partial<Record<string, unknown>>;
}

type EntityCountResponse = Partial<Record<string, CountedEntities & { groupBy?: CountedGroup[] }>>;

// A proxy may answer 200 with an HTML page: anything but a number counts as zero.
function toEntityCount(counted: CountedEntities | undefined): EntityCount {
  const count = (value: unknown) => (typeof value === 'number' && Number.isFinite(value) ? value : 0);
  return { total: count(counted?.total), withInsights: count(counted?.withInsights) };
}

/**
 * Counts for each type over the last hour, in one request. A type given a `groupBy` property also
 * comes back split by it: a row per value on the stack, from which the caller adds up any set of
 * values. Asking the graph for the count within a list of values instead takes a request per
 * type, each seconds long.
 */
export async function fetchEntityCounts(
  datasource: Pick<DataSourceInstanceListItem, 'uid'>,
  types: Array<{ entityType: string; groupBy?: string }>
): Promise<Record<string, EntityCounts>> {
  const end = Date.now();
  const response = await withDeadline(PROBE_TIMEOUT_MS, undefined, (signal) =>
    postToKnowledgeGraph<EntityCountResponse>(
      datasource,
      '/v1/search/count',
      {
        items: types.map(({ entityType, groupBy }) => ({
          entityType,
          withInsights: PROBLEM_INSIGHTS,
          groupBy: groupBy === undefined ? undefined : [groupBy],
        })),
        timeCriteria: { start: end - GRAPH_WINDOW_MS, end },
      },
      signal
    )
  );
  return Object.fromEntries(
    types.map(({ entityType, groupBy }) => {
      const counted = response?.[entityType];
      const groups = counted?.groupBy;
      const byGroup = new Map<string, EntityCount>();
      if (groupBy !== undefined && Array.isArray(groups)) {
        for (const group of groups) {
          const value = group?.groupedBy?.[groupBy];
          if (typeof value === 'string' && value !== '') {
            byGroup.set(value, toEntityCount(group));
          }
        }
      }
      return [entityType, { ...toEntityCount(counted), byGroup }];
    })
  );
}
