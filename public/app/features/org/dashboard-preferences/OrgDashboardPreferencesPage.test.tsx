import { http, HttpResponse } from 'msw';
import { selectOptionInTest } from 'test/helpers/selectOptionInTest';
import { act, render, screen, waitFor } from 'test/test-utils';

import { locationService, setBackendSrv } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { DASHBOARD_PREFERENCES_URL } from '@grafana/test-utils/handlers';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { mockDashboardPreferences, setMockDashboardPreferences, setTestFlags } from '@grafana/test-utils/unstable';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';

import OrgDashboardPreferencesPage from './OrgDashboardPreferencesPage';

setBackendSrv(backendSrv);
setupMockServer();

const renderPage = () =>
  render(<OrgDashboardPreferencesPage />, { historyOptions: { initialEntries: ['/org/dashboards'] } });

const save = async (user: ReturnType<typeof renderPage>['user']) => {
  await user.click(screen.getByRole('button', { name: 'Save preferences' }));
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Save preferences' })).not.toBeInTheDocument());
};

describe('OrgDashboardPreferencesPage', () => {
  const originalOrgName = contextSrv.user.orgName;

  beforeEach(() => {
    contextSrv.user.orgName = 'Main Org.';
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
  });

  afterEach(async () => {
    contextSrv.user.orgName = originalOrgName;
    jest.restoreAllMocks();
    // setTestFlags fires OpenFeature events that update the still-mounted page.
    await act(async () => {
      setTestFlags({});
    });
  });

  it('redirects to /org with the flag off and sends no request', async () => {
    setTestFlags({ [FlagKeys.GrafanaDashboardPreferences]: false });
    const requests: string[] = [];
    server.events.on('request:start', ({ request }) => {
      requests.push(request.url);
    });

    renderPage();

    await waitFor(() => expect(locationService.getLocation().pathname).toBe('/org'));
    expect(requests.filter((url) => url.includes('dashboardpreferences'))).toEqual([]);
    server.events.removeAllListeners();
  });

  describe('with the flag on', () => {
    beforeEach(() => {
      setTestFlags({ [FlagKeys.GrafanaDashboardPreferences]: true });
    });

    it('shows the Dashboards tab selected', async () => {
      renderPage();

      expect(await screen.findByRole('tab', { name: 'Dashboards' })).toHaveAttribute('aria-selected', 'true');
      expect(screen.getByRole('tab', { name: 'General' })).toHaveAttribute('href', '/org');
    });

    it('fresh org saves and creates the tier', async () => {
      const { user } = renderPage();

      expect(await screen.findByRole('heading', { name: 'Dashboard preferences for Main Org.' })).toBeInTheDocument();
      expect(screen.getAllByText('Grafana default')).toHaveLength(5);

      await user.click(screen.getByLabelText(/^Preload panels/));
      expect(screen.getByText('1 unsaved change')).toBeInTheDocument();
      await save(user);

      expect(mockDashboardPreferences.namespace).toEqual({ dashboard: { preload: true } });
      expect(screen.getByText('Set for Main Org.')).toBeInTheDocument();
    });

    it('reverting a field clears it', async () => {
      setMockDashboardPreferences('namespace', { dashboard: { preload: true, cursorSync: 'Crosshair' } });
      const { user } = renderPage();

      await user.click(await screen.findByRole('button', { name: 'Revert Cursor sync to Grafana default' }));
      await save(user);

      expect(mockDashboardPreferences.namespace).toEqual({ dashboard: { preload: true } });
    });

    it('a reset field shows the default and can be set', async () => {
      setMockDashboardPreferences('namespace', { reset: ['dashboard.autoRefresh'] });
      const { user } = renderPage();

      expect(await screen.findAllByText('Grafana default')).toHaveLength(5);
      await selectOptionInTest(screen.getByLabelText(/^Auto refresh/), '1m');
      await save(user);

      expect(mockDashboardPreferences.namespace).toEqual({ dashboard: { autoRefresh: '1m' } });
    });

    it('a stored auto refresh outside the intervals stays selected', async () => {
      setMockDashboardPreferences('namespace', {
        dashboard: { autoRefresh: '2m', autoRefreshIntervals: ['1m', '5m'] },
      });
      renderPage();

      expect(await screen.findByText('2m')).toBeInTheDocument();
    });

    it('discard restores stored values', async () => {
      setMockDashboardPreferences('namespace', { dashboard: { preload: true } });
      const patches: unknown[] = [];
      server.events.on('request:start', ({ request }) => {
        if (request.method === 'PATCH') {
          patches.push(request.url);
        }
      });
      const { user } = renderPage();

      const preload = await screen.findByLabelText(/^Preload panels/);
      await user.click(preload);
      await user.click(screen.getByRole('radio', { name: 'Tooltip' }));
      expect(screen.getByText('2 unsaved changes')).toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: 'Discard' }));

      expect(preload).toBeChecked();
      expect(screen.getByRole('radio', { name: 'Off' })).toBeChecked();
      expect(screen.queryByRole('button', { name: 'Save preferences' })).not.toBeInTheDocument();
      expect(patches).toEqual([]);
      server.events.removeAllListeners();
    });

    it('a 422 shows on its field', async () => {
      setMockDashboardPreferences('namespace', { dashboard: { autoRefreshIntervals: ['1m'] } });
      server.use(
        http.patch(`${DASHBOARD_PREFERENCES_URL}/:name`, () =>
          HttpResponse.json(
            {
              kind: 'Status',
              apiVersion: 'v1',
              metadata: {},
              status: 'Failure',
              message: 'DashboardPreferences.dashboard.grafana.app "namespace" is invalid',
              code: 422,
              details: {
                causes: [
                  { field: 'spec.dashboard.autoRefreshIntervals.0', message: 'below the minimum refresh interval' },
                ],
              },
            },
            { status: 422 }
          )
        )
      );
      const { user } = renderPage();

      await user.click(await screen.findByLabelText(/^Preload panels/));
      await user.click(screen.getByRole('button', { name: 'Save preferences' }));

      expect(await screen.findByText('below the minimum refresh interval')).toBeInTheDocument();
      expect(mockDashboardPreferences.namespace).toEqual({ dashboard: { autoRefreshIntervals: ['1m'] } });
    });

    it('is read-only without write permission', async () => {
      jest
        .spyOn(contextSrv, 'hasPermission')
        .mockImplementation((action) => action !== AccessControlAction.OrgsPreferencesWrite);
      setMockDashboardPreferences('namespace', { dashboard: { preload: true } });
      renderPage();

      expect(await screen.findByLabelText(/^Preload panels/)).toBeDisabled();
      expect(screen.getByText('Set for Main Org.')).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /^Revert/ })).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Save preferences' })).not.toBeInTheDocument();
    });
  });
});
