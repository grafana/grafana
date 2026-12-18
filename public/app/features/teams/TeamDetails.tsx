import { useCallback } from 'react';

import { t } from '@grafana/i18n';
import { locationService } from '@grafana/runtime';
import { Button, Stack } from '@grafana/ui';
import { useGetTeamByIdQuery, useUpdateTeamMutation } from 'app/api/clients/legacy';
import { ActionError } from 'app/core/components/DetailRows/ActionError';
import { DetailRow, DetailTable, TextRow } from 'app/core/components/DetailRows/DetailRows';
import { useAction } from 'app/core/components/DetailRows/useAction';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';
import { type Team } from 'app/types/teams';

import { useTeamDeleteFlow } from './useTeamDeleteFlow';

interface Props {
  team: Team;
}

export function TeamDetails({ team }: Props) {
  const { run, error } = useAction();
  const [updateTeam, update] = useUpdateTeamMutation();
  // Same query as the page, so that a field closes once the team is read again and shows what the server stored.
  // It refetches when the tab opens, because member changes go through the access-control API and leave the
  // cached member count behind.
  const stored = useGetTeamByIdQuery({ teamId: team.uid, accesscontrol: true }, { refetchOnMountOrArgChange: true });
  const onDeleted = useCallback(() => locationService.push('/org/teams'), []);
  const showDeleteModal = useTeamDeleteFlow({ source: 'details', onDeleted });

  const canWrite = contextSrv.hasPermissionInMetadata(AccessControlAction.ActionTeamsWrite, team);
  const canDelete = contextSrv.hasPermissionInMetadata(AccessControlAction.ActionTeamsDelete, team);
  const provisioned = team.isProvisioned;

  // Name and email are sent together, so a save waits until the previous one is stored.
  const save = (field: 'name' | 'email') =>
    canWrite
      ? (value: string) =>
          run(
            updateTeam({
              teamId: team.uid,
              updateTeamCommand: { name: team.name, email: team.email ?? '', [field]: value.trim() },
            })
              .unwrap()
              // Every save sends both fields from the stored team, so a row only closes once that team is current.
              // A failed read keeps the row open, rather than letting the next save send stale values.
              .then(() => stored.refetch().unwrap())
          )
      : undefined;

  return (
    <Stack direction="column" gap={3}>
      {Boolean(error) && <ActionError error={error} />}
      <DetailTable>
        <TextRow
          label={t('teams.team-details.name', 'Name')}
          value={team.name}
          required
          locked={provisioned ? t('teams.team-details.managed-externally', 'Managed externally') : undefined}
          onSave={provisioned ? undefined : save('name')}
          busy={update.isLoading || stored.isFetching}
        />
        <TextRow
          label={t('teams.team-details.email', 'Email')}
          type="email"
          value={team.email ?? ''}
          onSave={save('email')}
          busy={update.isLoading || stored.isFetching}
        />
        <DetailRow
          label={t('teams.team-details.numerical-identifier', 'Numerical identifier')}
          value={team.id > 0 ? String(team.id) : undefined}
        />
        <DetailRow label={t('teams.team-details.uid', 'UID')} value={team.uid} />
        <DetailRow
          label={t('teams.team-details.provisioned', 'Provisioned')}
          // SCIM is currently the only mechanism that marks teams as provisioned.
          value={provisioned ? t('teams.team-details.provisioned-scim', 'SCIM') : t('teams.team-details.no', 'No')}
        />
        {team.externalUID && (
          <DetailRow label={t('teams.team-details.external-uid', 'External UID')} value={team.externalUID} />
        )}
        <DetailRow label={t('teams.team-details.members', 'Members')} value={String(team.memberCount)} />
      </DetailTable>
      {canDelete && !provisioned && (
        <div>
          <Button variant="destructive" onClick={() => showDeleteModal(team)}>
            {t('teams.team-details.delete-button', 'Delete team')}
          </Button>
        </div>
      )}
    </Stack>
  );
}
