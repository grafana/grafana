import { useMemo } from 'react';

import { t } from '@grafana/i18n';
import { Avatar, type Column, Icon, InteractiveTable } from '@grafana/ui';

import {
  PermissionInfo,
  PermissionInherited,
  PermissionLevelPicker,
  PermissionName,
  PermissionRemove,
  getPermissionName,
} from './PermissionListItem';
import { type ResourcePermission } from './types';

interface Props {
  title: string;
  permissionTooltip?: string;
  linkUsers?: boolean;
  items: ResourcePermission[];
  permissionLevels: string[];
  canSet: boolean;
  onRemove: (item: ResourcePermission) => void;
  onChange: (item: ResourcePermission, permission: string) => void;
}

const collator = new Intl.Collator(undefined, { sensitivity: 'base' });
const compareNames = (a: ResourcePermission, b: ResourcePermission) =>
  collator.compare(getPermissionName(a) ?? '', getPermissionName(b) ?? '');

/** The permission list as an InteractiveTable, sortable by name and permission. */
export const PermissionTable = ({
  title,
  permissionTooltip,
  linkUsers,
  items,
  permissionLevels,
  canSet,
  onRemove,
  onChange,
}: Props) => {
  const columns = useMemo<Array<Column<ResourcePermission>>>(() => {
    const level = (item: ResourcePermission) => permissionLevels.indexOf(item.permission);
    return [
      {
        id: 'avatar',
        header: '',
        disableGrow: true,
        cell: ({ row: { original } }) => <TableAvatar item={original} />,
      },
      {
        id: 'name',
        header: title,
        sortType: (a, b) => compareNames(a.original, b.original),
        cell: ({ row: { original } }) => <PermissionName item={original} linkUsers={linkUsers} />,
      },
      {
        id: 'inherited',
        header: '',
        disableGrow: true,
        cell: ({ row: { original } }) => <PermissionInherited item={original} />,
      },
      {
        id: 'permission',
        header: t('access-control.permission-list.permission', 'Permission'),
        // Permission levels sort by their order (e.g. Member before Admin), then by name.
        sortType: (a, b) => level(a.original) - level(b.original) || compareNames(a.original, b.original),
        cell: ({ row: { original } }) => (
          <PermissionLevelPicker
            item={original}
            permissionLevels={permissionLevels}
            canSet={canSet}
            onChange={onChange}
          />
        ),
      },
      {
        id: 'info',
        header: '',
        disableGrow: true,
        cell: ({ row: { original } }) => <PermissionInfo item={original} />,
      },
      {
        id: 'remove',
        header: '',
        disableGrow: true,
        cell: ({ row: { original } }) => <PermissionRemove item={original} canSet={canSet} onRemove={onRemove} />,
      },
    ];
  }, [title, linkUsers, permissionLevels, canSet, onRemove, onChange]);

  return (
    <InteractiveTable
      columns={columns}
      data={items}
      headerTooltips={permissionTooltip ? { permission: { content: permissionTooltip } } : undefined}
      getRowId={(item) => `${item.userId ?? ''}:${item.teamId ?? ''}:${item.builtInRole ?? ''}`}
    />
  );
};

// The list's avatar class is only sized inside the legacy filter table.
const TableAvatar = ({ item }: { item: ResourcePermission }) => {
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
