import { HttpResponse, http } from 'msw';
import { render, screen, waitFor, within } from 'test/test-utils';

import { locationService, setBackendSrv } from '@grafana/runtime';
import { setupMockServer } from '@grafana/test-utils/server';
import { MOCK_TEAMS } from '@grafana/test-utils/unstable';
import { ModalRoot } from '@grafana/ui';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';
import { type Team } from 'app/types/teams';

import { TeamDetails } from './TeamDetails';

setBackendSrv(backendSrv);
const server = setupMockServer();

const baseTeam: Team = {
  id: Number(MOCK_TEAMS[0].metadata.labels['grafana.app/deprecatedInternalID']),
  uid: MOCK_TEAMS[0].metadata.name,
  name: MOCK_TEAMS[0].spec.title,
  email: MOCK_TEAMS[0].spec.email,
  memberCount: 3,
  orgId: 1,
  isProvisioned: false,
};

const setup = (team: Partial<Team> = {}) =>
  render(
    <>
      <TeamDetails team={{ ...baseTeam, ...team }} />
      <ModalRoot />
    </>
  );

const getRow = (label: string) => screen.getByRole('row', { name: new RegExp(`^${label}`) });

const grantAll = () => jest.spyOn(contextSrv, 'hasPermissionInMetadata').mockReturnValue(true);

describe('TeamDetails', () => {
  beforeEach(() => {
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('lists the team information', () => {
    grantAll();
    setup();

    expect(within(getRow('Name')).getByText(baseTeam.name)).toBeInTheDocument();
    expect(within(getRow('Email')).getByText(baseTeam.email!)).toBeInTheDocument();
    expect(within(getRow('Numerical identifier')).getByText(String(baseTeam.id))).toBeInTheDocument();
    expect(within(getRow('UID')).getByText(baseTeam.uid)).toBeInTheDocument();
    expect(within(getRow('Provisioned')).getByText('No')).toBeInTheDocument();
    expect(within(getRow('Members')).getByText('3')).toBeInTheDocument();
    expect(screen.queryByRole('row', { name: /^External UID/ })).not.toBeInTheDocument();
  });

  it('reads the team again each time it opens, so the member count is current', async () => {
    grantAll();
    let requests = 0;
    server.use(
      http.get('/api/teams/:uid', () => {
        requests++;
        return HttpResponse.json(baseTeam);
      })
    );
    const { rerender } = setup();
    await waitFor(() => expect(requests).toBe(1));

    // A new key remounts the details on the same store, like returning to the tab.
    rerender(
      <>
        <TeamDetails key="again" team={baseTeam} />
        <ModalRoot />
      </>
    );

    await waitFor(() => expect(requests).toBe(2));
  });

  it('shows SCIM provisioning and locks the name of provisioned teams', () => {
    grantAll();
    setup({ isProvisioned: true, externalUID: 'okta-group-1' });

    expect(within(getRow('Provisioned')).getByText('SCIM')).toBeInTheDocument();
    expect(within(getRow('External UID')).getByText('okta-group-1')).toBeInTheDocument();
    expect(within(getRow('Name')).getByText('Managed externally')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Edit Name' })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Edit Email' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Delete team' })).not.toBeInTheDocument();
  });

  it('shows a placeholder when the team has no numerical identifier', () => {
    grantAll();
    setup({ id: 0 });

    expect(within(getRow('Numerical identifier')).getByText('—')).toBeInTheDocument();
  });

  it('hides edit and delete controls without write and delete access', () => {
    jest
      .spyOn(contextSrv, 'hasPermissionInMetadata')
      .mockImplementation(
        (action) => action !== AccessControlAction.ActionTeamsWrite && action !== AccessControlAction.ActionTeamsDelete
      );
    setup();

    expect(screen.queryByRole('button', { name: /^Edit/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Delete team' })).not.toBeInTheDocument();
  });

  it('keeps the field open when the team cannot be read again after a save', async () => {
    grantAll();
    let saved = false;
    server.use(
      http.get('/api/teams/:uid', () =>
        saved ? HttpResponse.json({ message: 'unavailable' }, { status: 503 }) : HttpResponse.json(baseTeam)
      ),
      http.put('/api/teams/:uid', () => {
        saved = true;
        return HttpResponse.json({ message: 'Team updated' });
      })
    );
    const { user } = setup();

    await user.click(screen.getByRole('button', { name: 'Edit Name' }));
    await user.type(screen.getByRole('textbox', { name: 'Name' }), ' 2');
    await user.click(screen.getByRole('button', { name: 'Save' }));

    // Closing would leave the old name on the page, and the next save of the email would send it back.
    expect(
      await screen.findByRole('alert', { name: 'Unable to complete the request. Please try again.' })
    ).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Name' })).toBeInTheDocument();
  });

  it('saves an edited name and keeps the other fields', async () => {
    grantAll();
    let body: unknown;
    server.use(
      http.put('/api/teams/:uid', async ({ request }) => {
        body = await request.json();
        return HttpResponse.json({ message: 'Team updated' });
      })
    );
    const { user } = setup();

    await user.click(screen.getByRole('button', { name: 'Edit Name' }));
    const input = screen.getByRole('textbox', { name: 'Name' });
    await user.clear(input);
    await user.type(input, 'Renamed team');
    await user.click(screen.getByRole('button', { name: 'Save' }));

    await waitFor(() => expect(body).toEqual({ name: 'Renamed team', email: baseTeam.email }));
    await waitFor(() => expect(screen.queryByRole('textbox', { name: 'Name' })).not.toBeInTheDocument());
  });

  it('does not allow saving an empty name', async () => {
    grantAll();
    const { user } = setup();

    await user.click(screen.getByRole('button', { name: 'Edit Name' }));
    await user.clear(screen.getByRole('textbox', { name: 'Name' }));

    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
  });

  it('keeps the field in edit mode and shows the backend error when saving fails', async () => {
    grantAll();
    server.use(http.put('/api/teams/:uid', () => HttpResponse.json({ message: 'Team name taken' }, { status: 400 })));
    const { user } = setup();

    await user.click(screen.getByRole('button', { name: 'Edit Name' }));
    await user.type(screen.getByRole('textbox', { name: 'Name' }), ' 2');
    await user.click(screen.getByRole('button', { name: 'Save' }));

    const alert = await screen.findByRole('alert', { name: 'Unable to complete the request. Please try again.' });
    expect(within(alert).getByText('Team name taken')).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Name' })).toBeInTheDocument();
  });

  it('deletes the team and returns to the team list', async () => {
    grantAll();
    let deletedUid: unknown;
    server.use(
      http.delete('/api/teams/:uid', ({ params }) => {
        deletedUid = params.uid;
        return HttpResponse.json({ message: 'Team deleted' });
      })
    );
    const { user } = setup();
    // The test renderer installs its own location service, so spy after rendering.
    const push = jest.spyOn(locationService, 'push');

    await user.click(screen.getByRole('button', { name: 'Delete team' }));
    const modal = await screen.findByRole('dialog');
    await user.click(within(modal).getByRole('button', { name: 'Delete' }));

    await waitFor(() => expect(deletedUid).toBe(baseTeam.uid));
    await waitFor(() => expect(push).toHaveBeenCalledWith('/org/teams'));
    expect(deletedUid).toBe(baseTeam.uid);
  });
});
