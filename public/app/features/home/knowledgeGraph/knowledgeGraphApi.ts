import { type DataSourceInstanceListItem } from '@grafana/data';

import { listProbeCandidates, PROBE_TIMEOUT_MS, probeResourcePost } from '../solutions/probeUtils';

const KNOWLEDGE_GRAPH_DATASOURCE_TYPE = 'grafana-knowledgegraph-datasource';

// The uid Grafana Cloud gives the Knowledge Graph datasource it provisions on a stack.
const CLOUD_KNOWLEDGE_GRAPH_DATASOURCE_UID = 'grafanacloud-knowledgegraph';

// Graph reads require a time window and have no default; the last hour is what Knowledge Graph tooling defaults to.
const GRAPH_WINDOW_MS = 60 * 60 * 1000;

// The Cypher endpoint gives up after 2s, and the alerts list waits on its answer.
const CYPHER_TIMEOUT_MS = 2000;

type KnowledgeGraphDatasource = Pick<DataSourceInstanceListItem, 'uid'>;

/**
 * The Knowledge Graph datasource that reads this stack's graph; null when the stack has none. An
 * added instance can read another stack's graph, so among several only the provisioned one counts.
 */
export async function resolveKnowledgeGraphDatasource(): Promise<DataSourceInstanceListItem | null> {
  const candidates = await listProbeCandidates(KNOWLEDGE_GRAPH_DATASOURCE_TYPE);
  if (candidates.length === 1) {
    return candidates[0];
  }
  return candidates.find((candidate) => candidate.uid === CLOUD_KNOWLEDGE_GRAPH_DATASOURCE_UID) ?? null;
}

// POST to the Knowledge Graph API behind `datasource`, deadline-bounded. Never toasts.
async function post<T>(
  datasource: KnowledgeGraphDatasource,
  path: string,
  body: object,
  timeoutMs: number
): Promise<T> {
  // The datasource's resource router, not /api/ds/query: it takes none of BackendSrv's data-request slots.
  // The instance sends to whichever resource route the stack serves.
  const response = await probeResourcePost<T>(datasource.uid, `api-server${path}`, body, timeoutMs);
  if (response === null) {
    throw new Error('The Knowledge Graph datasource has no backend');
  }
  return response;
}

/** Runs tasks one at a time, in call order; a failed task does not hold up the next. */
function createSerialQueue(): <T>(task: () => Promise<T>) => Promise<T> {
  let tail: Promise<unknown> = Promise.resolve();
  return (task) => {
    const run = tail.then(task, task);
    tail = run.catch(() => undefined);
    return run;
  };
}

// The Cypher endpoint admits two queries per stack at a time and refuses a third, so the homepage
// sends its own one by one.
const oneAtATime = createSerialQueue();

interface CypherResponse {
  rows?: unknown[][];
}

/**
 * Rows of a Cypher read over the last hour. Queries go out one at a time, in the order they were
 * asked for. Rejects when the graph cannot be read.
 */
export function queryGraph(datasource: KnowledgeGraphDatasource, query: string): Promise<unknown[][]> {
  return oneAtATime(async () => {
    const end = Date.now();
    const response = await post<CypherResponse>(
      datasource,
      '/v1/query/cypher',
      { query, start: end - GRAPH_WINDOW_MS, end },
      CYPHER_TIMEOUT_MS
    );
    return response.rows ?? [];
  });
}

/** Entities the graph holds, and how many of them had a problem insight within the window. */
export interface EntityCount {
  total: number;
  withInsights: number;
}

// Insights raised on the entity itself that report a problem. The other categories report a
// deviation ('anomaly') or a change ('amend').
const PROBLEM_INSIGHTS = { insightSource: 'SELF', alertCategories: ['failure', 'error', 'saturation'] };

interface CountedGroup {
  total?: unknown;
  withInsights?: unknown;
  groupedBy?: Partial<Record<string, unknown>>;
}

type EntityCountResponse = Partial<Record<string, { groupBy?: CountedGroup[] }>>;

// A proxy may answer 200 with an HTML page: anything but a number counts as zero.
function toEntityCount(counted: CountedGroup): EntityCount {
  const count = (value: unknown) => (typeof value === 'number' && Number.isFinite(value) ? value : 0);
  return { total: count(counted.total), withInsights: count(counted.withInsights) };
}

/**
 * For each type, its entities over the last hour counted per value of its `groupBy` property, in
 * one request: a row per value on the stack, from which the caller adds up any set of values.
 * Asking the graph for the count within a list of values instead takes a request per type, each
 * seconds long.
 */
export async function fetchEntityCounts(
  datasource: KnowledgeGraphDatasource,
  types: Array<{ entityType: string; groupBy: string }>
): Promise<Record<string, Map<string, EntityCount>>> {
  const end = Date.now();
  const response = await post<EntityCountResponse>(
    datasource,
    '/v1/search/count',
    {
      items: types.map(({ entityType, groupBy }) => ({
        entityType,
        withInsights: PROBLEM_INSIGHTS,
        groupBy: [groupBy],
      })),
      timeCriteria: { start: end - GRAPH_WINDOW_MS, end },
    },
    PROBE_TIMEOUT_MS
  );
  return Object.fromEntries(
    types.map(({ entityType, groupBy }) => {
      const groups = response?.[entityType]?.groupBy;
      const byGroup = new Map<string, EntityCount>();
      for (const group of Array.isArray(groups) ? groups : []) {
        const value = group?.groupedBy?.[groupBy];
        if (typeof value === 'string' && value !== '') {
          byGroup.set(value, toEntityCount(group));
        }
      }
      return [entityType, byGroup];
    })
  );
}
