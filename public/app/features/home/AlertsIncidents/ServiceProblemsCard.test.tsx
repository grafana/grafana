import { http, HttpResponse } from 'msw';
import { render, screen, within } from 'test/test-utils';

import { getDataSourceInstance, getDataSourceInstanceList, locationService, setBackendSrv } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';

import {
  ENTITY_SEARCH_PATH,
  knowledgeGraphDatasource,
  knowledgeGraphInstance,
  mockEntitySearch,
  mockOwnedNamespaces,
  mockOwnership,
} from '../mockKnowledgeGraphApi';
import { resetOwnedScope } from '../ownedScope';
import { accessibleAppPage } from '../solutions/pluginPages';

import { ServiceProblemsCard } from './ServiceProblemsCard';

// The datasource registry is not available under Jest, so the listing and the instance lookup are stubbed.
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstance: jest.fn(),
  getDataSourceInstanceList: jest.fn(),
  getDefaultDataSourceInstanceListItem: jest.fn(),
}));

jest.mock('../analytics/main', () => ({ ownedScopeResolved: jest.fn() }));

jest.mock('../solutions/pluginPages', () => ({
  ...jest.requireActual('../solutions/pluginPages'),
  accessibleAppPage: jest.fn(),
}));

setBackendSrv(backendSrv);
setupMockServer();

const mockAccessibleAppPage = jest.mocked(accessibleAppPage);

// What the graph answers for a team's namespaces: three services with a problem, and one that only deviates.
const SERVICES = [
  {
    name: 'querier',
    scope: { env: 'prod', namespace: 'loki-prod' },
    insights: [{ name: 'OUTBOUND::span_errors::ErrorRatioBreach', category: 'error', severity: 'critical' }],
  },
  {
    name: 'ingester',
    scope: { env: 'dev', namespace: 'loki-dev' },
    insights: [{ name: 'KubeStatefulsetDown', category: 'failure', severity: 'warning' }],
  },
  {
    name: 'gateway',
    scope: { env: 'prod', site: 'us-east', namespace: 'loki-prod' },
    insights: [
      { name: 'INBOUND::RequestRateAnomaly', category: 'anomaly', severity: 'warning' },
      { name: 'INBOUND::p99_breach::LatencyP99ErrorBuildup', category: 'error', severity: 'warning' },
      { name: 'INBOUND::server_errors::ErrorRatioBreach', category: 'error', severity: 'critical' },
      { name: 'OUTBOUND::span_errors::ErrorRatioBreach', category: 'error', severity: 'critical' },
    ],
  },
  {
    name: 'compactor',
    scope: { env: 'prod', namespace: 'loki-prod' },
    insights: [{ name: 'INBOUND::RequestRateAnomaly', category: 'anomaly', severity: 'warning' }],
  },
];

beforeEach(() => {
  resetOwnedScope();
  setTestFlags({ [FlagKeys.GrafanaHomepageKnowledgeGraphScope]: true });
  jest.mocked(getDataSourceInstanceList).mockResolvedValue([knowledgeGraphDatasource]);
  jest.mocked(getDataSourceInstance).mockImplementation(knowledgeGraphInstance);
  jest.replaceProperty(contextSrv, 'isSignedIn', true);
  jest.replaceProperty(contextSrv.user, 'email', 'jo@example.com');
  mockAccessibleAppPage.mockReset();
  mockAccessibleAppPage.mockImplementation(async (appId, path) => `/a/${appId}${path}`);
  mockOwnedNamespaces(['loki-dev', 'loki-prod']);
});

afterEach(() => {
  setTestFlags({});
  locationService.push('/');
  jest.restoreAllMocks();
});

