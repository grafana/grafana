import { skipToken } from '@reduxjs/toolkit/query';
import { useMemo } from 'react';

import { t } from '@grafana/i18n';
import { Alert, type Column, EmptyState, InteractiveTable, Stack } from '@grafana/ui';
import { useListTeamRolesQuery } from 'app/api/clients/roles';
import { EditRoles } from 'app/core/components/AccessControl/EditRoles';
import { getRoleColumn, type RoleColumnRow } from 'app/core/components/AccessControl/roleColumn';
import { LoadError, LoadState } from 'app/core/components/RequestState/LoadState';
import { TeamRolePicker } from 'app/core/components/RolePicker/TeamRolePicker';
import { contextSrv } from 'app/core/services/context_srv';
import { getRoleLabel } from 'app/core/utils/roles';
import { type Team } from 'app/types/teams';

import { canUpdateRoles } from './hooks';

interface RoleRow extends RoleColumnRow {
  uid: string;
}

interface Props {
  team: Team;
}

export function TeamRoles({ team }: Props) {
  const orgId = contextSrv.user.orgId;
  const hasInternalId = team.id > 0;

  const roles = useListTeamRolesQuery(hasInternalId ? { teamId: team.id, targetOrgId: orgId } : skipToken);

  const columns = useMemo<Array<Column<RoleRow>>>(() => [getRoleColumn<RoleRow>()], []);
  const rows = useMemo<RoleRow[]>(
    () =>
      (roles.currentData ?? []).map((role) => ({
        uid: role.uid,
        role: getRoleLabel(role),
        description: role.description,
      })),
    [roles.currentData]
  );

  if (!hasInternalId) {
    return (
      <Alert
        severity="info"
        title={t('teams.team-roles.unavailable', 'Role assignments are not available for this team')}
      />
    );
  }

  return (
    <Stack direction="column" gap={2}>
      {canUpdateRoles() && (
        <EditRoles>
          {({ roleOptions, isLoading, disabled }) => (
            <TeamRolePicker
              teamId={team.id}
              orgId={orgId}
              roleOptions={roleOptions}
              isLoading={isLoading}
              disabled={disabled}
            />
          )}
        </EditRoles>
      )}
      {Boolean(roles.error) && <LoadError error={roles.error} />}
      {roles.isLoading && <LoadState />}
      {rows.length > 0 && <InteractiveTable columns={columns} data={rows} getRowId={(row) => row.uid} />}
      {roles.currentData?.length === 0 && (
        <EmptyState
          variant="call-to-action"
          message={t('teams.team-roles.empty', 'This team has no roles assigned.')}
        />
      )}
    </Stack>
  );
}
