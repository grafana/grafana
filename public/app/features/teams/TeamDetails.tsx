import { Trans, t } from '@grafana/i18n';
import { locationService } from '@grafana/runtime';
import { Button, Stack } from '@grafana/ui';
import { useUpdateTeamMutation } from 'app/api/clients/legacy';
import { DetailRow, DetailTable, TextRow } from 'app/core/components/DetailRows/DetailRows';
import { useStoredAction } from 'app/core/components/DetailRows/useStoredAction';
import { ActionError } from 'app/core/components/RequestState/ActionError';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';

import { useGetTeam } from './hooks';
import { canDeleteTeam, useTeamDeleteFlow } from './useTeamDeleteFlow';

interface Props {
  /** The team as the page URL names it, so that the page and this tab read the same cached team. */
  uid: string;
}

export function TeamDetails({ uid }: Props) {
  const stored = useGetTeam({ uid });
  const { save, busy, error } = useStoredAction(stored);
  const [updateTeam] = useUpdateTeamMutation();
  const showDeleteModal = useTeamDeleteFlow({
    source: 'details',
    onDeleted: () => locationService.push('/org/teams'),
  });
  const team = stored.currentData;
  if (!team) {
    return null;
  }

  const canWrite = contextSrv.hasPermissionInMetadata(AccessControlAction.ActionTeamsWrite, team);
  const provisioned = team.isProvisioned;

  // Name and email are sent together, so these rows wait for each other while busy.
  const saveField = (field: 'name' | 'email') =>
    canWrite
      ? (value: string) =>
          save(
            updateTeam({
              teamId: team.uid,
              updateTeamCommand: { name: team.name, email: team.email ?? '', [field]: value.trim() },
            }).unwrap()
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
          onSave={provisioned ? undefined : saveField('name')}
          busy={busy}
        />
        <TextRow
          label={t('teams.team-details.email', 'Email')}
          type="email"
          value={team.email ?? ''}
          onSave={saveField('email')}
          busy={busy}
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
      {canDeleteTeam(team) && (
        <div>
          <Button variant="destructive" onClick={() => showDeleteModal(team)}>
            <Trans i18nKey="teams.team-details.delete-button">Delete team</Trans>
          </Button>
        </div>
      )}
    </Stack>
  );
}
