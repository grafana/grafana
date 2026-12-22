import { type Store } from '@reduxjs/toolkit';
import { http, HttpResponse } from 'msw';
import { selectOptionInTest } from 'test/helpers/selectOptionInTest';
import { act, render, screen, waitFor } from 'test/test-utils';

import { config, isFetchError, locationService, setBackendSrv } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { DASHBOARD_PREFERENCES_URL } from '@grafana/test-utils/handlers';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { mockDashboardPreferences, setMockDashboardPreferences, setTestFlags } from '@grafana/test-utils/unstable';
import { dashboardAPIv2beta1, type DashboardPreferencesSpec } from 'app/api/clients/dashboard/v2beta1';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';
import { type StoreState } from 'app/types/store';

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

type OrgTierQuery = ReturnType<ReturnType<typeof dashboardAPIv2beta1.endpoints.getDashboardPreferences.select>>;

// The store batches notifications, so this waits for the one that tells the page about the org tier query.
const orgTierNotified = (store: Store<StoreState>, until: (query: OrgTierQuery) => boolean) =>
  new Promise<void>((resolve) => {
    const select = dashboardAPIv2beta1.endpoints.getDashboardPreferences.select({ name: 'namespace' });
    const unsubscribe = store.subscribe(() => {
      if (until(select(store.getState()))) {
        unsubscribe();
        resolve();
      }
    });
  });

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

    it('keeps an edit made while the save is in flight', async () => {
      let releaseSave = () => {};
      const saveGate = new Promise<void>((resolve) => {
        releaseSave = resolve;
      });
      // Returning nothing hands the request on to the default handler.
      server.use(http.patch(`${DASHBOARD_PREFERENCES_URL}/:name`, () => saveGate.then(() => undefined)));
      const { user } = renderPage();

      await user.click(await screen.findByLabelText(/^Preload panels/));
      await user.click(screen.getByRole('button', { name: 'Save preferences' }));
      await user.click(screen.getByRole('radio', { name: 'Tooltip' }));
      await act(async () => releaseSave());

      await waitFor(() => expect(screen.getByRole('button', { name: 'Save preferences' })).toBeEnabled());
      expect(mockDashboardPreferences.namespace).toEqual({ dashboard: { preload: true } });
      expect(screen.getByRole('radio', { name: 'Tooltip' })).toBeChecked();
      expect(screen.getByText('1 unsaved change')).toBeInTheDocument();
    });

    it('keeps an edit made before the refetch after a save arrives', async () => {
      const tier = (spec: DashboardPreferencesSpec, resourceVersion: string) => ({
        apiVersion: 'dashboard.grafana.app/v2beta1',
        kind: 'DashboardPreferences',
        metadata: { name: 'namespace', namespace: 'default', resourceVersion },
        spec,
      });
      let stored = tier({ dashboard: { preload: true } }, '1');
      let releaseRefetch = () => {};
      const refetchGate = new Promise<void>((resolve) => {
        releaseRefetch = resolve;
      });
      let gets = 0;
      server.use(
        http.get(`${DASHBOARD_PREFERENCES_URL}/:name`, async () => {
          if (gets++ > 0) {
            await refetchGate;
          }
          return HttpResponse.json(stored);
        }),
        http.patch(`${DASHBOARD_PREFERENCES_URL}/:name`, () => {
          stored = tier({ dashboard: { preload: true, cursorSync: 'Tooltip' } }, '2');
          return HttpResponse.json(stored);
        })
      );
      const { user, store } = renderPage();

      await user.click(await screen.findByRole('radio', { name: 'Tooltip' }));
      await save(user);
      await waitFor(() => expect(gets).toBe(2));
      await user.click(screen.getByLabelText(/^Preload panels/));
      const refetched = orgTierNotified(store!, (query) => query.data?.metadata.resourceVersion === '2');
      await act(async () => {
        releaseRefetch();
        await refetched;
      });

      expect(screen.getByLabelText(/^Preload panels/)).not.toBeChecked();
      expect(screen.getByText('1 unsaved change')).toBeInTheDocument();
    });

    it('keeps the form when the refetch after the first save fails', async () => {
      let gets = 0;
      server.use(
        http.get(`${DASHBOARD_PREFERENCES_URL}/:name`, () =>
          gets++ === 0 ? undefined : HttpResponse.json({ message: 'unavailable' }, { status: 503 })
        )
      );
      const { user, store } = renderPage();
      const refetchFailed = orgTierNotified(store!, (query) => isFetchError(query.error) && query.error.status === 503);

      await user.click(await screen.findByLabelText(/^Preload panels/));
      await save(user);
      await act(async () => {
        await refetchFailed;
      });

      expect(screen.queryByText('Failed to load dashboard preferences')).not.toBeInTheDocument();
      expect(screen.getByText('Set for Main Org.')).toBeInTheDocument();
    });

    it('a conflict reloads the newer tier', async () => {
      setMockDashboardPreferences('namespace', { dashboard: { preload: true } });
      server.use(
        http.patch(
          `${DASHBOARD_PREFERENCES_URL}/:name`,
          () => {
            setMockDashboardPreferences('namespace', { dashboard: { preload: true, cursorSync: 'Crosshair' } });
            return HttpResponse.json(
              { kind: 'Status', apiVersion: 'v1', metadata: {}, status: 'Failure', code: 409 },
              { status: 409 }
            );
          },
          { once: true }
        )
      );
      const { user } = renderPage();

      await user.click(await screen.findByRole('radio', { name: 'Tooltip' }));
      await user.click(screen.getByRole('button', { name: 'Save preferences' }));

      await waitFor(() => expect(screen.getByRole('radio', { name: 'Crosshair' })).toBeChecked());
      expect(screen.queryByRole('button', { name: 'Save preferences' })).not.toBeInTheDocument();
    });

    it('a conflict whose reload fails keeps the edits', async () => {
      setMockDashboardPreferences('namespace', { dashboard: { preload: true } });
      let tierUnavailable = false;
      server.use(
        http.get(`${DASHBOARD_PREFERENCES_URL}/namespace`, () =>
          tierUnavailable ? HttpResponse.json({ message: 'unavailable' }, { status: 500 }) : undefined
        ),
        http.patch(
          `${DASHBOARD_PREFERENCES_URL}/:name`,
          () => {
            tierUnavailable = true;
            return HttpResponse.json(
              { kind: 'Status', apiVersion: 'v1', metadata: {}, status: 'Failure', code: 409 },
              { status: 409 }
            );
          },
          { once: true }
        )
      );
      const { user } = renderPage();

      await user.click(await screen.findByRole('radio', { name: 'Tooltip' }));
      await user.click(screen.getByRole('button', { name: 'Save preferences' }));

      await waitFor(() => expect(screen.getByRole('button', { name: 'Save preferences' })).toBeEnabled());
      expect(screen.getByRole('radio', { name: 'Tooltip' })).toBeChecked();
    });

    it('keeps save disabled while a conflict reloads the tier', async () => {
      setMockDashboardPreferences('namespace', { dashboard: { preload: true } });
      let gets = 0;
      let releaseReload = () => {};
      const reloadReleased = new Promise<void>((resolve) => (releaseReload = resolve));
      server.use(
        http.get(`${DASHBOARD_PREFERENCES_URL}/:name`, async () => {
          if (gets++ > 0) {
            await reloadReleased;
          }
          return undefined;
        }),
        http.patch(
          `${DASHBOARD_PREFERENCES_URL}/:name`,
          () => {
            setMockDashboardPreferences('namespace', { dashboard: { preload: true, cursorSync: 'Crosshair' } });
            return HttpResponse.json(
              { kind: 'Status', apiVersion: 'v1', metadata: {}, status: 'Failure', code: 409 },
              { status: 409 }
            );
          },
          { once: true }
        )
      );
      const { user } = renderPage();

      await user.click(await screen.findByRole('radio', { name: 'Tooltip' }));
      await user.click(screen.getByRole('button', { name: 'Save preferences' }));
      await waitFor(() => expect(gets).toBe(2));

      expect(screen.getByRole('button', { name: 'Save preferences' })).toBeDisabled();
      expect(screen.getByRole('button', { name: 'Discard' })).toBeDisabled();

      releaseReload();
      await waitFor(() => expect(screen.getByRole('radio', { name: 'Crosshair' })).toBeChecked());
    });

    it('a save pinned to a deleted tier reloads it, and the next save creates it', async () => {
      // A reset field pins the patch to the tier's resourceVersion, and a pinned patch never creates the tier.
      let deleted = false;
      let pinnedTo: unknown;
      server.use(
        // Once the tier is deleted, the default handlers answer: a 404, then a save that creates it.
        http.get(`${DASHBOARD_PREFERENCES_URL}/:name`, () =>
          deleted
            ? undefined
            : HttpResponse.json({
                apiVersion: 'dashboard.grafana.app/v2beta1',
                kind: 'DashboardPreferences',
                metadata: { name: 'namespace', namespace: 'default', resourceVersion: '1' },
                spec: { reset: ['dashboard.cursorSync'] },
              })
        ),
        http.patch(
          `${DASHBOARD_PREFERENCES_URL}/:name`,
          async ({ request }) => {
            pinnedTo = ((await request.json()) as { metadata?: unknown }).metadata;
            deleted = true;
            return HttpResponse.json(
              { kind: 'Status', apiVersion: 'v1', metadata: {}, status: 'Failure', code: 404 },
              { status: 404 }
            );
          },
          { once: true }
        )
      );
      const { user } = renderPage();

      await user.click(await screen.findByRole('radio', { name: 'Tooltip' }));
      await user.click(screen.getByRole('button', { name: 'Save preferences' }));
      await waitFor(() => expect(screen.getByRole('radio', { name: 'Off' })).toBeChecked());
      expect(pinnedTo).toEqual({ resourceVersion: '1' });
      expect(screen.queryByRole('button', { name: 'Save preferences' })).not.toBeInTheDocument();

      await user.click(screen.getByRole('radio', { name: 'Tooltip' }));
      await save(user);

      expect(mockDashboardPreferences.namespace).toEqual({ dashboard: { cursorSync: 'Tooltip' } });
    });

    it('shows an error when the first load fails', async () => {
      server.use(
        http.get(`${DASHBOARD_PREFERENCES_URL}/:name`, () =>
          HttpResponse.json({ message: 'unavailable' }, { status: 500 })
        )
      );
      renderPage();

      expect(await screen.findByText('Failed to load dashboard preferences')).toBeInTheDocument();
      expect(screen.queryByLabelText(/^Preload panels/)).not.toBeInTheDocument();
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

      expect(await screen.findAllByText('Grafana default')).toHaveLength(4);
      expect(screen.getByText('Grafana default (reset)')).toBeInTheDocument();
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

    it('rejects auto as a refresh interval before saving', async () => {
      setMockDashboardPreferences('namespace', { dashboard: { autoRefreshIntervals: ['1m'] } });
      const patches: string[] = [];
      server.events.on('request:start', ({ request }) => {
        if (request.method === 'PATCH') {
          patches.push(request.url);
        }
      });
      const { user } = renderPage();

      await user.type(await screen.findByLabelText(/^Refresh intervals/), 'auto{enter}');
      await user.click(screen.getByRole('button', { name: 'Save preferences' }));

      expect(
        await screen.findByText('auto is not a valid refresh interval, or is below the minimum refresh interval')
      ).toBeInTheDocument();
      expect(patches).toEqual([]);
      server.events.removeAllListeners();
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
