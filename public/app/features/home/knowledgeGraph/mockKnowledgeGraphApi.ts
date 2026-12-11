import { http, HttpResponse } from 'msw';

import { type DataSourceInstanceListItem } from '@grafana/data';
import { DataSourceWithBackend, getDataSourceInstance, getDataSourceInstanceList } from '@grafana/runtime';
import server from '@grafana/test-utils/server';

import { stubDatasource } from '../solutions/test-utils';
import { resetTeamScope } from '../teamScope/teamScope';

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

/**
 * Arranges a stack whose data sources are `datasources`, by default the one Knowledge Graph
 * datasource, with nothing cached from the test before. For a test file that mocks the runtime's
 * datasource registry, which is not available under Jest.
 */
export function arrangeKnowledgeGraphStack(datasources: DataSourceInstanceListItem[] = [knowledgeGraphDatasource]) {
  resetTeamScope();
  jest.mocked(getDataSourceInstanceList).mockReset().mockResolvedValue(datasources);
  jest.mocked(getDataSourceInstance).mockReset().mockImplementation(knowledgeGraphInstance);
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

/** What the user's teams own, and who else owns something. */
interface Ownership extends Owned {
  /** Teams and groups the user belongs to: a Grafana team has a title, a group may have a display name. */
  memberships?: Array<{ name: string; title?: string; displayName?: string }>;
  /** The stack's groups that own something, by name: what each owns, and what it is shown as. */
  groups?: Record<string, Owned & { displayName?: string }>;
}

/**
 * Mocks the graph's Cypher endpoint for what the homepage asks it: the namespaces the owners own,
 * what they own by type, the names they go by, and which groups own something. The owners are
 * the user's teams, or the group a query names. Returns each request received, with the uid of
 * the datasource it was sent to.
 */
export function mockOwnership({ namespaces = [], entities = {}, memberships = [], groups = {} }: Ownership = {}) {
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
      return HttpResponse.json({
        columns: ['namespace'],
        rows: (owned.namespaces ?? []).map((namespace) => [namespace]),
      });
    })
  );
  return requests;
}

/** {@link mockOwnership} for a user whose teams own `namespaces` and nothing else. */
export function mockOwnedNamespaces(namespaces: string[]) {
  return mockOwnership({ namespaces });
}

export const ENTITY_COUNT_PATH = '/api/datasources/uid/:uid/resources/api-server/v1/search/count';

interface EntityCountRequestBody {
  items: Array<{
    entityType: string;
    withInsights: { insightSource: string; alertCategories: string[] };
    groupBy: string[];
  }>;
  timeCriteria: { start: number; end: number };
}

interface MockEntityCount {
  total: number;
  withInsights: number;
}

/** A type's count across the stack, and its count per value of the property a request splits it by. */
type MockEntityCounts = Record<string, MockEntityCount & { groups?: Record<string, MockEntityCount> }>;

/**
 * Mocks the graph's entity count endpoint with `counts`: a type gets a row per entry of its
 * `groups`, under the property the request splits it by. Returns each request received.
 */
export function mockEntityCounts(counts: MockEntityCounts) {
  const requests: EntityCountRequestBody[] = [];
  server.use(
    http.post<{ uid: string }, EntityCountRequestBody>(ENTITY_COUNT_PATH, async ({ request }) => {
      const body = await request.json();
      requests.push(body);
      return HttpResponse.json(
        Object.fromEntries(
          body.items.map(({ entityType, groupBy: [property] }) => {
            const { groups = {}, ...count } = counts[entityType] ?? { total: 0, withInsights: 0 };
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
