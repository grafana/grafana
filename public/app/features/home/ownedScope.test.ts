import { delay, http, HttpResponse } from 'msw';

import { getDataSourceInstance, getDataSourceInstanceList, setBackendSrv } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';

import { ownedScopeResolved } from './analytics/main';
import {
  CYPHER_PATH,
  knowledgeGraphDatasource,
  knowledgeGraphInstance,
  mockOwnedNamespaces,
  mockOwnership,
} from './mockKnowledgeGraphApi';
import {
  ownedEntityCounts,
  ownedNamespaces,
  ownerTeams,
  ownsNoNamespace,
  ownTeamNames,
  resetOwnedScope,
} from './ownedScope';

// The datasource registry is not available under Jest, so the listing and the instance lookup are stubbed.
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstance: jest.fn(),
  getDataSourceInstanceList: jest.fn(),
  getDefaultDataSourceInstanceListItem: jest.fn(),
}));

jest.mock('./analytics/main', () => ({ ownedScopeResolved: jest.fn() }));

setBackendSrv(backendSrv);
setupMockServer();

const mockLookupReported = jest.mocked(ownedScopeResolved);

beforeEach(() => {
  resetOwnedScope();
  mockLookupReported.mockClear();
  setTestFlags({ [FlagKeys.GrafanaHomepageKnowledgeGraphScope]: true });
  jest.mocked(getDataSourceInstanceList).mockResolvedValue([knowledgeGraphDatasource]);
  jest.mocked(getDataSourceInstance).mockImplementation(knowledgeGraphInstance);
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

  it.each([
    {
      name: 'the one Grafana Cloud provisions, when the stack has several',
      datasources: [{ ...knowledgeGraphDatasource, uid: 'another-stack-graph' }, knowledgeGraphDatasource],
      owned: ['loki-dev'],
      asked: ['grafanacloud-knowledgegraph'],
    },
    {
      name: 'the only one, whatever its uid',
      datasources: [{ ...knowledgeGraphDatasource, uid: 'self-hosted-graph' }],
      owned: ['loki-dev'],
      asked: ['self-hosted-graph'],
    },
    {
      name: 'none of several that Grafana Cloud did not provision: any of them may read another stack',
      datasources: [
        { ...knowledgeGraphDatasource, uid: 'graph-a' },
        { ...knowledgeGraphDatasource, uid: 'graph-b' },
      ],
      owned: [],
      asked: [],
    },
  ])('asks $name', async ({ datasources, owned, asked }) => {
    jest.mocked(getDataSourceInstanceList).mockResolvedValue(datasources);
    const requests = mockOwnedNamespaces(['loki-dev']);

    await expect(ownedNamespaces()).resolves.toEqual(owned);
    expect(requests.map((request) => request.uid)).toEqual(asked);
  });

  it('splices the email into the query as an escaped, lower-cased string literal', async () => {
    jest.replaceProperty(contextSrv.user, 'email', 'O"Brien\\@Example.com');
    const requests = mockOwnedNamespaces([]);

    await ownedNamespaces();

    expect(requests[0].query).toBe(
      'MATCH (u:User)<-[:HAS_MEMBER]-(owner)-[:OWNS]->(ns:Namespace) WHERE toLower(u.email) = "o\\"brien\\\\@example.com" RETURN DISTINCT ns.name AS namespace ORDER BY namespace LIMIT 300'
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
      server.use(http.post(CYPHER_PATH, () => delay('infinite')));

      const namespaces = ownedNamespaces();
      await jest.advanceTimersByTimeAsync(2000);

      await expect(namespaces).resolves.toEqual([]);
      expect(mockLookupReported).toHaveBeenCalledWith({ state: 'timeout', namespace_count: 0, duration_ms: 2000 });
    } finally {
      jest.useRealTimers();
    }
  });
});

