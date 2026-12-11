import { http, HttpResponse } from 'msw';

import { getDataSourceInstance, setBackendSrv } from '@grafana/runtime';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';

import { resolveOverviewCard } from '../Overview/solutionGroups';
import {
  CYPHER_PATH,
  ENTITY_COUNT_PATH,
  knowledgeGraphDatasource,
  knowledgeGraphInstance,
  mockEntityCounts,
  mockOwnedNamespaces,
  mockOwnership,
} from '../knowledgeGraph/mockKnowledgeGraphApi';
import { ownersFor, resetOwners } from '../teamScope/owners';

import { knowledgeGraphSolutions } from './knowledgeGraphSolution';
import { accessibleAppPage } from './pluginPages';

// The datasource registry is not available under Jest, so the instance lookup is stubbed.
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstance: jest.fn(),
}));

jest.mock('./pluginPages', () => ({
  ...jest.requireActual('./pluginPages'),
  accessibleAppPage: jest.fn(),
}));

setBackendSrv(backendSrv);
setupMockServer();

const mockAccessibleAppPage = jest.mocked(accessibleAppPage);

// One stack's answer: its SLOs by team label, and its services and databases by namespace.
const STACK = {
  Slo: {
    total: 427,
    withInsights: 0,
    groups: {
      o11y_apps_backend: { total: 15, withInsights: 0 },
      loki: { total: 18, withInsights: 0 },
      search_storage: { total: 27, withInsights: 0 },
    },
  },
  Service: {
    total: 49904,
    withInsights: 5444,
    groups: {
      'loki-dev': { total: 30, withInsights: 1 },
      'loki-prod': { total: 8, withInsights: 0 },
      mimir: { total: 900, withInsights: 40 },
    },
  },
  Database: {
    total: 1583,
    withInsights: 5,
    groups: { 'loki-dev': { total: 2, withInsights: 0 }, mimir: { total: 12, withInsights: 1 } },
  },
};

const NOT_PLACED = { card: null, unread: false };
const NOT_READ = { card: null, unread: true };

/** The cards of a homepage viewed as `team`; as the teams of the signed-in user when it names none. */
function cards(team: string | null = null) {
  const solutions = knowledgeGraphSolutions(ownersFor(knowledgeGraphDatasource, team));
  const byId = Object.fromEntries(solutions.map((solution) => [solution.id, solution]));
  return {
    slo: byId['slo'],
    application: byId['application-observability'],
    database: byId['database-observability'],
    serviceCenter: byId['service-center'],
  };
}

beforeEach(() => {
  resetOwners();
  jest.mocked(getDataSourceInstance).mockImplementation(knowledgeGraphInstance);
  jest.replaceProperty(contextSrv.user, 'email', 'jo@example.com');
  mockAccessibleAppPage.mockReset();
  mockAccessibleAppPage.mockImplementation(async (appId, path) => `/a/${appId}${path}`);
  // The user's teams own nothing unless a test says so.
  mockOwnership();
});

afterEach(() => {
  jest.restoreAllMocks();
});

