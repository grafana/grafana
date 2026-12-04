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

/** What a set of owners owns. */
interface Owned {
  /** Namespaces the owners own. */
  namespaces?: string[];
  /** Entities the owners own, counted by type. */
  entities?: Record<string, number>;
}

/** What the user's teams own, and what the stack records besides. */
interface Ownership extends Owned {
  /** Whether any namespace of the stack has an owner; by default, whether the user's teams own one. */
  ownershipRecorded?: boolean;
  /** Teams and groups the user belongs to: a Grafana team has a title, a group may have a display name. */
  memberships?: Array<{ name: string; title?: string; displayName?: string }>;
  /** The stack's groups that own something, by name: what each owns, and what it is shown as. */
  groups?: Record<string, Owned & { displayName?: string }>;
}

/**
 * Mocks the graph's Cypher endpoint for what the homepage asks it: the namespaces the owners own,
 * whether anyone on the stack owns a namespace, what the owners own by type, the names they go
 * by, and which groups own something. The owners are the user's teams, or the group a query
 * names. Returns each request received, with the uid of the datasource it was sent to.
 */
export function mockOwnership({
  namespaces = [],
  ownershipRecorded = namespaces.length > 0,
  entities = {},
  memberships = [],
  groups = {},
}: Ownership = {}) {
  const requests: Array<CypherRequestBody & { uid: string }> = [];
  server.use(
    http.post<{ uid: string }, CypherRequestBody>(CYPHER_PATH, async ({ request, params }) => {
      const body = await request.json();
      requests.push({ uid: params.uid, ...body });
      if (body.query.includes('(owner:Group)-[:OWNS]->(owned)')) {
        return HttpResponse.json({
          columns: ['name', 'displayName'],
          rows: Object.entries(groups).map(([name, { displayName = null }]) => [name, displayName]),
        });
      }
      // A query about one group names it; any other is about the user's teams.
      const groupName = /\(owner:Group \{name: "([^"]*)"\}\)/.exec(body.query)?.[1];
      const group = groupName === undefined ? undefined : groups[groupName];
      const owned: Owned = groupName === undefined ? { namespaces, entities } : (group ?? {});
      if (body.query.includes('labels(owned)')) {
        return HttpResponse.json({
          columns: ['type', 'entities'],
          rows: Object.entries(owned.entities ?? {}).map(([type, count]) => [[type], count]),
        });
      }
      if (body.query.includes('owner.title')) {
        const owners = groupName === undefined ? memberships : group ? [{ name: groupName, ...group }] : [];
        return HttpResponse.json({
          columns: ['name', 'title', 'displayName'],
          rows: owners.map(({ name, title = null, displayName = null }) => [name, title, displayName]),
        });
      }
      // Of the namespace lookups, only the one about the whole stack lists them as they come.
      const rows = body.query.includes('DISTINCT ns.name')
        ? (owned.namespaces ?? [])
        : ownershipRecorded
          ? ['some-namespace']
          : [];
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

export const ENTITY_SEARCH_PATH = '/api/datasources/uid/:uid/resources/api-server/v1/search';

interface EntitySearchRequestBody {
  timeCriteria: { start: number; end: number };
  scopeCriteria: { nameAndValues: { namespace: string[] } };
  filterCriteria: Array<{ entityType: string; havingAssertion: boolean }>;
  pageNum: number;
  includeTraffic: boolean;
}

interface MockSearchedEntity {
  name: string;
  scope?: { env?: string; site?: string; namespace?: string };
  /** The insights raised on the entity itself. */
  insights: Array<{ name: string; category: string; severity: string }>;
}

/**
 * Mocks the graph's entity search with `entities`, each in the shape the graph answers with.
 * Returns each request received.
 */
export function mockEntitySearch(entities: MockSearchedEntity[]) {
  const requests: EntitySearchRequestBody[] = [];
  server.use(
    http.post<{ uid: string }, EntitySearchRequestBody>(ENTITY_SEARCH_PATH, async ({ request }) => {
      const body = await request.json();
      requests.push(body);
      const [{ entityType }] = body.filterCriteria;
      return HttpResponse.json({
        type: 'graph',
        data: {
          entities: entities.map(({ name, scope = {}, insights }) => ({
            name,
            type: entityType,
            scope,
            assertion: {
              assertions: insights.map(({ name: assertionName, category, severity }) => ({
                assertionName,
                category,
                severity,
                entityType,
              })),
            },
          })),
          edges: [],
          pageNum: body.pageNum,
          lastPage: true,
        },
      });
    })
  );
  return requests;
}
