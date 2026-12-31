import { http, HttpResponse } from 'msw';
import { act, render, screen, waitFor, within } from 'test/test-utils';

import { setBackendSrv } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { DASHBOARD_PREFERENCES_MERGED_URL } from '@grafana/test-utils/handlers';
import server, { setupMockServer } from '@grafana/test-utils/server';
import {
  MOCK_DASHBOARD_PREFERENCES_USER_UID,
  mockDashboardPreferences,
  setMockDashboardPreferences,
  setTestFlags,
} from '@grafana/test-utils/unstable';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';

import { UserDashboardPreferences } from './UserDashboardPreferences';

setBackendSrv(backendSrv);
setupMockServer();

const USER_TIER = `user-${MOCK_DASHBOARD_PREFERENCES_USER_UID}`;

describe('UserDashboardPreferences', () => {
  const originalOrgName = contextSrv.user.orgName;
  const originalUid = contextSrv.user.uid;

  let requests: string[];

  beforeEach(() => {
    contextSrv.user.orgName = 'Main Org.';
    contextSrv.user.uid = MOCK_DASHBOARD_PREFERENCES_USER_UID;
    requests = [];
    server.events.on('request:start', ({ request }) => {
      requests.push(request.url);
    });
  });

  afterEach(async () => {
    server.events.removeAllListeners();
    contextSrv.user.orgName = originalOrgName;
    contextSrv.user.uid = originalUid;
    // setTestFlags fires OpenFeature events that update the still-mounted section.
    await act(async () => {
      setTestFlags({});
    });
  });

  it('renders nothing and sends no request with the flag off', async () => {
    setTestFlags({ [FlagKeys.GrafanaDashboardPreferences]: false });

    const { container } = render(<UserDashboardPreferences />);
    // A request from a query that wasn't skipped starts after the render, so let it get that far.
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 100));
    });

    expect(container).toBeEmptyDOMElement();
    expect(requests.filter((url) => url.includes('dashboardpreferences'))).toEqual([]);
  });

  describe('with the flag on', () => {
    beforeEach(() => {
      setTestFlags({ [FlagKeys.GrafanaDashboardPreferences]: true });
    });

    it('renders nothing and sends no request without a user uid', async () => {
      contextSrv.user.uid = '';

      const { container } = render(<UserDashboardPreferences />);
      await act(async () => {
        await new Promise((resolve) => setTimeout(resolve, 100));
      });

      expect(container).toBeEmptyDOMElement();
      expect(requests.filter((url) => url.includes('dashboardpreferences'))).toEqual([]);
    });

    it('shows the intro naming the org', async () => {
      render(<UserDashboardPreferences />);

      expect(await screen.findByRole('heading', { name: 'Dashboard preferences' })).toBeInTheDocument();
      expect(screen.getByText(/New dashboards you create in Main Org\. start with these values/)).toBeInTheDocument();
    });

    it('inherits from the org', async () => {
      setMockDashboardPreferences('namespace', { dashboard: { preload: true } });

      render(<UserDashboardPreferences />);

      expect(await screen.findByLabelText(/^Preload panels/)).toBeChecked();
      expect(screen.getByText('Inherited from Main Org.')).toBeInTheDocument();
    });

    it("ignores the user's own tier in inherited values", async () => {
      setMockDashboardPreferences('namespace', { dashboard: { cursorSync: 'Crosshair' } });
      setMockDashboardPreferences(USER_TIER, { dashboard: { cursorSync: 'Tooltip' } });

      const { user } = render(<UserDashboardPreferences />);

      expect(await screen.findByText('Set for you')).toBeInTheDocument();
      expect(screen.getByRole('radio', { name: 'Tooltip' })).toBeChecked();

      // Reverting shows the inherited value, which is the org's only when the merged query leaves the user's tier out.
      await user.click(screen.getByRole('button', { name: 'Revert Cursor sync to Main Org.' }));

      expect(screen.getByRole('radio', { name: 'Crosshair' })).toBeChecked();
      expect(screen.getByText('Inherited from Main Org.')).toBeInTheDocument();
    });

    it('saves to the user tier', async () => {
      const { user } = render(<UserDashboardPreferences />);

      await user.click(await screen.findByLabelText(/^Preload panels/));
      await user.click(screen.getByRole('button', { name: 'Save preferences' }));

      await waitFor(() => expect(mockDashboardPreferences[USER_TIER]).toEqual({ dashboard: { preload: true } }));
      expect(await screen.findByText('Set for you')).toBeInTheDocument();
    });

    it('a merged failure shows an alert and still saves', async () => {
      setMockDashboardPreferences('namespace', { dashboard: { preload: true } });
      server.use(
        http.get(DASHBOARD_PREFERENCES_MERGED_URL, () => HttpResponse.json({ message: 'unavailable' }, { status: 500 }))
      );
      const { user } = render(<UserDashboardPreferences />);

      expect(await screen.findByText("Couldn't load inherited values")).toBeInTheDocument();
      // Without the merged values the form falls back to Grafana defaults, not the org's stored preload.
      const preload = screen.getByLabelText(/^Preload panels/);
      expect(preload).not.toBeChecked();
      let row = preload.parentElement;
      while (row && !within(row).queryByText('Grafana default')) {
        row = row.parentElement;
      }
      expect(row).not.toBeNull();
      expect(within(row!).queryByText(/^Inherited from/)).not.toBeInTheDocument();
      await user.click(preload);
      await user.click(screen.getByRole('button', { name: 'Save preferences' }));

      await waitFor(() => expect(mockDashboardPreferences[USER_TIER]).toEqual({ dashboard: { preload: true } }));
    });

    it('a conflict reloads the newer tier', async () => {
      setMockDashboardPreferences(USER_TIER, { dashboard: { preload: true } });
      server.use(
        http.patch(
          /\/dashboardpreferences\/[^/]+$/,
          () => {
            setMockDashboardPreferences(USER_TIER, { dashboard: { preload: true, cursorSync: 'Crosshair' } });
            return HttpResponse.json(
              { kind: 'Status', apiVersion: 'v1', metadata: {}, status: 'Failure', code: 409 },
              { status: 409 }
            );
          },
          { once: true }
        )
      );
      const { user } = render(<UserDashboardPreferences />);

      await user.click(await screen.findByRole('radio', { name: 'Tooltip' }));
      await user.click(screen.getByRole('button', { name: 'Save preferences' }));

      await waitFor(() => expect(screen.getByRole('radio', { name: 'Crosshair' })).toBeChecked());
      expect(screen.queryByRole('button', { name: 'Save preferences' })).not.toBeInTheDocument();
    });

    it('a conflict whose reload fails keeps the edits', async () => {
      setMockDashboardPreferences(USER_TIER, { dashboard: { preload: true } });
      let tierUnavailable = false;
      server.use(
        http.get(/\/dashboardpreferences\/user-[^/]+$/, () =>
          tierUnavailable ? HttpResponse.json({ message: 'unavailable' }, { status: 500 }) : undefined
        ),
        http.patch(
          /\/dashboardpreferences\/[^/]+$/,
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
      const { user } = render(<UserDashboardPreferences />);

      await user.click(await screen.findByRole('radio', { name: 'Tooltip' }));
      await user.click(screen.getByRole('button', { name: 'Save preferences' }));

      await waitFor(() => expect(screen.getByRole('button', { name: 'Save preferences' })).toBeEnabled());
      expect(screen.getByRole('radio', { name: 'Tooltip' })).toBeChecked();
    });
  });
});
