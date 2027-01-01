import { HttpResponse, http } from 'msw';
import { render, screen } from 'test/test-utils';

import { setBackendSrv } from '@grafana/runtime';
import { setupMockServer } from '@grafana/test-utils/server';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';
import { type Team } from 'app/types/teams';

import { TeamRoles } from './TeamRoles';

setBackendSrv(backendSrv);
const server = setupMockServer();

const team: Team = { id: 7, uid: 'team-7', name: 'Team 7', memberCount: 0, orgId: 1, isProvisioned: false };

const role = (uid: string, displayName: string, description = '', group = 'Dashboards') => ({
  uid,
  name: `fixed:${uid}`,
  displayName,
  description,
  group,
  global: false,
  version: 1,
  created: '',
  updated: '',
});

const mockTeamRoles = (roles: Array<ReturnType<typeof role>>) => {
  let requests = 0;
  server.use(
    http.get('/api/access-control/teams/:teamId/roles', () => {
      requests++;
      return HttpResponse.json(roles);
    }),
    http.get('/api/access-control/roles', () => HttpResponse.json([]))
  );
  return () => requests;
};

describe('TeamRoles', () => {
  beforeEach(() => {
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('lists the roles assigned to the team', async () => {
    mockTeamRoles([
      role('dash-reader', 'Reader', 'Read all dashboards', 'Dashboards'),
      role('ds-reader', 'Reader', '', 'Data sources'),
    ]);
    render(<TeamRoles team={team} />);

    expect(await screen.findByText('Dashboards:Reader')).toBeInTheDocument();
    expect(screen.getByText('Read all dashboards')).toBeInTheDocument();
    expect(screen.getByText('Data sources:Reader')).toBeInTheDocument();
    expect(screen.getAllByRole('columnheader')).toHaveLength(1);
  });

  it('shows an empty state when the team has no roles', async () => {
    mockTeamRoles([]);
    render(<TeamRoles team={team} />);

    expect(await screen.findByText('This team has no roles assigned.')).toBeInTheDocument();
  });

  it('does not request roles for a team without a numerical identifier', async () => {
    const requests = mockTeamRoles([]);
    render(<TeamRoles team={{ ...team, id: 0 }} />);

    expect(await screen.findByText('Role assignments are not available for this team')).toBeInTheDocument();
    expect(requests()).toBe(0);
  });

  it('opens the role picker when editing roles', async () => {
    mockTeamRoles([role('dash-reader', 'Dashboard reader')]);
    const { user } = render(<TeamRoles team={team} />);

    await user.click(await screen.findByRole('button', { name: 'Edit roles' }));

    expect(await screen.findByText('1 role')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Done' }));

    expect(screen.queryByText('1 role')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Edit roles' })).toBeInTheDocument();
  });

  it('does not offer editing without permission to add and remove team roles', async () => {
    jest
      .spyOn(contextSrv, 'hasPermission')
      .mockImplementation((action) => action !== AccessControlAction.ActionTeamsRolesRemove);
    mockTeamRoles([role('dash-reader', 'Dashboard reader')]);
    render(<TeamRoles team={team} />);

    expect(await screen.findByText('Dashboards:Dashboard reader')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Edit roles' })).not.toBeInTheDocument();
  });
});
