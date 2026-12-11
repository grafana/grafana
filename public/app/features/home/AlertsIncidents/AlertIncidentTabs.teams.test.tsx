import { http, HttpResponse } from 'msw';
import { render, screen, waitFor } from 'test/test-utils';

import server from '@grafana/test-utils/server';
import { contextSrv } from 'app/core/services/context_srv';

import {
  arrangeKnowledgeGraphStack,
  CYPHER_PATH,
  mockOwnedNamespaces,
  mockOwnership,
} from '../knowledgeGraph/mockKnowledgeGraphApi';

import {
  AlertIncidentTabsWithData,
  activeIncident,
  mockIrmPlugin,
  setupAlertIncidentTabsTests,
} from './alertIncidentTabsTestUtils';
import { ACTIVE_INCIDENTS_QUERY, mockIncidentFields, mockIncidents } from './mockIncidentsApi';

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
}));

jest.mock('app/core/services/context_srv', () => ({
  contextSrv: {
    ...jest.requireActual('app/core/services/context_srv').contextSrv,
    hasPermission: jest.fn(),
    isSignedIn: true,
  },
}));

setupAlertIncidentTabsTests();

// A stack with a Knowledge Graph: the tabs keep to what the user's teams own.
beforeEach(() => {
  arrangeKnowledgeGraphStack();
  jest.replaceProperty(contextSrv.user, 'email', 'jo@example.com');
});

const failGraph = () =>
  server.use(http.post(CYPHER_PATH, () => HttpResponse.json({ message: 'nope' }, { status: 500 })));

describe("AlertIncidentTabs kept to the user's teams", () => {
  describe('firing alerts', () => {
    it("starts at the user's teams and offers no way to list every alert", async () => {
      mockOwnedNamespaces(['loki-dev']);
      const { user } = render(<AlertIncidentTabsWithData />);

      const filter = await screen.findByRole('combobox', { name: 'Filter alerts by label' });
      expect(filter).toHaveDisplayValue('Your teams');
      await user.click(filter);

      expect(await screen.findByRole('option', { name: 'Your teams' })).toBeInTheDocument();
      expect(screen.queryByRole('option', { name: 'All alerts' })).not.toBeInTheDocument();
    });

    it('says no alert is traced to the teams, not that all is clear, when they have nothing to trace one by', async () => {
      mockOwnedNamespaces([]);

      render(<AlertIncidentTabsWithData />);

      expect(await screen.findByText(/^No alerts are traced to your teams\./)).toBeInTheDocument();
    });

    it('says the alerts could not be loaded, not that all is clear, when the graph cannot say what the teams own', async () => {
      failGraph();

      render(<AlertIncidentTabsWithData />);

      expect(await screen.findByText('Could not load firing alerts')).toBeInTheDocument();
    });
  });

  describe('incidents', () => {
    // The org labels its incidents with a team under two fields, and with the service they hit.
    const mockIncidentLabels = () =>
      mockIncidentFields([
        { slug: 'team', name: 'team', domainName: 'labels', selectoptions: [{ value: 'loki' }, { value: 'mimir' }] },
        {
          slug: 'team_name',
          name: 'team_name',
          domainName: 'labels',
          selectoptions: [{ value: 'Loki-Squad' }, { value: 'alerting' }],
        },
        {
          slug: 'service_name',
          name: 'service_name',
          domainName: 'labels',
          selectoptions: [{ value: 'loki' }, { value: 'ingester' }],
        },
      ]);

    beforeEach(() => {
      // Without alerts to read, the incidents tab is the one open.
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(false);
      mockIrmPlugin();
      mockIncidentLabels();
    });

    it("lists only the incidents whose team or team_name label names one of the user's teams", async () => {
      mockOwnership({ memberships: [{ name: 'loki' }, { name: 'loki-squad', displayName: 'Loki Squad' }] });
      const queries = mockIncidents([activeIncident]);

      render(<AlertIncidentTabsWithData />);

      expect(await screen.findByText('Database outage')).toBeInTheDocument();
      // A label names a team under any labeling convention. The service label names none, whatever it holds.
      expect(queries).toEqual([`${ACTIVE_INCIDENTS_QUERY} or(field:team:"loki" field:team_name:"Loki-Squad")`]);
    });

    it('narrows them by a picked label, and offers no way to list every incident', async () => {
      mockOwnership({ memberships: [{ name: 'loki' }] });
      const queries = mockIncidents([activeIncident]);
      const { user } = render(<AlertIncidentTabsWithData />);

      const filter = await screen.findByRole('combobox', { name: 'Filter incidents by label' });
      expect(filter).toHaveDisplayValue('Your teams');
      await user.click(filter);
      expect(await screen.findByRole('option', { name: 'Your teams' })).toBeInTheDocument();
      expect(screen.queryByRole('option', { name: 'All incidents' })).not.toBeInTheDocument();
      await user.click(screen.getByRole('option', { name: 'ingester' }));

      await waitFor(() => expect(queries).toHaveLength(2));
      expect(queries[1]).toBe(`${ACTIVE_INCIDENTS_QUERY} or(field:team:"loki") field:service_name:"ingester"`);
    });

    it('asks for no incident, and says none is traced to the teams, when no team label names one of them', async () => {
      mockOwnership({ memberships: [{ name: 'frontend-platform' }] });
      const queries = mockIncidents([activeIncident]);

      render(<AlertIncidentTabsWithData />);

      expect(await screen.findByText(/^No incidents are traced to your teams\./)).toBeInTheDocument();
      expect(queries).toEqual([]);
    });

    it('says the incidents could not be loaded, not that there are none, when the graph cannot name the teams', async () => {
      failGraph();
      const queries = mockIncidents([activeIncident]);
      const { user } = render(<AlertIncidentTabsWithData />);

      expect(await screen.findByText('Could not load active incidents')).toBeInTheDocument();
      expect(queries).toEqual([]);

      mockOwnership({ memberships: [{ name: 'loki' }] });
      await user.click(screen.getByRole('button', { name: 'Retry' }));

      expect(await screen.findByText('Database outage')).toBeInTheDocument();
    });

    it('lists the incidents of the team the homepage is viewed as', async () => {
      mockOwnership({ memberships: [{ name: 'loki' }], groups: { mimir: {} } });
      const queries = mockIncidents([activeIncident]);

      render(<AlertIncidentTabsWithData />, { historyOptions: { initialEntries: ['/?team=mimir'] } });

      expect(await screen.findByText('Database outage')).toBeInTheDocument();
      expect(queries).toEqual([`${ACTIVE_INCIDENTS_QUERY} or(field:team:"mimir")`]);
    });
  });
});
