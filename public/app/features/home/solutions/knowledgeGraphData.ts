import { uniq } from 'lodash';

import { type DataSourceInstanceListItem } from '@grafana/data';
import { isRecord } from 'app/core/utils/isRecord';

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

// Where the graph files an entity, as far as the entity has each part.
type EntityScope = Partial<Record<'env' | 'site' | 'namespace', string>>;

const SCOPE_PARTS = ['env', 'site', 'namespace'] as const;

/** An entity with problem insights raised on it within the window. */
export interface EntityWithProblems {
  name: string;
  scope: EntityScope;
  /** The most severe of its problem insights, in the graph's words: 'critical', 'warning' or 'info'. */
  severity: string;
  /** The names of its problem insights, most severe first, each once. */
  insights: string[];
}

// The graph's insight severities, most severe first.
const INSIGHT_SEVERITIES = ['critical', 'warning', 'info'];

// How far down the severities one is; any other word ranks below them all.
function severityOrder(severity: string): number {
  const index = INSIGHT_SEVERITIES.indexOf(severity);
  return index === -1 ? INSIGHT_SEVERITIES.length : index;
}

const byName = new Intl.Collator();

const stringOr = (value: unknown, fallback: string): string => (typeof value === 'string' ? value : fallback);

// The graph names an insight by what it watches, as in `OUTBOUND::span_errors::ErrorRatioBreach`,
// or by its name alone.
function insightName(assertionName: string): string {
  return assertionName.split('::').at(-1) ?? assertionName;
}

// A searched entity as the homepage lists it; null for one without a name or a problem insight.
function toEntityWithProblems(entity: unknown): EntityWithProblems | null {
  if (!isRecord(entity) || typeof entity.name !== 'string') {
    return null;
  }
  const raised: unknown[] =
    isRecord(entity.assertion) && Array.isArray(entity.assertion.assertions) ? entity.assertion.assertions : [];
  const problems = raised
    .filter(isRecord)
    .filter((insight) => PROBLEM_INSIGHTS.alertCategories.includes(stringOr(insight.category, '')))
    .map((insight) => ({
      name: insightName(stringOr(insight.assertionName, '')),
      severity: stringOr(insight.severity, ''),
    }))
    .sort((a, b) => severityOrder(a.severity) - severityOrder(b.severity));
  if (problems.length === 0) {
    return null;
  }
  const scope: EntityScope = {};
  if (isRecord(entity.scope)) {
    for (const part of SCOPE_PARTS) {
      const value = entity.scope[part];
      if (typeof value === 'string' && value !== '') {
        scope[part] = value;
      }
    }
  }
  return {
    name: entity.name,
    scope,
    severity: problems[0].severity,
    insights: uniq(problems.map((problem) => problem.name).filter((name) => name !== '')),
  };
}

interface EntitySearchResponse {
  data?: { entities?: unknown };
}

/**
 * The entities of one type in `namespaces` that had a problem insight within the last hour: the
 * most severe first, then the ones with the most insights. The graph's search cannot filter by
 * the kind of insight, so it answers with every entity that has any, a page at a time. Only the
 * first page is read: where more entities have insights than a page holds, the list misses some.
 */
export async function fetchEntitiesWithProblems(
  datasource: Pick<DataSourceInstanceListItem, 'uid'>,
  entityType: string,
  namespaces: string[]
): Promise<EntityWithProblems[]> {
  const end = Date.now();
  const response = await withDeadline(PROBE_TIMEOUT_MS, undefined, (signal) =>
    postToKnowledgeGraph<EntitySearchResponse>(
      datasource,
      '/v1/search',
      {
        timeCriteria: { start: end - GRAPH_WINDOW_MS, end },
        scopeCriteria: { nameAndValues: { namespace: namespaces } },
        filterCriteria: [{ entityType, havingAssertion: true }],
        pageNum: 0,
        // The answer runs to megabytes for a team with many namespaces, before any traffic figures.
        includeTraffic: false,
      },
      signal
    )
  );
  const entities: unknown[] = Array.isArray(response?.data?.entities) ? response.data.entities : [];
  return entities
    .flatMap((entity) => toEntityWithProblems(entity) ?? [])
    .sort(
      (a, b) =>
        severityOrder(a.severity) - severityOrder(b.severity) ||
        b.insights.length - a.insights.length ||
        byName.compare(a.name, b.name)
    );
}
