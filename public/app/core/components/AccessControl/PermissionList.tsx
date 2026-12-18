import { useMemo } from 'react';

import { Trans } from '@grafana/i18n';
import { Box, Icon, Stack, Tooltip } from '@grafana/ui';

import { PermissionListItem } from './PermissionListItem';
import { PermissionTable } from './PermissionTable';
import { type ResourcePermission } from './types';

interface Props {
  title: string;
  permissionTooltip?: string;
  /** Shows the list as an InteractiveTable, sortable by name and permission. */
  interactiveTable?: boolean;
  /** Links users to their user page. */
  linkUsers?: boolean;
  compareKey: 'builtInRole' | 'userLogin' | 'team';
  items: ResourcePermission[];
  permissionLevels: string[];
  canSet: boolean;
  onRemove: (item: ResourcePermission) => void;
  onChange: (resourcePermission: ResourcePermission, permission: string) => void;
}

export const PermissionList = ({
  title,
  permissionTooltip,
  interactiveTable,
  linkUsers,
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

  if (computed.length === 0) {
    return null;
  }

  if (interactiveTable) {
    return (
      <Box marginBottom={3}>
        <PermissionTable
          title={title}
          permissionTooltip={permissionTooltip}
          linkUsers={linkUsers}
          items={computed}
          permissionLevels={permissionLevels}
          canSet={canSet}
          onRemove={onRemove}
          onChange={onChange}
        />
      </Box>
    );
  }

  return (
    <div>
      <table className="filter-table gf-form-group">
        <thead>
          <tr>
            <th style={{ width: '1%' }} />
            <th>{title}</th>
            <th style={{ width: '1%' }} />

            <th style={{ width: '40%' }}>
              <Stack gap={0.5} alignItems="center">
                <Trans i18nKey="access-control.permission-list.permission">Permission</Trans>
                {permissionTooltip && (
                  <Tooltip content={permissionTooltip}>
                    <Icon name="info-circle" />
                  </Tooltip>
                )}
              </Stack>
            </th>

            <th style={{ width: '1%' }} />
            <th style={{ width: '1%' }} />
          </tr>
        </thead>
        <tbody>
          {computed.map((item) => (
            <PermissionListItem
              item={item}
              onRemove={onRemove}
              onChange={onChange}
              canSet={canSet}
              key={item[compareKey]}
              permissionLevels={permissionLevels}
              linkUsers={linkUsers}
            />
          ))}
        </tbody>
      </table>
    </div>
  );
};
