import { skipToken } from '@reduxjs/toolkit/query';
import { useMemo, useState } from 'react';

import { t } from '@grafana/i18n';
import { Alert, Button, type Column, InteractiveTable, Stack, Text } from '@grafana/ui';
import { useListRolesQuery, useListTeamRolesQuery } from 'app/api/clients/roles';
import { TeamRolePicker } from 'app/core/components/RolePicker/TeamRolePicker';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';
import { type Team } from 'app/types/teams';

interface RoleRow {
  uid: string;
  role: string;
  description?: string;
}

const columns: Array<Column<RoleRow>> = [
  {
    id: 'role',
    header: () => t('teams.team-roles.role', 'Role'),
    sortType: 'string',
    cell: ({ row: { original } }) => (
      <Stack direction="column" gap={0}>
        <Text>{original.role}</Text>
        {original.description && <Text color="secondary">{original.description}</Text>}
      </Stack>
    ),
  },
];

interface Props {
  team: Team;
}

export function TeamRoles({ team }: Props) {
  const [editing, setEditing] = useState(false);
  const orgId = contextSrv.user.orgId;
  const hasInternalId = team.id > 0;
  const canEdit =
    contextSrv.hasPermission(AccessControlAction.ActionTeamsRolesAdd) &&
    contextSrv.hasPermission(AccessControlAction.ActionTeamsRolesRemove);

  const roles = useListTeamRolesQuery(hasInternalId ? { teamId: team.id, targetOrgId: orgId } : skipToken);
  const options = useListRolesQuery(editing ? { delegatable: true, targetOrgId: orgId } : skipToken);

  const rows = useMemo<RoleRow[]>(
    () =>
      (roles.currentData ?? []).map((role) => ({
        uid: role.uid,
        role: role.displayName || role.name,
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
      {canEdit &&
        (editing ? (
          <Stack gap={2}>
            <TeamRolePicker
              teamId={team.id}
              orgId={orgId}
              roleOptions={options.data ?? []}
              isLoading={options.isFetching}
              disabled={!!options.error}
            />
            <Button variant="secondary" onClick={() => setEditing(false)}>
              {t('teams.team-roles.done', 'Done')}
            </Button>
          </Stack>
        ) : (
          <div>
            <Button variant="secondary" icon="pen" onClick={() => setEditing(true)}>
              {t('teams.team-roles.edit-roles', 'Edit roles')}
            </Button>
          </div>
        ))}
      {Boolean(options.error) && (
        <Alert severity="warning" title={t('teams.team-roles.options-error', 'Unable to load available roles')} />
      )}
      {Boolean(roles.error) && (
        <Alert severity="warning" title={t('teams.team-roles.load-error', 'Unable to load the roles of this team')} />
      )}
      {roles.isFetching && <Text>{t('teams.team-roles.loading', 'Loading…')}</Text>}
      {!roles.isFetching && !roles.error && rows.length === 0 && (
        <Text color="secondary">{t('teams.team-roles.empty', 'This team has no roles assigned.')}</Text>
      )}
      {rows.length > 0 && <InteractiveTable columns={columns} data={rows} getRowId={(row) => row.uid} />}
    </Stack>
  );
}
