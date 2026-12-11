import { delay, http, HttpResponse } from 'msw';
import { selectOptionInTest } from 'test/helpers/selectOptionInTest';
import { render, screen, within } from 'test/test-utils';

import { setBackendSrv } from '@grafana/runtime';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';

import { Permissions } from './Permissions';

setBackendSrv(backendSrv);
setupMockServer();

const description = {
  permissions: ['View', 'Edit', 'Admin'],
  assignments: { users: true, serviceAccounts: true, teams: true, builtInRoles: true },
};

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
      http.get('/api/access-control/folders/folder-1', () =>
        HttpResponse.json([
          {
            id: 1,
            isManaged: true,
            isInherited: false,
            isServiceAccount: false,
            userId: 1,
            userUid: 'user-1',
            userLogin: 'alice',
            actions: [],
            permission: 'Edit',
          },
        ])
      )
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
      // As over a network: an answer within the same task would skip the reload in between
      http.get('/api/access-control/folders/folder-1', async () => {
        await delay(20);
        return HttpResponse.json(rows);
      }),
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

  it('sorts by name and by permission level in the interactive table', async () => {
    const member = (id: number, userLogin: string, permission: string) => ({
      id,
      isManaged: true,
      isInherited: false,
      isServiceAccount: false,
      userId: id,
      userUid: `user-${id}`,
      userLogin,
      actions: [],
      permission,
    });
    server.use(
      http.get('/api/access-control/teams/description', () =>
        HttpResponse.json({ permissions: ['Member', 'Admin'], assignments: { ...description.assignments } })
      ),
      http.get('/api/access-control/teams/7', () =>
        HttpResponse.json([member(1, 'carol', 'Member'), member(2, 'alice', 'Admin'), member(3, 'bob', 'Member')])
      )
    );
    const { user } = render(<Permissions resource="teams" resourceId={7} canSetPermissions={false} interactiveTable />);
    const names = () =>
      screen
        .getAllByRole('row')
        .slice(1)
        .map((row) =>
          within(row)
            .getByText(/^(alice|bob|carol)$/)
            .textContent?.trim()
        );

    await screen.findByText('alice');
    await user.click(screen.getByRole('button', { name: 'Sort column User' }));
    expect(names()).toEqual(['alice', 'bob', 'carol']);

    await user.click(screen.getByRole('button', { name: 'Sort column User' }));
    expect(names()).toEqual(['carol', 'bob', 'alice']);

    await user.click(screen.getByRole('button', { name: 'Sort column Permission' }));
    expect(names()).toEqual(['bob', 'carol', 'alice']);

    await user.click(screen.getByRole('button', { name: 'Sort column Permission' }));
    expect(names()).toEqual(['alice', 'carol', 'bob']);
  });

  it('explains the permission column of the interactive table when a tooltip is provided', async () => {
    server.use(
      http.get('/api/access-control/teams/description', () =>
        HttpResponse.json({ permissions: ['Member', 'Admin'], assignments: { ...description.assignments } })
      ),
      http.get('/api/access-control/teams/7', () =>
        HttpResponse.json([
          {
            id: 1,
            isManaged: true,
            isInherited: false,
            isServiceAccount: false,
            userId: 1,
            userUid: 'user-1',
            userLogin: 'alice',
            actions: [],
            permission: 'Admin',
          },
        ])
      )
    );
    const { user } = render(
      <Permissions
        resource="teams"
        resourceId={7}
        canSetPermissions={false}
        interactiveTable
        permissionTooltip="Controls whether this member can manage the team."
      />
    );

    await user.hover(await screen.findByTestId('header-tooltip-icon'));

    expect(await screen.findByRole('tooltip')).toHaveTextContent('Controls whether this member can manage the team.');
  });

  describe('linking users', () => {
    beforeEach(() => {
      server.use(
        http.get('/api/access-control/teams/description', () =>
          HttpResponse.json({ permissions: ['Member', 'Admin'], assignments: { ...description.assignments } })
        ),
        http.get('/api/access-control/teams/7', () =>
          HttpResponse.json([
            {
              id: 1,
              isManaged: true,
              isInherited: false,
              isServiceAccount: false,
              userId: 1,
              userUid: 'alice-uid',
              userLogin: 'alice',
              actions: [],
              permission: 'Member',
            },
            {
              id: 2,
              isManaged: true,
              isInherited: false,
              isServiceAccount: true,
              userId: 2,
              userUid: 'sa-uid',
              userLogin: 'sa-bot',
              actions: [],
              permission: 'Member',
            },
          ])
        )
      );
    });

    afterEach(() => {
      jest.restoreAllMocks();
    });

    it('links users, but not service accounts, to the user page', async () => {
      jest
        .spyOn(contextSrv, 'hasPermission')
        .mockImplementation((action) => action === AccessControlAction.OrgUsersRead);
      render(<Permissions resource="teams" resourceId={7} canSetPermissions={false} linkUsers />);

      expect(await screen.findByRole('link', { name: 'alice' })).toHaveAttribute('href', '/admin/users/edit/alice-uid');
      expect(screen.getByText('sa-bot')).toBeInTheDocument();
      expect(screen.queryByRole('link', { name: 'sa-bot' })).not.toBeInTheDocument();
    });

    it('shows plain names when the viewer cannot open the user page', async () => {
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(false);
      render(<Permissions resource="teams" resourceId={7} canSetPermissions={false} linkUsers />);

      expect(await screen.findByText('alice')).toBeInTheDocument();
      expect(screen.queryByRole('link', { name: 'alice' })).not.toBeInTheDocument();
    });
  });

  it('explains the permission column when a tooltip is provided', async () => {
    server.use(
      http.get('/api/access-control/teams/description', () =>
        HttpResponse.json({ permissions: ['Member', 'Admin'], assignments: { ...description.assignments } })
      ),
      http.get('/api/access-control/teams/7', () =>
        HttpResponse.json([
          {
            id: 1,
            isManaged: true,
            isInherited: false,
            isServiceAccount: false,
            userId: 1,
            userUid: 'user-1',
            userLogin: 'alice',
            actions: [],
            permission: 'Admin',
          },
        ])
      )
    );
    const { user } = render(
      <Permissions
        resource="teams"
        resourceId={7}
        canSetPermissions={false}
        permissionTooltip="Controls whether this member can manage the team."
      />
    );

    const header = await screen.findByRole('columnheader', { name: 'Permission' });
    await user.hover(within(header).getByTestId('icon-info-circle'));

    expect(await screen.findByRole('tooltip')).toHaveTextContent('Controls whether this member can manage the team.');
  });
});
