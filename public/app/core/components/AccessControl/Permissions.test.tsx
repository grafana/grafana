import { delay, http, HttpResponse } from 'msw';
import { selectOptionInTest } from 'test/helpers/selectOptionInTest';
import { render, screen, waitFor, within } from 'test/test-utils';

import { setBackendSrv } from '@grafana/runtime';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';

import { Permissions } from './Permissions';
import { type ResourcePermission } from './types';

setBackendSrv(backendSrv);
setupMockServer();

const description = {
  permissions: ['View', 'Edit', 'Admin'],
  assignments: { users: true, serviceAccounts: true, teams: true, builtInRoles: true },
};

const member = (id: number, userLogin: string, permission: string, isServiceAccount = false): ResourcePermission => ({
  id,
  isManaged: true,
  isInherited: false,
  isServiceAccount,
  userId: id,
  userUid: `${userLogin}-uid`,
  userLogin,
  actions: [],
  permission,
});

/** Serves the members of team 7. Each request reads `members` again, so a test may change them. */
const mockTeamMembers = (members: ResourcePermission[]) =>
  server.use(
    http.get('/api/access-control/teams/description', () =>
      HttpResponse.json({ ...description, permissions: ['Member', 'Admin'] })
    ),
    // As over a network: an answer within the same task would hide what the editor shows while it reads again.
    http.get('/api/access-control/teams/7', async () => {
      await delay(20);
      return HttpResponse.json(members);
    })
  );

const getMemberNames = () =>
  screen
    .getAllByRole('row')
    .slice(1)
    .map((row) =>
      within(row)
        .getByText(/^(alice|bob|carol)$/)
        .textContent?.trim()
    );

