import { HttpResponse, http } from 'msw';
import { Route, Routes } from 'react-router-dom-v5-compat';
import { screen, render, testWithLicenseFeatures, waitFor } from 'test/test-utils';

import { setBackendSrv } from '@grafana/runtime';
import { setupMockServer } from '@grafana/test-utils/server';
import { MOCK_TEAMS } from '@grafana/test-utils/unstable';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';

import TeamPages from './TeamPages';

setBackendSrv(backendSrv);
const server = setupMockServer();

const setup = (propOverrides: { teamUid?: string; pageName?: string } = {}) => {
  const pageName = propOverrides.pageName ?? 'members';
  const teamUid = propOverrides.teamUid ?? MOCK_TEAMS[0].metadata.name;
  const path = pageName ? `/org/teams/${teamUid}/${pageName}` : `/org/teams/${teamUid}`;
  render(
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
    expect(screen.queryByRole('row', { name: /^Interface theme/ })).not.toBeInTheDocument();
  });

  it('shows the team details when no tab is selected', async () => {
    setup({ pageName: '' });

    expect(await screen.findByRole('row', { name: /^UID/ })).toBeInTheDocument();
  });

  it('shows the preferences on their own tab', async () => {
    setup({ pageName: 'preferences' });

    expect(await screen.findByRole('row', { name: /^Interface theme/ })).toBeInTheDocument();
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

  describe('teamsync feature disabled', () => {
    testWithLicenseFeatures({ disable: ['teamsync'] });

    it('should not render group sync page', async () => {
      setup({
        pageName: 'groupsync',
      });
      await waitFor(() => expect(screen.queryAllByText(/loading .../i)).toHaveLength(0));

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
      const team = MOCK_TEAMS[0];
      server.use(
        http.get('/api/teams/:uid', () =>
          HttpResponse.json({
            id: Number(team.metadata.labels['grafana.app/deprecatedInternalID']),
            uid: team.metadata.name,
            name: team.spec.title,
            orgId: 1,
            memberCount: 0,
            isProvisioned: true,
            accessControl: { 'teams:read': true, 'teams.permissions:read': true },
          })
        )
      );
      setup({ pageName: 'groupsync' });

      expect(await screen.findByRole('row', { name: /^Provisioned/ })).toHaveTextContent('SCIM');
      expect(screen.queryByRole('tab', { name: 'External group sync' })).not.toBeInTheDocument();
      expect(screen.queryByRole('columnheader', { name: /External Group ID/ })).not.toBeInTheDocument();
    });
  });
});
