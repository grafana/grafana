import { http, HttpResponse } from 'msw';
import { selectOptionInTest } from 'test/helpers/selectOptionInTest';
import { act, render, screen, waitFor } from 'test/test-utils';

import { config, locationService, setBackendSrv } from '@grafana/runtime';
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

const orgSettingsNode = { id: 'org-settings', text: 'Default preferences', url: '/org' };

const renderPage = ({ withNavNode = true } = {}) =>
  render(<OrgDashboardPreferencesPage />, {
    historyOptions: { initialEntries: ['/org/dashboards'] },
    preloadedState: { navIndex: withNavNode ? { 'org-settings': orgSettingsNode } : {} },
  });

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

    it('redirects to /org without the org-settings nav node and sends no request', async () => {
      const requests: string[] = [];
      server.events.on('request:start', ({ request }) => {
        requests.push(request.url);
      });

      renderPage({ withNavNode: false });

      await waitFor(() => expect(locationService.getLocation().pathname).toBe('/org'));
      expect(requests.filter((url) => url.includes('dashboardpreferences'))).toEqual([]);
      server.events.removeAllListeners();
    });

    it('clearing every interval reverts the field', async () => {
      setMockDashboardPreferences('namespace', { dashboard: { autoRefreshIntervals: ['1m'] } });
      const { user } = renderPage();

      await user.click(await screen.findByRole('button', { name: 'Remove tag: 1m' }));

      expect(screen.getAllByText('Grafana default')).toHaveLength(5);
      expect(screen.getByRole('button', { name: 'Remove tag: 5s' })).toBeInTheDocument();
      await save(user);
      expect(mockDashboardPreferences.namespace).toEqual({ dashboard: {} });
    });

    describe('with a minimum refresh interval', () => {
      const originalMin = config.minRefreshInterval;
      beforeEach(() => {
        config.minRefreshInterval = '30s';
      });
      afterEach(() => {
        config.minRefreshInterval = originalMin;
      });

      it('saves other fields when stored intervals are below a raised minimum', async () => {
        setMockDashboardPreferences('namespace', { dashboard: { autoRefreshIntervals: ['10s', '1m'] } });
        const { user } = renderPage();

        await user.click(await screen.findByLabelText(/^Preload panels/));
        await save(user);

        expect(mockDashboardPreferences.namespace).toEqual({
          dashboard: { autoRefreshIntervals: ['10s', '1m'], preload: true },
        });
      });

      it('adds an interval to the defaults without tripping over defaults below the minimum', async () => {
        const { user } = renderPage();

        expect(await screen.findByRole('button', { name: 'Remove tag: 1m' })).toBeInTheDocument();
        expect(screen.queryByRole('button', { name: 'Remove tag: 5s' })).not.toBeInTheDocument();
        await user.type(screen.getByLabelText(/^Refresh intervals/), '3h{enter}');
        await save(user);

        const saved = mockDashboardPreferences.namespace?.dashboard?.autoRefreshIntervals ?? [];
        expect(saved).toContain('3h');
        expect(saved).toContain('1m');
        expect(saved).not.toContain('5s');
      });

      it('rejects a newly added interval below the minimum before saving', async () => {
        setMockDashboardPreferences('namespace', { dashboard: { autoRefreshIntervals: ['1m'] } });
        const { user } = renderPage();

        await user.type(await screen.findByLabelText(/^Refresh intervals/), '5s{enter}');
        await user.click(screen.getByRole('button', { name: 'Save preferences' }));

        expect(
          await screen.findByText('5s is not a valid refresh interval, or is below the minimum refresh interval')
        ).toBeInTheDocument();
        expect(mockDashboardPreferences.namespace).toEqual({ dashboard: { autoRefreshIntervals: ['1m'] } });
      });

      it('does not offer auto refresh intervals below the minimum, but keeps the stored one', async () => {
        setMockDashboardPreferences('namespace', { dashboard: { autoRefresh: '10s' } });
        const { user } = renderPage();

        await user.click(await screen.findByLabelText(/^Auto refresh/));
        const options = screen.getAllByRole('option').map((option) => option.textContent);

        expect(options).toContain('10s');
        expect(options).toContain('1m');
        expect(options).not.toContain('5s');
      });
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

    it('offers auto when it is one of the intervals', async () => {
      setMockDashboardPreferences('namespace', { dashboard: { autoRefreshIntervals: ['auto', '1m'] } });
      const { user } = renderPage();

      await user.click(await screen.findByLabelText(/^Auto refresh/));

      expect(screen.getAllByRole('option').map((option) => option.textContent)).toContain('auto');
    });

    it('keeps field errors when a later 422 names no field', async () => {
      setMockDashboardPreferences('namespace', { dashboard: { autoRefreshIntervals: ['1m'] } });
      const causes = [
        [{ field: 'spec.dashboard.autoRefreshIntervals.0', message: 'below the minimum refresh interval' }],
        [{ field: 'spec.reset.0', message: 'listed twice' }],
      ];
      let call = 0;
      server.use(
        http.patch(`${DASHBOARD_PREFERENCES_URL}/:name`, () =>
          HttpResponse.json(
            {
              kind: 'Status',
              apiVersion: 'v1',
              metadata: {},
              status: 'Failure',
              code: 422,
              details: { causes: causes[call++] },
            },
            { status: 422 }
          )
        )
      );
      const { user } = renderPage();

      await user.click(await screen.findByLabelText(/^Preload panels/));
      await user.click(screen.getByRole('button', { name: 'Save preferences' }));
      expect(await screen.findByText('below the minimum refresh interval')).toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: 'Save preferences' }));
      await waitFor(() => expect(call).toBe(2));

      expect(screen.getByText('below the minimum refresh interval')).toBeInTheDocument();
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