describe('Permissions', () => {
  it('shows loading, not an empty editor, until the permissions arrive', async () => {
    let releaseDescription = () => {};
    const descriptionHeld = new Promise<void>((resolve) => {
      releaseDescription = resolve;
    });
    server.use(
      http.get('/api/access-control/folders/description', async () => {
        await descriptionHeld;
        return HttpResponse.json(description);
      }),
      http.get('/api/access-control/folders/folder-1', () => HttpResponse.json([member(1, 'alice', 'Edit')]))
    );

    render(<Permissions resource="folders" resourceId="folder-1" canSetPermissions />);

    expect(screen.getByText('Loading permissions...')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Add a permission' })).not.toBeInTheDocument();

    releaseDescription();

    expect(await screen.findByRole('button', { name: 'Remove permission for alice' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Add a permission' })).toBeInTheDocument();
  });

  it('starts the add form over once a permission is added', async () => {
    const rows: Array<Record<string, unknown>> = [];
    server.use(
      http.get('/api/access-control/folders/description', () => HttpResponse.json(description)),
      http.get('/api/access-control/folders/folder-1', () => HttpResponse.json(rows)),
      http.post<{ role: string }, { permission: string }>(
        '/api/access-control/folders/folder-1/builtInRoles/:role',
        async ({ params, request }) => {
          const { permission } = await request.json();
          rows.push({
            id: 2,
            isManaged: true,
            isInherited: false,
            isServiceAccount: false,
            builtInRole: params.role,
            actions: [],
            permission,
          });
          return HttpResponse.json({});
        }
      )
    );
    const { user } = render(<Permissions resource="folders" resourceId="folder-1" canSetPermissions />);

    await user.click(await screen.findByRole('button', { name: 'Add a permission' }));
    await selectOptionInTest(screen.getByRole('combobox', { name: 'Role to add new permission to' }), 'Role');
    await selectOptionInTest(screen.getByRole('combobox', { name: 'Built-in role picker' }), 'Viewer');
    await user.click(screen.getByRole('button', { name: 'Save' }));

    expect(await screen.findByRole('button', { name: 'Remove permission for Viewer' })).toBeInTheDocument();
    // Still showing the role just added would invite saving it again
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
    expect(screen.queryByRole('combobox', { name: 'Built-in role picker' })).not.toBeInTheDocument();
  });

  it('sorts by name and by permission level', async () => {
    mockTeamMembers([member(1, 'carol', 'Member'), member(2, 'alice', 'Admin'), member(3, 'bob', 'Member')]);
    const { user } = render(<Permissions resource="teams" resourceId={7} canSetPermissions={false} />);

    await screen.findByText('alice');
    await user.click(screen.getByRole('button', { name: 'Sort column User' }));
    expect(getMemberNames()).toEqual(['alice', 'bob', 'carol']);

    await user.click(screen.getByRole('button', { name: 'Sort column User' }));
    expect(getMemberNames()).toEqual(['carol', 'bob', 'alice']);

    await user.click(screen.getByRole('button', { name: 'Sort column Permission' }));
    expect(getMemberNames()).toEqual(['bob', 'carol', 'alice']);

    await user.click(screen.getByRole('button', { name: 'Sort column Permission' }));
    expect(getMemberNames()).toEqual(['alice', 'carol', 'bob']);
  });

  it('keeps the sort order after a permission changes', async () => {
    const members = [member(1, 'carol', 'Member'), member(2, 'alice', 'Admin'), member(3, 'bob', 'Member')];
    mockTeamMembers(members);
    server.use(
      http.post<{ uid: string }, { permission: string }>(
        '/api/access-control/teams/7/users/:uid',
        async ({ params, request }) => {
          const { permission } = await request.json();
          const changed = members.find(({ userUid }) => userUid === params.uid);
          if (changed) {
            changed.permission = permission;
          }
          return HttpResponse.json({});
        }
      )
    );
    const { user } = render(<Permissions resource="teams" resourceId={7} canSetPermissions />);

    // Descending, because a list that starts over comes back in ascending order.
    await user.click(await screen.findByRole('button', { name: 'Sort column User' }));
    await user.click(screen.getByRole('button', { name: 'Sort column User' }));
    expect(getMemberNames()).toEqual(['carol', 'bob', 'alice']);

    const getBob = () => screen.getByRole('row', { name: /bob/ });
    await selectOptionInTest(within(getBob()).getByRole('combobox'), 'Admin');

    await waitFor(() => expect(within(getBob()).getByText('Admin')).toBeInTheDocument());
    expect(getMemberNames()).toEqual(['carol', 'bob', 'alice']);
  });

  it('explains the permission column when a tooltip is provided', async () => {
    mockTeamMembers([member(1, 'alice', 'Admin')]);
    const { user } = render(
      <Permissions
        resource="teams"
        resourceId={7}
        canSetPermissions={false}
        permissionTooltip="Controls whether this member can manage the team."
      />
    );

    await user.hover(await screen.findByTestId('header-tooltip-icon'));

    expect(await screen.findByRole('tooltip')).toHaveTextContent('Controls whether this member can manage the team.');
  });

  describe('linking users', () => {
    beforeEach(() => {
      mockTeamMembers([member(1, 'alice', 'Member'), member(2, 'sa-bot', 'Member', true)]);
    });

    afterEach(() => {
      jest.restoreAllMocks();
    });

    it('links users, but not service accounts, to the user page', async () => {
      jest
        .spyOn(contextSrv, 'hasPermission')
        .mockImplementation((action) => action === AccessControlAction.OrgUsersRead);
      render(<Permissions resource="teams" resourceId={7} canSetPermissions={false} />);

      expect(await screen.findByRole('link', { name: 'alice' })).toHaveAttribute('href', '/admin/users/edit/alice-uid');
      expect(screen.getByText('sa-bot')).toBeInTheDocument();
      expect(screen.queryByRole('link', { name: 'sa-bot' })).not.toBeInTheDocument();
    });

    it('shows plain names when the viewer cannot open the user page', async () => {
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(false);
      render(<Permissions resource="teams" resourceId={7} canSetPermissions={false} />);

      expect(await screen.findByText('alice')).toBeInTheDocument();
      expect(screen.queryByRole('link', { name: 'alice' })).not.toBeInTheDocument();
    });
  });
});
