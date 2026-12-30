import { useMemo } from 'react';

import { t } from '@grafana/i18n';
import { Box, type Column, InteractiveTable } from '@grafana/ui';

import {
  PermissionAvatar,
  PermissionInfo,
  PermissionInherited,
  PermissionLevelPicker,
  PermissionName,
  PermissionRemove,
} from './PermissionCells';
import { type ResourcePermission } from './types';

interface Props {
  title: string;
  permissionTooltip?: string;
  compareKey: 'builtInRole' | 'userLogin' | 'team';
  items: ResourcePermission[];
  permissionLevels: string[];
  canSet: boolean;
  onRemove: (item: ResourcePermission) => void;
  onChange: (resourcePermission: ResourcePermission, permission: string) => void;
}

const collator = new Intl.Collator(undefined, { sensitivity: 'base' });

// Fixed widths keep the columns aligned between the role, user, service account and team tables,
// which are separate tables stacked on top of each other.
const ICON_COLUMN_WIDTH = 40;
const PERMISSION_COLUMN_WIDTH = 240;

export const PermissionList = ({
  title,
  permissionTooltip,
  items,
  compareKey,
  permissionLevels,
  canSet,
  onRemove,
  onChange,
}: Props) => {
  const computed = useMemo(() => {
    const keep: { [key: string]: ResourcePermission } = {};
    for (let item of items) {
      const key = item[compareKey]!;
      if (!keep[key]) {
        keep[key] = item;
        continue;
      }

      if (item.actions.length > keep[key].actions.length) {
        keep[key] = item;
        continue;
      }

      // Determine which permission to keep for display
      // If the same permission has been applied more than once (i.e. one copy is ready kept)
      if (item.actions.length === keep[key].actions.length) {
        // replace the kept permission if it is managed and this item is not (i.e. it is inherited or provisioned)
        if (keep[key].isManaged && !item.isManaged) {
          keep[key] = item;
        }
      }
    }
    return Object.keys(keep).map((k) => keep[k]);
  }, [items, compareKey]);

  const columns = useMemo<Array<Column<ResourcePermission>>>(() => {
    const compareNames = (a: ResourcePermission, b: ResourcePermission) =>
      collator.compare(a[compareKey] ?? '', b[compareKey] ?? '');
    return [
      {
        id: 'avatar',
        header: '',
        width: ICON_COLUMN_WIDTH,
        cell: ({ row: { original } }) => <PermissionAvatar item={original} />,
      },
      {
        id: 'name',
        header: title,
        sortType: (a, b) => compareNames(a.original, b.original),
        cell: ({ row: { original } }) => <PermissionName item={original} />,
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
        width: PERMISSION_COLUMN_WIDTH,
        // Permission levels sort by their order (e.g. Member before Admin), then by name.
        sortType: (a, b) =>
          permissionLevels.indexOf(a.original.permission) - permissionLevels.indexOf(b.original.permission) ||
          compareNames(a.original, b.original),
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
        width: ICON_COLUMN_WIDTH,
        cell: ({ row: { original } }) => <PermissionRemove item={original} canSet={canSet} onRemove={onRemove} />,
      },
    ];
  }, [title, compareKey, permissionLevels, canSet, onRemove, onChange]);

  if (computed.length === 0) {
    return null;
  }

  return (
    <Box marginBottom={3}>
      <InteractiveTable
        columns={columns}
        data={computed}
        headerTooltips={permissionTooltip ? { permission: { content: permissionTooltip } } : undefined}
        // The items are unique by this key: it is what the duplicates above are merged on.
        getRowId={(item) => item[compareKey] ?? ''}
      />
    </Box>
  );
};
