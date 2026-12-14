import { act, render, screen, waitFor } from 'test/test-utils';

import { locationService, setBackendSrv } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { backendSrv } from 'app/core/services/backend_srv';

import OrgDashboardPreferencesPage from './OrgDashboardPreferencesPage';

setBackendSrv(backendSrv);
setupMockServer();

const renderPage = () =>
  render(<OrgDashboardPreferencesPage />, { historyOptions: { initialEntries: ['/org/dashboards'] } });

describe('OrgDashboardPreferencesPage', () => {
  afterEach(async () => {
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

  it('shows the Dashboards tab selected with the flag on', async () => {
    setTestFlags({ [FlagKeys.GrafanaDashboardPreferences]: true });

    renderPage();

    expect(await screen.findByRole('tab', { name: 'Dashboards' })).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByRole('tab', { name: 'General' })).toHaveAttribute('href', '/org');
  });
});