describe('knowledgeGraphSolutions', () => {
  it('places no card, and asks for no count, for a user nothing on the stack can be traced to', async () => {
    const requests = mockEntityCounts(STACK);
    const { slo, application, database, serviceCenter } = cards();

    await expect(resolveOverviewCard(slo)).resolves.toEqual(NOT_PLACED);
    await expect(resolveOverviewCard(application)).resolves.toEqual(NOT_PLACED);
    await expect(resolveOverviewCard(database)).resolves.toEqual(NOT_PLACED);
    await expect(resolveOverviewCard(serviceCenter)).resolves.toEqual(NOT_PLACED);
    await expect(application.stats()).resolves.toBeNull();
    expect(requests).toEqual([]);
  });

  it("counts what lives in the namespaces the user's teams own, from one request for the last hour", async () => {
    mockOwnedNamespaces(['loki-dev', 'loki-prod']);
    const requests = mockEntityCounts(STACK);
    const { slo, application, database } = cards();

    await expect(resolveOverviewCard(application)).resolves.toMatchObject({
      card: { kind: 'live', needsAttention: true },
    });
    await expect(application.datasource()).resolves.toEqual(knowledgeGraphDatasource);
    await expect(application.stats()).resolves.toEqual({
      primary: '38 services',
      secondary: 'In namespaces your teams own',
    });
    await expect(application.alert()).resolves.toEqual({
      primary: '1 with failure, error or saturation insights · last hour',
    });
    await expect(resolveOverviewCard(database)).resolves.toMatchObject({
      card: { kind: 'live', needsAttention: false },
    });
    await expect(database.stats()).resolves.toEqual({
      primary: '2 databases',
      secondary: 'In namespaces your teams own',
    });
    await expect(database.alert()).resolves.toBeNull();
    // A namespace traces no SLO to a team, and these teams go by no name to match a label with.
    await expect(resolveOverviewCard(slo)).resolves.toEqual(NOT_PLACED);

    expect(requests).toHaveLength(1);
    // Only the types something could trace to the teams are counted, each split by what does.
    expect(requests[0].items).toEqual(
      ['Service', 'Database'].map((entityType) => ({
        entityType,
        withInsights: { insightSource: 'SELF', alertCategories: ['failure', 'error', 'saturation'] },
        groupBy: ['namespace'],
      }))
    );
    expect(requests[0].timeCriteria.end - requests[0].timeCriteria.start).toBe(3_600_000);
  });

  it('places no services card when the namespaces the teams own hold no service', async () => {
    mockOwnedNamespaces(['tempo-dev']);
    mockEntityCounts(STACK);
    const { application } = cards();

    await expect(resolveOverviewCard(application)).resolves.toEqual(NOT_PLACED);
    await expect(application.stats()).resolves.toBeNull();
  });

  it("counts what a team the homepage is viewed as owns, in place of the user's teams", async () => {
    mockOwnership({
      namespaces: ['mimir'],
      groups: { loki: { namespaces: ['loki-dev', 'loki-prod'], entities: { System: 4 } } },
    });
    mockEntityCounts(STACK);
    const { slo, application, serviceCenter } = cards('loki');

    await expect(application.stats()).resolves.toEqual({
      primary: '38 services',
      secondary: 'In namespaces your teams own',
    });
    // The team's name is what its SLOs are labelled with.
    await expect(slo.stats()).resolves.toEqual({ primary: '18 SLOs', secondary: 'Labelled for your teams' });
    await expect(serviceCenter.stats()).resolves.toMatchObject({ primary: '4 systems' });
  });

  it.each([
    {
      name: "a Grafana team's title",
      memberships: [{ name: 'ff5v8in4', title: 'O11y Apps Backend' }],
      slos: '15 SLOs',
    },
    { name: "a group's name", memberships: [{ name: 'loki' }], slos: '18 SLOs' },
    {
      name: "a group's display name",
      memberships: [{ name: 'grafana-search-storage', displayName: 'Search & Storage' }],
      slos: '27 SLOs',
    },
    {
      name: 'several teams, added up',
      memberships: [{ name: 'ff5v8in4', title: 'O11y Apps Backend' }, { name: 'loki' }],
      slos: '33 SLOs',
    },
  ])(
    'counts the SLOs whose team label matches $name, whatever its case or separators',
    async ({ memberships, slos }) => {
      mockOwnership({ memberships });
      const requests = mockEntityCounts(STACK);
      const { slo } = cards();

      await expect(resolveOverviewCard(slo)).resolves.toMatchObject({ card: { kind: 'live' } });
      await expect(slo.stats()).resolves.toEqual({ primary: slos, secondary: 'Labelled for your teams' });
      expect(requests[0].items).toEqual([expect.objectContaining({ entityType: 'Slo', groupBy: ['team_name'] })]);
    }
  );

  it("places no SLO card when no SLO's team label names one of the user's teams", async () => {
    mockOwnership({ memberships: [{ name: 'eerxzqe5', title: 'Grafana Frontend Navigation' }] });
    mockEntityCounts(STACK);

    await expect(resolveOverviewCard(cards().slo)).resolves.toEqual(NOT_PLACED);
  });

  it('places no card, and reports it could not be read, when the count fails', async () => {
    mockOwnership({ memberships: [{ name: 'loki' }] });
    server.use(http.post(ENTITY_COUNT_PATH, () => HttpResponse.json({ message: 'nope' }, { status: 500 })));

    await expect(resolveOverviewCard(cards().slo)).resolves.toEqual(NOT_READ);
  });

  it('places no card, and reports none could be read, when the graph cannot say what the teams own', async () => {
    server.use(http.post(CYPHER_PATH, () => HttpResponse.json({ message: 'nope' }, { status: 500 })));
    const requests = mockEntityCounts(STACK);
    const { slo, application, serviceCenter } = cards();

    await expect(resolveOverviewCard(slo)).resolves.toEqual(NOT_READ);
    await expect(resolveOverviewCard(application)).resolves.toEqual(NOT_READ);
    await expect(resolveOverviewCard(serviceCenter)).resolves.toEqual(NOT_READ);
    expect(requests).toEqual([]);
  });

  it("opens the card's app, and offers no action to a user who cannot reach it", async () => {
    mockEntityCounts(STACK);

    await expect(cards().slo.cta()).resolves.toEqual({
      label: 'Open SLO',
      href: '/a/grafana-slo-app',
      action: 'open_solution',
    });

    mockAccessibleAppPage.mockResolvedValue(null);
    await expect(cards().slo.cta()).resolves.toBeNull();
  });

  it("places the Service Center card with what the user's teams own in the catalog", async () => {
    mockOwnership({ entities: { Namespace: 179, Resource: 131, System: 10, API: 1 } });
    mockEntityCounts(STACK);
    const { serviceCenter } = cards();

    await expect(resolveOverviewCard(serviceCenter)).resolves.toMatchObject({
      card: { kind: 'live', needsAttention: false },
    });
    await expect(serviceCenter.stats()).resolves.toEqual({
      primary: '10 systems',
      secondary: 'Owned by your teams · 1 API · 131 resources',
    });
    await expect(serviceCenter.cta()).resolves.toEqual({
      label: 'Open Service Center',
      href: '/a/grafana-servicecenter-app/services',
      action: 'open_solution',
    });
  });

  it('places no Service Center card for a user whose teams own nothing in the catalog', async () => {
    mockOwnership({ namespaces: ['loki-dev'], entities: { Namespace: 3 } });
    mockEntityCounts(STACK);

    await expect(resolveOverviewCard(cards().serviceCenter)).resolves.toEqual(NOT_PLACED);
  });
});
