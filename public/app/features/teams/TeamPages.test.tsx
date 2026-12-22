import { HttpResponse, http } from 'msw';
import { Route, Routes } from 'react-router-dom-v5-compat';
import { act, screen, render, testWithLicenseFeatures, waitFor, within } from 'test/test-utils';

import { locationService, setBackendSrv } from '@grafana/runtime';
import { setupMockServer } from '@grafana/test-utils/server';
import { MOCK_TEAMS } from '@grafana/test-utils/unstable';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';
import { type Team } from 'app/types/teams';

import TeamPages from './TeamPages';

setBackendSrv(backendSrv);
const server = setupMockServer();

const teamUid = MOCK_TEAMS[0].metadata.name;

/** The first mock team as the legacy API returns it. */
const legacyTeam = (team: Partial<Team>): Team => ({
  id: Number(MOCK_TEAMS[0].metadata.labels['grafana.app/deprecatedInternalID']),
  uid: teamUid,
  name: MOCK_TEAMS[0].spec.title,
  orgId: 1,
  memberCount: 0,
  isProvisioned: false,
  ...team,
});

const setup = (propOverrides: { teamUid?: string; pageName?: string } = {}) => {
  const pageName = propOverrides.pageName ?? 'members';
  const uid = propOverrides.teamUid ?? teamUid;
  const path = pageName ? `/org/teams/${uid}/${pageName}` : `/org/teams/${uid}`;
  return render(
    <Routes>
      <Route path="/org/teams/:uid/:page" element={<TeamPages />} />
      <Route path="/org/teams/:uid" element={<TeamPages />} />
    </Routes>,
    { historyOptions: { initialEntries: [path] } }
  );
};

const getTabNames = () => screen.getAllByRole('tab').map((tab) => tab.textContent);

describe('TeamPages', () => {
  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('shows the team details on the settings URL', async () => {
    setup({ pageName: 'settings' });

    expect(await screen.findByRole('row', { name: /^UID/ })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Save preferences' })).not.toBeInTheDocument();
  });

  it('shows the team details when no tab is selected', async () => {
    setup({ pageName: '' });

    expect(await screen.findByRole('row', { name: /^UID/ })).toBeInTheDocument();
  });

  it('shows the preferences on their own tab', async () => {
    setup({ pageName: 'preferences' });

    expect(await screen.findByRole('button', { name: 'Save preferences' })).toBeInTheDocument();
    expect(screen.queryByRole('row', { name: /^UID/ })).not.toBeInTheDocument();
  });

  it('orders the tabs with team details first', async () => {
    jest.spyOn(contextSrv, 'licensedAccessControlEnabled').mockReturnValue(true);
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
    jest.spyOn(contextSrv, 'hasPermissionInMetadata').mockReturnValue(true);
    setup({ pageName: 'settings' });

    await screen.findByRole('row', { name: /^UID/ });
    await waitFor(() => expect(getTabNames()).toEqual(['Team details', 'Members', 'Roles', 'Preferences', 'Folders']));
  });

  it('falls back to the team details on the roles URL without licensed access control', async () => {
    jest.spyOn(contextSrv, 'licensedAccessControlEnabled').mockReturnValue(false);
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
    jest.spyOn(contextSrv, 'hasPermissionInMetadata').mockReturnValue(true);
    setup({ pageName: 'roles' });

    expect(await screen.findByRole('row', { name: /^UID/ })).toBeInTheDocument();
    expect(await screen.findByRole('tab', { name: 'Team details' })).toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: 'Roles' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Edit roles' })).not.toBeInTheDocument();
  });

  it.each(['members', 'folders'])(
    'falls back to the team details on the %s URL without access to that tab',
    async (pageName) => {
      server.use(http.get('/api/teams/:uid', () => HttpResponse.json(legacyTeam({ accessControl: {} }))));
      setup({ pageName });

      expect(await screen.findByRole('row', { name: /^UID/ })).toBeInTheDocument();
      expect(getTabNames()).toEqual(['Team details']);
    }
  );

  it('explains why a team cannot be shown', async () => {
    setup({ teamUid: 'no-such-team', pageName: 'settings' });

    expect(await screen.findByText('This information is not available')).toBeInTheDocument();
    expect(screen.queryByRole('tab')).not.toBeInTheDocument();
  });

  it('shows the new member count after a member is removed', async () => {
    const members = ['alice', 'bob'].map((userLogin, index) => ({
      id: index + 1,
      isManaged: true,
      isInherited: false,
      isServiceAccount: false,
      userId: index + 1,
      userUid: `${userLogin}-uid`,
      userLogin,
      actions: [],
      permission: 'Member',
    }));
    server.use(
      http.get('/api/teams/:uid', () =>
        HttpResponse.json(
          legacyTeam({
            memberCount: members.length,
            accessControl: { 'teams:read': true, 'teams.permissions:read': true, 'teams.permissions:write': true },
          })
        )
      ),
      http.get('/api/access-control/teams/description', () =>
        HttpResponse.json({
          permissions: ['Member', 'Admin'],
          assignments: { users: true, serviceAccounts: true, teams: false, builtInRoles: false },
        })
      ),
      http.get('/api/access-control/teams/:teamId', () => HttpResponse.json(members)),
      http.post<{ userUid: string }>('/api/access-control/teams/:teamId/users/:userUid', ({ params }) => {
        members.splice(
          members.findIndex(({ userUid }) => userUid === params.userUid),
          1
        );
        return HttpResponse.json({});
      })
    );
    const { user } = setup({ pageName: 'members' });

    await user.click(await screen.findByRole('button', { name: 'Remove permission for alice' }));
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: 'Remove permission for alice' })).not.toBeInTheDocument()
    );
    act(() => locationService.push(`/org/teams/${teamUid}/settings`));

    await waitFor(() =>
      expect(within(screen.getByRole('row', { name: /^Members/ })).getByText('1')).toBeInTheDocument()
    );
  });

  describe('teamsync feature disabled', () => {
    testWithLicenseFeatures({ disable: ['teamsync'] });

    it('falls back to the team details on the group sync URL', async () => {
      setup({
        pageName: 'groupsync',
      });

      expect(await screen.findByRole('row', { name: /^UID/ })).toBeInTheDocument();
      expect(screen.queryByRole('columnheader', { name: /External Group ID/ })).not.toBeInTheDocument();
    });
  });

  describe('teamsync feature enabled', () => {
    testWithLicenseFeatures({ enable: ['teamsync'] });

    it('should render group sync page', async () => {
      setup({
        pageName: 'groupsync',
      });
      expect(await screen.findByRole('columnheader', { name: /External Group ID/ })).toBeInTheDocument();
    });

    it('hides group sync for teams provisioned by SCIM', async () => {
      server.use(
        http.get('/api/teams/:uid', () =>
          HttpResponse.json(
            legacyTeam({
              isProvisioned: true,
              accessControl: { 'teams:read': true, 'teams.permissions:read': true },
            })
          )
        )
      );
      setup({ pageName: 'groupsync' });

      expect(await screen.findByRole('row', { name: /^Provisioned/ })).toHaveTextContent('SCIM');
      expect(screen.queryByRole('tab', { name: 'External group sync' })).not.toBeInTheDocument();
      expect(screen.queryByRole('columnheader', { name: /External Group ID/ })).not.toBeInTheDocument();
    });
  });
});
