import { css } from '@emotion/css';
import { type ReactNode, useMemo, useState } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { Trans } from '@grafana/i18n';
import { Icon, Stack, Tooltip, useStyles2 } from '@grafana/ui';

import { PermissionListItem } from './PermissionListItem';
import { type ResourcePermission } from './types';

interface Props {
  title: string;
  permissionTooltip?: string;
  /** Lets the name and permission columns be sorted by clicking their headers. */
  sortable?: boolean;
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
  sortable,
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

  const [sort, setSort] = useState<Sort>();
  const sorted = useMemo(() => {
    if (!sort) {
      return computed;
    }
    const level = (item: ResourcePermission) => permissionLevels.indexOf(item.permission);
    const direction = sort.desc ? -1 : 1;
    return [...computed].sort((a, b) => {
      const byName = collator.compare(a[compareKey] ?? '', b[compareKey] ?? '');
      // Permission levels sort by their order (e.g. Member before Admin), then by name.
      return direction * (sort.column === 'permission' ? level(a) - level(b) || byName : byName);
    });
  }, [computed, sort, compareKey, permissionLevels]);

  const toggleSort = (column: SortColumn) =>
    setSort((current) => ({ column, desc: current?.column === column ? !current.desc : false }));

  if (computed.length === 0) {
    return null;
  }

  return (
    <div>
      <table className="filter-table gf-form-group">
        <thead>
          <tr>
            <th style={{ width: '1%' }} />
            {sortable ? (
              <SortableHeader column="name" sort={sort} onSort={toggleSort}>
                {title}
              </SortableHeader>
            ) : (
              <th>{title}</th>
            )}
            <th style={{ width: '1%' }} />

            {sortable ? (
              <SortableHeader
                column="permission"
                sort={sort}
                onSort={toggleSort}
                width="40%"
                tooltip={permissionTooltip}
              >
                <Trans i18nKey="access-control.permission-list.permission">Permission</Trans>
              </SortableHeader>
            ) : (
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
            )}

            <th style={{ width: '1%' }} />
            <th style={{ width: '1%' }} />
          </tr>
        </thead>
        <tbody>
          {sorted.map((item) => (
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

type SortColumn = 'name' | 'permission';
type Sort = { column: SortColumn; desc: boolean };

const collator = new Intl.Collator(undefined, { sensitivity: 'base' });

interface SortableHeaderProps {
  column: SortColumn;
  sort?: Sort;
  onSort: (column: SortColumn) => void;
  width?: string;
  tooltip?: string;
  children: ReactNode;
}

function SortableHeader({ column, sort, onSort, width, tooltip, children }: SortableHeaderProps) {
  const styles = useStyles2(getStyles);
  const active = sort?.column === column;

  return (
    <th style={width ? { width } : undefined} aria-sort={active ? (sort.desc ? 'descending' : 'ascending') : 'none'}>
      <Stack gap={0.5} alignItems="center">
        <button type="button" className={styles.sortButton} onClick={() => onSort(column)}>
          {children}
          {active && <Icon name={sort.desc ? 'arrow-down' : 'arrow-up'} size="sm" />}
        </button>
        {tooltip && (
          <Tooltip content={tooltip}>
            <Icon name="info-circle" />
          </Tooltip>
        )}
      </Stack>
    </th>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  sortButton: css({
    display: 'inline-flex',
    alignItems: 'center',
    gap: theme.spacing(0.5),
    padding: 0,
    border: 'none',
    background: 'none',
    color: 'inherit',
    font: 'inherit',
    fontWeight: 'inherit',
    cursor: 'pointer',
  }),
});
