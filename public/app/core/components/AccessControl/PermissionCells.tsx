import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import { Avatar, Box, Button, Icon, Select, Tooltip, useStyles2 } from '@grafana/ui';
import { UserLink } from 'app/features/admin/UserOverview/UserLink';

import { type ResourcePermission } from './types';

interface Props {
  item: ResourcePermission;
  permissionLevels: string[];
  canSet: boolean;
  onRemove: (item: ResourcePermission) => void;
  onChange: (item: ResourcePermission, permission: string) => void;
}

export const PermissionAvatar = ({ item }: { item: ResourcePermission }) => {
  if (item.teamId) {
    return item.teamAvatarUrl ? (
      <Avatar src={item.teamAvatarUrl} alt={`Avatar for team ${item.teamId}`} />
    ) : (
      <Icon size="lg" name="users-alt" />
    );
  }
  if (item.userId) {
    return item.userAvatarUrl ? (
      <Avatar src={item.userAvatarUrl} alt={`Avatar for user ${item.userId}`} />
    ) : (
      <Icon size="lg" name="user" />
    );
  }
  return <Icon size="lg" name="shield" />;
};

/** The user login, team name or basic role the permission is granted to. */
const getPermissionName = (item: ResourcePermission) => {
  if (item.userId) {
    return item.userLogin;
  }
  if (item.teamId) {
    return item.team;
  }
  return item.builtInRole;
};

export const PermissionName = ({ item }: { item: ResourcePermission }) => {
  // Service accounts have no user page.
  if (item.userId && item.userUid && !item.isServiceAccount) {
    return <UserLink uid={item.userUid} login={item.userLogin ?? ''} />;
  }
  return <span>{getPermissionName(item)} </span>;
};

export const PermissionInherited = ({ item }: { item: ResourcePermission }) => {
  const styles = useStyles2(getStyles);
  if (!item.isInherited) {
    return null;
  }
  return (
    <em className={styles.inherited}>
      <Trans i18nKey="access-control.permission-list-item.inherited">Inherited from folder</Trans>
    </em>
  );
};

export const PermissionLevelPicker = ({
  item,
  permissionLevels,
  canSet,
  onChange,
}: Pick<Props, 'item' | 'permissionLevels' | 'canSet' | 'onChange'>) => (
  <Select
    disabled={!canSet || !item.isManaged}
    onChange={(p) => onChange(item, p.value!)}
    value={permissionLevels.find((p) => p === item.permission)}
    options={permissionLevels.map((p) => ({ value: p, label: p }))}
  />
);

export const PermissionInfo = ({ item }: { item: ResourcePermission }) => {
  const styles = useStyles2(getStyles);
  return item.warning ? (
    <Tooltip
      content={
        <>
          <Box marginBottom={1}>{item.warning}</Box>
          {getPermissionInfo(item)}
        </>
      }
    >
      <Icon name="exclamation-triangle" className={styles.warning} />
    </Tooltip>
  ) : (
    <Tooltip content={getPermissionInfo(item)}>
      <Icon name="info-circle" />
    </Tooltip>
  );
};

export const PermissionRemove = ({ item, canSet, onRemove }: Pick<Props, 'item' | 'canSet' | 'onRemove'>) =>
  item.isManaged ? (
    <Button
      size="sm"
      icon="trash-alt"
      variant="secondary"
      disabled={!canSet}
      onClick={() => onRemove(item)}
      aria-label={t('access-control.permission-list-item.remove-aria-label', 'Remove permission for {{identifier}}', {
        identifier: getPermissionName(item),
      })}
    />
  ) : (
    <Tooltip
      content={
        item.isInherited
          ? t('access-control.permission-list-item.tooltip-inherited-permission', 'Inherited permission')
          : t('access-control.permission-list-item.tooltip-provisioned-permission', 'Provisioned permission')
      }
    >
      <Icon name="lock" />
    </Tooltip>
  );

const getPermissionInfo = (p: ResourcePermission) => `Actions: ${[...new Set(p.actions)].sort().join(' ')}`;

const getStyles = (theme: GrafanaTheme2) => ({
  warning: css({
    color: theme.colors.warning.main,
  }),
  inherited: css({
    color: theme.colors.text.secondary,
    // The column shrinks to its content, which would otherwise break the label at every word.
    whiteSpace: 'nowrap',
  }),
});
