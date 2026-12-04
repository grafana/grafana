import { render, screen } from 'test/test-utils';

import { getDataSourceInstance, getDataSourceInstanceList } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { contextSrv } from 'app/core/services/context_srv';

import {
  knowledgeGraphDatasource,
  knowledgeGraphInstance,
  mockEntitySearch,
  mockOwnedNamespaces,
} from '../mockKnowledgeGraphApi';
import { resetOwnedScope } from '../ownedScope';
import { accessibleAppPage } from '../solutions/pluginPages';

import { AlertIncidentTabsWithData, setupAlertIncidentTabsTests } from './alertIncidentTabsTestUtils';

// The datasource registry is not available under Jest, so the listing and the instance lookup are stubbed.
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstance: jest.fn(),
  getDataSourceInstanceList: jest.fn(),
  getDefaultDataSourceInstanceListItem: jest.fn(),
}));

jest.mock('../analytics/main', () => ({
  ctaClicked: jest.fn(),
  tabChanged: jest.fn(),
  clearHistoryClicked: jest.fn(),
  homepageViewed: jest.fn(),
  ownedScopeResolved: jest.fn(),
}));

jest.mock('app/core/services/context_srv', () => ({
  contextSrv: {
    ...jest.requireActual('app/core/services/context_srv').contextSrv,
    hasPermission: jest.fn(),
    isSignedIn: true,
  },
}));

jest.mock('../solutions/pluginPages', () => ({
  ...jest.requireActual('../solutions/pluginPages'),
  accessibleAppPage: jest.fn(),
}));

setupAlertIncidentTabsTests();

const TAB = { name: 'Service problems' };

beforeEach(() => {
  resetOwnedScope();
  setTestFlags({ [FlagKeys.GrafanaHomepageKnowledgeGraphScope]: true });
  jest.mocked(getDataSourceInstanceList).mockResolvedValue([knowledgeGraphDatasource]);
  jest.mocked(getDataSourceInstance).mockImplementation(knowledgeGraphInstance);
  jest.replaceProperty(contextSrv.user, 'email', 'jo@example.com');
  jest.mocked(accessibleAppPage).mockResolvedValue(null);
});

afterEach(() => {
  setTestFlags({});
});

describe('AlertIncidentTabs service problems', () => {
  it('offers them to a user whose teams own a namespace, and searches only once the tab is opened', async () => {
    mockOwnedNamespaces(['loki-dev']);
    const searches = mockEntitySearch([
      {
        name: 'gateway',
        scope: { namespace: 'loki-dev' },
        insights: [{ name: 'ErrorRatioBreach', category: 'error', severity: 'critical' }],
      },
    ]);
    const { user } = render(<AlertIncidentTabsWithData />);

    const tab = await screen.findByRole('tab', TAB);
    expect(searches).toHaveLength(0);

    await user.click(tab);

    expect(await screen.findByText('gateway')).toBeInTheDocument();
    expect(searches).toHaveLength(1);
  });

  it('offers none when the teams own no namespace: there is nothing to scope the list by', async () => {
    mockOwnedNamespaces([]);
    render(<AlertIncidentTabsWithData />);

    // The alerts list waits for the same lookup of the owned namespaces, so it has settled by now. With
    // nothing to trace an alert by, it says so instead of calling the stack all clear.
    expect(await screen.findByText(/^No alerts are traced to your teams\./)).toBeInTheDocument();
    expect(screen.queryByRole('tab', TAB)).not.toBeInTheDocument();
  });
});

describe('AlertIncidentTabs alerts filter', () => {
  it("starts at the user's teams and offers no way to list every alert", async () => {
    mockOwnedNamespaces(['loki-dev']);
    const { user } = render(<AlertIncidentTabsWithData />);

    const filter = await screen.findByRole('combobox', { name: 'Filter alerts by label' });
    expect(filter).toHaveDisplayValue('Your teams');
    await user.click(filter);

    expect(await screen.findByRole('option', { name: 'Your teams' })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: 'All alerts' })).not.toBeInTheDocument();
  });
});
