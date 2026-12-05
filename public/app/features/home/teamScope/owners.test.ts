import { delay, http, HttpResponse } from 'msw';

import { getDataSourceInstance, setBackendSrv } from '@grafana/runtime';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';

import {
  CYPHER_PATH,
  knowledgeGraphDatasource,
  knowledgeGraphInstance,
  mockOwnedNamespaces,
  mockOwnership,
} from '../knowledgeGraph/mockKnowledgeGraphApi';

import { ownersFor, owningTeams, resetOwners } from './owners';

// The datasource registry is not available under Jest, so the instance lookup is stubbed.
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstance: jest.fn(),
}));

setBackendSrv(backendSrv);
setupMockServer();

/** The owners of a homepage viewed as `team`; the teams of the signed-in user when it names none. */
const owners = (team: string | null = null) => ownersFor(knowledgeGraphDatasource, team);

const failGraph = () =>
  server.use(http.post(CYPHER_PATH, () => HttpResponse.json({ message: 'nope' }, { status: 500 })));

beforeEach(() => {
  resetOwners();
  jest.mocked(getDataSourceInstance).mockImplementation(knowledgeGraphInstance);
  jest.replaceProperty(contextSrv.user, 'email', 'jo@example.com');
});

afterEach(() => {
  jest.restoreAllMocks();
});

describe('namespaces', () => {
  it("returns the namespaces the graph says the user's teams own, read over the last hour", async () => {
    const requests = mockOwnedNamespaces(['loki-dev', 'loki-prod']);

    await expect(owners().namespaces()).resolves.toEqual(['loki-dev', 'loki-prod']);
    expect(requests).toHaveLength(1);
    expect(requests[0].uid).toBe('grafanacloud-knowledgegraph');
    expect(requests[0].query).toBe(
      'MATCH (u:User)<-[:HAS_MEMBER]-(owner)-[:OWNS]->(ns:Namespace) WHERE toLower(u.email) = "jo@example.com" RETURN DISTINCT ns.name AS namespace ORDER BY namespace LIMIT 300'
    );
    expect(requests[0].end - requests[0].start).toBe(3_600_000);
  });

  it('asks the datasource the owners were made for', async () => {
    const requests = mockOwnedNamespaces(['loki-dev']);

    await ownersFor({ ...knowledgeGraphDatasource, uid: 'self-hosted-graph' }, null).namespaces();

    expect(requests.map((request) => request.uid)).toEqual(['self-hosted-graph']);
  });

  it('splices the email into the query as an escaped, lower-cased string literal', async () => {
    jest.replaceProperty(contextSrv.user, 'email', 'O"Brien\\@Example.com');
    const requests = mockOwnedNamespaces([]);

    await owners().namespaces();

    expect(requests[0].query).toBe(
      'MATCH (u:User)<-[:HAS_MEMBER]-(owner)-[:OWNS]->(ns:Namespace) WHERE toLower(u.email) = "o\\"brien\\\\@example.com" RETURN DISTINCT ns.name AS namespace ORDER BY namespace LIMIT 300'
    );
  });

  it('asks the graph once for callers within the cache window', async () => {
    const requests = mockOwnedNamespaces(['loki-dev']);

    const [first, second] = await Promise.all([owners().namespaces(), owners().namespaces()]);

    expect(first).toEqual(['loki-dev']);
    expect(second).toBe(first);
    expect(requests).toHaveLength(1);
  });

  it('rejects when the request fails, and asks again the next time', async () => {
    failGraph();
    await expect(owners().namespaces()).rejects.toBeDefined();

    mockOwnedNamespaces(['loki-dev']);
    await expect(owners().namespaces()).resolves.toEqual(['loki-dev']);
  });

  it('rejects once the graph has not answered for two seconds', async () => {
    jest.useFakeTimers();
    try {
      server.use(http.post(CYPHER_PATH, () => delay('infinite')));

      const rejection = expect(owners().namespaces()).rejects.toThrow(/timed out/);
      await jest.advanceTimersByTimeAsync(2000);

      await rejection;
    } finally {
      jest.useRealTimers();
    }
  });

  it('rejects when the datasource has no backend to reach the graph through', async () => {
    jest.mocked(getDataSourceInstance).mockResolvedValue({} as never);

    await expect(owners().namespaces()).rejects.toThrow('The Knowledge Graph datasource has no backend');
  });
});

describe('entityCounts', () => {
  it("counts what the user's teams own by entity type", async () => {
    const requests = mockOwnership({ entities: { Namespace: 179, System: 10 } });

    await expect(owners().entityCounts()).resolves.toEqual({ Namespace: 179, System: 10 });
    // It lets the namespaces lookup go first, which the alerts list waits on.
    expect(requests.map((request) => request.query)).toEqual([
      expect.stringContaining('(ns:Namespace)'),
      'MATCH (u:User)<-[:HAS_MEMBER]-(owner)-[:OWNS]->(owned) WHERE toLower(u.email) = "jo@example.com" RETURN labels(owned) AS type, count(DISTINCT owned) AS entities ORDER BY entities DESC LIMIT 50',
    ]);
  });

  it('rejects when the lookup fails', async () => {
    failGraph();

    await expect(owners().entityCounts()).rejects.toBeDefined();
  });
});

