import { http, HttpResponse } from 'msw';

import { type DataSourceInstanceListItem } from '@grafana/data';
import server from '@grafana/test-utils/server';

import { stubDatasource } from './solutions/test-utils';

/** The Knowledge Graph datasource of a stack; tests stub the datasource listing with it. */
export const knowledgeGraphDatasource: DataSourceInstanceListItem = {
  uid: 'grafanacloud-knowledgegraph',
  name: 'grafanacloud-stack-knowledgegraph',
  type: 'grafana-knowledgegraph-datasource',
  meta: { ...stubDatasource.meta, id: 'grafana-knowledgegraph-datasource' },
};

export const CYPHER_PATH = '/api/datasources/uid/:uid/resources/api-server/v1/query/cypher';

interface CypherRequestBody {
  query: string;
  start: number;
  end: number;
}

/**
 * Mocks the graph's Cypher endpoint with one row per namespace the user's teams own; returns each
 * request received, with the uid of the datasource it was sent to.
 */
export function mockOwnedNamespaces(namespaces: string[]) {
  const requests: Array<CypherRequestBody & { uid: string }> = [];
  server.use(
    http.post<{ uid: string }, CypherRequestBody>(CYPHER_PATH, async ({ request, params }) => {
      requests.push({ uid: params.uid, ...(await request.json()) });
      return HttpResponse.json({ columns: ['namespace'], rows: namespaces.map((namespace) => [namespace]) });
    })
  );
  return requests;
}
