import { http, HttpResponse } from 'msw';

import { getDataSourceInstance, getDataSourceInstanceList, setBackendSrv } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';

import { resolveOverviewCard } from '../Overview/solutionGroups';
import {
  ENTITY_COUNT_PATH,
  knowledgeGraphDatasource,
  knowledgeGraphInstance,
  mockEntityCounts,
  mockOwnedNamespaces,
  mockOwnership,
} from '../mockKnowledgeGraphApi';
import { resetOwnedScope } from '../ownedScope';

import { knowledgeGraphSolutions } from './knowledgeGraphSolution';
import { accessibleAppPage } from './pluginPages';

// The datasource registry is not available under Jest, so the listing and the instance lookup are stubbed.
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstance: jest.fn(),
  getDataSourceInstanceList: jest.fn(),
  getDefaultDataSourceInstanceListItem: jest.fn(),
}));

jest.mock('../analytics/main', () => ({ ownedScopeResolved: jest.fn() }));

jest.mock('./pluginPages', () => ({
  ...jest.requireActual('./pluginPages'),
  accessibleAppPage: jest.fn(),
}));

setBackendSrv(backendSrv);
setupMockServer();

const mockAccessibleAppPage = jest.mocked(accessibleAppPage);

// One stack's answer: it has SLOs, services and databases, and no frontend app reports.
const STACK = {
  Slo: { total: 427, withInsights: 0 },
  Service: {
    total: 49904,
    withInsights: 5444,
    byNamespace: {
      'loki-dev': { total: 30, withInsights: 1 },
      'loki-prod': { total: 8, withInsights: 0 },
      mimir: { total: 900, withInsights: 40 },
    },
  },
  Database: {
    total: 1583,
    withInsights: 5,
    byNamespace: { 'loki-dev': { total: 2, withInsights: 0 }, mimir: { total: 12, withInsights: 1 } },
  },
  Frontend: { total: 0, withInsights: 0 },
};

function cards() {
  const byId = Object.fromEntries(knowledgeGraphSolutions().map((solution) => [solution.id, solution]));
  return {
    slo: byId['slo'],
    application: byId['application-observability'],
    database: byId['database-observability'],
    frontend: byId['frontend-observability'],
    serviceCenter: byId['service-center'],
  };
}

beforeEach(() => {
  window.localStorage.clear();
  resetOwnedScope();
  setTestFlags({ [FlagKeys.GrafanaHomepageKnowledgeGraphScope]: true });
  jest.mocked(getDataSourceInstanceList).mockResolvedValue([knowledgeGraphDatasource]);
  jest.mocked(getDataSourceInstance).mockImplementation(knowledgeGraphInstance);
  jest.replaceProperty(contextSrv, 'isSignedIn', true);
  jest.replaceProperty(contextSrv.user, 'email', 'jo@example.com');
  mockAccessibleAppPage.mockReset();
  mockAccessibleAppPage.mockImplementation(async (appId, path) => `/a/${appId}${path}`);
  // The user's teams own nothing unless a test says so.
  mockOwnership();
});

afterEach(() => {
  setTestFlags({});
  jest.restoreAllMocks();
});

