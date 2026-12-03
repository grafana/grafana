import { http, HttpResponse } from 'msw';

import { type DataSourceInstanceListItem } from '@grafana/data';
import { DataSourceWithBackend } from '@grafana/runtime';
import server from '@grafana/test-utils/server';

import { stubDatasource } from './solutions/test-utils';

/** The Knowledge Graph datasource of a stack; tests stub the datasource listing with it. */
export const knowledgeGraphDatasource: DataSourceInstanceListItem = {
  uid: 'grafanacloud-knowledgegraph',
  name: 'grafanacloud-stack-knowledgegraph',
  type: 'grafana-knowledgegraph-datasource',
  meta: { ...stubDatasource.meta, id: 'grafana-knowledgegraph-datasource' },
};

/**
 * The instance behind a Knowledge Graph datasource; tests stub the instance lookup with it. It is
 * the runtime's own backend client, so a request takes the resource route of the datasource asked for.
 */
export async function knowledgeGraphInstance(ref?: { uid?: string } | string | null): Promise<DataSourceWithBackend> {
  const uid = (typeof ref === 'string' ? ref : ref?.uid) ?? knowledgeGraphDatasource.uid;
  return new DataSourceWithBackend({ ...knowledgeGraphDatasource, uid, readOnly: true, jsonData: {}, access: 'proxy' });
}

export const CYPHER_PATH = '/api/datasources/uid/:uid/resources/api-server/v1/query/cypher';

interface CypherRequestBody {
  query: string;
  start: number;
  end: number;
}

interface Ownership {
  /** Namespaces the user's teams own. */
  namespaces?: string[];
  /** Whether any namespace of the stack has an owner; by default, whether the user's teams own one. */
  ownershipRecorded?: boolean;
  /** Entities the user's teams own, counted by type. */
  entities?: Record<string, number>;
  /** Teams and groups the user belongs to: a Grafana team has a title, a group may have a display name. */
  memberships?: Array<{ name: string; title?: string; displayName?: string }>;
}

/**
 * Mocks the graph's Cypher endpoint for the four things the homepage asks it: the namespaces the
 * user's teams own, whether anyone on the stack owns a namespace, what the teams own by type, and
 * which teams the user belongs to. Returns each request received, with the uid of the datasource
 * it was sent to.
 */
export function mockOwnership({
  namespaces = [],
  ownershipRecorded = namespaces.length > 0,
  entities = {},
  memberships = [],
}: Ownership = {}) {
  const requests: Array<CypherRequestBody & { uid: string }> = [];
  server.use(
    http.post<{ uid: string }, CypherRequestBody>(CYPHER_PATH, async ({ request, params }) => {
      const body = await request.json();
      requests.push({ uid: params.uid, ...body });
      if (body.query.includes('labels(owned)')) {
        return HttpResponse.json({
          columns: ['type', 'entities'],
          rows: Object.entries(entities).map(([type, count]) => [[type], count]),
        });
      }
      if (body.query.includes('owner.title')) {
        return HttpResponse.json({
          columns: ['name', 'title', 'displayName'],
          rows: memberships.map(({ name, title = null, displayName = null }) => [name, title, displayName]),
        });
      }
      // Of the two namespace lookups, only the one for the user names a user.
      const rows = body.query.includes('(u:User)') ? namespaces : ownershipRecorded ? ['some-namespace'] : [];
      return HttpResponse.json({ columns: ['namespace'], rows: rows.map((namespace) => [namespace]) });
    })
  );
  return requests;
}

/** {@link mockOwnership} for a user whose teams own `namespaces` and nothing else. */
export function mockOwnedNamespaces(namespaces: string[], ownershipRecorded?: boolean) {
  return mockOwnership({ namespaces, ownershipRecorded });
}

export const ENTITY_COUNT_PATH = '/api/datasources/uid/:uid/resources/api-server/v1/search/count';

interface EntityCountRequestBody {
  items: Array<{
    entityType: string;
    withInsights: { insightSource: string; alertCategories: string[] };
    groupBy?: string[];
  }>;
  timeCriteria: { start: number; end: number };
}

interface MockEntityCount {
  total: number;
  withInsights: number;
}

/** A type's count across the stack, and its count per group for a request that splits it by a property. */
type MockEntityCounts = Record<string, MockEntityCount & { groups?: Record<string, MockEntityCount> }>;

/**
 * Mocks the graph's entity count endpoint with `counts`; a type the request splits by a property
 * also gets a row per entry of its `groups`, under that property. Returns each request received.
 */
export function mockEntityCounts(counts: MockEntityCounts) {
  const requests: EntityCountRequestBody[] = [];
  server.use(
    http.post<{ uid: string }, EntityCountRequestBody>(ENTITY_COUNT_PATH, async ({ request }) => {
      const body = await request.json();
      requests.push(body);
      return HttpResponse.json(
        Object.fromEntries(
          body.items.map(({ entityType, groupBy }) => {
            const { groups = {}, ...count } = counts[entityType] ?? { total: 0, withInsights: 0 };
            const [property] = groupBy ?? [];
            if (property === undefined) {
              return [entityType, count];
            }
            const rows = Object.entries(groups).map(([value, group]) => ({
              groupedBy: { [property]: value },
              ...group,
            }));
            return [entityType, { ...count, groupBy: rows }];
          })
        )
      );
    })
  );
  return requests;
}
