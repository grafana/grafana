import { HttpResponse, http } from 'msw';
import { render, screen, waitFor, within } from 'test/test-utils';

import { setBackendSrv } from '@grafana/runtime';
import { mockComboboxRect } from '@grafana/test-utils';
import { setupMockServer } from '@grafana/test-utils/server';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';
import { getGrafanaSearcher } from 'app/features/search/service/searcher';
import { AccessControlAction } from 'app/types/accessControl';
import { type Team } from 'app/types/teams';

import { TeamPreferences } from './TeamPreferences';

setBackendSrv(backendSrv);
const server = setupMockServer();

const PREFS_URL = '/apis/preferences.grafana.app/v1/namespaces/:namespace/preferences';

const team: Team = { id: 7, uid: 'team-7', name: 'Team 7', memberCount: 0, orgId: 1, isProvisioned: false };

const mockPreferences = (spec: Record<string, string>) =>
  server.use(
    http.get(PREFS_URL, () =>
      HttpResponse.json({ metadata: {}, items: [{ metadata: { name: `team-${team.uid}` }, spec }] })
    )
  );

const getRow = (label: string) => screen.getByRole('row', { name: new RegExp(`^${label}`) });

const setWriteAccess = (canWrite: boolean) =>
  jest
    .spyOn(contextSrv, 'hasPermissionInMetadata')
    .mockImplementation((action) => canWrite || action !== AccessControlAction.ActionTeamsWrite);

describe('TeamPreferences', () => {
  beforeEach(() => {
    mockComboboxRect();
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('shows the preferences read-only without write access', async () => {
    setWriteAccess(false);
    mockPreferences({ theme: 'dark', weekStart: 'monday' });
    render(<TeamPreferences team={team} />);

    expect(within(await screen.findByRole('row', { name: /^Interface theme/ })).getByText('Dark')).toBeInTheDocument();
    expect(within(getRow('Week start')).getByText('Monday')).toBeInTheDocument();
    expect(within(getRow('Language')).getByText('Default')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Edit/ })).not.toBeInTheDocument();
  });

  it('shows the home dashboard UID when its title cannot be looked up', async () => {
    setWriteAccess(false);
    jest.spyOn(getGrafanaSearcher(), 'search').mockRejectedValue(new Error('search unavailable'));
    mockPreferences({ homeDashboardUID: 'dash-uid' });
    render(<TeamPreferences team={team} />);

    expect(
      within(await screen.findByRole('row', { name: /^Home Dashboard/ })).getByText('dash-uid')
    ).toBeInTheDocument();
  });

  it('saves an edited preference', async () => {
    setWriteAccess(true);
    mockPreferences({ theme: 'dark' });
    let body: unknown;
    server.use(
      http.patch(`${PREFS_URL}/:name`, async ({ request, params }) => {
        body = { name: params.name, ...((await request.json()) as object) };
        return HttpResponse.json({ metadata: { name: params.name }, spec: { theme: 'light' } });
      })
    );
    const { user } = render(<TeamPreferences team={team} />);

    await user.click(await screen.findByRole('button', { name: 'Edit Interface theme' }));
    await user.click(screen.getByRole('combobox', { name: 'Interface theme' }));
    await user.click(await screen.findByRole('option', { name: 'Light' }));
    await user.click(screen.getByRole('button', { name: 'Save' }));

    await waitFor(() => expect(body).toEqual({ name: `team-${team.uid}`, spec: { theme: 'light' } }));
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument());
  });

  it('keeps the row open until the saved preference has been read again', async () => {
    setWriteAccess(true);
    let stored = 'dark';
    let saved = false;
    let readStarted = false;
    let releaseRead = () => {};
    const heldRead = new Promise<void>((resolve) => {
      releaseRead = resolve;
    });
    server.use(
      http.get(PREFS_URL, async () => {
        if (saved) {
          readStarted = true;
          await heldRead;
        }
        return HttpResponse.json({
          metadata: {},
          items: [{ metadata: { name: `team-${team.uid}` }, spec: { theme: stored } }],
        });
      }),
      http.patch(`${PREFS_URL}/:name`, ({ params }) => {
        stored = 'light';
        saved = true;
        return HttpResponse.json({ metadata: { name: params.name }, spec: { theme: stored } });
      })
    );
    const { user } = render(<TeamPreferences team={team} />);

    await user.click(await screen.findByRole('button', { name: 'Edit Interface theme' }));
    await user.click(screen.getByRole('combobox', { name: 'Interface theme' }));
    await user.click(await screen.findByRole('option', { name: 'Light' }));
    await user.click(screen.getByRole('button', { name: 'Save' }));

    // The patch has succeeded, and the read that follows it is held open.
    await waitFor(() => expect(readStarted).toBe(true));
    expect(screen.getByRole('button', { name: 'Save' })).toBeInTheDocument();

    releaseRead();

    await waitFor(() => expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument());
    expect(within(screen.getByRole('row', { name: /^Interface theme/ })).getByText('Light')).toBeInTheDocument();
  });

  it('closes the row without an error when the read after a save fails', async () => {
    setWriteAccess(true);
    let saved = false;
    server.use(
      http.get(PREFS_URL, () =>
        saved
          ? HttpResponse.json({ message: 'unavailable' }, { status: 503 })
          : HttpResponse.json({
              metadata: {},
              items: [{ metadata: { name: `team-${team.uid}` }, spec: { theme: 'dark' } }],
            })
      ),
      http.patch(`${PREFS_URL}/:name`, ({ params }) => {
        saved = true;
        return HttpResponse.json({ metadata: { name: params.name }, spec: { theme: 'light' } });
      })
    );
    const { user } = render(<TeamPreferences team={team} />);

    await user.click(await screen.findByRole('button', { name: 'Edit Interface theme' }));
    await user.click(screen.getByRole('combobox', { name: 'Interface theme' }));
    await user.click(await screen.findByRole('option', { name: 'Light' }));
    await user.click(screen.getByRole('button', { name: 'Save' }));

    await waitFor(() => expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument());
    expect(screen.queryByText('Unable to complete the request. Please try again.')).not.toBeInTheDocument();
  });

  it('explains when the preferences cannot be viewed', async () => {
    setWriteAccess(false);
    server.use(http.get(PREFS_URL, () => HttpResponse.json({ message: 'forbidden' }, { status: 403 })));
    render(<TeamPreferences team={team} />);

    expect(await screen.findByText('You do not have permission to view this information')).toBeInTheDocument();
    expect(screen.queryByRole('row')).not.toBeInTheDocument();
  });
});
