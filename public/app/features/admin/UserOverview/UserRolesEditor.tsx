import { type OrgRole } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Stack } from '@grafana/ui';
import { useUpdateOrgUserForCurrentOrgMutation } from 'app/api/clients/legacy';
import { EditRoles } from 'app/core/components/AccessControl/EditRoles';
import { ActionError } from 'app/core/components/RequestState/ActionError';
import { useAction } from 'app/core/components/RequestState/useAction';
import { UserRolePicker } from 'app/core/components/RolePicker/UserRolePicker';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';
import { type OrgUser } from 'app/types/user';

import { OrgRolePicker } from '../OrgRolePicker';
import { getBasicRoleDisabled } from '../Users/userRolePermissions';

export function UserRolesEditor({ member }: { member: OrgUser }) {
  const [updateBasicRole, { isLoading: pending }] = useUpdateOrgUserForCurrentOrgMutation();
  const { run, error } = useAction();
  const licensed = contextSrv.licensedAccessControlEnabled();
  const canEditBasic = !getBasicRoleDisabled(member);
  const canEditDirect =
    licensed &&
    contextSrv.hasPermission(AccessControlAction.ActionUserRolesList) &&
    contextSrv.hasPermission(AccessControlAction.ActionRolesList) &&
    contextSrv.hasPermission(AccessControlAction.ActionUserRolesAdd) &&
    contextSrv.hasPermission(AccessControlAction.ActionUserRolesRemove);
  if (!canEditBasic && !canEditDirect) {
    return null;
  }

  const updateBasic = (role: OrgRole) => {
    const update = updateBasicRole({ userId: member.userId, updateOrgUserCommand: { role } }).unwrap();
    run(update);
    // The role picker awaits the write itself, to drop its selection when the server rejects it.
    return update;
  };

  return (
    <Stack direction="column" gap={2}>
      {Boolean(error) && <ActionError error={error} />}
      <EditRoles loadOptions={canEditDirect}>
        {({ roleOptions, isLoading, disabled }) =>
          canEditDirect ? (
            <UserRolePicker
              userId={member.userId}
              orgId={contextSrv.user.orgId}
              basicRole={member.role}
              roleOptions={roleOptions}
              isLoading={isLoading || pending}
              disabled={disabled}
              basicRoleDisabled={!canEditBasic}
              onBasicRoleChange={updateBasic}
              onRolesUpdate={run}
            />
          ) : (
            <OrgRolePicker
              value={member.role}
              onChange={(role) => {
                run(updateBasicRole({ userId: member.userId, updateOrgUserCommand: { role } }).unwrap());
              }}
              disabled={pending}
              aria-label={t('admin.user-overview.basic', 'Basic role')}
            />
          )
        }
      </EditRoles>
    </Stack>
  );
}