describe('ServiceProblemsCard', () => {
  it("lists the services with a problem in the namespaces the user's teams own, worst first", async () => {
    const requests = mockEntitySearch(SERVICES);

    render(<ServiceProblemsCard />);

    const [first, second, third, ...others] = await screen.findAllByRole('listitem');
    expect(others).toEqual([]);
    // Critical before warning, and among the critical the one with more problem insights.
    expect(within(first).getByText('gateway')).toBeInTheDocument();
    expect(within(first).getByText('loki-prod · prod · us-east')).toBeInTheDocument();
    expect(within(first).getByText('Critical')).toBeInTheDocument();
    // Its worst insight by name, each name once; the deviation is not a problem.
    expect(within(first).getByText('ErrorRatioBreach +1')).toBeInTheDocument();
    expect(within(second).getByText('querier')).toBeInTheDocument();
    expect(within(second).getByText('ErrorRatioBreach')).toBeInTheDocument();
    expect(within(third).getByText('ingester')).toBeInTheDocument();
    expect(within(third).getByText('Warning')).toBeInTheDocument();
    expect(within(third).getByText('KubeStatefulsetDown')).toBeInTheDocument();

    expect(requests).toHaveLength(1);
    expect(requests[0]).toMatchObject({
      scopeCriteria: { nameAndValues: { namespace: ['loki-dev', 'loki-prod'] } },
      filterCriteria: [{ entityType: 'Service', havingAssertion: true }],
      pageNum: 0,
      includeTraffic: false,
    });
    expect(requests[0].timeCriteria.end - requests[0].timeCriteria.start).toBe(3_600_000);
  });

  it('links each service to its insights in the Knowledge Graph app, by name and scope', async () => {
    mockEntitySearch(SERVICES);

    render(<ServiceProblemsCard />);

    const [first] = await screen.findAllByRole('link');
    const url = new URL(first.getAttribute('href') ?? '', 'http://localhost');
    expect(url.pathname).toBe('/a/grafana-asserts-app/assertions');
    expect(Object.fromEntries(url.searchParams)).toEqual({
      start: 'now-1h',
      end: 'now',
      'env[0]': 'prod',
      'we[0][sc][env]': 'prod',
      'namespace[0]': 'loki-prod',
      'we[0][sc][ns]': 'loki-prod',
      'site[0]': 'us-east',
      'we[0][sc][site]': 'us-east',
      'we[0][n]': 'gateway',
      'we[0][tp]': 'Service',
      view: 'BY_ENTITY',
    });
  });

  it('lists the services as plain text for a user who cannot open the Knowledge Graph app', async () => {
    mockAccessibleAppPage.mockResolvedValue(null);
    mockEntitySearch(SERVICES);

    render(<ServiceProblemsCard />);

    expect(await screen.findByText('gateway')).toBeInTheDocument();
    expect(screen.queryByRole('link')).not.toBeInTheDocument();
  });

  it('says all clear when no service has more than a deviation', async () => {
    mockEntitySearch(SERVICES.filter((service) => service.name === 'compactor'));

    render(<ServiceProblemsCard />);

    expect(await screen.findByText(/^All clear! No service in your teams' namespaces had/)).toBeInTheDocument();
    expect(screen.queryByRole('listitem')).not.toBeInTheDocument();
  });

  it('lists the services of the team the homepage is viewed as', async () => {
    mockOwnership({ namespaces: ['loki-dev'], groups: { 'mimir-team': { namespaces: ['mimir-prod'] } } });
    const requests = mockEntitySearch(SERVICES);
    locationService.push('/?team=mimir-team');

    render(<ServiceProblemsCard />);

    expect(await screen.findByText('gateway')).toBeInTheDocument();
    expect(requests.map((request) => request.scopeCriteria.nameAndValues.namespace)).toEqual([['mimir-prod']]);
  });

  it('offers a retry when the search fails, and lists the services once it answers', async () => {
    server.use(http.post(ENTITY_SEARCH_PATH, () => HttpResponse.json({ message: 'nope' }, { status: 500 })));
    const { user } = render(<ServiceProblemsCard />);
    expect(await screen.findByText('Could not load service problems')).toBeInTheDocument();

    mockEntitySearch(SERVICES);
    await user.click(screen.getByRole('button', { name: 'Retry' }));

    expect(await screen.findByText('gateway')).toBeInTheDocument();
  });
});