describe('knowledgeGraphSolutions', () => {
  it('places a card for each entity type the graph holds, and none for a type it does not', async () => {
    mockEntityCounts(STACK);
    const { slo, application, database, frontend } = cards();

    await expect(resolveOverviewCard(slo)).resolves.toMatchObject({ kind: 'live', needsAttention: false });
    await expect(resolveOverviewCard(application)).resolves.toMatchObject({ kind: 'live', needsAttention: true });
    await expect(resolveOverviewCard(database)).resolves.toMatchObject({ kind: 'live', needsAttention: true });
    await expect(resolveOverviewCard(frontend)).resolves.toBeNull();

    await expect(slo.datasource()).resolves.toEqual(knowledgeGraphDatasource);
    await expect(slo.stats()).resolves.toEqual({ primary: '427 SLOs', secondary: undefined });
    await expect(slo.alert()).resolves.toBeNull();
    await expect(application.stats()).resolves.toEqual({ primary: '49.9 K services', secondary: undefined });
    await expect(application.alert()).resolves.toEqual({
      primary: '5.44 K with failure, error or saturation insights · last hour',
    });
    await expect(database.stats()).resolves.toEqual({ primary: '1.58 K databases', secondary: undefined });
  });

  it('asks the graph once for every card, for problem insights over the last hour', async () => {
    const requests = mockEntityCounts(STACK);

    await Promise.all(knowledgeGraphSolutions().map(resolveOverviewCard));

    expect(requests).toHaveLength(1);
    // The user's teams own no namespace, so no type is split by namespace.
    expect(requests[0].items).toEqual(
      ['Slo', 'Service', 'Database', 'Frontend'].map((entityType) => ({
        entityType,
        withInsights: { insightSource: 'SELF', alertCategories: ['failure', 'error', 'saturation'] },
      }))
    );
    expect(requests[0].timeCriteria.end - requests[0].timeCriteria.start).toBe(3_600_000);
  });

  it("counts what lives in the namespaces the user's teams own from that one request, split by namespace", async () => {
    mockOwnedNamespaces(['loki-dev', 'loki-prod']);
    const requests = mockEntityCounts(STACK);
    const { slo, application, database } = cards();

    await expect(application.stats()).resolves.toEqual({
      primary: '38 services',
      secondary: 'In namespaces your teams own',
    });
    await expect(application.alert()).resolves.toEqual({
      primary: '1 with failure, error or saturation insights · last hour',
    });
    await expect(database.stats()).resolves.toEqual({
      primary: '2 databases',
      secondary: 'In namespaces your teams own',
    });
    await expect(database.alert()).resolves.toBeNull();
    // SLOs have no namespace: the card keeps the stack's count.
    await expect(slo.stats()).resolves.toEqual({ primary: '427 SLOs', secondary: undefined });
    await expect(resolveOverviewCard(application)).resolves.toMatchObject({ outsideOwnScope: false });

    expect(requests).toHaveLength(1);
    expect(requests[0].items.map(({ entityType, groupBy }) => [entityType, groupBy])).toEqual([
      ['Slo', undefined],
      ['Service', ['namespace']],
      ['Database', ['namespace']],
      ['Frontend', undefined],
    ]);
  });

  it("shows the stack's services, outside the user's own scope, when the owned namespaces hold none", async () => {
    mockOwnedNamespaces(['tempo-dev']);
    mockEntityCounts(STACK);
    const { application } = cards();

    await expect(application.stats()).resolves.toEqual({ primary: '49.9 K services', secondary: undefined });
    await expect(resolveOverviewCard(application)).resolves.toMatchObject({ kind: 'live', outsideOwnScope: true });
  });

  it("reads the namespaced cards as outside the user's own scope when the graph says their teams own no namespace", async () => {
    mockOwnedNamespaces([], true);
    mockEntityCounts(STACK);
    const { slo, application, database } = cards();

    await expect(resolveOverviewCard(application)).resolves.toMatchObject({ kind: 'live', outsideOwnScope: true });
    await expect(resolveOverviewCard(database)).resolves.toMatchObject({ kind: 'live', outsideOwnScope: true });
    // SLOs have no namespace, so who owns namespaces says nothing about them.
    await expect(resolveOverviewCard(slo)).resolves.toMatchObject({ kind: 'live', outsideOwnScope: false });
  });

  it('keeps the services card on a stack where no namespace has an owner', async () => {
    mockOwnedNamespaces([], false);
    mockEntityCounts(STACK);

    await expect(resolveOverviewCard(cards().application)).resolves.toMatchObject({ outsideOwnScope: false });
  });

  it('places no card, and asks for no count, on a stack without a Knowledge Graph datasource', async () => {
    jest.mocked(getDataSourceInstanceList).mockResolvedValue([]);
    const requests = mockEntityCounts(STACK);
    const { slo, application, serviceCenter } = cards();

    await expect(resolveOverviewCard(slo)).resolves.toBeNull();
    await expect(resolveOverviewCard(application)).resolves.toBeNull();
    await expect(resolveOverviewCard(serviceCenter)).resolves.toBeNull();
    await expect(slo.signal()).resolves.toBe('inactive');
    expect(requests).toEqual([]);
  });

  it('places no card, and reads as unknown, when the count fails', async () => {
    server.use(http.post(ENTITY_COUNT_PATH, () => HttpResponse.json({ message: 'nope' }, { status: 500 })));
    const { slo } = cards();

    await expect(resolveOverviewCard(slo)).resolves.toBeNull();
    await expect(slo.signal()).resolves.toBe('unknown');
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
      kind: 'live',
      needsAttention: false,
      outsideOwnScope: false,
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

    await expect(resolveOverviewCard(cards().serviceCenter)).resolves.toBeNull();
  });
});
