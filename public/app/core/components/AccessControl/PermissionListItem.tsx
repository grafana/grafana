import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import { Box, Button, Icon, Select, TextLink, Tooltip, useStyles2 } from '@grafana/ui';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';

import { type ResourcePermission } from './types';

interface Props {
  item: ResourcePermission;
  permissionLevels: string[];
  canSet: boolean;
  onRemove: (item: ResourcePermission) => void;
  onChange: (item: ResourcePermission, permission: string) => void;
  /** Links users to their user page when the viewer can open it. */
  linkUsers?: boolean;
}

export const PermissionListItem = ({ item, permissionLevels, canSet, onRemove, onChange, linkUsers }: Props) => {
  return (
    <tr>
      <td>
        <PermissionAvatar item={item} />
      </td>
      <td>
        <PermissionName item={item} linkUsers={linkUsers} />
      </td>
      <td>
        <PermissionInherited item={item} />
      </td>
      <td>
        <PermissionLevelPicker item={item} permissionLevels={permissionLevels} canSet={canSet} onChange={onChange} />
      </td>
      <td>
        <PermissionInfo item={item} />
      </td>
      <td>
        <PermissionRemove item={item} canSet={canSet} onRemove={onRemove} />
      </td>
    </tr>
  );
};

export const PermissionAvatar = ({ item }: { item: ResourcePermission }) => {
  if (item.teamId) {
    return <img className="filter-table__avatar" src={item.teamAvatarUrl} alt={`Avatar for team ${item.teamId}`} />;
  } else if (item.userId) {
    return <img className="filter-table__avatar" src={item.userAvatarUrl} alt={`Avatar for user ${item.userId}`} />;
  }
  return <Icon size="xl" name="shield" />;
};

/** The user login, team name or basic role the permission is granted to. */
export const getPermissionName = (item: ResourcePermission) => {
  if (item.userId) {
    return item.userLogin;
  }
  if (item.teamId) {
    return item.team;
  }
  return item.builtInRole;
};

// Mirrors the access check of the user page route.
const canOpenUserPage = () =>
  contextSrv.hasPermission(AccessControlAction.OrgUsersRead) || contextSrv.hasPermission(AccessControlAction.UsersRead);

export const PermissionName = ({ item, linkUsers }: { item: ResourcePermission; linkUsers?: boolean }) => {
  if (item.userId && linkUsers && item.userUid && !item.isServiceAccount && canOpenUserPage()) {
    return (
      <TextLink color="primary" inline={false} href={`/admin/users/edit/${item.userUid}`}>
        {item.userLogin ?? ''}
      </TextLink>
    );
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
    flexWrap: 'nowrap',
  }),
});
