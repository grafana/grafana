import { type FormEventHandler, useCallback, useMemo, useState } from 'react';

import {
  type TeamGroupDto,
  useAddTeamGroupApiMutation,
  useGetTeamGroupsApiQuery,
  useRemoveTeamGroupApiQueryMutation,
} from '@grafana/api-clients/internal/rtkq/legacy';
import { Trans, t } from '@grafana/i18n';
import {
  Box,
  Input,
  Button,
  type Column,
  EmptyState,
  InlineField,
  InlineFieldRow,
  InteractiveTable,
  TextLink,
} from '@grafana/ui';
import { SlideDown } from 'app/core/components/Animations/SlideDown';
import { CloseButton } from 'app/core/components/CloseButton/CloseButton';

interface Props {
  isReadOnly: boolean;
  teamUid: string;
}

const TeamGroupSync = ({ isReadOnly, teamUid }: Props) => {
  const [isAddBoxVisible, setIsAddBoxVisible] = useState(false);
  const [newGroupId, setNewGroupId] = useState('');

  const { data: groups = [] } = useGetTeamGroupsApiQuery({ teamId: teamUid });
  const [addTeamGroup] = useAddTeamGroupApiMutation();
  const [removeTeamGroup] = useRemoveTeamGroupApiQueryMutation();

  const onToggleAdding = () => {
    setIsAddBoxVisible(!isAddBoxVisible);
  };

  const onNewGroupIdChanged: FormEventHandler<HTMLInputElement> = (event) => {
    setNewGroupId(event.currentTarget.value);
  };

  const onAddGroup: FormEventHandler<HTMLFormElement> = async (event) => {
    event.preventDefault();
    await addTeamGroup({ teamId: teamUid, teamGroupMapping: { groupId: newGroupId } });
    setIsAddBoxVisible(false);
    setNewGroupId('');
  };

  const onRemoveGroup = useCallback(
    async (groupId: string | undefined) => {
      if (!groupId) {
        return;
      }
      await removeTeamGroup({ teamId: teamUid, groupId });
    },
    [removeTeamGroup, teamUid]
  );

  const isNewGroupValid = () => {
    return newGroupId.length > 1;
  };

  const columns = useMemo<Array<Column<TeamGroupDto>>>(
    () => [
      {
        id: 'groupId',
        header: t('teams.team-group-sync.external-group-id', 'External Group ID'),
        sortType: 'string',
      },
      {
        id: 'remove',
        header: '',
        disableGrow: true,
        cell: ({ row: { original } }) => (
          <Button
            size="sm"
            icon="trash-alt"
            variant="secondary"
            onClick={() => onRemoveGroup(original.groupId)}
            disabled={isReadOnly}
            aria-label={t('teams.team-group-sync.aria-label-remove', 'Remove group {{groupName}}', {
              groupName: original.groupId,
            })}
          />
        ),
      },
    ],
    [isReadOnly, onRemoveGroup]
  );

  return (
    <div>
      {groups.length === 0 && !isAddBoxVisible && (
        <EmptyState
          variant="call-to-action"
          message={t('teams.team-group-sync.title-there-external-groups', 'There are no external groups to sync with')}
          button={
            <Button icon="users-alt" onClick={onToggleAdding} disabled={isReadOnly}>
              <Trans i18nKey="teams.team-group-sync.add-group-button">Add group</Trans>
            </Button>
          }
        >
          <Trans i18nKey="teams.team-group-sync.description">
            Sync LDAP, OAuth or SAML groups with your Grafana teams.{' '}
            <TextLink
              external
              href="https://grafana.com/docs/grafana/latest/setup-grafana/configure-security/configure-team-sync/"
            >
              Learn more
            </TextLink>
          </Trans>
        </EmptyState>
      )}

      {groups.length > 0 && (
        <>
          <Box marginBottom={2}>
            <InteractiveTable columns={columns} data={groups} getRowId={(group) => group.groupId ?? ''} />
          </Box>
          <Box marginBottom={2}>
            <Button onClick={onToggleAdding} icon="plus" disabled={isReadOnly}>
              <Trans i18nKey="teams.team-group-sync.add-group-button">Add group</Trans>
            </Button>
          </Box>
        </>
      )}

      <SlideDown in={isAddBoxVisible}>
        <div className="cta-form">
          <CloseButton onClick={onToggleAdding} />
          <form onSubmit={onAddGroup}>
            <InlineFieldRow>
              <InlineField
                label={t('teams.team-group-sync.label-add-external-group', 'Add external group')}
                tooltip={t('teams.team-group-sync.tooltip-add-external-group', 'LDAP group example: {{example}}', {
                  example: 'cn=users,ou=groups,dc=grafana,dc=org',
                })}
              >
                <Input
                  type="text"
                  id={'add-external-group'}
                  placeholder=""
                  value={newGroupId}
                  onChange={onNewGroupIdChanged}
                  disabled={isReadOnly}
                />
              </InlineField>
              <Button type="submit" disabled={isReadOnly || !isNewGroupValid()} style={{ marginLeft: 4 }}>
                <Trans i18nKey="teams.team-group-sync.add-group">Add group</Trans>
              </Button>
            </InlineFieldRow>
          </form>
        </div>
      </SlideDown>
    </div>
  );
};

export default TeamGroupSync;
