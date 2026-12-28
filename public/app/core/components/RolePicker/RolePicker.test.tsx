import { act, render, screen, userEvent, within, waitFor } from 'test/test-utils';

import { OrgRole } from '@grafana/data';
import { contextSrv } from 'app/core/services/context_srv';
import { type Role } from 'app/types/accessControl';

import { RolePicker } from './RolePicker';
import { UserRolePicker } from './UserRolePicker';
import { SUB_MENU_CLOSE_DELAY_MS } from './constants';

const noRoles: Role[] = [];
const reader: Role = {
  uid: 'reader',
  name: 'custom:reader',
  displayName: 'Dashboard reader',
  filteredDisplayName: 'Dashboards:Dashboard reader',
  group: 'Dashboards',
  description: 'Read dashboards',
  delegatable: true,
  created: '2026-01-01T00:00:00Z',
  updated: '2026-01-01T00:00:00Z',
  version: 1,
};

it('restores user roles after a failed apply callback and allows retrying', async () => {
  const permissions = jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
  const onApplyRoles = jest
    .fn()
    .mockRejectedValueOnce(new Error('Roles update rejected'))
    .mockResolvedValueOnce(undefined);
  try {
    const { user } = render(
      <UserRolePicker
        userId={12}
        orgId={1}
        basicRole={OrgRole.Viewer}
        roles={noRoles}
        roleOptions={[reader]}
        onBasicRoleChange={jest.fn()}
        apply
        onApplyRoles={onApplyRoles}
      />
    );
    for (let attempt = 1; attempt <= 2; attempt++) {
      await user.click(within(screen.getByTestId('role-picker')).getByText('Viewer'));
      const checkbox = within(screen.getByLabelText('Role picker menu')).getAllByRole('checkbox')[0];
      expect(checkbox).not.toBeChecked();
      await user.click(checkbox);
      await user.click(screen.getByRole('button', { name: 'Apply' }));
      await waitFor(() => expect(onApplyRoles).toHaveBeenCalledTimes(attempt));
      expect(onApplyRoles).toHaveBeenLastCalledWith([reader], 12, 1);
    }
    expect(within(screen.getByTestId('role-picker')).getByText('+1 role')).toBeInTheDocument();
  } finally {
    permissions.mockRestore();
  }
});

it('restores the saved basic role after a rejected update and allows retrying', async () => {
  const onBasicRoleChange = jest.fn().mockRejectedValue(new Error('Last organization admin'));
  const onRolesChange = jest.fn();
  const { user } = render(
    <RolePicker
      basicRole={OrgRole.Admin}
      appliedRoles={[]}
      roleOptions={[]}
      showBasicRole
      onBasicRoleChange={onBasicRoleChange}
      onRolesChange={onRolesChange}
    />
  );
  for (let attempt = 1; attempt <= 2; attempt++) {
    await user.click(within(screen.getByTestId('role-picker')).getByText('Admin'));
    await user.click(screen.getByText('Editor'));
    await user.click(screen.getByRole('button', { name: 'Update' }));
    await waitFor(() => expect(within(screen.getByTestId('role-picker')).getByText('Admin')).toBeInTheDocument());
    expect(onBasicRoleChange).toHaveBeenCalledTimes(attempt);
    expect(onBasicRoleChange).toHaveBeenLastCalledWith(OrgRole.Editor);
    expect(onRolesChange).not.toHaveBeenCalled();
  }
});

it('restores the applied roles after a rejected roles update', async () => {
  const onRolesChange = jest.fn().mockRejectedValue(new Error('Roles update rejected'));
  const { user } = render(
    <RolePicker
      basicRole={OrgRole.Viewer}
      appliedRoles={noRoles}
      roleOptions={[reader]}
      showBasicRole
      onRolesChange={onRolesChange}
    />
  );
  await user.click(within(screen.getByTestId('role-picker')).getByText('Viewer'));
  await user.click(within(screen.getByLabelText('Role picker menu')).getAllByRole('checkbox')[0]);
  await user.click(screen.getByRole('button', { name: 'Update' }));
  expect(onRolesChange).toHaveBeenCalledWith([reader]);
  await waitFor(() => expect(within(screen.getByTestId('role-picker')).queryByText('+1 role')).not.toBeInTheDocument());
  expect(within(screen.getByTestId('role-picker')).getByText('Viewer')).toBeInTheDocument();
});

it('does not send the roles when only the basic role changes', async () => {
  const onBasicRoleChange = jest.fn();
  const onRolesChange = jest.fn();
  const { user } = render(
    <RolePicker
      basicRole={OrgRole.Viewer}
      appliedRoles={[reader]}
      roleOptions={[reader]}
      showBasicRole
      onBasicRoleChange={onBasicRoleChange}
      onRolesChange={onRolesChange}
    />
  );
  await user.click(within(screen.getByTestId('role-picker')).getByText('Viewer'));
  await user.click(screen.getByText('Editor'));
  await user.click(screen.getByRole('button', { name: 'Update' }));
  await waitFor(() => expect(onBasicRoleChange).toHaveBeenCalledWith(OrgRole.Editor));
  expect(onRolesChange).not.toHaveBeenCalled();
});

describe('role group submenu', () => {
  beforeEach(() => {
    jest.useFakeTimers();
    // jsdom has no layout. The picker renders the submenu only after it positions the menu from this rect.
    const rect = { x: 100, y: 100, top: 100, left: 100, bottom: 132, right: 460, width: 360, height: 32 };
    jest.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({ ...rect, toJSON: () => rect });
  });

  afterEach(() => {
    jest.restoreAllMocks();
    jest.useRealTimers();
  });

  const openGroupSubMenu = async () => {
    const user = userEvent.setup({ advanceTimers: jest.advanceTimersByTime });
    render(
      <RolePicker
        basicRole={OrgRole.Viewer}
        appliedRoles={noRoles}
        roleOptions={[reader]}
        showBasicRole
        onRolesChange={jest.fn()}
      />
    );
    await user.click(within(screen.getByTestId('role-picker')).getByText('Viewer'));
    await user.hover(screen.getByLabelText('Role picker option'));
    expect(screen.getByLabelText('Role picker submenu')).toBeInTheDocument();
    return user;
  };

  // The pointer crosses the menu scrollbar when it moves from a group option to its submenu.
  it('stays open when the pointer leaves the group option and enters the submenu', async () => {
    const user = await openGroupSubMenu();
    await user.hover(screen.getByLabelText('Role picker menu'));
    await user.hover(screen.getByLabelText('Role picker submenu'));
    act(() => jest.advanceTimersByTime(SUB_MENU_CLOSE_DELAY_MS * 2));
    expect(screen.getByLabelText('Role picker submenu')).toBeInTheDocument();
  });

  it('closes after the delay when the pointer leaves the group option', async () => {
    const user = await openGroupSubMenu();
    await user.hover(screen.getByRole('button', { name: 'Update' }));
    expect(screen.getByLabelText('Role picker submenu')).toBeInTheDocument();
    act(() => jest.advanceTimersByTime(SUB_MENU_CLOSE_DELAY_MS));
    expect(screen.queryByLabelText('Role picker submenu')).not.toBeInTheDocument();
  });
});
