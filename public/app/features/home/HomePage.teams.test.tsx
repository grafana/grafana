import { http, HttpResponse } from 'msw';
import { render, screen } from 'test/test-utils';

import { OrgRole } from '@grafana/data';
import { setBackendSrv, setPluginComponentsHook } from '@grafana/runtime';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';
import { usePluginBridge } from 'app/features/alerting/unified/hooks/usePluginBridge';

import HomePage from './HomePage';
import { arrangeKnowledgeGraphStack, mockEntityCounts, mockOwnership } from './knowledgeGraph/mockKnowledgeGraphApi';

// The datasource registry is not available under Jest, so the listing and the instance lookup are stubbed.
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstance: jest.fn(),
  getDataSourceInstanceList: jest.fn(),
  getDefaultDataSourceInstanceListItem: jest.fn(),
}));

jest.mock('app/features/alerting/unified/hooks/usePluginBridge', () => ({
  ...jest.requireActual('app/features/alerting/unified/hooks/usePluginBridge'),
  usePluginBridge: jest.fn(),
}));

jest.mock('./analytics/main', () => ({
  ctaClicked: jest.fn(),
  tabChanged: jest.fn(),
  clearHistoryClicked: jest.fn(),
  homepageViewed: jest.fn(),
  recentActivityShown: jest.fn(),
}));

setBackendSrv(backendSrv);
setupMockServer();

beforeEach(() => {
  window.localStorage.clear();
  arrangeKnowledgeGraphStack();
  setPluginComponentsHook(() => ({ components: [], isLoading: false }));
  jest.mocked(usePluginBridge).mockReturnValue({ installed: false, loading: false });

  jest.replaceProperty(contextSrv, 'isSignedIn', true);
  jest.replaceProperty(contextSrv.user, 'uid', 'u000000001');
  jest.replaceProperty(contextSrv.user, 'email', 'jo@example.com');
  jest.replaceProperty(contextSrv.user, 'orgRole', OrgRole.Viewer);
  // Without alerting or plugin permissions the alerts card and the recommendations render nothing.
  jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(false);
  server.use(
    http.get('/api/user/teams', () => HttpResponse.json([])),
    // Report any probed app plugin as absent so plugin-gated cards and actions render nothing.
    http.get('/api/plugins/:pluginId/settings', () => HttpResponse.json({ enabled: false }))
  );
});

afterEach(() => {
  jest.restoreAllMocks();
});

describe('HomePage on a stack with a Knowledge Graph', () => {
  it("keeps to what the user's teams own, and offers to view it as another team", async () => {
    mockOwnership({ memberships: [{ name: 'loki' }], groups: { 'loki-team': {} } });
    mockEntityCounts({ Slo: { total: 427, withInsights: 0, groups: { loki: { total: 18, withInsights: 0 } } } });

    render(<HomePage />);

    expect(await screen.findByRole('combobox', { name: 'View the homepage as a team' })).toHaveValue('Your teams');
    // The Overview holds the cards the Knowledge Graph fills in for the teams, and calls them theirs.
    expect(await screen.findByText('18 SLOs')).toBeInTheDocument();
    expect(await screen.findByRole('button', { name: /your solutions/i })).toBeInTheDocument();
  });
});