describe('teamNames', () => {
  it('names the teams and groups the user belongs to, in every form the graph holds', async () => {
    const requests = mockOwnership({
      memberships: [
        { name: 'ff5v8in4', title: 'O11y Apps Backend' },
        { name: 'loki-squad', displayName: 'Loki Squad' },
        { name: 'all-staff', displayName: 'all-staff' },
      ],
    });

    await expect(owners().teamNames()).resolves.toEqual([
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
    { name: "the user's teams", team: null },
    { name: 'a team the homepage is viewed as', team: 'platform' },
  ])('rejects for $name when the lookup fails: no name then says nothing about them', async ({ team }) => {
    failGraph();

    await expect(owners(team).teamNames()).rejects.toBeDefined();
  });
});

describe('for a user without an email', () => {
  it('owns nothing and goes by no name, without asking the graph, which knows a user by their email', async () => {
    jest.replaceProperty(contextSrv.user, 'email', '');
    const requests = mockOwnership({
      namespaces: ['loki-dev'],
      entities: { System: 1 },
      memberships: [{ name: 'loki-squad' }],
    });

    await expect(owners().namespaces()).resolves.toEqual([]);
    await expect(owners().teamNames()).resolves.toEqual([]);
    await expect(owners().entityCounts()).resolves.toEqual({});
    expect(requests).toEqual([]);
  });
});

describe('for a team the homepage is viewed as', () => {
  it('asks what that team owns, by name, in place of the signed-in user', async () => {
    const requests = mockOwnership({
      namespaces: ['mine'],
      groups: { 'loki-team': { namespaces: ['loki-dev', 'loki-prod'], entities: { Namespace: 2, System: 1 } } },
    });

    await expect(owners('loki-team').namespaces()).resolves.toEqual(['loki-dev', 'loki-prod']);
    await expect(owners('loki-team').entityCounts()).resolves.toEqual({ Namespace: 2, System: 1 });
    expect(requests.map((request) => request.query)).toEqual([
      'MATCH (owner:Group {name: "loki-team"})-[:OWNS]->(ns:Namespace) RETURN DISTINCT ns.name AS namespace ORDER BY namespace LIMIT 300',
      'MATCH (owner:Group {name: "loki-team"})-[:OWNS]->(owned) RETURN labels(owned) AS type, count(DISTINCT owned) AS entities ORDER BY entities DESC LIMIT 50',
    ]);
  });

  it('splices the team name into the query as an escaped string literal', async () => {
    const requests = mockOwnership();

    await owners('lo"ki\\team').namespaces();

    expect(requests[0].query).toContain('(owner:Group {name: "lo\\"ki\\\\team"})');
  });

  it('keeps what each team owns apart, and asks about none twice within the cache window', async () => {
    const requests = mockOwnership({ namespaces: ['mine'], groups: { 'loki-team': { namespaces: ['loki-dev'] } } });

    await expect(owners().namespaces()).resolves.toEqual(['mine']);
    await expect(owners('loki-team').namespaces()).resolves.toEqual(['loki-dev']);
    await expect(owners().namespaces()).resolves.toEqual(['mine']);
    await expect(owners('loki-team').namespaces()).resolves.toEqual(['loki-dev']);
    expect(requests).toHaveLength(2);
  });

  it('names the team by its name and by what the graph shows it as', async () => {
    const requests = mockOwnership({ groups: { 'loki-team': { displayName: 'Loki' } } });

    await expect(owners('loki-team').teamNames()).resolves.toEqual(['loki-team', 'Loki']);
    expect(requests.map((request) => request.query)).toEqual([
      expect.stringContaining('(ns:Namespace)'),
      'MATCH (owner:Group {name: "loki-team"}) RETURN DISTINCT owner.name AS name, owner.title AS title, owner.displayName AS displayName LIMIT 100',
    ]);
  });

  it('still names the team as it was given when the graph holds no such group, so its labels match', async () => {
    mockOwnership();

    await expect(owners('platform').teamNames()).resolves.toEqual(['platform']);
  });
});

describe('owningTeams', () => {
  it('lists the groups that own something, with what each is shown as when that is not its name', async () => {
    const requests = mockOwnership({
      groups: { 'app-platform': { displayName: 'App Platform' }, 'loki-team': { displayName: 'loki-team' }, mimir: {} },
    });

    await expect(owningTeams(knowledgeGraphDatasource)).resolves.toEqual([
      { name: 'app-platform', displayName: 'App Platform' },
      { name: 'loki-team' },
      { name: 'mimir' },
    ]);
    expect(requests.map((request) => request.query)).toEqual([
      'MATCH (owner:Group)-[:OWNS]->(owned) RETURN DISTINCT owner.name AS name, owner.displayName AS displayName ORDER BY name LIMIT 300',
    ]);
  });

  it('rejects when the graph cannot be read, and asks again the next time', async () => {
    failGraph();
    await expect(owningTeams(knowledgeGraphDatasource)).rejects.toBeDefined();

    mockOwnership({ groups: { 'loki-team': {} } });
    await expect(owningTeams(knowledgeGraphDatasource)).resolves.toEqual([{ name: 'loki-team' }]);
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

    await Promise.all([
      owners().namespaces(),
      owners().entityCounts(),
      owners().teamNames(),
      owningTeams(knowledgeGraphDatasource),
    ]);

    expect(most).toBe(1);
  });
});