describe('ownsNoNamespace', () => {
  it('is true when the graph answers that the teams own none, on a stack that records who owns namespaces', async () => {
    const requests = mockOwnedNamespaces([], true);

    await expect(ownsNoNamespace()).resolves.toBe(true);
    expect(requests.map((request) => request.query)).toEqual([
      expect.stringContaining('(u:User)'),
      'MATCH (owner)-[:OWNS]->(ns:Namespace) RETURN ns.name AS namespace LIMIT 1',
    ]);
  });

  it('is false on a stack where no namespace has an owner: owning none says nothing there', async () => {
    mockOwnedNamespaces([], false);

    await expect(ownsNoNamespace()).resolves.toBe(false);
  });

  it('is false, without asking about the stack, when the teams own a namespace', async () => {
    const requests = mockOwnedNamespaces(['loki-dev']);

    await expect(ownsNoNamespace()).resolves.toBe(false);
    expect(requests).toHaveLength(1);
  });

  it.each([
    {
      name: 'the lookup fails',
      arrange: () => server.use(http.post(CYPHER_PATH, () => HttpResponse.json({ message: 'nope' }, { status: 500 }))),
    },
    {
      name: 'the stack cannot be asked who owns its namespaces',
      arrange: () =>
        server.use(
          http.post<never, { query: string }>(CYPHER_PATH, async ({ request }) =>
            (await request.json()).query.includes('(u:User)')
              ? HttpResponse.json({ columns: ['namespace'], rows: [] })
              : HttpResponse.json({ message: 'nope' }, { status: 500 })
          )
        ),
    },
    {
      name: 'the stack has no Knowledge Graph datasource',
      arrange: () => jest.mocked(getDataSourceInstanceList).mockResolvedValue([]),
    },
    { name: 'the toggle is off', arrange: () => setTestFlags({}) },
  ])('is false when $name, so nothing is hidden on a guess', async ({ arrange }) => {
    mockOwnedNamespaces([], true);
    arrange();

    await expect(ownsNoNamespace()).resolves.toBe(false);
  });
});

describe('ownedEntityCounts', () => {
  it("counts what the user's teams own by entity type", async () => {
    const requests = mockOwnership({ entities: { Namespace: 179, System: 10 } });

    await expect(ownedEntityCounts()).resolves.toEqual({ Namespace: 179, System: 10 });
    // It lets the namespaces lookup go first, which the alerts list waits on.
    expect(requests.map((request) => request.query)).toEqual([
      expect.stringContaining('(ns:Namespace)'),
      'MATCH (u:User)<-[:HAS_MEMBER]-(owner)-[:OWNS]->(owned) WHERE toLower(u.email) = "jo@example.com" RETURN labels(owned) AS type, count(DISTINCT owned) AS entities ORDER BY entities DESC LIMIT 50',
    ]);
  });

  it.each([
    {
      name: 'the lookup fails',
      arrange: () => server.use(http.post(CYPHER_PATH, () => HttpResponse.json({ message: 'nope' }, { status: 500 }))),
    },
    { name: 'the toggle is off', arrange: () => setTestFlags({}) },
  ])('owns nothing, rather than rejecting, when $name', async ({ arrange }) => {
    mockOwnership({ entities: { System: 10 } });
    arrange();

    await expect(ownedEntityCounts()).resolves.toEqual({});
  });
});

describe('ownTeamNames', () => {
  it('names the teams and groups the user belongs to, in every form the graph holds', async () => {
    const requests = mockOwnership({
      memberships: [
        { name: 'ff5v8in4', title: 'O11y Apps Backend' },
        { name: 'loki-squad', displayName: 'Loki Squad' },
        { name: 'all-staff', displayName: 'all-staff' },
      ],
    });

    await expect(ownTeamNames()).resolves.toEqual([
      'ff5v8in4',
      'O11y Apps Backend',
      'loki-squad',
      'Loki Squad',
      'all-staff',
    ]);
    // It lets the namespaces lookup go first, which the alerts list waits on.
    expect(requests.map((request) => request.query)).toEqual([
      expect.stringContaining('(ns:Namespace)'),
      'MATCH (u:User)<-[:HAS_MEMBER]-(owner) WHERE toLower(u.email) = "jo@example.com" RETURN DISTINCT owner.name AS name, owner.title AS title, owner.displayName AS displayName LIMIT 100',
    ]);
  });

  it.each([
    {
      name: 'the lookup fails',
      arrange: () => server.use(http.post(CYPHER_PATH, () => HttpResponse.json({ message: 'nope' }, { status: 500 }))),
    },
    { name: 'the toggle is off', arrange: () => setTestFlags({}) },
  ])('finds no team, rather than rejecting, when $name', async ({ arrange }) => {
    mockOwnership({ memberships: [{ name: 'loki-squad' }] });
    arrange();

    await expect(ownTeamNames()).resolves.toEqual([]);
  });
});

