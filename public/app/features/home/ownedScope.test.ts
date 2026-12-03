import { http, HttpResponse } from 'msw';

import { getDataSourceInstanceList, setBackendSrv } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';

import { ownedScopeResolved } from './analytics/main';
import { CYPHER_PATH, knowledgeGraphDatasource, mockOwnedNamespaces } from './mockKnowledgeGraphApi';
import { OWNED_SCOPE_PREVIEW_EMAIL_STORAGE_KEY, ownedNamespaces, resetOwnedScope } from './ownedScope';

// The datasource registry is not available under Jest, so the listing is stubbed.
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstanceList: jest.fn(),
  getDefaultDataSourceInstanceListItem: jest.fn(),
}));

jest.mock('./analytics/main', () => ({ ownedScopeResolved: jest.fn() }));

setBackendSrv(backendSrv);
setupMockServer();

const mockLookupReported = jest.mocked(ownedScopeResolved);

beforeEach(() => {
  window.localStorage.clear();
  resetOwnedScope();
  mockLookupReported.mockClear();
  setTestFlags({ [FlagKeys.GrafanaHomepageKnowledgeGraphScope]: true });
  jest.mocked(getDataSourceInstanceList).mockResolvedValue([knowledgeGraphDatasource]);
  jest.replaceProperty(contextSrv, 'isSignedIn', true);
  jest.replaceProperty(contextSrv.user, 'email', 'jo@example.com');
});

afterEach(() => {
  setTestFlags({});
  jest.restoreAllMocks();
});

describe('ownedNamespaces', () => {
  it.each([
    { name: 'the toggle is off', arrange: () => setTestFlags({}) },
    {
      name: 'the homepage is multi-tenant',
      arrange: () =>
        setTestFlags({
          [FlagKeys.GrafanaHomepageKnowledgeGraphScope]: true,
          [FlagKeys.GrafanaMultiTenantHomepage]: true,
        }),
    },
    { name: 'the user is signed out', arrange: () => jest.replaceProperty(contextSrv, 'isSignedIn', false) },
  ])('owns nothing, without asking the graph or reporting a lookup, when $name', async ({ arrange }) => {
    const requests = mockOwnedNamespaces(['loki-dev']);
    arrange();

    await expect(ownedNamespaces()).resolves.toEqual([]);
    expect(requests).toEqual([]);
    expect(mockLookupReported).not.toHaveBeenCalled();
  });

  it("returns the namespaces the graph says the user's teams own, read over the last hour", async () => {
    const requests = mockOwnedNamespaces(['loki-dev', 'loki-prod']);

    await expect(ownedNamespaces()).resolves.toEqual(['loki-dev', 'loki-prod']);
    expect(requests).toHaveLength(1);
    expect(requests[0].uid).toBe('grafanacloud-knowledgegraph');
    expect(requests[0].query).toBe(
      'MATCH (u:User)<-[:HAS_MEMBER]-(owner)-[:OWNS]->(ns:Namespace) WHERE toLower(u.email) = "jo@example.com" RETURN DISTINCT ns.name AS namespace ORDER BY namespace LIMIT 300'
    );
    expect(requests[0].end - requests[0].start).toBe(3_600_000);
  });

  it('splices the email into the query as an escaped, lower-cased string literal', async () => {
    jest.replaceProperty(contextSrv.user, 'email', 'O"Brien\\@Example.com');
    const requests = mockOwnedNamespaces([]);

    await ownedNamespaces();

    expect(requests[0].query).toBe(
      'MATCH (u:User)<-[:HAS_MEMBER]-(owner)-[:OWNS]->(ns:Namespace) WHERE toLower(u.email) = "o\\"brien\\\\@example.com" RETURN DISTINCT ns.name AS namespace ORDER BY namespace LIMIT 300'
    );
  });

  it("looks up the preview email in place of the signed-in user's", async () => {
    window.localStorage.setItem(OWNED_SCOPE_PREVIEW_EMAIL_STORAGE_KEY, 'owner@example.com');
    const requests = mockOwnedNamespaces(['loki-dev']);

    await ownedNamespaces();

    expect(requests[0].query).toBe(
      'MATCH (u:User)<-[:HAS_MEMBER]-(owner)-[:OWNS]->(ns:Namespace) WHERE toLower(u.email) = "owner@example.com" RETURN DISTINCT ns.name AS namespace ORDER BY namespace LIMIT 300'
    );
  });

  it('asks the graph once for callers within the cache window, and reports that one lookup', async () => {
    const requests = mockOwnedNamespaces(['loki-dev']);

    const [first, second] = await Promise.all([ownedNamespaces(), ownedNamespaces()]);

    expect(first).toEqual(['loki-dev']);
    expect(second).toBe(first);
    expect(requests).toHaveLength(1);
    expect(mockLookupReported).toHaveBeenCalledTimes(1);
  });

  it('reports the owned namespaces as a count, never by name', async () => {
    mockOwnedNamespaces(['loki-dev', 'loki-prod']);

    await ownedNamespaces();

    expect(mockLookupReported).toHaveBeenCalledTimes(1);
    expect(mockLookupReported).toHaveBeenCalledWith({
      state: 'owned',
      namespace_count: 2,
      duration_ms: expect.any(Number),
    });
  });

  it('owns nothing and reports an empty lookup when the graph returns no namespace', async () => {
    mockOwnedNamespaces([]);

    await expect(ownedNamespaces()).resolves.toEqual([]);
    expect(mockLookupReported).toHaveBeenCalledWith({
      state: 'empty',
      namespace_count: 0,
      duration_ms: expect.any(Number),
    });
  });

  it('reports the graph as unavailable, without a request, on a stack with no Knowledge Graph datasource', async () => {
    jest.mocked(getDataSourceInstanceList).mockResolvedValue([]);
    const requests = mockOwnedNamespaces(['loki-dev']);

    await expect(ownedNamespaces()).resolves.toEqual([]);
    expect(requests).toEqual([]);
    expect(mockLookupReported).toHaveBeenCalledWith({
      state: 'unavailable',
      namespace_count: 0,
      duration_ms: expect.any(Number),
    });
  });

  it('owns nothing and reports an error, rather than rejecting, when the request fails', async () => {
    server.use(http.post(CYPHER_PATH, () => HttpResponse.json({ message: 'nope' }, { status: 500 })));

    await expect(ownedNamespaces()).resolves.toEqual([]);
    expect(mockLookupReported).toHaveBeenCalledWith({
      state: 'error',
      namespace_count: 0,
      duration_ms: expect.any(Number),
    });
  });

  it('reports a timeout once the graph has not answered for two seconds', async () => {
    jest.useFakeTimers();
    try {
      jest.spyOn(backendSrv, 'post').mockReturnValue(new Promise(() => {}));

      const namespaces = ownedNamespaces();
      await jest.advanceTimersByTimeAsync(2000);

      await expect(namespaces).resolves.toEqual([]);
      expect(mockLookupReported).toHaveBeenCalledWith({ state: 'timeout', namespace_count: 0, duration_ms: 2000 });
    } finally {
      jest.useRealTimers();
    }
  });
});