describe('for a team the homepage is viewed as', () => {
  it('asks what that team owns, by name, in place of the signed-in user', async () => {
    const requests = mockOwnership({
      namespaces: ['mine'],
      groups: { 'loki-team': { namespaces: ['loki-dev', 'loki-prod'], entities: { Namespace: 2, System: 1 } } },
    });

    await expect(ownedNamespaces('loki-team')).resolves.toEqual(['loki-dev', 'loki-prod']);
    await expect(ownedEntityCounts('loki-team')).resolves.toEqual({ Namespace: 2, System: 1 });
    expect(requests.map((request) => request.query)).toEqual([
      'MATCH (owner:Group {name: "loki-team"})-[:OWNS]->(ns:Namespace) RETURN DISTINCT ns.name AS namespace ORDER BY namespace LIMIT 300',
      'MATCH (owner:Group {name: "loki-team"})-[:OWNS]->(owned) RETURN labels(owned) AS type, count(DISTINCT owned) AS entities ORDER BY entities DESC LIMIT 50',
    ]);
  });

  it('splices the team name into the query as an escaped string literal', async () => {
    const requests = mockOwnership();

    await ownedNamespaces('lo"ki\\team');

    expect(requests[0].query).toContain('(owner:Group {name: "lo\\"ki\\\\team"})');
  });

  it('keeps what each team owns apart, and asks about none twice within the cache window', async () => {
    const requests = mockOwnership({ namespaces: ['mine'], groups: { 'loki-team': { namespaces: ['loki-dev'] } } });

    await expect(ownedNamespaces()).resolves.toEqual(['mine']);
    await expect(ownedNamespaces('loki-team')).resolves.toEqual(['loki-dev']);
    await expect(ownedNamespaces()).resolves.toEqual(['mine']);
    await expect(ownedNamespaces('loki-team')).resolves.toEqual(['loki-dev']);
    expect(requests).toHaveLength(2);
  });

  it('says a team owns no namespace, on a stack that records who owns namespaces', async () => {
    mockOwnership({ namespaces: ['mine'], groups: { 'slo-team': {} } });

    await expect(ownsNoNamespace('slo-team')).resolves.toBe(true);
    await expect(ownsNoNamespace()).resolves.toBe(false);
  });

  it('names the team by its name and by what the graph shows it as', async () => {
    const requests = mockOwnership({ groups: { 'loki-team': { displayName: 'Loki' } } });

    await expect(ownTeamNames('loki-team')).resolves.toEqual(['loki-team', 'Loki']);
    expect(requests.map((request) => request.query)).toEqual([
      expect.stringContaining('(ns:Namespace)'),
      'MATCH (owner:Group {name: "loki-team"}) RETURN DISTINCT owner.name AS name, owner.title AS title, owner.displayName AS displayName LIMIT 100',
    ]);
  });

  it.each([
    { name: 'the graph holds no such group', arrange: () => mockOwnership() },
    {
      name: 'the lookup fails',
      arrange: () => server.use(http.post(CYPHER_PATH, () => HttpResponse.json({ message: 'nope' }, { status: 500 }))),
    },
  ])('still names the team as it was given when $name, so its labels match', async ({ arrange }) => {
    arrange();

    await expect(ownTeamNames('platform')).resolves.toEqual(['platform']);
  });
});

describe('ownerTeams', () => {
  it('lists the groups that own something, with what each is shown as when that is not its name', async () => {
    const requests = mockOwnership({
      groups: { 'app-platform': { displayName: 'App Platform' }, 'loki-team': { displayName: 'loki-team' }, mimir: {} },
    });

    await expect(ownerTeams()).resolves.toEqual([
      { name: 'app-platform', displayName: 'App Platform' },
      { name: 'loki-team' },
      { name: 'mimir' },
    ]);
    expect(requests.map((request) => request.query)).toEqual([
      'MATCH (owner:Group)-[:OWNS]->(owned) RETURN DISTINCT owner.name AS name, owner.displayName AS displayName ORDER BY name LIMIT 300',
    ]);
  });

  it('lists none, without asking the graph, while the toggle is off', async () => {
    const requests = mockOwnership({ groups: { 'loki-team': {} } });
    setTestFlags({});

    await expect(ownerTeams()).resolves.toEqual([]);
    expect(requests).toEqual([]);
  });

  it('rejects when the graph cannot be read, and asks again the next time', async () => {
    server.use(http.post(CYPHER_PATH, () => HttpResponse.json({ message: 'nope' }, { status: 500 })));
    await expect(ownerTeams()).rejects.toBeDefined();

    mockOwnership({ groups: { 'loki-team': {} } });
    await expect(ownerTeams()).resolves.toEqual([{ name: 'loki-team' }]);
  });
});

describe('the lookups together', () => {
  it('reach the graph one at a time, since it refuses a third query while two run', async () => {
    let inFlight = 0;
    let most = 0;
    server.use(
      http.post(CYPHER_PATH, async () => {
        most = Math.max(most, ++inFlight);
        await delay(20);
        inFlight--;
        return HttpResponse.json({ columns: [], rows: [] });
      })
    );

    await Promise.all([ownedNamespaces(), ownedEntityCounts(), ownsNoNamespace(), ownTeamNames()]);

    expect(most).toBe(1);
  });
});
